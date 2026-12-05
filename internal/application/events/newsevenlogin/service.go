// Package newsevenlogin applies the event 1200 account seven-day login rules
// (I11A_EVENTS_WAVE_E1_V1 section 2.3): MID 229 exact details, the explicit
// award_id MID 231 claim through MutationRunner and Entitlements, the shared
// 1003 login-day state and the settlement/purge arm.
package newsevenlogin

import (
	"context"
	"errors"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	nsd "gxb.local/backend/v2/internal/domain/events/newsevenlogin"
	d "gxb.local/backend/v2/internal/domain/events/sevenlogin"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/eventnewsevenlogin"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Store is the shared event 1003/1200 login progress port.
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
	EventNewSevenLoginCatalogTx(context.Context, tx.Queryer, string) (eventnewsevenlogin.Catalog, error)
}

// Child is the event 1200 module: exact MID 229 details, the explicit
// award_id MID 231 claim and the MINIGAME settlement/purge arms.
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

// CheckCatalogueTx validates the pinned revision's seven-day catalogue.
func (c Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if q == nil || activityID != eventnewsevenlogin.ActivityID || c.Content == nil {
		return appevents.ErrCatalogueMissing
	}
	catalog, err := c.Content.EventNewSevenLoginCatalogTx(ctx, q, revision)
	if errors.Is(err, eventnewsevenlogin.ErrUnavailable) {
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
// the login day (only the login reconciler writes progress).
func (c Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	return c.ExactDetailsTx(ctx, q, playerID, occurrence, appevents.DefinitionRecord{}, at)
}

// ExactDetailsTx is the exact-revision details builder the MID 229 projection
// calls for a transactional module.
func (c Child) ExactDetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, _ appevents.DefinitionRecord, at time.Time) (map[string]any, error) {
	if !c.ready() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != eventnewsevenlogin.ActivityID {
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
	return nsd.Details(state, claimedDays(claims))
}

// AllowsNoAwardClaim is false: Activity1200.lua always sends award_id.
func (Child) AllowsNoAwardClaim() bool { return false }

// ClaimRewardTx grants the requested counted, unclaimed login day inside the
// MutationRunner transaction. The exact operation receipt answers before this
// body runs; Entitlements reserves the day row before the grant.
func (c Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !c.claimReady() || request.ActivityID != eventnewsevenlogin.ActivityID || !request.HasAward {
		return appevents.ClaimResult{}, appevents.ErrClaimRejected
	}
	if request.Choice != 0 || len(request.ChoiceIDs) > 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	if scope.Occurrence.ID <= 0 || scope.Occurrence.ActivityID != eventnewsevenlogin.ActivityID ||
		scope.Occurrence.State(scope.TimedOperation.DecisionAt()) != events.PhaseRunning ||
		scope.Definition.Body.Archetype != events.ArchetypeMinigame {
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
	if err := nsd.ClaimDay(state, claimed, request.AwardID); err != nil {
		return appevents.ClaimResult{}, claimError(err)
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope, appevents.Entitlement{RowID: request.AwardID, Period: appevents.PermanentPeriod(), Choice: 1},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			catalog, err := c.Content.EventNewSevenLoginCatalogTx(ctx, read.Query, read.ContentRevision)
			if err != nil {
				return nil, err
			}
			row, present := catalog.RowOf(request.AwardID)
			if !present {
				return nil, appevents.ErrClaimRejected
			}
			return rewardLines(row), nil
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards}, nil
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

func rewardLines(row eventnewsevenlogin.Row) []events.RewardLine {
	lines := make([]events.RewardLine, 0, len(row.Lines))
	for _, line := range row.Lines {
		lines = append(lines, events.RewardLine{Kind: line.Kind, ItemID: line.ItemID, ResourceKey: line.ResourceKey, Amount: line.Amount})
	}
	return lines
}

func claimError(err error) error {
	if errors.Is(err, nsd.ErrInvalid) {
		return appevents.ErrClaimMalformed
	}
	if errors.Is(err, nsd.ErrRefused) {
		return appevents.ErrClaimRejected
	}
	return err
}

// SettleMinigameTx settles nothing: D2 sends no post-end auto-mail and an
// unclaimed gift simply expires with the occurrence.
func (c Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if !c.ready() || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != eventnewsevenlogin.ActivityID {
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
	_ appevents.MinigameChild              = Child{}
	_ appevents.CatalogueReadiness         = Child{}
)
