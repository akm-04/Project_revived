// Package kitelogin applies event 1054's seven-day kite login gifts as an
// EA-17 transactional MINIGAME module. It shares the seven-login state table
// and login-day reconciler with event 1003: MID 229 exact details, the
// no-award MID 231 daily claim and the settlement/purge arm.
package kitelogin

import (
	"context"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/sevenlogin"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Store is the shared event_sevenlogin_state port, keyed by occurrence.
type Store interface {
	ReadSevenLoginStateTx(context.Context, tx.Queryer, identity.PlayerID, int64) (d.State, bool, error)
	LockSevenLoginStateTx(context.Context, tx.Tx, identity.PlayerID, int64, d.State, time.Time) (d.State, error)
	SaveSevenLoginStateTx(context.Context, tx.Tx, identity.PlayerID, int64, d.State, time.Time) error
	PurgeSevenLoginSettledTx(context.Context, tx.Tx, time.Time, int) (int64, error)
}

// Claims reads the claimed day rows of the shared ledger.
type Claims interface {
	ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error)
}

// Gifts expands a pinned content revision's gift row into reward lines.
type Gifts interface {
	GiftTxAtRevision(context.Context, tx.Queryer, string, int64) ([]events.RewardLine, bool, error)
}

// Child is event 1054's module.
type Child struct {
	Store        Store
	Claims       Claims
	Gifts        Gifts
	Entitlements appevents.Entitlements
}

func (c *Child) ready() bool {
	return c != nil && c.Store != nil && c.Claims != nil
}

func (c *Child) claimReady() bool {
	return c.ready() && c.Gifts != nil && c.Entitlements.Claims != nil && c.Entitlements.Grant.Grants != nil
}

// DetailsTx is never the served path: the directory selects ExactDetailsTx for
// a transactional module.
func (c *Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	return c.ExactDetailsTx(ctx, q, playerID, occurrence, appevents.DefinitionRecord{}, at)
}

// ExactDetailsTx builds the MID 229 object from indexed reads only. It never
// advances the login day; only the login reconciler writes progress.
func (c *Child) ExactDetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, _ appevents.DefinitionRecord, at time.Time) (map[string]any, error) {
	if !c.ready() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != d.KiteActivityID {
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
	return d.KiteDetails(state, claimedDays(claims))
}

// AllowsNoAwardClaim keeps the stock MID 231 request shape: Activity1054.lua
// calls getActivityReward with no award id.
func (*Child) AllowsNoAwardClaim() bool { return true }

// ClaimRewardTx grants the next counted, unclaimed login day inside the
// MutationRunner transaction.
func (c *Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !c.claimReady() || request.ActivityID != d.KiteActivityID || request.HasAward {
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
	state, found, err := c.Store.ReadSevenLoginStateTx(ctx, scope.Tx, playerID, scope.Occurrence.ID)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if !found {
		return appevents.ClaimResult{}, appevents.ErrClaimRejected
	}
	rowID, claimable, err := d.KiteClaimRow(state, claimedDays(claims))
	if err != nil {
		return appevents.ClaimResult{}, appevents.ErrClaimRejected
	}
	if !claimable {
		return appevents.ClaimResult{}, appevents.ErrClaimRejected
	}
	row, found := d.KiteRowOf(rowID)
	if !found {
		return appevents.ClaimResult{}, appevents.ErrClaimRejected
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope, appevents.Entitlement{RowID: row.ID, Period: appevents.PermanentPeriod(), Choice: 1},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			lines, expanded, err := c.Gifts.GiftTxAtRevision(ctx, read.Query, read.ContentRevision, row.GiftID)
			if err != nil {
				return nil, err
			}
			if !expanded || len(lines) == 0 {
				return nil, appevents.ErrClaimRejected
			}
			return lines, nil
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards}, nil
}

// CheckCatalogueTx is the module's pinned-readiness gate: every kite gift must
// exist with non-empty lines in the pinned content revision.
func (c *Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || c.Gifts == nil || q == nil || activityID != d.KiteActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	for _, row := range d.KiteRows() {
		lines, found, err := c.Gifts.GiftTxAtRevision(ctx, q, revision, row.GiftID)
		if err != nil {
			return err
		}
		if !found || len(lines) == 0 {
			return appevents.ErrCatalogueMissing
		}
	}
	return nil
}

// SettleMinigameTx settles nothing: an unclaimed kite gift simply expires.
func (c *Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if !c.ready() || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != d.KiteActivityID {
		return d.ErrInvalid
	}
	return nil
}

// PurgeMinigameTx deletes one bounded batch of login rows 15 days after their
// occurrence settled.
func (c *Child) PurgeMinigameTx(ctx context.Context, t tx.Tx, settledBefore time.Time, limit int) (int64, error) {
	if !c.ready() || t == nil || settledBefore.IsZero() || limit <= 0 {
		return 0, d.ErrInvalid
	}
	return c.Store.PurgeSevenLoginSettledTx(ctx, t, settledBefore, limit)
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

var (
	_ appevents.ActivityDetailBuilder      = (*Child)(nil)
	_ appevents.ExactActivityDetailBuilder = (*Child)(nil)
	_ appevents.TransactionalClaims        = (*Child)(nil)
	_ appevents.TransactionalDailyClaims   = (*Child)(nil)
	_ appevents.MinigameChild              = (*Child)(nil)
	_ appevents.CatalogueReadiness         = (*Child)(nil)
)
