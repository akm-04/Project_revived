package lvbu

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"sync"
	"time"

	ca "gxb.local/backend/v2/internal/application/characterasset"
	"gxb.local/backend/v2/internal/application/combat"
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
	tournamentNearbyRows   = 2 * (d.TournamentOpponents + d.TournamentRounds)
	// Rounds resolved at once; matches the default combat worker count on the
	// 12-CPU host. Each staged outcome is fixed at START, so resolving a round
	// past the stop rule changes nothing the player sees.
	tournamentResolveWave = 4
)

// tournamentRound is one staged round of the current run.
type tournamentRound struct {
	opponent d.Opponent
	locator  cd.Locator
	attempt  ids.UUID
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
	if _, _, err := s.Timed.Run(c, op, modeProfile(), tx.Options{Isolation: tx.Serializable}, retry(), nil, func(c context.Context, sc gen.TimedScope) error {
		scope, err := s.tournamentScope(c, sc, a)
		if err != nil {
			return err
		}
		ticketID, err := scope.catalog.MiscInt("lvbu_match_ticket")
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
		opponents := make([]d.Opponent, 0, d.TournamentRounds)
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
		coherent, err := ca.NewCoherentReadScope(tx.Scope{Tx: sc.Tx, Operation: sc.Operation.Operation(), Attempt: sc.Attempt, Options: sc.Options}, scope.revision, sc.Operation.DecisionAt())
		if err != nil {
			return err
		}
		requests := make([]combat.StartRequest, 0, len(opponents))
		locators := make([]cd.Locator, 0, len(opponents))
		for index, opponent := range opponents {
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
				StartFingerprint: hex.EncodeToString(digest[:]), ResultDeadline: sc.Operation.DecisionAt().Add(tournamentResultWindow), Battle: tournamentBattle(scope.state.PartnerIDs, opponent.PartnerIDs)})
			locators = append(locators, locator)
		}
		started, err := s.Combat.StartManyTx(c, sc.Tx, coherent, requests)
		if err != nil {
			return err
		}
		if len(started) != len(opponents) {
			return d.ErrUnavailable
		}
		staged = staged[:0]
		for index, round := range started {
			staged = append(staged, tournamentRound{opponent: opponents[index], locator: locators[index], attempt: round.Attempt.ID})
		}
		return nil
	}); err != nil {
		return nil, err
	}
	played, err := s.resolveTournament(c, op, staged)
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
		ticketID, err := scope.catalog.MiscInt("lvbu_match_ticket")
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
		balances := map[string]int64{}
		if err := s.debit(c, sc, a.PlayerID, d.Cost{Items: []d.ItemCost{{ItemID: ticketID, Amount: 1}}}, balances); err != nil {
			return err
		}
		at := sc.Operation.DecisionAt()
		rounds := make([]d.Round, 0, len(played))
		wins, losses := int64(0), int64(0)
		for index, round := range played {
			settled, err := s.Combat.TerminalTx(c, sc.Tx, combat.TerminalRequest{Locator: round.locator, GenerationRef: tournamentGeneration(scope.occurrence.ID), TerminalKind: tournamentTerminalKind,
				SemanticReceiptID: fmt.Sprintf("lvbu-tournament:%s:%d", recordID, index+1), At: at})
			if err != nil {
				return err
			}
			star := settled.Resolution.Outcome.Star
			if star > 0 {
				wins++
			} else {
				losses++
			}
			rounds = append(rounds, tournamentRoundRow(round, scope.state.PartnerIDs, star))
			if d.TournamentOver(wins, losses) {
				break
			}
		}
		reward, err := d.MatchRewardFor(scope.catalog, wins)
		if err != nil {
			return err
		}
		upStar, err := s.upHeroStar(c, sc, scope.catalog, a.PlayerID)
		if err != nil {
			return err
		}
		rate, err := d.UpRateForStar(scope.catalog, upStar)
		if err != nil {
			return err
		}
		dollars := d.RewardDollars(reward.Dollars, rate)
		grants := []d.Grant{}
		if dollars > 0 {
			grants = append(grants, d.Grant{ResourceKey: "lvbu_coin", Amount: dollars})
		}
		if err := s.settle(c, sc, a, scope.occurrence, "1431", grants); err != nil {
			return err
		}
		score := scope.score + reward.Point
		if err := s.Store.SaveLvbuStateTx(c, sc.Tx, a.PlayerID, scope.occurrence.ID, scope.state, score, at); err != nil {
			return err
		}
		record := d.Record{ID: recordID, OccurrenceID: scope.occurrence.ID, PlayerID: a.PlayerID, CreatedAt: at, Wins: wins, Losses: losses, Dollars: dollars, Rounds: rounds}
		if err := s.Store.InsertLvbuRecordTx(c, sc.Tx, record); err != nil {
			return err
		}
		rows := make([]any, 0, len(rounds))
		for _, round := range rounds {
			rows = append(rows, round.Reply())
		}
		out = map[string]any{"battle_result": rows, "dollars": dollars, "wins": wins}
		recorded, _ := changes.Recorded(c)
		for key, amount := range recorded {
			balances[key] = amount
		}
		changes.WriteEconomy(out, balances)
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
// the registered stop rule; later staged attempts stay unplayed.
func (s Service) resolveTournament(c context.Context, op operation.Context, staged []tournamentRound) ([]tournamentRound, error) {
	wins, losses := int64(0), int64(0)
	played := make([]tournamentRound, 0, len(staged))
	for start := 0; start < len(staged); start += tournamentResolveWave {
		wave := staged[start:min(start+tournamentResolveWave, len(staged))]
		stars, errs := s.resolveWave(c, op, wave)
		// A deferral already issued this wave's jobs, so it wins over a
		// retryable sibling and the request answers the batch now. The loop
		// never advances to a later wave only to fill the batch.
		if deferred := tournamentClientBattleDeferral(errs); deferred != nil {
			return nil, deferred
		}
		for index, round := range wave {
			if errs[index] != nil {
				return nil, errs[index]
			}
			if stars[index] > 0 {
				wins++
			} else {
				losses++
			}
			played = append(played, round)
			if d.TournamentOver(wins, losses) {
				return played, nil
			}
		}
	}
	return played, nil
}

// tournamentClientBattleDeferral joins the typed deferrals of one resolve wave
// into the one batch the 39901 reply delivers: every job keeps its aligned
// canonical prepared input and the batch is ordered by attempt id, the same
// order the wire uses. The reply's bounded batch is the wire's rule; a larger
// batch is a programming error there, never silently truncated here.
func tournamentClientBattleDeferral(errs []error) *cd.ClientBattleRequiredError {
	batches := make([]*cd.ClientBattleRequiredError, 0, len(errs))
	for _, err := range errs {
		var deferred *cd.ClientBattleRequiredError
		if errors.As(err, &deferred) && deferred != nil {
			batches = append(batches, deferred)
		}
	}
	if len(batches) == 0 {
		return nil
	}
	if len(batches) == 1 {
		return batches[0]
	}
	type deferredJob struct {
		job      cd.ClientJob
		prepared json.RawMessage
	}
	jobs := []deferredJob{}
	for _, batch := range batches {
		if len(batch.Jobs) != len(batch.PreparedInputs) {
			// A misaligned batch is the wire's programming error; preserve it
			// rather than reordering or truncating its jobs.
			return batch
		}
		for index, job := range batch.Jobs {
			jobs = append(jobs, deferredJob{job: job, prepared: batch.PreparedInputs[index]})
		}
	}
	slices.SortStableFunc(jobs, func(left, right deferredJob) int {
		return cmp.Compare(left.job.AttemptID.String(), right.job.AttemptID.String())
	})
	combined := cd.ClientBattleRequiredError{Jobs: make([]cd.ClientJob, len(jobs)), PreparedInputs: make([]json.RawMessage, len(jobs))}
	for index, entry := range jobs {
		combined.Jobs[index], combined.PreparedInputs[index] = entry.job, entry.prepared
	}
	return &combined
}

// resolveWave resolves one wave of staged rounds in parallel; an error past
// the stop rule is never read.
func (s Service) resolveWave(c context.Context, op operation.Context, wave []tournamentRound) ([]int64, []error) {
	stars := make([]int64, len(wave))
	errs := make([]error, len(wave))
	var group sync.WaitGroup
	for index, round := range wave {
		group.Add(1)
		go func() {
			defer group.Done()
			resolved, err := s.Combat.Resolve(c, op, round.attempt)
			stars[index], errs[index] = int64(resolved.Resolution.Outcome.Star), err
		}()
	}
	group.Wait()
	// A wave wider than the free workers is refused at admission, not failed;
	// those rounds run again one at a time.
	for index, round := range wave {
		if !errors.Is(errs[index], combat.ErrWorkerSaturated) || combat.IsClientBattleRequired(errs[index]) {
			continue
		}
		resolved, err := s.Combat.Resolve(c, op, round.attempt)
		stars[index], errs[index] = int64(resolved.Resolution.Outcome.Star), err
	}
	return stars, errs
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
	definition, err := s.Events.DefinitionTx(c, sc.Tx, locked.ActivityID, locked.DefinitionRevision)
	if err != nil {
		return tournamentScope{}, err
	}
	if definition == nil || definition.Body.Archetype != events.ArchetypeMinigame {
		return tournamentScope{}, d.ErrUnavailable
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
	state, score, err := s.Store.LockLvbuStateTx(c, sc.Tx, a.PlayerID, locked.ID, initial, at)
	if err != nil {
		return tournamentScope{}, err
	}
	state = d.ResetDaily(state, modes.Day(at))
	if err := state.Validate(); err != nil {
		return tournamentScope{}, err
	}
	return tournamentScope{occurrence: locked, state: state, score: score, catalog: catalog, revision: revision}, nil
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
	registration := cd.MustMode(cd.ModeLvbuTournament)
	if registration.Retention == nil {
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
