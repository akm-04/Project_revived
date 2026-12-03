// Package recharge applies the event 1102 (Mi Zhu's Treasure Bowl) and 1103
// (Goddess Strategy Path) paid-recharge boards (I11A_EVENT_RECHARGE_V1): one
// EA-17 module per activity, a MID 229 details builder, and the MID 231 child
// arm whose claims grant the generated board's gift lines. Every counter is
// derived from the commerceprivilege charge ledger and player_event_claims;
// the boards keep no state table of their own.
package recharge

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/playerroot"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/recharge"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/eventrecharge"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/payload"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Store is the events claim ledger the child reads and writes.
type Store interface {
	InsertClaimTx(context.Context, tx.Tx, appevents.Claim) (appevents.Claim, bool, error)
	UpdateClaimReplyTx(context.Context, tx.Tx, appevents.Claim, json.RawMessage) error
	ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error)
}

// Occurrences is the events owner read and lock the child needs.
type Occurrences interface {
	ClaimOccurrenceTx(context.Context, tx.Queryer, int64, int64, time.Time) (*events.Occurrence, error)
	LockOccurrenceSharedTx(context.Context, tx.Tx, int64) (*events.Occurrence, error)
	DefinitionTx(context.Context, tx.Queryer, int64, int64) (*appevents.DefinitionRecord, error)
}

// Content reads the generated board catalogue of the pinned revision.
type Content interface {
	ActiveRevision(context.Context, tx.Queryer) (string, error)
	EventRechargeCatalogTx(context.Context, tx.Queryer, string) (eventrecharge.Catalog, error)
}

// ChargeLedger is commerceprivilege's typed read port: two bounded SUMs over
// the paid-recharge ledger, no lock (I11A_EVENT_RECHARGE_V1 section 1).
type ChargeLedger interface {
	PlayerChargeTx(context.Context, tx.Queryer, identity.PlayerID, time.Time, time.Time) (int64, error)
	ServerChargeTx(context.Context, tx.Queryer, identity.LogicalServerID, time.Time, time.Time) (int64, error)
}

// Fence is the I5 actor fence (rank 315 before the player root).
type Fence interface {
	FenceActorTx(context.Context, tx.Tx, identity.ActorContext, time.Time) error
}

// Grants is the I5 caller-transaction settlement seam.
type Grants interface {
	SettleGrantTx(context.Context, tx.Tx, identity.ActorContext, grant.Plan, operation.Context, appi5.GrantTxOptions) (appi5.GrantResult, error)
}

// Child is one recharge board: its activity id, the ports and the MID 231 arm.
type Child struct {
	ActivityID int64
	Runner     tx.Runner
	Store      Store
	Events     Occurrences
	Content    Content
	Charges    ChargeLedger
	Fence      Fence
	Players    playerroot.TxLocker
	Grants     Grants
}

// Module is one activity's EA-17 entry: the same child serves MID 229 details,
// the MID 231 claim arm and the settlement/purge hooks.
func Module(child Child) appevents.Module {
	return appevents.Module{ActivityID: child.ActivityID, Archetype: events.ArchetypeMinigame, Details: child, Minigame: child, Claims: child}
}

func (c Child) ready() bool {
	return c.ActivityID > 0 && c.Runner.DB != nil && c.Store != nil && c.Events != nil && c.Content != nil && c.Charges != nil && c.Fence != nil && c.Players != nil && c.Grants != nil
}

// DetailsTx builds the stock MID 229 details object of one board.
func (c Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.ready() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != c.ActivityID {
		return nil, d.ErrUnavailable
	}
	activity, err := c.board(ctx, q)
	if err != nil {
		return nil, err
	}
	facts, err := c.facts(ctx, q, activity, playerID, identity.LogicalServerID(occurrence.LogicalServerID), occurrence, at)
	if err != nil {
		return nil, err
	}
	return d.Details(activity, facts), nil
}

func (c Child) board(ctx context.Context, q tx.Queryer) (eventrecharge.Activity, error) {
	revision, err := c.Content.ActiveRevision(ctx, q)
	if err != nil {
		return eventrecharge.Activity{}, err
	}
	catalog, err := c.Content.EventRechargeCatalogTx(ctx, q, revision)
	if err != nil {
		return eventrecharge.Activity{}, err
	}
	activity, found := catalog.Board(c.ActivityID)
	if !found {
		return eventrecharge.Activity{}, d.ErrUnavailable
	}
	return activity, nil
}

// facts reads the ledger counters and the claim sets of one board read.
func (c Child) facts(ctx context.Context, q tx.Queryer, activity eventrecharge.Activity, playerID identity.PlayerID, server identity.LogicalServerID, occurrence events.Occurrence, at time.Time) (d.Facts, error) {
	facts := d.Facts{ClaimedPersonal: map[int64]bool{}, ClaimedWhole: map[int64]bool{}}
	from, to := OccurrenceWindow(occurrence, at)
	if !to.After(from) {
		return facts, nil
	}
	personal, err := c.Charges.PlayerChargeTx(ctx, q, playerID, from, to)
	if err != nil {
		return facts, err
	}
	facts.PersonalCharge = personal
	if activity.ActivityID == eventrecharge.GoddessActivityID {
		points, err := c.goddessFacts(ctx, q, activity, playerID, from, to, at)
		if err != nil {
			return facts, err
		}
		facts.PersonalCharge, facts.TotalPoint = points.daily, points.total
	} else {
		facts.ServerCharge, err = c.Charges.ServerChargeTx(ctx, q, server, from, to)
		if err != nil {
			return facts, err
		}
	}
	claims, err := c.Store.ClaimsForPlayerTx(ctx, q, int64(playerID), occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return facts, err
	}
	personalPeriod := d.Period(activity.ActivityID, eventrecharge.TypePersonal, at)
	for _, claim := range claims {
		row, found := activity.RowOf(claim.Tier)
		if !found {
			continue
		}
		switch {
		case row.Type == eventrecharge.TypePersonal && claim.Period == personalPeriod:
			facts.ClaimedPersonal[row.ID] = true
		case row.Type == eventrecharge.TypeWhole && claim.Period == d.PermanentPeriod:
			facts.ClaimedWhole[row.ID] = true
		}
	}
	return facts, nil
}

// boardPoints is event 1103's two ledger figures: the current game day's
// personal charge and the summed daily tier points of the occurrence.
type boardPoints struct {
	daily int64
	total int64
}

// goddessFacts reads event 1103's daily charge (the current game day
// intersected with the occurrence) and the point total. The day sums are
// bounded by d.MaxPointDays, so a long occurrence never turns one read into an
// unbounded scan.
func (c Child) goddessFacts(ctx context.Context, q tx.Queryer, activity eventrecharge.Activity, playerID identity.PlayerID, from, to, at time.Time) (boardPoints, error) {
	var out boardPoints
	dayFrom, dayTo := CurrentDayWindow(at)
	dailyFrom, dailyTo := Intersect(from, to, dayFrom, dayTo)
	if dailyTo.After(dailyFrom) {
		daily, err := c.Charges.PlayerChargeTx(ctx, q, playerID, dailyFrom, dailyTo)
		if err != nil {
			return out, err
		}
		out.daily = daily
	}
	windows, err := d.DayWindows(from, to, d.MaxPointDays)
	if err != nil {
		return out, err
	}
	charges := make([]int64, 0, len(windows))
	for _, window := range windows {
		charge, err := c.Charges.PlayerChargeTx(ctx, q, playerID, window.From, window.To)
		if err != nil {
			return out, err
		}
		charges = append(charges, charge)
	}
	out.total = d.PointTotal(activity, charges)
	return out, nil
}

// OccurrenceWindow is the board read window [occurrence start, min(now, end)).
func OccurrenceWindow(occurrence events.Occurrence, at time.Time) (time.Time, time.Time) {
	from := occurrence.StartsAt
	to := at
	if occurrence.EndsAt != nil && occurrence.EndsAt.Before(to) {
		to = *occurrence.EndsAt
	}
	return from, to
}

// CurrentDayWindow is the 05:00 GMT+8 game day of at, half-open.
func CurrentDayWindow(at time.Time) (time.Time, time.Time) {
	day := modes.Day(at)
	return modes.DayBegins(day), modes.DayBegins(day + 1)
}

// Intersect returns the overlap of two half-open ranges; an empty overlap is a
// zero-width range at the later lower bound.
func Intersect(from, to, lower, upper time.Time) (time.Time, time.Time) {
	start := from
	if lower.After(start) {
		start = lower
	}
	end := to
	if upper.Before(end) {
		end = upper
	}
	if end.Before(start) {
		end = start
	}
	return start, end
}

// ClaimMilestone answers the recharge board arm of MID 231.
func (c Child) ClaimMilestone(ctx context.Context, a identity.ActorContext, activityID, awardID int64, choiceIndex int, op operation.Context) (appevents.ClaimResult, error) {
	if !c.ready() || !a.PlayerID.Valid() || op.ID.IsZero() || op.StartedAt.IsZero() || activityID != c.ActivityID || awardID <= 0 {
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
	// Both tables carry one gift per row, so the client's gift index is always 1.
	if choiceIndex < 0 || choiceIndex > 1 {
		return appevents.ClaimResult{}, fmt.Errorf("%w: sub_award_id %d", appevents.ErrClaimMalformed, choiceIndex)
	}
	var out appevents.ClaimResult
	_, err := c.Runner.Run(ctx, op, appevents.ClaimProfile(), tx.Options{Isolation: tx.Serializable}, appevents.ClaimRetry(), nil, func(txCtx context.Context, scope tx.Scope) error {
		at := op.StartedAt
		if err := c.Fence.FenceActorTx(txCtx, scope.Tx, a, at); err != nil {
			return err
		}
		roots, err := c.Players.LockPlayerRootsTx(txCtx, scope.Tx, a.LogicalServerID, []identity.PlayerID{a.PlayerID})
		if err != nil {
			return err
		}
		if len(roots) != 1 {
			return refused("the canonical player root is unavailable")
		}
		occurrence, err := c.Events.ClaimOccurrenceTx(txCtx, scope.Tx, int64(a.LogicalServerID), activityID, at)
		if err != nil {
			return err
		}
		if occurrence == nil {
			return refused("the activity is not running on this server")
		}
		locked, err := c.Events.LockOccurrenceSharedTx(txCtx, scope.Tx, occurrence.ID)
		if err != nil {
			return err
		}
		if locked == nil {
			return refused("the activity is not running on this server")
		}
		occurrence = locked
		definition, err := c.Events.DefinitionTx(txCtx, scope.Tx, occurrence.ActivityID, occurrence.DefinitionRevision)
		if err != nil {
			return err
		}
		if definition == nil {
			return appevents.ErrUnavailable
		}
		if definition.Body.Archetype != events.ArchetypeMinigame {
			return refused("this event archetype has no claim")
		}
		op, revision, err := appevents.PinContentRevision(txCtx, op, c.Content, scope.Tx)
		if err != nil {
			return err
		}
		catalog, err := c.Content.EventRechargeCatalogTx(txCtx, scope.Tx, revision)
		if err != nil {
			return err
		}
		activity, found := catalog.Board(activityID)
		if !found {
			return appevents.ErrUnavailable
		}
		row, found := activity.RowOf(awardID)
		if !found {
			return refused("the award does not exist")
		}
		running := locked.State(at) == events.PhaseRunning
		if !d.ClaimWindowOpen(activityID, running, locked.Active(at)) {
			return refused("the activity is not open for claims")
		}
		period := d.Period(activityID, row.Type, at)
		claim := appevents.Claim{
			PlayerID: int64(a.PlayerID), OccurrenceID: occurrence.ID, Tier: awardID, Period: period,
			Choice: 1, ClaimedAt: at.UTC(), GrantReceipt: grantKey(occurrence.ID, int64(a.PlayerID), awardID, period),
		}
		stored, inserted, err := c.Store.InsertClaimTx(txCtx, scope.Tx, claim)
		if err != nil {
			return err
		}
		if !inserted {
			awards, err := storedAwards(stored)
			if err != nil {
				return err
			}
			out = appevents.ClaimResult{Awards: awards}
			return c.attachBaseInfo(txCtx, scope.Tx, activity, a, occurrence, at, &out)
		}
		facts, err := c.facts(txCtx, scope.Tx, activity, a.PlayerID, a.LogicalServerID, *occurrence, at)
		if err != nil {
			return err
		}
		if err := d.Eligible(activityID, row, facts); err != nil {
			return refused(err.Error())
		}
		lines, awards := giftPlan(row)
		plan := grant.Plan{PlayerID: a.PlayerID, Source: grant.SourceIdentity{
			Domain: "events", Operation: "recharge-claim", BusinessKey: claim.GrantReceipt,
			Occurrence: strconv.FormatInt(occurrence.ID, 10), PolicyVersion: d.PolicyID,
		}, Lines: lines}
		if len(lines) > 0 {
			if _, err := c.Grants.SettleGrantTx(txCtx, scope.Tx, a, plan, op, appi5.GrantTxOptions{AllowOverflowMail: true}); err != nil {
				return err
			}
		}
		if row.Type == eventrecharge.TypePersonal {
			facts.ClaimedPersonal[row.ID] = true
		} else {
			facts.ClaimedWhole[row.ID] = true
		}
		out = appevents.ClaimResult{Awards: awards}
		if activity.ActivityID == eventrecharge.GoddessActivityID {
			out.BaseInfo = d.Details(activity, facts)
		}
		body, version, err := payload.Encode(awardReply{Awards: awards})
		if err != nil {
			return err
		}
		claim.PayloadVersion = version
		return c.Store.UpdateClaimReplyTx(txCtx, scope.Tx, claim, body)
	})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return out, nil
}

// attachBaseInfo refreshes a replay's reply details (event 1103 only).
func (c Child) attachBaseInfo(ctx context.Context, q tx.Queryer, activity eventrecharge.Activity, a identity.ActorContext, occurrence *events.Occurrence, at time.Time, out *appevents.ClaimResult) error {
	if activity.ActivityID != eventrecharge.GoddessActivityID {
		return nil
	}
	facts, err := c.facts(ctx, q, activity, a.PlayerID, a.LogicalServerID, *occurrence, at)
	if err != nil {
		return err
	}
	out.BaseInfo = d.Details(activity, facts)
	return nil
}

func refused(reason string) error {
	return fmt.Errorf("%w: %s", appevents.ErrClaimRejected, reason)
}

func grantKey(occurrenceID, playerID, rowID int64, period string) string {
	return fmt.Sprintf("event:%d:%d:%d:%s", occurrenceID, playerID, rowID, period)
}

// giftPlan turns one board row into its grant lines and stock award rows.
func giftPlan(row eventrecharge.Row) ([]grant.Line, []map[string]any) {
	lines := make([]grant.Line, 0, len(row.Items))
	awards := make([]map[string]any, 0, len(row.Items))
	for _, item := range row.Items {
		lines = append(lines, grant.Line{Kind: grant.StackItem, ItemID: item.ItemID, Amount: item.ItemNum})
		awards = append(awards, map[string]any{"table_id": item.ItemID, "item_num": item.ItemNum, "is_partner": false, "to_stone": false})
	}
	return lines, awards
}

// awardReply is the stored MID 231 reply body; base_info is rebuilt on every
// replay so a stored reply never serves a stale counter.
type awardReply struct {
	Awards []map[string]any `json:"awards"`
}

func storedAwards(stored appevents.Claim) ([]map[string]any, error) {
	if len(stored.AwardBody) == 0 {
		return nil, refused("the tier is already claimed")
	}
	var reply awardReply
	if err := payload.Decode("player_event_claims", stored.PayloadVersion, stored.AwardBody, &reply); err != nil {
		return nil, err
	}
	if reply.Awards == nil {
		return []map[string]any{}, nil
	}
	return reply.Awards, nil
}

// SettleMinigameTx is the MINIGAME settlement arm of a recharge board. Every
// award is a per-player claim and the stock client expects no unclaimed-tier
// mail, so the board settles nothing; the caller marks the occurrence settled.
func (c Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if !c.ready() || t == nil || occurrence.ID <= 0 || at.IsZero() {
		return d.ErrUnavailable
	}
	return nil
}

// PurgeMinigameTx deletes nothing: a recharge board keeps no state of its own,
// and the claim ledger is kept forever (I11A_EVENTS_V1 ruling 12).
func (c Child) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

var (
	_ appevents.ActivityDetailBuilder = Child{}
	_ appevents.MinigameClaim         = Child{}
	_ appevents.MinigameChild         = Child{}
)
