package wavee13c

import (
	"context"
	"encoding/json"
	"fmt"
	"sort"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/playerdirectory"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee13c"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// roundDays is how many daily rounds this occurrence serves. When the
// occurrence window exceeds the round table length, RoundFor wraps modulo the
// table so multi-week occurrences keep advancing to fresh daily rounds.
func (c *Child) roundDays(occurrence events.Occurrence) int64 {
	table := int64(len(d.RoundsOf(c.ActivityID)))
	if table == 0 {
		return 0
	}
	fixed := d.RoundSeconds * int64(time.Second)
	served := table
	if occurrence.EndsAt != nil {
		window := occurrence.EndsAt.Sub(occurrence.StartsAt)
		if window > 0 {
			served = int64((window + time.Duration(fixed) - 1) / time.Duration(fixed))
		}
	}
	if served < 1 {
		return 1
	}
	return served
}

// roundDay is the occurrence's current 1-based round day, clamped to the last
// served round so a window that overruns its table stays on the final row.
func (c *Child) roundDay(occurrence events.Occurrence, at time.Time) int64 {
	day := d.Day(occurrence.StartsAt, at)
	if day < 1 {
		return 1
	}
	if last := c.roundDays(occurrence); day > last {
		return last
	}
	return day
}

func pickPeriod(day int64) string {
	return fmt.Sprintf("pick:%d", day)
}

func settledPeriod(day int64) string {
	return fmt.Sprintf("settled:%d", day)
}

func roundRow(activityID, day int64) (d.Round, error) {
	row, found := d.RoundFor(activityID, day)
	if !found {
		return d.Round{}, fmt.Errorf("%w: no lottery round for day %d", d.ErrInvalid, day)
	}
	return row, nil
}

func shopRewardKind(row d.ShopRow) string {
	if row.Hero {
		return events.RewardKindHero
	}
	return events.RewardKindItem
}

func shopRow(id int64) (d.ShopRow, bool) {
	for _, row := range d.ConsumeShop {
		if row.ID == id {
			return row, true
		}
	}
	return d.ShopRow{}, false
}

func (c *Child) active(scope appevents.MutationScope) error {
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || scope.Occurrence.State(at) != events.PhaseRunning {
		return refused("the activity is not running")
	}
	return nil
}

func (c *Child) loadStateRow(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64) (d.State, appevents.Claim, bool, error) {
	rows, err := c.Claims.RecentClaimsTx(ctx, q, int64(playerID), occurrenceID, d.StatePeriod, 1)
	if err != nil {
		return d.State{}, appevents.Claim{}, false, err
	}
	if len(rows) == 0 {
		return d.NewState(), appevents.Claim{}, false, nil
	}
	state := d.NewState()
	if len(rows[0].AwardBody) > 0 {
		if err := json.Unmarshal(rows[0].AwardBody, &state); err != nil {
			return d.State{}, appevents.Claim{}, false, err
		}
	}
	return state.Normalize(), rows[0], true, nil
}

func (c *Child) loadState(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64) (d.State, error) {
	state, _, _, err := c.loadStateRow(ctx, q, playerID, occurrenceID)
	return state, err
}

func (c *Child) saveState(ctx context.Context, scope appevents.MutationScope, state d.State, stored appevents.Claim, found bool) error {
	body, err := json.Marshal(state)
	if err != nil {
		return err
	}
	if !found {
		claim := appevents.Claim{
			PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: 1,
			Period: d.StatePeriod, Choice: 1, ClaimedAt: scope.TimedOperation.DecisionAt().UTC(),
			GrantReceipt: fmt.Sprintf("event:%d:%d:state", scope.Occurrence.ID, int64(scope.Actor.PlayerID)),
			AwardBody:    body, PayloadVersion: 1,
		}
		inserted, won, err := c.Claims.InsertClaimTx(ctx, scope.Tx, claim)
		if err != nil {
			return err
		}
		if won {
			return nil
		}
		stored = inserted
	}
	stored.PayloadVersion = 1
	return c.Claims.UpdateClaimReplyTx(ctx, scope.Tx, stored, body)
}

func (c *Child) playerPicks(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID, day int64) ([]int64, error) {
	rows, err := c.Claims.RecentClaimsTx(ctx, q, int64(playerID), occurrenceID, pickPeriod(day), d.MaxPickPage)
	if err != nil {
		return nil, err
	}
	return sortedTiers(rows), nil
}

func (c *Child) totalPicks(ctx context.Context, q tx.Queryer, occurrenceID, day int64) ([]int64, error) {
	rows, err := c.Claims.OccurrencePeriodClaimsTx(ctx, q, occurrenceID, pickPeriod(day), d.MaxPickPage)
	if err != nil {
		return nil, err
	}
	return sortedTiers(rows), nil
}

func sortedTiers(claims []appevents.Claim) []int64 {
	seen := make(map[int64]struct{}, len(claims))
	out := make([]int64, 0, len(claims))
	for _, claim := range claims {
		if claim.Tier <= 0 {
			continue
		}
		if _, duplicate := seen[claim.Tier]; duplicate {
			continue
		}
		seen[claim.Tier] = struct{}{}
		out = append(out, claim.Tier)
	}
	sort.Slice(out, func(left, right int) bool { return out[left] < out[right] })
	return out
}

func (c *Child) ticketCount(ctx context.Context, q tx.Queryer, playerID identity.PlayerID) (int64, error) {
	stacks, err := c.Stacks.ListStacksTx(ctx, q, playerID)
	if err != nil {
		return 0, err
	}
	ticket := d.TicketItem(c.ActivityID)
	var total int64
	for _, stack := range stacks {
		if stack.ItemID == ticket && stack.Quantity > 0 {
			total += stack.Quantity
		}
	}
	return total, nil
}

// chargeCredit is the happy lottery's daily charge reward: every 100 charged
// diamonds of the round day buys one selection (misc.lua
// activity_lottery_charge). The original client never sees this counter, so
// the window arithmetic is the server's own policy.
func (c *Child) chargeCredit(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, day int64, at time.Time) (int64, error) {
	length := time.Duration(d.RoundSeconds) * time.Second
	from := occurrence.StartsAt.Add(time.Duration(day-1) * length)
	to := from.Add(length)
	if at.Before(to) {
		to = at
	}
	if !to.After(from) {
		return 0, nil
	}
	charged, err := c.Charges.PlayerChargeTx(ctx, q, playerID, from, to)
	if err != nil {
		return 0, err
	}
	return charged / d.HappyChargePerExtra, nil
}

// credit is the remaining selection allowance of the round: banked extras,
// unconsumed charge credit and the player's ticket stacks.
func (c *Child) credit(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, state d.State, occurrence events.Occurrence, day int64, at time.Time) (d.Credit, error) {
	items, err := c.ticketCount(ctx, q, playerID)
	if err != nil {
		return d.Credit{}, err
	}
	out := d.Credit{Extra: state.ExtraTimes, Items: items}
	if c.ActivityID == d.ActivityHappyID {
		derived, err := c.chargeCredit(ctx, q, playerID, occurrence, day, at)
		if err != nil {
			return d.Credit{}, err
		}
		if derived > state.ChargedUsed {
			out.Charge = derived - state.ChargedUsed
		}
	}
	return out, nil
}

// spendPicks consumes count selections in the order extras, charge credit,
// ticket stacks, then debits the ticket items the selections came from.
func (c *Child) spendPicks(ctx context.Context, scope appevents.MutationScope, state *d.State, credit *d.Credit, count int64) error {
	if count <= 0 {
		return nil
	}
	if count > credit.Total() {
		return refused("not enough lottery selections")
	}
	taken := credit.Extra
	if taken > count {
		taken = count
	}
	credit.Extra -= taken
	state.ExtraTimes -= taken
	taken += takeBucket(&credit.Charge, &state.ChargedUsed, count-taken)
	remaining := count - taken
	if remaining <= 0 {
		return nil
	}
	credit.Items -= remaining
	cost := appi5.MaterialCost{Stacks: []appi5.StackMaterialCost{{ItemID: d.TicketItem(c.ActivityID), Amount: remaining}}}
	if _, err := c.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID, cost, scope.GrantOperation); err != nil {
		return err
	}
	return nil
}

func takeBucket(available, used *int64, count int64) int64 {
	if count <= 0 || *available <= 0 {
		return 0
	}
	take := count
	if take > *available {
		take = *available
	}
	*available -= take
	*used += take
	return take
}

// baseInfo is the reply body of MID 2228: the client assigns it straight to
// details.base_info (LotteryBuyConsumeWindow.lua:79-83).
func (c *Child) baseInfo(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, day int64, at time.Time) (map[string]any, error) {
	state, err := c.loadState(ctx, q, playerID, occurrence.ID)
	if err != nil {
		return nil, err
	}
	state = state.OnDay(day)
	selected, err := c.playerPicks(ctx, q, playerID, occurrence.ID, day)
	if err != nil {
		return nil, err
	}
	credit, err := c.credit(ctx, q, playerID, state, occurrence, day, at)
	if err != nil {
		return nil, err
	}
	details := d.Details(day, selected, nil, int64(len(selected))+credit.Total(), state.ExtraTimes, state.Point,
		state.BuyTimes, d.AwardTime(occurrence.StartsAt, day), nil)
	base, _ := details["base_info"].(map[string]any)
	return base, nil
}

// previousAward is the completed round immediately before day, or nil on day 1.
func (c *Child) previousAward(ctx context.Context, q tx.Queryer, occurrence events.Occurrence, day int64) (map[string]any, error) {
	if day <= 1 {
		return nil, nil
	}
	return c.awardEntry(ctx, q, occurrence, day-1)
}

// awardEntry renders one completed round: its deterministic winning numbers
// and the earliest claimer of the major number.
func (c *Child) awardEntry(ctx context.Context, q tx.Queryer, occurrence events.Occurrence, day int64) (map[string]any, error) {
	row, err := roundRow(c.ActivityID, day)
	if err != nil {
		return nil, err
	}
	numbers := d.WinningNumbers(c.ActivityID, occurrence.ID, day, row.TicketNum, row.LuckyNum)
	major := d.MajorNumber(numbers)
	majorAward, err := c.majorClaimer(ctx, q, occurrence.ID, day, major)
	if err != nil {
		return nil, err
	}
	return d.AwardInfo(major, d.LuckyNumbers(numbers), majorAward), nil
}

// majorClaimer is the first player who held the major number that round.
func (c *Child) majorClaimer(ctx context.Context, q tx.Queryer, occurrenceID, day, major int64) (map[string]any, error) {
	claims, err := c.Claims.OccurrencePeriodClaimsTx(ctx, q, occurrenceID, pickPeriod(day), d.MaxPickPage)
	if err != nil {
		return nil, err
	}
	winner := identity.PlayerID(0)
	for _, claim := range claims {
		if claim.Tier == major {
			winner = identity.PlayerID(claim.PlayerID)
			break
		}
	}
	if !winner.Valid() {
		return nil, nil
	}
	profiles, err := c.Directory.ProfilesTx(ctx, q, []identity.PlayerID{winner})
	if err != nil {
		return nil, err
	}
	profile, found := profiles[winner]
	if !found {
		return nil, nil
	}
	return profileWire(profile), nil
}

// profileWire is the profile projection the winner and tip windows render.
func profileWire(profile playerdirectory.Profile) map[string]any {
	return map[string]any{
		"player_id":       int64(profile.PlayerID),
		"player_name":     profile.Name,
		"lev":             profile.Level,
		"avatar_id":       profile.AvatarID,
		"avatar_frame_id": profile.AvatarFrameID,
		"conquer_lev":     profile.ConquerLevel,
		"conquer_loop_id": profile.ConquerLoopID,
	}
}
