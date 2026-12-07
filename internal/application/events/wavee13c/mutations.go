package wavee13c

import (
	"context"
	"errors"
	"fmt"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee13c"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// selectTx reserves one number of the current round and consumes one
// selection.
func (c *Child) selectTx(ctx context.Context, scope appevents.MutationScope, number int64) error {
	if err := c.active(scope); err != nil {
		return err
	}
	at := scope.TimedOperation.DecisionAt()
	day := c.roundDay(scope.Occurrence, at)
	row, err := roundRow(c.ActivityID, day)
	if err != nil {
		return ruleError(err)
	}
	if err := d.ValidateNumber(number, row.TicketNum); err != nil {
		return ruleError(err)
	}
	state, stored, found, err := c.loadStateRow(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return err
	}
	state = state.OnDay(day)
	total, err := c.totalPicks(ctx, scope.Tx, scope.Occurrence.ID, day)
	if err != nil {
		return err
	}
	if int64(len(total)) >= row.TicketNum {
		return refused("the round has no free number")
	}
	// shortcut: two players picking the same number in the same instant can
	// both win it; the PK cannot span players and a unique index needs a
	// migration. Upgrade when concurrent duplicate picks matter.
	if d.ContainsNumber(total, number) {
		return refused("the number is already chosen")
	}
	claim := appevents.Claim{
		PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: number,
		Period: pickPeriod(day), Choice: 1, ClaimedAt: at.UTC(),
		GrantReceipt:   fmt.Sprintf("event:%d:%d:pick:%d:%d", scope.Occurrence.ID, int64(scope.Actor.PlayerID), day, number),
		PayloadVersion: 1,
	}
	if _, won, err := c.Claims.InsertClaimTx(ctx, scope.Tx, claim); err != nil {
		return err
	} else if !won {
		return refused("the number is already chosen")
	}
	credit, err := c.credit(ctx, scope.Tx, scope.Actor.PlayerID, state, scope.Occurrence, day, at)
	if err != nil {
		return err
	}
	if credit.Total() < 1 {
		return refused("no lottery selection left")
	}
	if err := c.spendPicks(ctx, scope, &state, &credit, 1); err != nil {
		return err
	}
	if err := c.saveState(ctx, scope, state, stored, found); err != nil {
		return err
	}
	return c.settleCompleted(ctx, scope, day)
}

// autoSelectTx claims count deterministic free numbers, or every remaining
// selection when count is zero (MID 2209 sends no count).
func (c *Child) autoSelectTx(ctx context.Context, scope appevents.MutationScope, count int64) ([]int64, error) {
	if err := c.active(scope); err != nil {
		return nil, err
	}
	at := scope.TimedOperation.DecisionAt()
	day := c.roundDay(scope.Occurrence, at)
	row, err := roundRow(c.ActivityID, day)
	if err != nil {
		return nil, ruleError(err)
	}
	state, stored, found, err := c.loadStateRow(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return nil, err
	}
	state = state.OnDay(day)
	total, err := c.totalPicks(ctx, scope.Tx, scope.Occurrence.ID, day)
	if err != nil {
		return nil, err
	}
	selected, err := c.playerPicks(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, day)
	if err != nil {
		return nil, err
	}
	credit, err := c.credit(ctx, scope.Tx, scope.Actor.PlayerID, state, scope.Occurrence, day, at)
	if err != nil {
		return nil, err
	}
	want := count
	if want <= 0 {
		want = credit.Total()
	}
	if want > credit.Total() {
		want = credit.Total()
	}
	if free := row.TicketNum - int64(len(total)); want > free {
		want = free
	}
	if want <= 0 {
		return nil, refused("no lottery selection left")
	}
	taken := append(append([]int64(nil), total...), selected...)
	candidates := d.AutoNumbers(c.ActivityID, scope.Occurrence.ID, int64(scope.Actor.PlayerID), day, row.TicketNum, want, taken)
	if len(candidates) == 0 {
		return nil, refused("the round has no free number")
	}
	nums := make([]int64, 0, len(candidates))
	for _, number := range candidates {
		claim := appevents.Claim{
			PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: number,
			Period: pickPeriod(day), Choice: 1, ClaimedAt: at.UTC(),
			GrantReceipt:   fmt.Sprintf("event:%d:%d:pick:%d:%d", scope.Occurrence.ID, int64(scope.Actor.PlayerID), day, number),
			PayloadVersion: 1,
		}
		if _, won, err := c.Claims.InsertClaimTx(ctx, scope.Tx, claim); err != nil {
			return nil, err
		} else if !won {
			continue
		}
		nums = append(nums, number)
	}
	if len(nums) == 0 {
		return nil, refused("the round has no free number")
	}
	if err := c.spendPicks(ctx, scope, &state, &credit, int64(len(nums))); err != nil {
		return nil, err
	}
	if err := c.saveState(ctx, scope, state, stored, found); err != nil {
		return nil, err
	}
	if err := c.settleCompleted(ctx, scope, day); err != nil {
		return nil, err
	}
	return nums, nil
}

// buyItemTx sells count selection tickets for 188 diamonds each and adds 10
// shop points each (MID 2228).
func (c *Child) buyItemTx(ctx context.Context, scope appevents.MutationScope, count int64) (map[string]any, error) {
	if err := c.active(scope); err != nil {
		return nil, err
	}
	at := scope.TimedOperation.DecisionAt()
	day := c.roundDay(scope.Occurrence, at)
	state, stored, found, err := c.loadStateRow(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return nil, err
	}
	state = state.OnDay(day)
	cost := appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: d.ConsumePrice * count}}}
	if _, err := c.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID, cost, scope.GrantOperation); err != nil {
		return nil, err
	}
	state.ExtraTimes += count
	state.Point += count * d.ConsumePointPerBuy
	if err := c.saveState(ctx, scope, state, stored, found); err != nil {
		return nil, err
	}
	if err := c.settleCompleted(ctx, scope, day); err != nil {
		return nil, err
	}
	return c.baseInfo(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence, day, at)
}

// settleCompleted pays the acting player every completed round they won and
// have not been paid yet.
func (c *Child) settleCompleted(ctx context.Context, scope appevents.MutationScope, day int64) error {
	at := scope.TimedOperation.DecisionAt().UTC()
	for roundDay := int64(1); roundDay < day; roundDay++ {
		if err := c.settlePlayerRoundIfUnpaid(ctx, scope.Tx, scope.Occurrence, scope.Actor.PlayerID, roundDay, nil, at); err != nil {
			return err
		}
	}
	return nil
}

// settlePlayerRoundIfUnpaid settles one completed round for one player if no
// settled marker exists yet. When picks is nil it loads the player's picks from
// the claim ledger.
func (c *Child) settlePlayerRoundIfUnpaid(ctx context.Context, dbTx tx.Tx, occurrence events.Occurrence, playerID identity.PlayerID, day int64, picks []int64, at time.Time) error {
	marks, err := c.Claims.RecentClaimsTx(ctx, dbTx, int64(playerID), occurrence.ID, settledPeriod(day), 1)
	if err != nil {
		return err
	}
	if len(marks) > 0 {
		return nil
	}
	if picks == nil {
		picks, err = c.playerPicks(ctx, dbTx, playerID, occurrence.ID, day)
		if err != nil {
			return err
		}
	}
	if len(picks) > 0 {
		if err := c.deliverRoundReward(ctx, dbTx, occurrence, playerID, day, picks, at); err != nil {
			return err
		}
	}
	mark := appevents.Claim{
		PlayerID: int64(playerID), OccurrenceID: occurrence.ID, Tier: 1,
		Period: settledPeriod(day), Choice: 1, ClaimedAt: at.UTC(),
		GrantReceipt:   fmt.Sprintf("event:%d:%d:settled:%d", occurrence.ID, int64(playerID), day),
		PayloadVersion: 1,
	}
	_, _, err = c.Claims.InsertClaimTx(ctx, dbTx, mark)
	return err
}

func (c *Child) deliverRoundReward(ctx context.Context, dbTx tx.Tx, occurrence events.Occurrence, playerID identity.PlayerID, day int64, picks []int64, at time.Time) error {
	row, err := roundRow(c.ActivityID, day)
	if err != nil {
		return err
	}
	numbers := d.WinningNumbers(c.ActivityID, occurrence.ID, day, row.TicketNum, row.LuckyNum)
	lines := make([]grant.Line, 0, 2)
	if d.ContainsNumber(picks, d.MajorNumber(numbers)) {
		major, err := giftLines(row.GiftID)
		if err != nil {
			return err
		}
		lines = append(lines, major...)
	}
	for _, lucky := range d.LuckyNumbers(numbers) {
		if !d.ContainsNumber(picks, lucky) {
			continue
		}
		luckyLines, err := giftLines(d.LuckyGift(c.ActivityID))
		if err != nil {
			return err
		}
		lines = append(lines, luckyLines...)
	}
	if len(lines) == 0 {
		return nil
	}
	_, _, err = c.Mail.DeliverTx(ctx, dbTx, appi5.SettlementMailRequest{
		Recipient:     playerID,
		SourceKind:    lotteryMailKind,
		SourceKey:     fmt.Sprintf("lottery:%d:%d:%d", occurrence.ID, int64(playerID), day),
		Title:         lotteryMailTitle,
		Sender:        "System",
		Body:          lotteryMailBody,
		PolicyVersion: d.PolicyID,
		Lines:         lines,
		At:            at.UTC(),
	})
	return err
}

func giftLines(giftID int64) ([]grant.Line, error) {
	rewards, found := d.RewardLines(giftID)
	if !found {
		return nil, fmt.Errorf("%w: unknown lottery gift %d", d.ErrInvalid, giftID)
	}
	lines := make([]grant.Line, 0, len(rewards))
	for _, reward := range rewards {
		switch reward.Kind {
		case events.RewardKindItem:
			lines = append(lines, grant.Line{Kind: grant.StackItem, ItemID: reward.ItemID, Amount: reward.Amount})
		case events.RewardKindCurrency:
			lines = append(lines, grant.Line{Kind: grant.ScalarCurrency, ResourceKey: reward.ResourceKey, Amount: reward.Amount})
		default:
			return nil, fmt.Errorf("%w: unsupported lottery reward kind", d.ErrInvalid)
		}
	}
	return lines, nil
}

func ruleError(err error) error {
	switch {
	case errors.Is(err, d.ErrInvalid):
		return appevents.ErrClaimMalformed
	case errors.Is(err, d.ErrRefused):
		return fmt.Errorf("%w: %v", appevents.ErrClaimRejected, err)
	default:
		return err
	}
}

func refused(reason string) error {
	return fmt.Errorf("%w: %s", appevents.ErrClaimRejected, reason)
}
