// Package vipweekly applies event 1044's VIP weekly-pack rules
// (I11A_EVENTS_WAVE_E4_V1 section 1.1) on the shared claim ledger, mutation
// runtime and i5 purchase settlement: the thirteen activity_vipoff.lua offers,
// the weekly buy counts, the VIP and buy-limit gate and the atomic crystal
// debit plus gift grant. It keeps no state table, so it adds no migration.
package vipweekly

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/vipweekly"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Claims reads and reserves the shared claim ledger rows of one occurrence.
type Claims interface {
	ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error)
	InsertClaimTx(context.Context, tx.Tx, appevents.Claim) (appevents.Claim, bool, error)
}

// Gifts expands one gift row of the caller-pinned content revision.
type Gifts interface {
	GiftTxAtRevision(context.Context, tx.Queryer, string, int64) ([]events.RewardLine, bool, error)
}

// Privileges is the existing Commerce VIP reader.
type Privileges interface {
	SnapshotTx(context.Context, tx.Queryer, identity.PlayerID, time.Time) (appi5.PrivilegeSnapshot, error)
}

// Balances is the I5 scalar read the crystal price gate uses before the debit.
type Balances interface {
	ReadScalarTx(context.Context, tx.Queryer, identity.PlayerID, string) (economy.ScalarBalance, bool, error)
}

// Child is event 1044's module: MID 229 details, the transactional MID 231
// purchase, the lifecycle child and the pinned gift catalogue gate.
type Child struct {
	Claims     Claims
	Gifts      Gifts
	Privileges Privileges
	Balances   Balances
	Grant      appevents.ChoiceGrant
}

func (c Child) ready() bool {
	return c.Claims != nil && c.Gifts != nil && c.Privileges != nil && c.Balances != nil
}

// DetailsTx builds buy_nums and reset_weeks from indexed reads only; it never
// inserts a claim or writes inventory.
func (c Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.ready() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != d.ActivityID {
		return nil, d.ErrInvalid
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, q, int64(playerID), occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	return d.Details(d.Counts(records(claims), d.WeekPeriod(at)))
}

// ClaimRewardTx answers MID 231 with award_id 1..13. The shared MutationRunner
// already resolved any exact replay, pinned the occurrence and content, and
// applied the actor fence and player root lock, so this method only applies the
// row rules and settles the crystal debit plus the gift.
func (c Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !c.ready() || request.ActivityID != d.ActivityID || scope.Tx == nil || !scope.Actor.PlayerID.Valid() {
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
	if !request.HasAward || request.AwardID <= 0 || request.Choice != 0 || len(request.ChoiceIDs) > 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || scope.Occurrence.ID <= 0 || scope.Occurrence.ActivityID != d.ActivityID ||
		scope.Occurrence.State(at) != events.PhaseRunning || scope.Definition.Body.Archetype != events.ArchetypeMinigame {
		return appevents.ClaimResult{}, refused("the activity is not running")
	}
	row, found := d.RowOf(request.AwardID)
	if !found {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	counts := d.Counts(records(claims), d.WeekPeriod(at))
	snapshot, err := c.Privileges.SnapshotTx(ctx, scope.Tx, scope.Actor.PlayerID, at)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	balance, hasBalance, err := c.Balances.ReadScalarTx(ctx, scope.Tx, scope.Actor.PlayerID, d.CrystalKey)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	var crystal int64
	if hasBalance {
		crystal = balance.Amount
	}
	if err := d.Check(row, snapshot.VIPLevel, counts[row.ID-1], crystal); errors.Is(err, d.ErrInsufficientCrystal) {
		return appevents.ClaimResult{}, economy.InsufficientBalance(d.CrystalKey)
	} else if errors.Is(err, d.ErrRefused) {
		return appevents.ClaimResult{}, refused(err.Error())
	} else if err != nil {
		return appevents.ClaimResult{}, err
	}
	period := d.PurchasePeriod(at, counts[row.ID-1]+1)
	businessKey := claimReceipt(scope.Occurrence.ID, int64(scope.Actor.PlayerID), row.ID, period)
	_, inserted, err := c.Claims.InsertClaimTx(ctx, scope.Tx, appevents.Claim{
		PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: row.ID, Period: period,
		Choice: 1, ClaimedAt: at.UTC(), GrantReceipt: businessKey,
	})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if !inserted {
		return appevents.ClaimResult{}, refused("that purchase was already settled")
	}
	lines, found, err := c.Gifts.GiftTxAtRevision(ctx, scope.Tx, scope.ContentRevision, row.GiftID)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if !found || len(lines) == 0 {
		return appevents.ClaimResult{}, appevents.ErrCatalogueMissing
	}
	awards, err := c.Grant.SettlePurchaseTx(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence, lines,
		appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: d.CrystalKey, Amount: row.DiscountPrice}}},
		scope.ContentRevision, businessKey, false)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: awards}, nil
}

// CheckCatalogueTx is the pinned-catalogue gate: every offered gift must expand
// from the definition's exact content revision, so deploy refuses an older one.
func (c Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if !c.ready() || q == nil || activityID != d.ActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	for _, giftID := range d.GiftIDs() {
		lines, found, err := c.Gifts.GiftTxAtRevision(ctx, q, revision, giftID)
		if err != nil {
			return err
		}
		if !found || len(lines) == 0 {
			return appevents.ErrCatalogueMissing
		}
	}
	return nil
}

// SettleMinigameTx settles nothing: every purchase grants at once and the claim
// ledger keeps its rows forever (EA-16 ruling 13).
func (c Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if !c.ready() || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != d.ActivityID {
		return d.ErrInvalid
	}
	return nil
}

// PurgeMinigameTx deletes nothing: the activity owns no state table to purge.
func (c Child) PurgeMinigameTx(ctx context.Context, t tx.Tx, settledBefore time.Time, limit int) (int64, error) {
	if !c.ready() || t == nil || settledBefore.IsZero() || limit <= 0 {
		return 0, d.ErrInvalid
	}
	return 0, nil
}

func records(claims []appevents.Claim) []d.Record {
	out := make([]d.Record, 0, len(claims))
	for _, claim := range claims {
		out = append(out, d.Record{Tier: claim.Tier, Period: claim.Period})
	}
	return out
}

func claimReceipt(occurrenceID, playerID, rowID int64, period string) string {
	return "events:vipweekly:" + strconv.FormatInt(occurrenceID, 10) + ":" + strconv.FormatInt(playerID, 10) +
		":" + strconv.FormatInt(rowID, 10) + ":" + period
}

func refused(reason string) error {
	return fmt.Errorf("%w: %s", appevents.ErrClaimRejected, reason)
}

var (
	_ appevents.ActivityDetailBuilder = Child{}
	_ appevents.TransactionalClaims   = Child{}
	_ appevents.MinigameChild         = Child{}
	_ appevents.CatalogueReadiness    = Child{}
)
