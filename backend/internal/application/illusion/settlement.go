package illusion

import (
	"cmp"
	"context"
	"fmt"
	"slices"
	"time"

	cb "gxb.local/backend/v2/internal/application/combat"
	gen "gxb.local/backend/v2/internal/application/generation"
	"gxb.local/backend/v2/internal/application/i5"
	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	d "gxb.local/backend/v2/internal/domain/illusion"
	"gxb.local/backend/v2/internal/domain/sharedroom"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	settlementMailKind = "ILLUSION_SETTLEMENT"
	settlementTitle    = "Fantasy Settlement"
	settlementSender   = "Fantasy"
)

type Reconciler struct{ Service Mode }

func (Reconciler) Name() string { return "illusion" }

// Reconcile settles the 22:00 GMT+8 occurrence rewards once per occurrence day
// and advances the campaign after its rest day.
func (r Reconciler) Reconcile(c context.Context, timed gen.TimedOperation, limit int) (gen.ReconcileResult, error) {
	out := gen.ReconcileResult{Provider: r.Name()}
	s := r.Service
	if !s.ready() || limit < 1 || limit > gen.MaxReconcileBatch {
		return out, d.ErrUnavailable
	}
	parent, err := s.pin(c, timed.Operation())
	if err != nil {
		return out, err
	}
	occurrences, err := s.Store.ListOccurrencesTx(c, s.Fresh, int64(limit))
	if err != nil {
		return out, err
	}
	for _, occurrence := range occurrences {
		child, err := settlementOperation(parent, occurrence.LogicalServerID)
		if err != nil {
			return out, err
		}
		applied := false
		_, _, err = s.Timed.Run(c, child, profile(), tx.Options{Isolation: tx.Serializable}, retry(), nil, func(c context.Context, sc gen.TimedScope) error {
			at := sc.Operation.DecisionAt()
			current, err := s.Store.LockOccurrenceTx(c, sc.Tx, occurrence.LogicalServerID, at)
			if err != nil {
				return err
			}
			if !current.SettlementDue(at) {
				return nil
			}
			catalog, err := s.catalog(c, sc)
			if err != nil {
				return err
			}
			if err = s.settle(c, sc, current, catalog, at); err != nil {
				return err
			}
			if !current.Advance(catalog) {
				return d.ErrUnavailable
			}
			if err = s.Store.SaveOccurrenceTx(c, sc.Tx, current, at); err != nil {
				return err
			}
			applied = true
			return nil
		})
		if err != nil {
			return out, err
		}
		out.Scanned++
		if applied {
			out.Settled++
		} else {
			out.Noops++
		}
	}
	_, _, err = s.Timed.Run(c, timed.Operation(), profile(), tx.Options{Isolation: tx.Serializable}, retry(), nil, func(c context.Context, sc gen.TimedScope) error {
		_, err := s.Store.PurgeExpiredReportsTx(c, sc.Tx, sc.Operation.DecisionAt(), s.RetentionDays, int64(limit))
		return err
	})
	if err != nil {
		return out, err
	}
	scanned, settled, skipped, err := s.completeRoomAttempts(c, timed.Operation(), max(limit-out.Scanned, 0))
	out.Scanned += scanned
	out.Settled += settled
	out.Noops += skipped
	return out, err
}

// completeRoomAttempts resolves and settles the due client battle attempts of
// this mode outside room membership (A-270). A closed room has no request path
// left, so the reconciler owns the terminal SERVER fallback and the frozen
// roster's settlement.
func (s Mode) completeRoomAttempts(c context.Context, op operation.Context, limit int) (scanned, settled, skipped int, err error) {
	if limit < 1 {
		return 0, 0, 0, nil
	}
	now, err := s.Timed.Binder.Time.Now(c)
	if err != nil {
		return 0, 0, 0, err
	}
	return s.Combat.CompleteRoomAttempts(c, "ILLUSION", now, limit, func(attempt cd.Attempt) error {
		return s.completeRoomAttempt(c, op, attempt)
	})
}

func (s Mode) completeRoomAttempt(c context.Context, op operation.Context, attempt cd.Attempt) error {
	server, roomID, err := cb.RoomRef(attempt.Locator)
	if err != nil {
		return err
	}
	if _, err = s.Combat.Resolve(c, op, attempt.ID); err != nil {
		return err
	}
	_, found, err := s.RoomStore.ReadRoomTx(c, s.Fresh, roomID)
	if err != nil {
		return err
	}
	if !found {
		return s.settleDetachedTeamAttempt(c, op, attempt, server, roomID)
	}
	occurrence, err := attemptOccurrence(server, attempt)
	if err != nil {
		return err
	}
	_, _, err = s.Timed.Run(c, op, profile(), tx.Options{Isolation: tx.Serializable}, retry(), nil, func(c context.Context, sc gen.TimedScope) error {
		locked, found, err := s.RoomStore.LockRoomTx(c, sc.Tx, roomID)
		if err != nil || !found {
			return err
		}
		members, err := s.Combat.AttemptMembersTx(c, sc.Tx, attempt.ID)
		if err != nil {
			return err
		}
		if _, err = s.Players.LockPlayerRootsTx(c, sc.Tx, locked.LogicalServerID, members); err != nil {
			return err
		}
		_, err = s.settleTeamAttempt(c, sc, &locked, attempt.ID, occurrence, sc.Operation.DecisionAt(), nil)
		return err
	})
	return err
}

// settleDetachedTeamAttempt finishes a due attempt whose room row was purged.
// The frozen locator, generation and roster are enough: the room contributes
// only its id and server, and the TerminalTx receipt settles each member once.
func (s Mode) settleDetachedTeamAttempt(c context.Context, op operation.Context, attempt cd.Attempt, server identity.LogicalServerID, roomID int64) error {
	occurrence, err := attemptOccurrence(server, attempt)
	if err != nil {
		return err
	}
	room := sharedroom.Room{ID: roomID, LogicalServerID: server}
	_, _, err = s.Timed.Run(c, op, profile(), tx.Options{Isolation: tx.Serializable}, retry(), nil, func(c context.Context, sc gen.TimedScope) error {
		members, err := s.Combat.AttemptMembersTx(c, sc.Tx, attempt.ID)
		if err != nil {
			return err
		}
		if _, err = s.Players.LockPlayerRootsTx(c, sc.Tx, server, members); err != nil {
			return err
		}
		_, err = s.settleTeamAttempt(c, sc, &room, attempt.ID, occurrence, sc.Operation.DecisionAt(), nil)
		return err
	})
	return err
}

// attemptOccurrence rebuilds the occurrence the attempt froze from its
// generation, never from the occurrence open at settlement time.
func attemptOccurrence(server identity.LogicalServerID, attempt cd.Attempt) (d.Occurrence, error) {
	var roomID, openDay, campaignID int64
	if _, err := fmt.Sscanf(attempt.GenerationRef, "ILLUSION_TEAM/%d/%d/%d", &roomID, &openDay, &campaignID); err != nil {
		return d.Occurrence{}, cd.ErrInvalid
	}
	return d.Occurrence{LogicalServerID: int64(server), CampaignID: campaignID, OpenDay: openDay}, nil
}

// shortcut: one occurrence's participants and guild members all settle inside
// its 30 s shared-row transaction (rankLimit rows plus that many guild mails);
// split into a settlement outbox if one server grows beyond this batch.
func (s Mode) settle(c context.Context, sc gen.TimedScope, occurrence d.Occurrence, catalog d.Catalog, at time.Time) error {
	ranks, err := s.Store.ReadRankTx(c, sc.Tx, occurrence.LogicalServerID, occurrence.OpenDay, rankLimit)
	if err != nil {
		return err
	}
	rewards := map[identity.PlayerID][]grant.Line{}
	for index, entry := range ranks {
		recipient := identity.PlayerID(entry.PlayerID)
		reward := catalog.PersonReward(int64(index + 1))
		if reward.Coin > 0 {
			rewards[recipient] = append(rewards[recipient], grant.Line{Kind: grant.ScalarCurrency, ResourceKey: "paradise_coin", Amount: reward.Coin})
		}
		// The person band's item rows are the boss kill bonus, paid to a player
		// whose best run killed the boss (D428).
		if entry.Killed {
			for itemIndex, itemID := range reward.ItemIDs {
				if itemID > 0 && reward.ItemNums[itemIndex] > 0 {
					rewards[recipient] = append(rewards[recipient], grant.Line{Kind: grant.StackItem, ItemID: itemID, Amount: reward.ItemNums[itemIndex]})
				}
			}
		}
		gold := entry.Hurt * catalog.RewardPercentHundredths / 100
		if gold > 0 {
			rewards[recipient] = append(rewards[recipient], grant.Line{Kind: grant.ScalarCurrency, ResourceKey: "mana", Amount: gold})
		}
	}
	guilds, err := s.Guilds.GuildSummaries(c, identity.LogicalServerID(occurrence.LogicalServerID))
	if err != nil {
		return err
	}
	occurrenceKey := fmt.Sprintf("%d:%d:%d", occurrence.LogicalServerID, occurrence.OpenDay, occurrence.CampaignID)
	// The guild-level community band is guild active points (I9_GUILD_ACTIVITY_V1
	// C9); source_key makes one occurrence credit each guild once.
	for index, score := range guildScores(guilds, ranks) {
		band := catalog.CommunityReward(int64(index + 1))
		// The person coin pays every member and the guild coin credits the guild
		// owner; one band may carry either or both (C9).
		if band.PersonCoin > 0 {
			for _, member := range score.Guild.Members {
				rewards[member] = append(rewards[member], grant.Line{Kind: grant.ScalarCurrency, ResourceKey: "guild_coin", Amount: band.PersonCoin})
			}
		}
		if band.Coin > 0 {
			key := fmt.Sprintf("%s:guild:%d", occurrenceKey, score.Guild.ID)
			if err := s.GuildActivity.CreditActivityAwardTx(c, sc.Tx, score.Guild.ID, key, band.Coin); err != nil {
				return err
			}
		}
	}
	recipients := make([]identity.PlayerID, 0, len(rewards))
	for recipient, lines := range rewards {
		if len(lines) > 0 {
			recipients = append(recipients, recipient)
		}
	}
	slices.Sort(recipients)
	sourceKey := occurrenceKey
	for _, recipient := range recipients {
		request := i5.SettlementMailRequest{Recipient: recipient, SourceKind: settlementMailKind, SourceKey: sourceKey,
			Title: settlementTitle, Sender: settlementSender,
			Body:          fmt.Sprintf("Fantasy boss %d on day %d", occurrence.CampaignID, occurrence.OpenDay),
			PolicyVersion: d.PolicyID, Lines: rewards[recipient], At: at}
		if _, _, err = s.Mail.DeliverTx(c, sc.Tx, request); err != nil {
			return err
		}
	}
	// C4: the fact rides this settlement after the owner's ranks and the I5
	// suffix; achievement rows are locked last, in player order like the mail
	// recipients. A failure retries the whole settlement (mail keeps its source key).
	revision, _ := sc.Operation.Operation().Policies.Get("content")
	positions := make([]int, len(ranks))
	for index := range positions {
		positions[index] = index
	}
	slices.SortFunc(positions, func(left, right int) int { return cmp.Compare(ranks[left].PlayerID, ranks[right].PlayerID) })
	for _, index := range positions {
		entry := ranks[index]
		if err = s.Achievements.ObserveFantasyTx(c, sc.Tx, revision, identity.PlayerID(entry.PlayerID), occurrence.CampaignID, occurrence.OpenDay, int64(index+1), entry.Hurt, at); err != nil {
			return err
		}
	}
	return nil
}

func (s Mode) catalog(c context.Context, sc gen.TimedScope) (d.Catalog, error) {
	revision, _ := sc.Operation.Operation().Policies.Get("content")
	return s.Content.IllusionCatalogTx(c, sc.Tx, revision)
}

func settlementOperation(parent operation.Context, server int64) (operation.Context, error) {
	id, err := ids.NewUUID()
	if err != nil {
		return operation.Context{}, err
	}
	return operation.Context{ID: id, StartedAt: parent.StartedAt, EntropySeed: parent.Derive(fmt.Sprintf("illusion:settle:%d", server), 0), Policies: parent.Policies}, nil
}
