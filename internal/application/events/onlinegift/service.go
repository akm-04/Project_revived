// Package onlinegift applies event 1029 Online Time Gift
// (I11A_EVENTS_WAVE_E1_V1 section 2.2): the MID 229 elapsed-time details, the
// sequential MID 231 gift claims through MutationRunner and ChoiceGrant, and
// the settlement/purge arms.
package onlinegift

import (
	"context"
	"errors"
	"fmt"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/onlinegift"
	"gxb.local/backend/v2/internal/domain/identity"
	itemsenergy "gxb.local/backend/v2/internal/domain/itemsenergy"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Store is the event 1029 progress port.
type Store interface {
	ReadOnlineGiftStateTx(context.Context, tx.Queryer, int64, identity.PlayerID) (d.State, bool, error)
	LockOnlineGiftStateTx(context.Context, tx.Tx, int64, identity.PlayerID, d.State, time.Time) (d.State, error)
	SaveOnlineGiftStateTx(context.Context, tx.Tx, int64, identity.PlayerID, d.State, time.Time) error
	PurgeOnlineGiftSettledTx(context.Context, tx.Tx, time.Time, int) (int64, error)
}

// Gifts expands a pinned content revision's gift row into reward lines. The
// 1029 rows carry random drop groups, so the claim rolls them from the grant
// operation and an exact replay stays on the stored snapshot.
type Gifts interface {
	GiftLinesTxAtRevision(context.Context, tx.Queryer, string, int64, itemsenergy.UniformSource) ([]events.RewardLine, bool, error)
}

// Child is event 1029's module: the exact MID 229 details, the sequential MID
// 231 claim arm and the settlement/purge arms.
type Child struct {
	Store  Store
	Levels appevents.LevelReader
	Gifts  Gifts
	Grant  appevents.ChoiceGrant
}

func (c *Child) detailsReady() bool {
	return c != nil && c.Store != nil
}

func (c *Child) claimReady() bool {
	return c.detailsReady() && c.Levels != nil && c.Gifts != nil && c.Grant.Grants != nil
}

// DetailsTx is never the served path: the directory selects ExactDetailsTx for
// a transactional module.
func (c *Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	return c.ExactDetailsTx(ctx, q, playerID, occurrence, appevents.DefinitionRecord{}, at)
}

// ExactDetailsTx builds the MID 229 object from one indexed read. An absent row
// projects the occurrence start as the timer start; the read never writes it.
func (c *Child) ExactDetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, _ appevents.DefinitionRecord, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != d.ActivityID {
		return nil, d.ErrInvalid
	}
	state, found, err := c.Store.ReadOnlineGiftStateTx(ctx, q, occurrence.ID, playerID)
	if err != nil {
		return nil, err
	}
	if !found {
		state = d.Initial(occurrence.StartsAt)
	}
	return d.Details(state, at)
}

// ClaimRewardTx serves one sequential MID 231 gift claim. The client sends the
// gift id as award_id; the next tier, the elapsed time and the state advance
// are decided here inside the shared runner's transaction.
func (c *Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !c.claimReady() || scope.Tx == nil || request.ActivityID != d.ActivityID || !request.HasAward {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	if request.Choice < 0 || request.Choice > 1 || len(request.ChoiceIDs) > 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	if _, found := d.RowOfGift(request.AwardID); !found {
		return appevents.ClaimResult{}, fmt.Errorf("%w: gift %d", appevents.ErrClaimMalformed, request.AwardID)
	}
	at := scope.TimedOperation.DecisionAt()
	if scope.Occurrence.State(at) != events.PhaseRunning {
		return appevents.ClaimResult{}, refused("the activity is not open for claims")
	}
	level, foundLevel, err := c.Levels.PlayerLevelTx(ctx, scope.Tx, scope.Actor.PlayerID)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if !foundLevel || level < d.LevelRequirement {
		return appevents.ClaimResult{}, refused("the player level requirement is not met")
	}
	state, err := c.Store.LockOnlineGiftStateTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, d.Initial(scope.Occurrence.StartsAt), at)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	row, next, err := d.Claim(state, request.AwardID, at)
	if err != nil {
		if errors.Is(err, d.ErrRefused) {
			return appevents.ClaimResult{}, refused(err.Error())
		}
		return appevents.ClaimResult{}, fmt.Errorf("%w: %s", appevents.ErrClaimMalformed, err.Error())
	}
	stream := combat.NewStream(scope.GrantOperation.Derive("events.onlinegift.gift/v1", uint64(row.Index)))
	lines, found, err := c.Gifts.GiftLinesTxAtRevision(ctx, scope.Tx, scope.ContentRevision, row.GiftID, stream)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if !found || len(lines) == 0 {
		return appevents.ClaimResult{}, refused("the gift row is unavailable")
	}
	businessKey := fmt.Sprintf("event:%d:%d:onlinegift:%d", scope.Occurrence.ID, int64(scope.Actor.PlayerID), row.Index)
	awards, err := c.Grant.GrantLines(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence, lines, scope.ContentRevision, businessKey)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if err := c.Store.SaveOnlineGiftStateTx(ctx, scope.Tx, scope.Occurrence.ID, scope.Actor.PlayerID, next, at); err != nil {
		return appevents.ClaimResult{}, err
	}
	giftTimes := next.GiftTimes
	awardTime := next.AwardTime.Unix()
	serverTime := at.Unix()
	return appevents.ClaimResult{Awards: awards, GiftTimes: &giftTimes, AwardTime: &awardTime, ServerTime: &serverTime}, nil
}

// CheckCatalogueTx is the module's pinned-readiness gate: every compiled
// online-gift tier's gift_id must exist with non-empty lines in the pinned
// content revision so deploy/schedule refuses older revisions.
func (c *Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || c.Gifts == nil || q == nil || activityID != d.ActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	for _, row := range d.Rows() {
		lines, found, err := c.Gifts.GiftLinesTxAtRevision(ctx, q, revision, row.GiftID, combat.NewStream([32]byte{byte(row.Index)}))
		if err != nil {
			return err
		}
		if !found || len(lines) == 0 {
			return appevents.ErrCatalogueMissing
		}
	}
	return nil
}

// SettleMinigameTx settles nothing: an unclaimed elapsed tier simply ends with
// the occurrence.
func (c *Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if !c.detailsReady() || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != d.ActivityID {
		return d.ErrInvalid
	}
	return nil
}

// PurgeMinigameTx deletes one bounded batch of progress rows 15 days after
// their occurrence settled.
func (c *Child) PurgeMinigameTx(ctx context.Context, t tx.Tx, settledBefore time.Time, limit int) (int64, error) {
	if !c.detailsReady() || t == nil || settledBefore.IsZero() || limit <= 0 {
		return 0, d.ErrInvalid
	}
	return c.Store.PurgeOnlineGiftSettledTx(ctx, t, settledBefore, limit)
}

func refused(reason string) error {
	return fmt.Errorf("%w: %s", appevents.ErrClaimRejected, reason)
}

var (
	_ appevents.ActivityDetailBuilder      = (*Child)(nil)
	_ appevents.ExactActivityDetailBuilder = (*Child)(nil)
	_ appevents.TransactionalClaims        = (*Child)(nil)
	_ appevents.MinigameChild              = (*Child)(nil)
	_ appevents.CatalogueReadiness         = (*Child)(nil)
)
