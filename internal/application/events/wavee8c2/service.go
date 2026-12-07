// Package wavee8c2 applies the Wave E8C2 activity windows on the shared event
// foundation: 1061 Dragon Boat Zongzi and 1081 Single Dog Gift own a MID 231
// claim; 1101 Scholarship Gift and 1192 Wipe-Test Recharge Rebate project
// display details only. Every counter is an indexed read of the shared claim
// ledger or an existing commerce read, so the wave keeps no state table of its
// own and needs no migration.
package wavee8c2

import (
	"context"
	"fmt"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee8c2"
	"gxb.local/backend/v2/internal/domain/identity"
	itemsenergy "gxb.local/backend/v2/internal/domain/itemsenergy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Claims reads the shared claim ledger rows of one occurrence.
type Claims interface {
	ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error)
}

// Gifts expands one gift row of the caller-pinned content revision. Event
// 1061's fifth zongzi of every day carries a stock drop group, so the read
// rolls from the entitlement's deterministic stream.
type Gifts interface {
	GiftLinesTxAtRevision(context.Context, tx.Queryer, string, int64, itemsenergy.UniformSource) ([]events.RewardLine, bool, error)
}

// Privileges reads the ordinary month-card flag of event 1192.
type Privileges interface {
	SnapshotTx(context.Context, tx.Queryer, identity.PlayerID, time.Time) (appi5.PrivilegeSnapshot, error)
}

// Child is one Wave E8C2 activity: MID 229 details plus the 1061 and 1081
// MID 231 claim arms.
type Child struct {
	ActivityID   int64
	Entitlements appevents.Entitlements
	Claims       Claims
	Charges      appevents.ChargeReads
	Privileges   Privileges
	Gifts        Gifts
}

func (c Child) detailsReady() bool {
	switch c.ActivityID {
	case d.ZongziActivityID, d.SingleDogActivityID:
		return c.Claims != nil
	case d.ScholarshipActivityID:
		return true
	case d.WipeRebateActivityID:
		return c.Charges != nil && c.Privileges != nil
	default:
		return false
	}
}

func (c Child) claimReady() bool {
	if c.ActivityID != d.ZongziActivityID && c.ActivityID != d.SingleDogActivityID {
		return false
	}
	return c.detailsReady() && c.Gifts != nil && c.Entitlements.Claims != nil && c.Entitlements.Grant.Grants != nil
}

// DetailsTx builds the MID 229/234 details object from indexed reads. It never
// writes and never advances shared state.
func (c Child) DetailsTx(ctx context.Context, query tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || query == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != c.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	switch c.ActivityID {
	case d.ZongziActivityID, d.SingleDogActivityID:
		claims, err := c.Claims.ClaimsForPlayerTx(ctx, query, int64(playerID), occurrence.ID, appevents.MaxClaimsLimit)
		if err != nil {
			return nil, err
		}
		if c.ActivityID == d.ZongziActivityID {
			return d.ZongziDetails(d.ZongziDay(occurrence.StartsAt, at), permanentMarks(claims)), nil
		}
		return d.SingleDogDetails(hasPermanentClaim(claims, 1)), nil
	case d.ScholarshipActivityID:
		return d.ScholarshipDetails(occurrence.StartsAt), nil
	case d.WipeRebateActivityID:
		// An absent commerce_privilege_roots row is canonical zero qualifying
		// charge for a freshly born player who has never charged.
		charge, _, err := c.Charges.LifetimeChargeTx(ctx, query, playerID)
		if err != nil {
			return nil, err
		}
		snapshot, err := c.Privileges.SnapshotTx(ctx, query, playerID, at)
		if err != nil {
			return nil, err
		}
		return d.WipeRebateDetails(charge, snapshot.MonthCardActive), nil
	default:
		return nil, appevents.ErrUnavailable
	}
}

// ClaimRewardTx grants one claim inside the shared MutationRunner transaction.
// Reservation comes first; only the winning reservation reads the fresh
// progress and expands the selected gift.
func (c Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !c.claimReady() || request.ActivityID != c.ActivityID || scope.Tx == nil || scope.Occurrence.ID <= 0 {
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
	if request.Choice != 0 || len(request.ChoiceIDs) > 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || !scope.Occurrence.Active(at) {
		return appevents.ClaimResult{}, refused("the activity is not running")
	}
	switch c.ActivityID {
	case d.ZongziActivityID:
		return c.claimZongzi(ctx, scope, request, at)
	case d.SingleDogActivityID:
		return c.claimSingleDog(ctx, scope, request, at)
	default:
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
}

// claimZongzi serves event 1061's per-position request (Activity1061.lua:121-146
// sends the tapped position as award_id). The server derives the game day, the
// zongzi type row and the gift; the reply carries the stock award block, the
// resolved zongzi_id and the refreshed details the window assigns
// (Activity1061.lua:225-233).
func (c Child) claimZongzi(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest, at time.Time) (appevents.ClaimResult, error) {
	if !request.HasAward {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	day := d.ZongziDay(scope.Occurrence.StartsAt, at)
	row, found := d.ZongziTypeOf(day, request.AwardID)
	if !found {
		return appevents.ClaimResult{}, refused("the zongzi position does not exist")
	}
	tier := d.ZongziTier(day, row.Position)
	result, err := c.Entitlements.ClaimTx(ctx, scope,
		appevents.Entitlement{RowID: tier, Period: appevents.PermanentPeriod(), Choice: 1},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			claims, err := c.Claims.ClaimsForPlayerTx(ctx, read.Query, int64(read.Actor.PlayerID), read.Occurrence.ID, appevents.MaxClaimsLimit)
			if err != nil {
				return nil, err
			}
			marks := marksExcept(permanentMarks(claims), tier)
			if err := d.ZongziEligible(day, row.Position, marks, read.DecisionAt); err != nil {
				return nil, refused("the zongzi is not ready")
			}
			return c.giftLines(ctx, read, row.GiftID)
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	details := d.ZongziDetails(day, permanentMarks(claims))
	return appevents.ClaimResult{
		Awards:         result.Awards,
		Counters:       map[string]int64{"zongzi_id": row.ID},
		ActivityInfo:   details,
		WrapAwardBlock: true,
	}, nil
}

// claimSingleDog serves event 1081's no-award request (Activity1081.lua:300
// calls getActivityReward with a nil award id). The fixed-table one-hour window
// chooses the online gift; every later tap grants the offline gift.
func (c Child) claimSingleDog(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest, at time.Time) (appevents.ClaimResult, error) {
	if request.HasAward {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	if !d.SingleDogOpen(at) {
		return appevents.ClaimResult{}, refused("the single dog box is not open")
	}
	giftID := d.SingleDogGiftID(at)
	result, err := c.Entitlements.ClaimTx(ctx, scope,
		appevents.Entitlement{RowID: 1, Period: appevents.PermanentPeriod(), Choice: 1},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			if !d.SingleDogOpen(read.DecisionAt) {
				return nil, refused("the single dog box is not open")
			}
			return c.giftLines(ctx, read, giftID)
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards}, nil
}

func (c Child) giftLines(ctx context.Context, read appevents.RewardReadScope, giftID int64) ([]events.RewardLine, error) {
	lines, found, err := c.Gifts.GiftLinesTxAtRevision(ctx, read.Query, read.ContentRevision, giftID, read.Stream)
	if err != nil {
		return nil, err
	}
	if !found || len(lines) == 0 {
		return nil, appevents.ErrUnavailable
	}
	return lines, nil
}

// CheckCatalogueTx is the pinned-catalogue gate: every gift the activity can
// grant must expand from the caller's exact content revision.
func (c Child) CheckCatalogueTx(ctx context.Context, query tx.Queryer, activityID int64, revision string) error {
	if query == nil || activityID != c.ActivityID {
		return appevents.ErrCatalogueMissing
	}
	if c.Gifts == nil || revision == "" {
		return appevents.ErrUnavailable
	}
	var giftIDs []int64
	switch activityID {
	case d.ZongziActivityID:
		giftIDs = d.ZongziGiftIDs()
	case d.SingleDogActivityID:
		giftIDs = []int64{d.SingleDogOnlineGiftID, d.SingleDogOfflineGiftID}
	case d.ScholarshipActivityID, d.WipeRebateActivityID:
		// The display-only windows grant no module gift, so the gate is
		// vacuous; Modules falls back to this child for every wave module.
		return nil
	default:
		return appevents.ErrCatalogueMissing
	}
	for _, giftID := range giftIDs {
		lines, found, err := c.Gifts.GiftLinesTxAtRevision(ctx, query, revision, giftID, combat.NewStream([32]byte{byte(giftID)}))
		if err != nil {
			return err
		}
		if !found || len(lines) == 0 {
			return appevents.ErrCatalogueMissing
		}
	}
	return nil
}

// SettleMinigameTx settles nothing: both awards are per-player claims.
func (Child) SettleMinigameTx(context.Context, tx.Tx, events.Occurrence, time.Time) error {
	return nil
}

// PurgeMinigameTx deletes nothing: the activities keep no state of their own.
func (Child) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

// AllowsNoAwardClaim reports the stock MID 231 shape: only 1081 calls
// getActivityReward with no award id (Activity1081.lua:300).
func (c Child) AllowsNoAwardClaim() bool { return c.ActivityID == d.SingleDogActivityID }

// Module is one activity's EA-17 registration. Only 1061 and 1081 own a claim
// and therefore carry the transactional arm and its pinned-catalogue gate.
func Module(child Child) appevents.Module {
	module := appevents.Module{
		ActivityID: child.ActivityID,
		Archetype:  events.ArchetypeMinigame,
		Details:    child,
		Minigame:   child,
	}
	if child.ActivityID == d.ZongziActivityID || child.ActivityID == d.SingleDogActivityID {
		module.TransactionalClaims = child
		module.Catalogue = child
	}
	if child.ActivityID == d.ZongziActivityID {
		module.RewardCounters = []string{"zongzi_id"}
	}
	return module
}

func permanentMarks(claims []appevents.Claim) []d.ClaimMark {
	marks := make([]d.ClaimMark, 0, len(claims))
	for _, claim := range claims {
		if claim.Period != appevents.PermanentPeriod() {
			continue
		}
		marks = append(marks, d.ClaimMark{Tier: claim.Tier, ClaimedAt: claim.ClaimedAt})
	}
	return marks
}

func marksExcept(marks []d.ClaimMark, tier int64) []d.ClaimMark {
	out := make([]d.ClaimMark, 0, len(marks))
	for _, mark := range marks {
		if mark.Tier != tier {
			out = append(out, mark)
		}
	}
	return out
}

func hasPermanentClaim(claims []appevents.Claim, tier int64) bool {
	for _, claim := range claims {
		if claim.Tier == tier && claim.Period == appevents.PermanentPeriod() {
			return true
		}
	}
	return false
}

func refused(reason string) error {
	return fmt.Errorf("%w: %s", appevents.ErrClaimRejected, reason)
}

var (
	_ appevents.ActivityDetailBuilder    = Child{}
	_ appevents.TransactionalClaims      = Child{}
	_ appevents.TransactionalDailyClaims = Child{}
	_ appevents.MinigameChild            = Child{}
	_ appevents.CatalogueReadiness       = Child{}
)
