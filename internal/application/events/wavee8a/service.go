// Package wavee8a applies Wave E8A's three commerce-independent LOGIN_DAY
// events — 1034 spring login gift, 1043 children's day peace login and 1048
// sakura login giveaway — as EA-17 transactional MINIGAME modules. They share
// the seven-login day state table and login-day reconciler with events 1003 and
// 1054: MID 229 exact details, the MID 231 claim and the settlement/purge arm.
package wavee8a

import (
	"context"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/events/sevenlogin"
	d "gxb.local/backend/v2/internal/domain/events/wavee8a"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Store is the shared event_sevenlogin_state read and purge port, keyed by
// occurrence. Only the login reconciler advances the day count.
type Store interface {
	ReadSevenLoginStateTx(context.Context, tx.Queryer, identity.PlayerID, int64) (sevenlogin.State, bool, error)
	PurgeSevenLoginSettledTx(context.Context, tx.Tx, time.Time, int) (int64, error)
}

// Claims reads the claimed row ids of the shared ledger.
type Claims interface {
	ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error)
}

// Gifts expands a pinned content revision's gift row into reward lines.
type Gifts interface {
	GiftTxAtRevision(context.Context, tx.Queryer, string, int64) ([]events.RewardLine, bool, error)
}

// Child is one activity's module. The three activities share the same ports and
// differ only by ActivityID, which selects the client table's rows and details.
type Child struct {
	ActivityID   int64
	Store        Store
	Claims       Claims
	Gifts        Gifts
	Entitlements appevents.Entitlements
}

func (c *Child) ready() bool {
	return c != nil && c.Store != nil && c.Claims != nil && d.Rows(c.ActivityID) != nil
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
	if !c.ready() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != c.ActivityID {
		return nil, d.ErrInvalid
	}
	state, found, err := c.Store.ReadSevenLoginStateTx(ctx, q, playerID, occurrence.ID)
	if err != nil {
		return nil, err
	}
	if !found {
		state = sevenlogin.State{}
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, q, int64(playerID), occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	return d.Details(c.ActivityID, state, claimedRows(c.ActivityID, claims))
}

// AllowsNoAwardClaim keeps the stock request shape: 1034 sends the gift id as
// award_id (Activity1034.lua:275-277) while 1043 (:145) and 1048 (:152) send no
// award id.
func (c *Child) AllowsNoAwardClaim() bool { return c.ActivityID != d.SpringLoginActivityID }

// ClaimRewardTx grants the next counted, unclaimed login row inside the
// MutationRunner transaction. 1034 must name the next row's gift id; the other
// two send no award id.
func (c *Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !c.claimReady() || request.ActivityID != c.ActivityID {
		return appevents.ClaimResult{}, appevents.ErrClaimRejected
	}
	if scope.Occurrence.State(scope.TimedOperation.DecisionAt()) != events.PhaseRunning {
		return appevents.ClaimResult{}, appevents.ErrClaimRejected
	}
	if request.Choice != 0 || len(request.ChoiceIDs) > 0 || request.SubAwardID != 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	hasAward := c.ActivityID == d.SpringLoginActivityID
	if request.HasAward != hasAward {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	if hasAward {
		if _, found := d.RowOfGift(c.ActivityID, request.AwardID); !found {
			return appevents.ClaimResult{}, appevents.ErrClaimMalformed
		}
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
	row, claimable, err := d.NextRow(c.ActivityID, state, claimedRows(c.ActivityID, claims))
	if err != nil {
		return appevents.ClaimResult{}, appevents.ErrClaimRejected
	}
	if !claimable {
		return appevents.ClaimResult{}, appevents.ErrClaimRejected
	}
	if hasAward && request.AwardID != row.GiftID {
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

// CheckCatalogueTx is the module's pinned-readiness gate: every gift of the
// activity's table must exist with non-empty lines in the pinned revision.
func (c *Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || c.Gifts == nil || q == nil || activityID != c.ActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	for _, row := range d.Rows(c.ActivityID) {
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

// SettleMinigameTx settles nothing: an unclaimed login gift expires with the
// occurrence.
func (c *Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if !c.ready() || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != c.ActivityID {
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

func claimedRows(activityID int64, claims []appevents.Claim) []int64 {
	rows := d.Rows(activityID)
	out := make([]int64, 0, len(claims))
	for _, claim := range claims {
		if claim.Period != appevents.ClaimPeriodPermanent || claim.Tier < 1 || claim.Tier > int64(len(rows)) {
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
