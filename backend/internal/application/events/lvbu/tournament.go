package lvbu

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	ca "gxb.local/backend/v2/internal/application/characterasset"
	"gxb.local/backend/v2/internal/application/combat"
	appevents "gxb.local/backend/v2/internal/application/events"
	gen "gxb.local/backend/v2/internal/application/generation"
	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/lvbu"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/domain/topfloor"
	"gxb.local/backend/v2/internal/foundation/changes"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/receipt"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	tournamentResultWindow = 10 * time.Minute
	tournamentTerminalKind = "LVBU_TOURNAMENT_SETTLED"
	tournamentExpiredKind  = "LVBU_TOURNAMENT_EXPIRED"
	tournamentNearbyRows   = 2 * (d.TournamentOpponents + d.TournamentRounds)
)

// tournamentRound is one staged round of the current run. row is the frozen
// result row (opponent display, both teams, locator); its star is filled when
// the round is played.
type tournamentRound struct {
	opponent d.Opponent
	locator  cd.Locator
	attempt  ids.UUID
	row      d.Round
}

// tournamentScope is the actor, occurrence, progress row and pinned catalogue
// both 1431 transactions read.
type tournamentScope struct {
	occurrence *events.Occurrence
	state      d.State
	score      int64
	catalog    d.Catalog
	revision   string
}

// Battle answers 1431. It stages the whole run in one serializable transaction,
// resolves the rounds the stop rule allows, then terminals them and settles the
// ticket, the lvbu_coin reward and the ladder score in the receipt-bound
// transaction. Combat's START commits before any resolver work and TerminalTx
// needs the persisted resolution (internal/application/combat/ports.go:1-6), so
// the rounds take the arena playoffs shape: StartManyTx, detached resolution,
// then TerminalTx in the settling transaction.
func (s Service) Battle(c context.Context, a identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !s.ready() || s.Combat == nil || s.Directory == nil || !a.PlayerID.Valid() || op.ID.IsZero() || op.StartedAt.IsZero() {
		return nil, d.ErrUnavailable
	}
	op, err := s.pin(c, op)
	if err != nil {
		return nil, err
	}
	// CLIENT_BATTLE_ROUTE_V3 ruling 3: 1431 is the authenticated request that
	// starts and finishes the run, so only it builds the client battle decision.
	battle := appevents.NewRequestBattle(c, a, cd.ModeLvbuTournament)
	id := receipt.Identity{OwnerKind: "player", OwnerKey: strconv.FormatInt(int64(a.PlayerID), 10), Domain: "events", Operation: "lvbu-1431", SemanticKey: op.ID.String()}
	fingerprint, err := receipt.FingerprintRequest(struct{}{})
	if err != nil {
		return nil, err
	}
	// A retried operation replays the committed reply before it reads the
	// ticket: the debit already happened and must not refuse the replay.
	if stored, found, err := s.ReceiptRead.Find(c, id); err != nil {
		return nil, err
	} else if found {
		if stored.RequestFingerprint != fingerprint {
			return nil, &receipt.ConflictError{Identity: id}
		}
		var replayed map[string]any
		if err := json.Unmarshal(stored.ResultPayload, &replayed); err != nil {
			return nil, d.ErrUnavailable
		}
		return replayed, nil
	}
	recordID := op.ID
	staged := []tournamentRound{}
	// admissionPaid is true only when this request replaces a run that already
	// paid: the replacement inherits that admission and must not debit again.
	admissionPaid := false
	if _, _, err := s.Timed.Run(c, op, modeProfile(), tx.Options{Isolation: tx.Serializable}, retry(), nil, func(c context.Context, sc gen.TimedScope) error {
		// The run retries this closure; a rolled-back attempt must not carry its
		// paid admission, or its identity, into the next one.
		recordID = op.ID
		admissionPaid = false
		scope, err := s.tournamentScope(c, sc, a)
		if err != nil {
			return err
		}
		// A stock re-send carries a new operation id but the same held request:
		// the pending record is the run's identity, so the re-send continues its
		// waves instead of buying a second ticket.
		pending, found, err := s.Store.ReadPendingLvbuRecordTx(c, sc.Tx, a.PlayerID, scope.occurrence.ID)
		if err != nil {
			return err
		}
		if found {
			replaced, err := s.retireStaleTournamentRun(c, sc, pending)
			if err != nil {
				return err
			}
			if !replaced {
				recordID = pending.ID
				staged, err = s.resumeTournamentRounds(c, sc.Tx, pending)
				return err
			}
			admissionPaid = true
		}
		ticketID := int64(0)
		if !admissionPaid {
			ticketID, err = scope.catalog.MiscInt("lvbu_match_ticket")
			if err != nil {
				return d.ErrUnavailable
			}
			ticket, _, err := s.Stacks.ReadStackTx(c, sc.Tx, a.PlayerID, ticketID)
			if err != nil {
				return err
			}
			if ticket.Quantity < 1 {
				return fmt.Errorf("%w: no tournament ticket", d.ErrRefused)
			}
		}
		selfTeam := scope.state.PartnerIDs
		var opponents []d.Opponent
		if admissionPaid {
			// Anti-exploit: a replacement reuses the retired run's exact frozen
			// opponents and the formation it froze, so neither a lost round nor a
			// retry can re-roll the pairing or counter-pick the player's team.
			opponents, selfTeam, err = frozenTournamentRun(pending)
			if err != nil {
				return err
			}
		} else {
			profile, found, err := s.Directory.ProfileTx(c, sc.Tx, a.PlayerID)
			if err != nil {
				return err
			}
			if !found {
				return d.ErrUnavailable
			}
			starterTeam, err := scope.catalog.StartTeam()
			if err != nil {
				return err
			}
			candidates, err := s.Store.LvbuCandidatesTx(c, sc.Tx, scope.occurrence.ID, a.PlayerID, scope.score, tournamentNearbyRows, starterTeam)
			if err != nil {
				return err
			}
			stream := cd.NewStream(sc.Operation.Operation().Derive("events.lvbu/1431/opponents/v1", 0))
			pool := make([]d.Opponent, 0, len(candidates))
			for _, candidate := range candidates {
				pool = append(pool, d.Opponent{PlayerID: int64(candidate.Player), Score: candidate.Score, PartnerIDs: candidate.PartnerIDs})
			}
			met := map[int64]bool{}
			opponents = make([]d.Opponent, 0, d.TournamentRounds)
			for round := 0; round < d.TournamentRounds; round++ {
				picked, found, err := d.PickOpponent(pool, scope.score, met, stream)
				if err != nil {
					return err
				}
				if !found {
					picked, err = s.robotOpponent(c, sc, scope.catalog, scope.revision, profile.Level, stream)
					if err != nil {
						return err
					}
				}
				if picked.PlayerID > 0 {
					face, found, err := s.Directory.ProfileTx(c, sc.Tx, identity.PlayerID(picked.PlayerID))
					if err != nil {
						return err
					}
					if !found {
						return d.ErrUnavailable
					}
					picked.Name, picked.AvatarID, picked.AvatarFrameID = face.Name, face.AvatarID, face.AvatarFrameID
					picked.Lev, picked.ConquerLev, picked.ConquerLoopID = face.Level, face.ConquerLevel, face.ConquerLoopID
					met[picked.PlayerID] = true
				}
				opponents = append(opponents, picked)
			}
		}
		coherent, err := ca.NewCoherentReadScope(tx.Scope{Tx: sc.Tx, Operation: sc.Operation.Operation(), Attempt: sc.Attempt, Options: sc.Options}, scope.revision, sc.Operation.DecisionAt())
		if err != nil {
			return err
		}
		requests := make([]combat.StartRequest, 0, len(opponents))
		locators := make([]cd.Locator, 0, len(opponents))
		for index, opponent := range opponents {
			// I11A_EVENT_LVBU_L3_V1 section 1 freezes the occurrence id as the
			// authority scope; the bench samples the run through the owning player
			// (A-263), never through this numeric scope.
			locator := cd.Locator{DomainKind: d.TournamentFamily, AuthorityScope: strconv.FormatInt(scope.occurrence.ID, 10), DomainLocator: fmt.Sprintf("%s:%d", recordID, index+1)}
			// START_REPLAY_IDENTITY_V1 ruling 1: the stage holds the opponent,
			// never the player's chosen team, so a changed team replays the frozen
			// START instead of conflicting.
			stageOpponent := "player:" + strconv.FormatInt(opponent.PlayerID, 10)
			if opponent.PlayerID == 0 {
				stageOpponent = "robot:" + d.FormatPipeIDs(opponent.PartnerIDs)
			}
			payload, err := cd.CanonicalJSON(map[string]any{"record": recordID.String(), "round": index + 1, "opponent": stageOpponent, "revision": scope.revision})
			if err != nil {
				return err
			}
			digest := sha256.Sum256(payload)
			requests = append(requests, combat.StartRequest{Mode: cd.ModeLvbuTournament, Actor: a, Locator: locator, GenerationRef: tournamentGeneration(scope.occurrence.ID),
				StartFingerprint: hex.EncodeToString(digest[:]), ResultDeadline: sc.Operation.DecisionAt().Add(tournamentResultWindow), Battle: tournamentBattle(selfTeam, opponent.PartnerIDs)})
			locators = append(locators, locator)
		}
		started, err := s.Combat.StartManyTx(c, sc.Tx, coherent, requests)
		if err != nil {
			return err
		}
		if len(started) != len(opponents) {
			return d.ErrUnavailable
		}
		// The ticket is spent when the run is admitted, not when it settles: the
		// run can span several stock re-sends (each batch is a new request), and
		// a ticket spent elsewhere in between must never strand a pending run.
		// It follows START, so the transaction keeps I9_MODE_FRAMEWORK_V2 F14's
		// Combat (609) before I5 (610+) lock rank.
		if !admissionPaid {
			if err := s.debit(c, sc, a.PlayerID, d.Cost{Items: []d.ItemCost{{ItemID: ticketID, Amount: 1}}}, map[string]int64{}); err != nil {
				return err
			}
		}
		staged = staged[:0]
		for index, round := range started {
			staged = append(staged, tournamentRound{opponent: opponents[index], locator: locators[index], attempt: round.Attempt.ID,
				row: tournamentRoundRow(tournamentRound{opponent: opponents[index], locator: locators[index]}, selfTeam, 0)})
		}
		recordRounds := make([]d.Round, len(staged))
		for index := range staged {
			recordRounds[index] = staged[index].row
		}
		// The pending row is the re-send's resume point. It carries no win or
		// loss until settlement, so the record list never shows a run in flight.
		if err := s.Store.InsertLvbuRecordTx(c, sc.Tx, d.Record{ID: recordID, OccurrenceID: scope.occurrence.ID, PlayerID: a.PlayerID,
			CreatedAt: sc.Operation.DecisionAt().UTC(), Rounds: recordRounds}); err != nil {
			return err
		}
		return nil
	}); err != nil {
		return nil, err
	}
	played, err := s.resolveTournament(c, op, staged, battle)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	_, result, err := s.Timed.Run(c, op, modeProfile(), tx.Options{Isolation: tx.Serializable}, retry(), timedReceipt{receipt.Resolver{Reader: s.ReceiptRead, Identity: id, Fingerprint: fingerprint}}, func(c context.Context, sc gen.TimedScope) error {
		scope, err := s.tournamentScope(c, sc, a)
		if err != nil {
			return err
		}
		stored, found, err := s.Receipts.FindTx(c, sc.Tx, id)
		if err != nil {
			return err
		}
		if found {
			if stored.RequestFingerprint != fingerprint {
				return &receipt.ConflictError{Identity: id}
			}
			return json.Unmarshal(stored.ResultPayload, &out)
		}
		out, err = s.settleTournamentRun(c, sc, a, scope, recordID, played)
		if errors.Is(err, errTournamentSettled) {
			record, found, readErr := s.Store.ReadLvbuRecordTx(c, sc.Tx, a.PlayerID, recordID)
			if readErr != nil {
				return readErr
			}
			if !found {
				return d.ErrUnavailable
			}
			out = tournamentReply(record)
			err = nil
		}
		if err != nil {
			return err
		}
		raw, err := json.Marshal(out)
		if err != nil {
			return err
		}
		r, err := receipt.New(sc.Operation.Operation(), id, d.PolicyID, "gxb.events.lvbu.v1", raw, fingerprint)
		if err != nil {
			return err
		}
		r.PolicyVersion, r.ActorAccountUID, r.ContextID = d.PolicyID, string(a.AccountUID), a.ContextID.UUID()
		_, err = s.Receipts.PutTx(c, sc.Tx, r)
		return err
	})
	if err == nil && result.Reconciled {
		stored, ok := result.Evidence.(receipt.Receipt)
		if !ok {
			return nil, d.ErrUnavailable
		}
		err = json.Unmarshal(stored.ResultPayload, &out)
	}
	return out, err
}

// resolveTournament runs the round resolutions outside any lock and stops at
// the registered stop rule. A round that already holds a result (an uploaded
// client result or a server resolution) is resolved first, so the wave issued
// next is computed from the run's real score: a round the stop rule can no
// longer reach is never issued. The wave itself goes to the batch issue API on
// the authenticated request; its deferral ends the request with no settlement.
func (s Service) resolveTournament(c context.Context, op operation.Context, staged []tournamentRound, battle appevents.RequestBattle) ([]tournamentRound, error) {
	wins, losses := int64(0), int64(0)
	played := make([]tournamentRound, 0, len(staged))
	next := 0
	for next < len(staged) && !d.TournamentOver(wins, losses) {
		ready := 0
		for next+ready < len(staged) {
			settled, err := s.roundHoldsResult(c, staged[next+ready].attempt)
			if err != nil {
				return nil, err
			}
			if !settled {
				break
			}
			ready++
		}
		width := ready
		if width == 0 {
			// The most rounds that can still be played before the stop rule is
			// settled: the wins still needed plus the losses still allowed, one of
			// which is the deciding round. The batch caps the width it issues.
			width = int(min(d.TournamentWins-wins+d.TournamentLosses-losses-1, int64(len(staged)-next)))
		}
		stars, err := s.resolveRoundBatch(c, op, staged[next:next+width], battle)
		if err != nil {
			return nil, err
		}
		for index := 0; index < width && !d.TournamentOver(wins, losses); index++ {
			if stars[index] > 0 {
				wins++
			} else {
				losses++
			}
			round := staged[next+index]
			round.row.Star = stars[index]
			played = append(played, round)
		}
		next += width
	}
	return played, nil
}

// errTournamentSettled reports a run that another operation already settled.
// The guarded record update is the exactly-once fence, so the loser of a race
// writes no reward and no score.
var errTournamentSettled = errors.New("lvbu: the run is already settled")

// settleTournamentRun terminals the played rounds and settles the run inside
// sc.Tx: the record, the lvbu_coin reward and the ladder score commit together.
func (s Service) settleTournamentRun(c context.Context, sc gen.TimedScope, a identity.ActorContext, scope tournamentScope, recordID ids.UUID, played []tournamentRound) (map[string]any, error) {
	balances := map[string]int64{}
	at := sc.Operation.DecisionAt()
	rounds := make([]d.Round, 0, len(played))
	wins, losses := int64(0), int64(0)
	for index, round := range played {
		settled, err := s.Combat.TerminalTx(c, sc.Tx, combat.TerminalRequest{Locator: round.locator, GenerationRef: tournamentGeneration(scope.occurrence.ID), TerminalKind: tournamentTerminalKind,
			SemanticReceiptID: fmt.Sprintf("lvbu-tournament:%s:%d", recordID, index+1), At: at})
		if err != nil {
			return nil, err
		}
		star := settled.Resolution.Outcome.Star
		if star > 0 {
			wins++
		} else {
			losses++
		}
		round.row.Star = star
		rounds = append(rounds, round.row)
		if d.TournamentOver(wins, losses) {
			break
		}
	}
	reward, err := d.MatchRewardFor(scope.catalog, wins)
	if err != nil {
		return nil, err
	}
	upStar, err := s.upHeroStar(c, sc, scope.catalog, a.PlayerID)
	if err != nil {
		return nil, err
	}
	rate, err := d.UpRateForStar(scope.catalog, upStar)
	if err != nil {
		return nil, err
	}
	dollars := d.RewardDollars(reward.Dollars, rate)
	// Settlement completes the pending row staging inserted: one durable record
	// per run, never a second row. A run another caller already settled matches
	// no row, so its reward and score are not written a second time.
	record := d.Record{ID: recordID, OccurrenceID: scope.occurrence.ID, PlayerID: a.PlayerID, CreatedAt: at, Wins: wins, Losses: losses, Dollars: dollars, Rounds: rounds}
	settledNow, err := s.Store.SettleLvbuRecordTx(c, sc.Tx, record)
	if err != nil {
		return nil, err
	}
	if !settledNow {
		return nil, errTournamentSettled
	}
	grants := []d.Grant{}
	if dollars > 0 {
		grants = append(grants, d.Grant{ResourceKey: "lvbu_coin", Amount: dollars})
	}
	if err := s.settle(c, sc, a, scope.occurrence, "1431", grants); err != nil {
		return nil, err
	}
	score := scope.score + reward.Point
	if err := s.Store.SaveLvbuStateTx(c, sc.Tx, a.PlayerID, scope.occurrence.ID, scope.state, score, at); err != nil {
		return nil, err
	}
	out := tournamentReply(record)
	recorded, _ := changes.Recorded(c)
	for key, amount := range recorded {
		balances[key] = amount
	}
	changes.WriteEconomy(out, balances)
	return out, nil
}

// tournamentReply renders a stored run as the stock 1431 reply.
func tournamentReply(record d.Record) map[string]any {
	rows := make([]any, 0, len(record.Rounds))
	for _, round := range record.Rounds {
		rows = append(rows, round.Reply())
	}
	return map[string]any{"battle_result": rows, "dollars": record.Dollars, "wins": record.Wins}
}

// roundHoldsResult reports whether a staged round already has a resolution to
// load instead of a job to issue.
func (s Service) roundHoldsResult(c context.Context, attempt ids.UUID) (bool, error) {
	current, found, err := s.Combat.AttemptTx(c, s.Fresh, attempt)
	if err != nil {
		return false, err
	}
	if !found {
		return false, d.ErrUnavailable
	}
	return current.State != cd.Staged || current.ResolutionHash != "", nil
}

// resolveRoundBatch sends one wave through the batch issue API and returns its
// stars in wave order. A deferral is returned unchanged.
func (s Service) resolveRoundBatch(c context.Context, op operation.Context, wave []tournamentRound, battle appevents.RequestBattle) ([]int64, error) {
	attempts := make([]ids.UUID, len(wave))
	for index := range wave {
		attempts[index] = wave[index].attempt
	}
	resolved, err := battle.ResolveBatch(c, s.Combat, op, attempts)
	if err != nil {
		return nil, err
	}
	if len(resolved) != len(wave) {
		return nil, d.ErrUnavailable
	}
	stars := make([]int64, len(resolved))
	for index := range resolved {
		stars[index] = resolved[index].Resolution.Outcome.Star
	}
	return stars, nil
}

// retireStaleTournamentRun ends a pending run that can no longer settle: a
// required round failed permanently, or every open round is already closable.
// It closes every open round atomically and removes the record so it is no
// longer the resume point.
//
// The prefix check protects the stop rule: rounds are scanned in order and
// their resolved stars tally the run's wins and losses. Once the run is
// decided, retirement stops and reports false, so a player cannot escape an
// already-lost run by failing a later round. A run with a live open round and
// no permanent failure stays resumable and also reports false.
func (s Service) retireStaleTournamentRun(c context.Context, sc gen.TimedScope, record d.Record) (bool, error) {
	at := sc.Operation.DecisionAt()
	open := make([]cd.Attempt, 0, len(record.Rounds))
	wins, losses := int64(0), int64(0)
	readyPrefix := true
	permanentFailure := false
	allClosable := true
	for _, row := range record.Rounds {
		current, found, err := s.Combat.CurrentAttemptTx(c, sc.Tx, row.Locator)
		if err != nil {
			return false, err
		}
		if !found {
			return false, fmt.Errorf("%w: pending run %s round %s", d.ErrUnavailable, record.ID, row.Locator.DomainLocator)
		}
		if !current.Attempt.Unresolved() {
			continue
		}
		if current.Attempt.State == cd.ResolutionReady {
			if readyPrefix {
				resolved, resolvedFound, err := s.Combat.ResolutionTx(c, sc.Tx, current.Attempt.ID)
				if err != nil {
					return false, err
				}
				if !resolvedFound {
					return false, fmt.Errorf("%w: pending run %s round %s has no resolution", d.ErrUnavailable, record.ID, row.Locator.DomainLocator)
				}
				if resolved.Resolution.Outcome.Star > 0 {
					wins++
				} else {
					losses++
				}
				if d.TournamentOver(wins, losses) {
					return false, nil
				}
			}
		} else {
			readyPrefix = false
		}
		if current.Attempt.State == cd.Staged && current.Attempt.ResolverStatus == cd.ResolverPermanentFailed {
			permanentFailure = true
		}
		if !current.Attempt.Closable(at) {
			allClosable = false
		}
		open = append(open, current.Attempt)
	}
	if len(open) == 0 || !permanentFailure && !allClosable {
		return false, nil
	}
	requests := make([]combat.TerminalRequest, 0, len(open))
	for _, attempt := range open {
		requests = append(requests, combat.TerminalRequest{Locator: attempt.Locator, GenerationRef: attempt.GenerationRef,
			TerminalKind: tournamentExpiredKind, SemanticReceiptID: "lvbu-tournament-expired:" + attempt.ID.String(), At: at})
	}
	if _, err := s.Combat.CloseFailedRunTx(c, sc.Tx, requests); err != nil {
		return false, err
	}
	if err := s.Store.DeletePendingLvbuRecordTx(c, sc.Tx, record); err != nil {
		return false, err
	}
	return true, nil
}

// frozenTournamentRun rebuilds the retired run's exact frozen opponents and
// the player's frozen formation from its record rows, so a replacement neither
// re-draws opponents nor reads a formation the player may have changed since.
func frozenTournamentRun(record d.Record) ([]d.Opponent, []int64, error) {
	if len(record.Rounds) == 0 {
		return nil, nil, d.ErrUnavailable
	}
	self, err := d.ParsePipeIDs(record.Rounds[0].SelfTeam)
	if err != nil || len(self) != d.TeamSize {
		return nil, nil, d.ErrUnavailable
	}
	opponents := make([]d.Opponent, 0, len(record.Rounds))
	for _, row := range record.Rounds {
		enemy, err := d.ParsePipeIDs(row.EnemyTeam)
		if err != nil || len(enemy) != d.TeamSize {
			return nil, nil, d.ErrUnavailable
		}
		opponents = append(opponents, d.Opponent{PlayerID: row.PlayerID, PartnerIDs: enemy, Name: row.PlayerName,
			AvatarID: row.AvatarID, AvatarFrameID: row.AvatarFrameID, Lev: row.Lev, ConquerLev: row.ConquerLev,
			ConquerLoopID: row.ConquerLoopID, Robot: row.PlayerID == 0})
	}
	return opponents, self, nil
}

// resumeTournamentRounds rebuilds the staged rounds of a pending run from its
// record; the record froze each round's locator, opponent and both teams.
func (s Service) resumeTournamentRounds(c context.Context, q tx.Queryer, record d.Record) ([]tournamentRound, error) {
	staged := make([]tournamentRound, 0, len(record.Rounds))
	for _, row := range record.Rounds {
		current, found, err := s.Combat.CurrentAttemptTx(c, q, row.Locator)
		if err != nil {
			return nil, err
		}
		if !found {
			return nil, d.ErrUnavailable
		}
		staged = append(staged, tournamentRound{locator: row.Locator, attempt: current.Attempt.ID, row: row})
	}
	return staged, nil
}

// tournamentScope is the shared read side of both 1431 transactions: the actor
// fence, the player root, the occurrence lock and the 1083 state row.
func (s Service) tournamentScope(c context.Context, sc gen.TimedScope, a identity.ActorContext) (tournamentScope, error) {
	at := sc.Operation.DecisionAt()
	if err := s.Fence.FenceActorTx(c, sc.Tx, a, at); err != nil {
		return tournamentScope{}, err
	}
	roots, err := s.Players.LockPlayerRootsTx(c, sc.Tx, a.LogicalServerID, []identity.PlayerID{a.PlayerID})
	if err != nil {
		return tournamentScope{}, err
	}
	if len(roots) != 1 {
		return tournamentScope{}, fmt.Errorf("%w: player root", d.ErrUnavailable)
	}
	found, err := s.Events.ActiveOccurrenceTx(c, sc.Tx, int64(a.LogicalServerID), d.ActivityID, at)
	if err != nil {
		return tournamentScope{}, err
	}
	if found == nil {
		return tournamentScope{}, fmt.Errorf("%w: the activity is not running", d.ErrRefused)
	}
	locked, err := s.Events.LockOccurrenceSharedTx(c, sc.Tx, found.ID)
	if err != nil {
		return tournamentScope{}, err
	}
	if locked == nil || locked.State(at) != events.PhaseRunning {
		return tournamentScope{}, fmt.Errorf("%w: the activity is not running", d.ErrRefused)
	}
	return s.tournamentCatalogScope(c, sc, locked, a.PlayerID)
}

// tournamentCatalogScope is the shared read side after the occurrence row is
// locked: the definition, the pinned catalogue and the locked progress row.
func (s Service) tournamentCatalogScope(c context.Context, sc gen.TimedScope, occurrence *events.Occurrence, player identity.PlayerID) (tournamentScope, error) {
	at := sc.Operation.DecisionAt()
	definition, err := s.Events.DefinitionTx(c, sc.Tx, occurrence.ActivityID, occurrence.DefinitionRevision)
	if err != nil {
		return tournamentScope{}, err
	}
	if definition == nil || definition.Body.Archetype != events.ArchetypeMinigame {
		return tournamentScope{}, fmt.Errorf("%w: occurrence %d definition", d.ErrUnavailable, occurrence.ID)
	}
	revision, _ := sc.Operation.Operation().Policies.Get("content")
	catalog, err := s.Content.EventLvbuCatalogTx(c, sc.Tx, revision)
	if err != nil {
		return tournamentScope{}, err
	}
	initial, err := d.Initial(catalog, modes.Day(at))
	if err != nil {
		return tournamentScope{}, err
	}
	state, score, err := s.Store.LockLvbuStateTx(c, sc.Tx, player, occurrence.ID, initial, at)
	if err != nil {
		return tournamentScope{}, err
	}
	state = d.ResetDaily(state, modes.Day(at))
	if err := state.Validate(); err != nil {
		return tournamentScope{}, err
	}
	return tournamentScope{occurrence: occurrence, state: state, score: score, catalog: catalog, revision: revision}, nil
}

func (s Service) robotOpponent(c context.Context, sc gen.TimedScope, catalog d.Catalog, revision string, playerLevel int64, stream *cd.Stream) (d.Opponent, error) {
	names, err := s.Content.TopFloorCatalogTx(c, sc.Tx, revision)
	if err != nil {
		return d.Opponent{}, err
	}
	team := int64(stream.Uniform(uint64(topfloor.RobotTeams))) + 1
	heroes, err := d.RobotTeam(catalog, stream)
	if err != nil {
		return d.Opponent{}, err
	}
	return d.Opponent{PartnerIDs: heroes, Name: names.RobotName(team), AvatarID: names.RobotAvatarID, AvatarFrameID: names.RobotFrameID, Lev: playerLevel, Robot: true}, nil
}

// upHeroStar reads the existing Character roster once: the up hero's star, or
// zero when the player does not own it (the client's getHeroIgnoreAwaken).
func (s Service) upHeroStar(c context.Context, sc gen.TimedScope, catalog d.Catalog, player identity.PlayerID) (int64, error) {
	upHero, err := d.TournamentUpHero(catalog)
	if err != nil {
		return 0, err
	}
	heroes, err := s.Roster.ListHeroesTx(c, sc.Tx, player)
	if err != nil {
		return 0, err
	}
	hero, owned := heroByOrigin(heroes, upHero)
	if !owned || hero.Star < 0 {
		return 0, nil
	}
	return hero.Star, nil
}

func tournamentBattle(self, enemy []int64) combat.BattleRequest {
	return combat.BattleRequest{CampaignType: d.TournamentCampaignType, BattleID: d.TournamentBattleID,
		TeamA: tournamentParticipants(self), WavesB: [][]combat.Participant{tournamentParticipants(enemy)},
		Context: &cd.BattleContext{Transform: d.TournamentTemplateProfileID}}
}

func tournamentParticipants(team []int64) []combat.Participant {
	out := make([]combat.Participant, 0, len(team))
	for _, tableID := range team {
		out = append(out, combat.Participant{Origin: cd.Template, Kind: cd.HeroActor, Identity: tableID, TemplateParams: d.TournamentTemplate(tableID)})
	}
	return out
}

func tournamentRoundRow(round tournamentRound, self []int64, star int64) d.Round {
	return d.Round{PlayerID: round.opponent.PlayerID, PlayerName: round.opponent.Name, AvatarID: round.opponent.AvatarID, AvatarFrameID: round.opponent.AvatarFrameID,
		Lev: round.opponent.Lev, ConquerLev: round.opponent.ConquerLev, ConquerLoopID: round.opponent.ConquerLoopID,
		SelfTeam: d.FormatPipeIDs(self), EnemyTeam: d.FormatPipeIDs(round.opponent.PartnerIDs), Star: star, Locator: round.locator}
}

func tournamentGeneration(occurrenceID int64) string {
	return fmt.Sprintf("%s/%d", d.TournamentGeneration, occurrenceID)
}

// ladderScore reads the score column of one state row; absent is zero.
func (s Service) ladderScore(c context.Context, q tx.Queryer, player identity.PlayerID, occurrenceID int64) (int64, error) {
	_, score, found, err := s.Store.ReadLvbuStateTx(c, q, player, occurrenceID)
	if err != nil || !found {
		return 0, err
	}
	return score, nil
}

// RecordList answers 1432: the player's newest records of this occurrence.
func (s Service) RecordList(c context.Context, a identity.ActorContext, op operation.Context) ([]map[string]any, error) {
	if !s.ready() || !a.PlayerID.Valid() || op.ID.IsZero() {
		return nil, d.ErrUnavailable
	}
	var out []map[string]any
	if _, _, err := s.Timed.Run(c, op, modeProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, retry(), nil, func(c context.Context, sc gen.TimedScope) error {
		if err := s.Fence.FenceActorTx(c, sc.Tx, a, sc.Operation.DecisionAt()); err != nil {
			return err
		}
		occurrence, err := s.Events.ActiveOccurrenceTx(c, sc.Tx, int64(a.LogicalServerID), d.ActivityID, sc.Operation.DecisionAt())
		if err != nil {
			return err
		}
		if occurrence == nil {
			return fmt.Errorf("%w: the activity is not running", d.ErrRefused)
		}
		records, err := s.Store.ReadLvbuRecordsTx(c, sc.Tx, a.PlayerID, occurrence.ID, d.TournamentRecordsKept)
		if err != nil {
			return err
		}
		out = make([]map[string]any, 0, len(records))
		for _, record := range records {
			list := make([]any, 0, len(record.Rounds))
			for _, round := range record.Rounds {
				list = append(list, round.Reply())
			}
			out = append(out, map[string]any{"record_id": record.ID.String(), "wins": record.Wins, "list": list})
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return out, nil
}

// BattleReport answers 1433 from the stored server report; a missing or expired
// report is served with no content so the client shows its out-of-date toast.
func (s Service) BattleReport(c context.Context, a identity.ActorContext, recordID ids.UUID, index int64, op operation.Context) (map[string]any, error) {
	if !s.ready() || s.Combat == nil || !a.PlayerID.Valid() || recordID.IsZero() || op.ID.IsZero() {
		return nil, d.ErrUnavailable
	}
	registration, found := cd.LookupMode(cd.ModeLvbuTournament)
	if !found || registration.Retention == nil {
		return nil, d.ErrUnavailable
	}
	var out map[string]any
	if _, _, err := s.Timed.Run(c, op, modeProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, retry(), nil, func(c context.Context, sc gen.TimedScope) error {
		if err := s.Fence.FenceActorTx(c, sc.Tx, a, sc.Operation.DecisionAt()); err != nil {
			return err
		}
		record, found, err := s.Store.ReadLvbuRecordTx(c, sc.Tx, a.PlayerID, recordID)
		if err != nil {
			return err
		}
		if !found {
			return fmt.Errorf("%w: record %s", d.ErrRefused, recordID)
		}
		if index < 1 || index > int64(len(record.Rounds)) {
			return fmt.Errorf("%w: round %d", d.ErrInvalid, index)
		}
		out = map[string]any{"report": []any{map[string]any{}}}
		current, found, err := s.Combat.CurrentAttemptTx(c, sc.Tx, record.Rounds[index-1].Locator)
		if err != nil || !found {
			return err
		}
		resolved, served, err := s.Combat.ReplayTx(c, sc.Tx, current.Attempt.ID, *registration.Retention, sc.Operation.DecisionAt())
		if err != nil {
			return err
		}
		if served {
			out = map[string]any{"report": []any{map[string]any{"content": string(resolved.Report)}}}
		}
		return nil
	}); err != nil {
		return nil, err
	}
	return out, nil
}

// RankInfo answers 1436: the player's score and rank and the top hundred rows of
// the occurrence ladder, named through the I4 player directory projection.
func (s Service) RankInfo(c context.Context, a identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !s.ready() || s.Directory == nil || !a.PlayerID.Valid() || op.ID.IsZero() {
		return nil, d.ErrUnavailable
	}
	out := map[string]any{"self_score": int64(0), "self_rank": int64(0), "list": []any{}}
	if _, _, err := s.Timed.Run(c, op, modeProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, retry(), nil, func(c context.Context, sc gen.TimedScope) error {
		if err := s.Fence.FenceActorTx(c, sc.Tx, a, sc.Operation.DecisionAt()); err != nil {
			return err
		}
		occurrence, err := s.Events.ActiveOccurrenceTx(c, sc.Tx, int64(a.LogicalServerID), d.ActivityID, sc.Operation.DecisionAt())
		if err != nil {
			return err
		}
		if occurrence == nil {
			return fmt.Errorf("%w: the activity is not running", d.ErrRefused)
		}
		score, err := s.ladderScore(c, sc.Tx, a.PlayerID, occurrence.ID)
		if err != nil {
			return err
		}
		rank := int64(0)
		if score > 0 {
			rank, err = s.Store.LvbuSelfRankTx(c, sc.Tx, occurrence.ID, a.PlayerID, score)
			if err != nil {
				return err
			}
		}
		rows, err := s.Store.LvbuLadderTx(c, sc.Tx, occurrence.ID, d.TournamentRankLimit)
		if err != nil {
			return err
		}
		list := make([]any, 0, len(rows))
		for _, row := range rows {
			profile, found, err := s.Directory.ProfileTx(c, sc.Tx, row.Player)
			if err != nil {
				return err
			}
			if !found {
				return d.ErrUnavailable
			}
			list = append(list, map[string]any{"player_id": int64(row.Player), "player_name": profile.Name, "avatar_id": profile.AvatarID,
				"avatar_frame_id": profile.AvatarFrameID, "lev": profile.Level, "conquer_lev": profile.ConquerLevel, "conquer_loop_id": profile.ConquerLoopID, "score": row.Score})
		}
		out = map[string]any{"self_score": score, "self_rank": rank, "list": list}
		return nil
	}); err != nil {
		return nil, err
	}
	return out, nil
}
