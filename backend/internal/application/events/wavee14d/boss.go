package wavee14d

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee14d"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	rankMailTitle  = "Event rank reward"
	rankMailSender = "Event"
	rankMailBody   = "Your fifth anniversary party rank reward is attached."
)

// BossStart serves MID 3046 FIFTH_ANNI_BOSS_START_FIGHT.
func (c *Child) BossStart(ctx context.Context, actor identity.ActorContext, request FightRequest, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if err := d.ValidateFormation(request.Formation); err != nil {
		return nil, ruleError(err)
	}
	return c.run(ctx, actor, op, bossStartAction, "boss_start", mustJSON(request),
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			return c.bossStartBody(ctx, scope)
		})
}

func (c *Child) bossStartBody(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
	if err := c.requireRunning(scope); err != nil {
		return nil, err
	}
	day := dayOf(scope.TimedOperation.DecisionAt())
	state, stored, err := c.loadBoss(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, day)
	if err != nil {
		return nil, err
	}
	state.DailyReset(day)
	state = state.Normalize()
	if state.Fighting {
		return nil, refused("a fight is already open")
	}
	if state.ChallengeTime <= 0 {
		return nil, refused("no challenge is left")
	}
	state.Fighting = true
	if err := c.saveBody(ctx, scope, scope.Actor.PlayerID, 1, d.BossPeriod, "boss_state", stored, state); err != nil {
		return nil, err
	}
	damage, err := c.serverDamage(ctx, scope.Tx, scope.Occurrence.ID)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"is_fighting": int64(1), "stage": d.BossStage(damage)})
}

// BossResult serves MID 3047 FIFTH_ANNI_BOSS_FIGHT_RESULT. A repeat terminal is
// the stock fight-exist code with an empty award list, never a second grant.
func (c *Child) BossResult(ctx context.Context, actor identity.ActorContext, request FightRequest, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() || request.Damage < 0 {
		return nil, appevents.ErrClaimMalformed
	}
	if err := d.ValidateFormation(request.Formation); err != nil {
		return nil, ruleError(err)
	}
	return c.run(ctx, actor, op, bossResultAction, "boss_result", mustJSON(request),
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			return c.bossResultBody(ctx, scope, request.Damage)
		})
}

func (c *Child) bossResultBody(ctx context.Context, scope appevents.MutationScope, damage int64) (json.RawMessage, error) {
	if err := c.requireRunning(scope); err != nil {
		return nil, err
	}
	day := dayOf(scope.TimedOperation.DecisionAt())
	state, stored, err := c.loadBoss(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, day)
	if err != nil {
		return nil, err
	}
	state.DailyReset(day)
	state = state.Normalize()
	if !state.Fighting {
		return json.Marshal(map[string]any{"error_code": int64(30005), "awards": []any{}})
	}
	serverBefore, err := c.serverDamage(ctx, scope.Tx, scope.Occurrence.ID)
	if err != nil {
		return nil, err
	}
	difficulty := state.Difficulty
	remainingPlayer := d.BossDifficultyHP[difficulty-1] - state.Hurt
	if remainingPlayer < 0 {
		remainingPlayer = 0
	}
	accepted := damage
	if accepted > remainingPlayer {
		accepted = remainingPlayer
	}
	globalRemaining := d.BossRemaining(serverBefore)
	if accepted > globalRemaining {
		accepted = globalRemaining
	}
	if accepted < 0 {
		accepted = 0
	}
	state.Fighting = false
	if state.ChallengeTime > 0 {
		state.ChallengeTime--
	}
	awards := make([]map[string]any, 0, 2)
	if accepted > 0 {
		points := d.BossPointsForDamage(accepted, difficulty)
		state.Hurt += accepted
		state.TotalHurt += accepted
		state.Point += points
		ranking := serverBefore < d.BossTotalHP
		if ranking {
			state.RankPoint += points
		}
		if err := c.appendBossHurt(ctx, scope, state.TotalHurt); err != nil {
			return nil, err
		}
		if ranking && state.RankPoint > 0 {
			if err := c.appendBossRank(ctx, scope, state.RankPoint); err != nil {
				return nil, err
			}
		}
		priorKill := state.BossKill
		if state.Hurt >= d.BossDifficultyHP[difficulty-1] {
			state.BossKill = difficulty
			state.Hurt = 0
			if difficulty < d.BossDifficulties {
				state.Difficulty = difficulty + 1
			}
			if difficulty > priorKill {
				gift, ok := d.GiftLines(d.BossFirstClearGifts[difficulty-1])
				if !ok {
					return nil, appevents.ErrUnavailable
				}
				granted, err := c.grantLines(ctx, scope, "boss_first_clear", difficulty, gift)
				if err != nil {
					return nil, err
				}
				awards = append(awards, granted...)
			}
		}
	}
	if err := c.saveBody(ctx, scope, scope.Actor.PlayerID, 1, d.BossPeriod, "boss_state", stored, state.Normalize()); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"awards": awards})
}

func (c *Child) appendBossHurt(ctx context.Context, scope appevents.MutationScope, total int64) error {
	_, _, err := c.Claims.InsertClaimTx(ctx, scope.Tx, appevents.Claim{
		PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: total,
		Period: d.BossHurtPeriod, Choice: 1, ClaimedAt: scope.TimedOperation.DecisionAt().UTC(),
		GrantReceipt: fmt.Sprintf("event:1232:%d:%d:hurt:%d", scope.Occurrence.ID, int64(scope.Actor.PlayerID), total),
		AwardBody:    json.RawMessage(`{}`), PayloadVersion: 1,
	})
	return err
}

func (c *Child) appendBossRank(ctx context.Context, scope appevents.MutationScope, total int64) error {
	_, _, err := c.Claims.InsertClaimTx(ctx, scope.Tx, appevents.Claim{
		PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: total,
		Period: d.BossRankPeriod, Choice: 1, ClaimedAt: scope.TimedOperation.DecisionAt().UTC(),
		GrantReceipt: fmt.Sprintf("event:1232:%d:%d:rank:%d", scope.Occurrence.ID, int64(scope.Actor.PlayerID), total),
		AwardBody:    json.RawMessage(`{}`), PayloadVersion: 1,
	})
	return err
}

// BossBuy serves MID 3048: the next challenge ladder row costs diamonds.
func (c *Child) BossBuy(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	return c.run(ctx, actor, op, bossBuyAction, "boss_buy", mustJSON(map[string]any{}),
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			return c.bossBuyBody(ctx, scope)
		})
}

func (c *Child) bossBuyBody(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
	if err := c.requireRunning(scope); err != nil {
		return nil, err
	}
	day := dayOf(scope.TimedOperation.DecisionAt())
	state, stored, err := c.loadBoss(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, day)
	if err != nil {
		return nil, err
	}
	state.DailyReset(day)
	state = state.Normalize()
	price := d.BossBuyPrice(state.BuyTime)
	if _, err := c.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID,
		appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: price}}}, scope.GrantOperation); err != nil {
		return nil, err
	}
	state.BuyTime++
	state.ChallengeTime++
	if err := c.saveBody(ctx, scope, scope.Actor.PlayerID, 1, d.BossPeriod, "boss_state", stored, state); err != nil {
		return nil, err
	}
	return json.RawMessage(`{}`), nil
}

// BossAward serves MID 3049: one person award row.
func (c *Child) BossAward(ctx context.Context, actor identity.ActorContext, awardID int64, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if _, found := d.BossPersonAwardOf(awardID); !found {
		return nil, appevents.ErrClaimMalformed
	}
	return c.run(ctx, actor, op, bossAwardAction, "boss_award", mustJSON(map[string]int64{"award_id": awardID}),
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			return c.bossAwardBody(ctx, scope, awardID)
		})
}

func (c *Child) bossAwardBody(ctx context.Context, scope appevents.MutationScope, awardID int64) (json.RawMessage, error) {
	if err := c.requireRunning(scope); err != nil {
		return nil, err
	}
	day := dayOf(scope.TimedOperation.DecisionAt())
	state, _, err := c.loadBoss(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, day)
	if err != nil {
		return nil, err
	}
	state.DailyReset(day)
	state = state.Normalize()
	award, _ := d.BossPersonAwardOf(awardID)
	if state.Point < award.Requirement {
		return nil, refused("the award is not unlocked")
	}
	claim, err := c.Claims.ClaimTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, awardID, d.BossAwardPeriod)
	if err != nil {
		return nil, err
	}
	if claim != nil {
		return nil, refused("the award is already claimed")
	}
	lines, ok := d.GiftLines(award.GiftID)
	if !ok {
		return nil, appevents.ErrUnavailable
	}
	granted, err := c.grantLines(ctx, scope, "boss_award", awardID, lines)
	if err != nil {
		return nil, err
	}
	if _, _, err := c.Claims.InsertClaimTx(ctx, scope.Tx, appevents.Claim{
		PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: awardID,
		Period: d.BossAwardPeriod, Choice: 1, ClaimedAt: scope.TimedOperation.DecisionAt().UTC(),
		GrantReceipt: fmt.Sprintf("event:1232:%d:%d:boss_award:%d", scope.Occurrence.ID, int64(scope.Actor.PlayerID), awardID),
		AwardBody:    json.RawMessage(`{}`), PayloadVersion: 1,
	}); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"awards": granted})
}

// BossAllAward serves MID 3050: every unlocked unclaimed person award.
func (c *Child) BossAllAward(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	return c.run(ctx, actor, op, bossAllAwardAction, "boss_all_award", mustJSON(map[string]any{}),
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			return c.bossAllAwardBody(ctx, scope)
		})
}

func (c *Child) bossAllAwardBody(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
	if err := c.requireRunning(scope); err != nil {
		return nil, err
	}
	day := dayOf(scope.TimedOperation.DecisionAt())
	state, _, err := c.loadBoss(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, day)
	if err != nil {
		return nil, err
	}
	state.DailyReset(day)
	state = state.Normalize()
	awards := make([]map[string]any, 0, 8)
	claimed := make(map[int64]bool, 8)
	for _, award := range d.BossPersonAwards {
		claim, err := c.Claims.ClaimTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, award.ID, d.BossAwardPeriod)
		if err != nil {
			return nil, err
		}
		if claim != nil {
			claimed[award.ID] = true
			continue
		}
		if state.Point < award.Requirement {
			continue
		}
		lines, ok := d.GiftLines(award.GiftID)
		if !ok {
			return nil, appevents.ErrUnavailable
		}
		granted, err := c.grantLines(ctx, scope, "boss_award", award.ID, lines)
		if err != nil {
			return nil, err
		}
		awards = append(awards, granted...)
		if _, _, err := c.Claims.InsertClaimTx(ctx, scope.Tx, appevents.Claim{
			PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: award.ID,
			Period: d.BossAwardPeriod, Choice: 1, ClaimedAt: scope.TimedOperation.DecisionAt().UTC(),
			GrantReceipt: fmt.Sprintf("event:1232:%d:%d:boss_award:%d", scope.Occurrence.ID, int64(scope.Actor.PlayerID), award.ID),
			AwardBody:    json.RawMessage(`{}`), PayloadVersion: 1,
		}); err != nil {
			return nil, err
		}
		claimed[award.ID] = true
	}
	return json.Marshal(map[string]any{"awards": awards, "info": map[string]any{"is_award": isAwardFlags(claimed)}})
}

// RankedPageTx pages the boss rank board, the party send board and the boss
// participants behind synthetic ranks so one settlement walks all three.
func (c *Child) RankedPageTx(ctx context.Context, q tx.Queryer, occurrence events.Occurrence, afterRank, limit int64) ([]appevents.RankEntry, error) {
	if c == nil || q == nil || occurrence.ID <= 0 || occurrence.ActivityID != d.ActivityID || afterRank < 0 || limit < 1 {
		return nil, appevents.ErrUnavailable
	}
	candidates := make([]appevents.RankEntry, 0, 2*d.RankDisplayLimit)
	boss, err := c.Board.WaveE13AHurtRankTx(ctx, q, occurrence.ID, d.BossRankPeriod, d.RankDisplayLimit)
	if err != nil {
		return nil, err
	}
	seen := make(map[identity.PlayerID]bool, len(boss))
	for _, entry := range boss {
		candidates = append(candidates, entry)
		seen[entry.PlayerID] = true
	}
	party, err := c.Board.WaveE13AHurtRankTx(ctx, q, occurrence.ID, d.PartySendPeriod, d.RankDisplayLimit)
	if err != nil {
		return nil, err
	}
	for _, entry := range party {
		candidates = append(candidates, appevents.RankEntry{PlayerID: entry.PlayerID, Rank: 1000 + entry.Rank, Score: entry.Score})
	}
	participants, err := c.Board.WaveE14DParticipantsTx(ctx, q, occurrence.ID, d.BossHurtPeriod)
	if err != nil {
		return nil, err
	}
	participantRank := int64(2001)
	for _, playerID := range participants {
		if seen[playerID] {
			continue
		}
		candidates = append(candidates, appevents.RankEntry{PlayerID: playerID, Rank: participantRank})
		participantRank++
	}
	out := make([]appevents.RankEntry, 0, limit)
	for _, entry := range candidates {
		if entry.Rank <= afterRank {
			continue
		}
		out = append(out, entry)
		if int64(len(out)) >= limit {
			break
		}
	}
	return out, nil
}

// SettleRankedRecipientTx mails one recipient's boss rank, party rank or server
// health award. The i5 source key makes a rerun mail nothing twice.
func (c *Child) SettleRankedRecipientTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, entry appevents.RankEntry, at time.Time) error {
	if c == nil || t == nil || occurrence.ID <= 0 || occurrence.ActivityID != d.ActivityID || !entry.PlayerID.Valid() || entry.Rank < 1 || at.IsZero() {
		return appevents.ErrUnavailable
	}
	if entry.Rank <= 1000 {
		rank := entry.Rank
		return c.settleBoss(ctx, t, occurrence, entry.PlayerID, rank, at)
	}
	if entry.Rank <= 2000 {
		rank := entry.Rank - 1000
		award, found := d.RankAwardFor(d.PartyRankAwards, rank)
		if !found {
			return nil
		}
		return c.mailGift(ctx, t, occurrence, entry.PlayerID, fmt.Sprintf("party_rank:%d", entry.PlayerID), award.GiftID, "party_rank", at)
	}
	return c.mailServerAwards(ctx, t, occurrence, entry.PlayerID, at)
}

func (c *Child) settleBoss(ctx context.Context, t tx.Tx, occurrence events.Occurrence, playerID identity.PlayerID, rank int64, at time.Time) error {
	if award, found := d.RankAwardFor(d.BossRankAwards, rank); found {
		if err := c.mailGift(ctx, t, occurrence, playerID, "boss_rank:"+itoa(rank), award.GiftID, "boss_rank", at); err != nil {
			return err
		}
	}
	return c.mailServerAwards(ctx, t, occurrence, playerID, at)
}

func (c *Child) mailServerAwards(ctx context.Context, t tx.Tx, occurrence events.Occurrence, playerID identity.PlayerID, at time.Time) error {
	total, err := c.Board.WaveE13AHurtTotalTx(ctx, t, occurrence.ID, d.BossHurtPeriod)
	if err != nil {
		return err
	}
	for _, award := range d.BossServerAwardsReached(total) {
		if err := c.mailGift(ctx, t, occurrence, playerID, "server:"+itoa(award.ID), award.GiftID, "server_award", at); err != nil {
			return err
		}
	}
	return nil
}

func (c *Child) mailGift(ctx context.Context, t tx.Tx, occurrence events.Occurrence, playerID identity.PlayerID, key string, giftID int64, label string, at time.Time) error {
	lines, ok := d.GiftLines(giftID)
	if !ok {
		return appevents.ErrUnavailable
	}
	request := appi5.SettlementMailRequest{
		Recipient: playerID, SourceKind: appevents.RankedSettlementMailSourceKind,
		SourceKey: fmt.Sprintf("event:%d:%d:%s:%s", occurrence.ID, int64(playerID), label, key),
		Title:     rankMailTitle, Sender: rankMailSender, Body: rankMailBody,
		PolicyVersion: appevents.SettlementPolicyVersion, Lines: mailLines(lines), At: at.UTC(),
	}
	_, _, err := c.Mail.DeliverTx(ctx, t, request)
	return err
}
