// Package sevenlogin applies the event 1003 New Server Seven-Day Login rules
// (I11A_EVENT_SEVENLOGIN_V1) as an EA-17 transactional MINIGAME module: MID 229
// exact details, the no-award MID 231 daily claim through MutationRunner and
// Entitlements, the login-day reconciler and the settlement/purge arm.
package sevenlogin

import (
	"context"
	"errors"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/sevenlogin"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/eventsevenlogin"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Store is the event 1003 login progress port.
type Store interface {
	ReadSevenLoginStateTx(context.Context, tx.Queryer, identity.PlayerID, int64) (d.State, bool, error)
	LockSevenLoginStateTx(context.Context, tx.Tx, identity.PlayerID, int64, d.State, time.Time) (d.State, error)
	SaveSevenLoginStateTx(context.Context, tx.Tx, identity.PlayerID, int64, d.State, time.Time) error
	PurgeSevenLoginSettledTx(context.Context, tx.Tx, time.Time, int) (int64, error)
}

// Occurrences is the events owner reads and locks the child needs.
type Occurrences interface {
	ActiveOccurrenceTx(context.Context, tx.Queryer, int64, int64, time.Time) (*events.Occurrence, error)
	LockOccurrenceSharedTx(context.Context, tx.Tx, int64) (*events.Occurrence, error)
}

// Claims reads the claimed day rows of the shared ledger.
type Claims interface {
	ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error)
}

// Content reads the pinned immutable login catalogue.
type Content interface {
	EventSevenLoginCatalogTx(context.Context, tx.Queryer, string) (eventsevenlogin.Catalog, error)
}

// Child is the event 1003 module: exact MID 229 details, the no-award MID 231
// daily claim and the MINIGAME settlement/purge arms.
type Child struct {
	Store        Store
	Events       Occurrences
	Claims       Claims
	Content      Content
	Entitlements appevents.Entitlements
}

func (c Child) ready() bool {
	return c.Store != nil && c.Events != nil && c.Claims != nil && c.Content != nil && c.Entitlements.Claims != nil
}

func (c Child) claimReady() bool {
	return c.ready() && c.Entitlements.Grant.Grants != nil
}

// CheckCatalogueTx validates the pinned revision's seven-day catalogue. An
// absent or invalid catalogue is the typed absence the schedule gate reports
// as BACKEND_CONTENT_MISSING; any other failure propagates.
func (c Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if q == nil || activityID != eventsevenlogin.ActivityID || c.Content == nil {
		return appevents.ErrCatalogueMissing
	}
	catalog, err := c.Content.EventSevenLoginCatalogTx(ctx, q, revision)
	if errors.Is(err, eventsevenlogin.ErrUnavailable) {
		return appevents.ErrCatalogueMissing
	}
	if err != nil {
		return err
	}
	if err := catalog.Validate(); err != nil {
		return appevents.ErrCatalogueMissing
	}
	return nil
}

// DetailsTx builds the MID 229 object from an indexed read. It never advances
// the login day (D1: only the login reconciler writes progress).
func (c Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	return c.ExactDetailsTx(ctx, q, playerID, occurrence, appevents.DefinitionRecord{}, at)
}

// ExactDetailsTx is the shared exact-revision details builder the MID 229
// projection calls for a transactional module.
func (c Child) ExactDetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, _ appevents.DefinitionRecord, at time.Time) (map[string]any, error) {
	if !c.ready() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != eventsevenlogin.ActivityID {
		return nil, d.ErrInvalid
	}
	state, found, err := c.Store.ReadSevenLoginStateTx(ctx, q, playerID, occurrence.ID)
	if err != nil {
		return nil, err
	}
	if !found {
		state = d.State{}
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, q, int64(playerID), occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	return d.Details(state, claimedDays(claims))
}

// AllowsNoAwardClaim keeps the stock MID 231 request shape: Activity1003.lua
// sends activity_id only.
func (Child) AllowsNoAwardClaim() bool { return true }

// ClaimRewardTx grants the next counted, unclaimed login day inside the
// MutationRunner transaction. The exact operation receipt answers before this
// body runs; Entitlements reserves the day row before the grant.
func (c Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !c.claimReady() || request.ActivityID != eventsevenlogin.ActivityID || request.HasAward {
		return appevents.ClaimResult{}, appevents.ErrClaimRejected
	}
	if scope.Occurrence.State(scope.TimedOperation.DecisionAt()) != events.PhaseRunning {
		return appevents.ClaimResult{}, appevents.ErrClaimRejected
	}
	playerID := scope.Actor.PlayerID
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, scope.Tx, int64(playerID), scope.Occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	claimed := claimedDays(claims)
	state, found, err := c.Store.ReadSevenLoginStateTx(ctx, scope.Tx, playerID, scope.Occurrence.ID)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if !found {
		return appevents.ClaimResult{}, appevents.ErrClaimRejected
	}
	day, claimable, err := d.NextDay(state, claimed)
	if err != nil {
		return appevents.ClaimResult{}, appevents.ErrClaimRejected
	}
	if !claimable {
		return appevents.ClaimResult{}, appevents.ErrClaimRejected
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope, appevents.Entitlement{RowID: day, Period: appevents.PermanentPeriod(), Choice: 1},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			catalog, err := c.Content.EventSevenLoginCatalogTx(ctx, read.Query, read.ContentRevision)
			if err != nil {
				return nil, err
			}
			row, present := catalog.RowOf(day)
			if !present {
				return nil, appevents.ErrClaimRejected
			}
			return rewardLines(row), nil
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	signTimes := day
	return appevents.ClaimResult{Awards: result.Awards, SignTimes: &signTimes}, nil
}

func claimedDays(claims []appevents.Claim) []int64 {
	out := make([]int64, 0, len(claims))
	for _, claim := range claims {
		if claim.Period != appevents.ClaimPeriodPermanent || claim.Tier < 1 || claim.Tier > d.MaxDays {
			continue
		}
		out = append(out, claim.Tier)
	}
	return out
}

func rewardLines(row eventsevenlogin.Row) []events.RewardLine {
	lines := make([]events.RewardLine, 0, len(row.Lines))
	for _, line := range row.Lines {
		lines = append(lines, events.RewardLine{Kind: line.Kind, ItemID: line.ItemID, ResourceKey: line.ResourceKey, Amount: line.Amount})
	}
	return lines
}

// SettleMinigameTx settles nothing: D2 sends no post-end auto-mail and an
// unclaimed gift simply expires with the occurrence.
func (c Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if !c.ready() || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != eventsevenlogin.ActivityID {
		return d.ErrInvalid
	}
	return nil
}

// PurgeMinigameTx deletes one bounded batch of login rows 15 days after their
// occurrence settled (EA-16 ruling 13).
func (c Child) PurgeMinigameTx(ctx context.Context, t tx.Tx, settledBefore time.Time, limit int) (int64, error) {
	if !c.ready() || t == nil || settledBefore.IsZero() || limit <= 0 {
		return 0, d.ErrInvalid
	}
	return c.Store.PurgeSevenLoginSettledTx(ctx, t, settledBefore, limit)
}

var (
	_ appevents.ActivityDetailBuilder      = Child{}
	_ appevents.ExactActivityDetailBuilder = Child{}
	_ appevents.TransactionalClaims        = Child{}
	_ appevents.TransactionalDailyClaims   = Child{}
	_ appevents.MinigameChild              = Child{}
	_ appevents.CatalogueReadiness         = Child{}
)
