// Package monthgift applies event 1228 Monthly Gift
// (I11A_EVENTS_WAVE_E2_V1 section 2.4): the MID 229 details and the MID 3032
// ACTIVITY_MONTH_FUND_AWARD weekly claim, both through the shared claim ledger,
// MutationRunner and ChoiceGrant seams.
package monthgift

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"strconv"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/monthgift"
	"gxb.local/backend/v2/internal/domain/identity"
	itemsenergy "gxb.local/backend/v2/internal/domain/itemsenergy"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	claimAction = "claim"
	claimSchema = "gxb.events.monthgift.claim.v1"
)

// Claims reads the shared claim ledger.
type Claims interface {
	ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error)
}

// Stacks reads the player's month gift item.
type Stacks interface {
	ReadStackTx(context.Context, tx.Queryer, identity.PlayerID, int64) (economy.StackState, bool, error)
}

// Gifts expands a pinned content revision's gift row into reward lines. Week
// five's gift draws a drop group, so the claim rolls it from a deterministic
// per-claim stream and an exact replay stays on the stored snapshot.
type Gifts interface {
	GiftLinesTxAtRevision(context.Context, tx.Queryer, string, int64, itemsenergy.UniformSource) ([]events.RewardLine, bool, error)
}

// Child is event 1228's module: the exact MID 229 details and the MID 3032
// weekly claim. Mutations is a pointer so composition can attach the shared
// runner after the module list exists.
type Child struct {
	Claims       Claims
	Stacks       Stacks
	Gifts        Gifts
	Entitlements appevents.Entitlements
	Mutations    *appevents.MutationRunner
}

func (c *Child) detailsReady() bool {
	return c != nil && c.Claims != nil && c.Stacks != nil
}

func (c *Child) claimReady() bool {
	return c.detailsReady() && c.Gifts != nil && c.Entitlements.Claims != nil &&
		c.Entitlements.Grant.Grants != nil && c.Mutations != nil
}

// DetailsTx is never the served path: the directory selects ExactDetailsTx for
// a transactional module.
func (c *Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	return c.ExactDetailsTx(ctx, q, playerID, occurrence, appevents.DefinitionRecord{}, at)
}

// ExactDetailsTx builds the MID 229 object from indexed reads only. It never
// inserts a claim or writes inventory.
func (c *Child) ExactDetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, _ appevents.DefinitionRecord, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != d.ActivityID {
		return nil, d.ErrInvalid
	}
	ownsItem, err := c.ownsGiftItem(ctx, q, playerID)
	if err != nil {
		return nil, err
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, q, int64(playerID), occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	return d.Details(ownsItem, claimedTiers(claims))
}

// Claim serves MID 3032 ACTIVITY_MONTH_FUND_AWARD. The stock client sends an
// empty request and assigns the awards array (Activity1228.lua:77-80).
func (c *Child) Claim(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.claimReady() || !actor.PlayerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	parameters, err := json.Marshal(map[string]any{})
	if err != nil {
		return nil, err
	}
	mutation := appevents.MutationRequest{ActivityID: d.ActivityID, Action: claimAction,
		Parameters: parameters, ResultSchema: claimSchema, PolicyVersion: d.PolicyID}
	raw, err := c.Mutations.Run(ctx, actor, op, mutation, c.claim)
	if err != nil {
		return nil, err
	}
	var reply map[string]any
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, err
	}
	return reply, nil
}

func (c *Child) claim(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
	at := scope.TimedOperation.DecisionAt()
	if scope.Occurrence.ActivityID != d.ActivityID || scope.ContentRevision == "" {
		return nil, refused("the activity is not running on this server")
	}
	tier, err := d.TierAt(at, scope.Occurrence.StartsAt, scope.Occurrence.EndsAt)
	if err != nil {
		return nil, refused(err.Error())
	}
	ownsItem, err := c.ownsGiftItem(ctx, scope.Tx, scope.Actor.PlayerID)
	if err != nil {
		return nil, err
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	if err := d.CheckClaim(tier, ownsItem, claimedTiers(claims)); err != nil {
		return nil, refused(err.Error())
	}
	row, found := d.RowOf(tier)
	if !found {
		return nil, refused("the week has no gift row")
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope, appevents.Entitlement{RowID: row.ID, Period: appevents.PermanentPeriod(), Choice: 1},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			stream := combat.NewStream(giftSeed(read.Occurrence.ID, int64(read.Actor.PlayerID), row.ID))
			lines, found, err := c.Gifts.GiftLinesTxAtRevision(ctx, read.Query, read.ContentRevision, row.GiftID, stream)
			if err != nil {
				return nil, err
			}
			if !found || len(lines) == 0 {
				return nil, refused("the gift row is unavailable")
			}
			return lines, nil
		})
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"awards": result.Awards})
}

// CheckCatalogueTx is the module's pinned-readiness gate: every weekly gift
// must expand from the pinned content revision so deploy/schedule refuses
// older revisions.
func (c *Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || c.Gifts == nil || q == nil || activityID != d.ActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	for _, row := range d.Rows() {
		lines, found, err := c.Gifts.GiftLinesTxAtRevision(ctx, q, revision, row.GiftID, combat.NewStream([32]byte{byte(row.ID)}))
		if err != nil {
			return err
		}
		if !found || len(lines) == 0 {
			return appevents.ErrCatalogueMissing
		}
	}
	return nil
}

// SettleMinigameTx settles nothing: unclaimed weeks simply end with the
// occurrence and their claim rows are kept forever.
func (c *Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if !c.detailsReady() || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != d.ActivityID {
		return d.ErrInvalid
	}
	return nil
}

// PurgeMinigameTx keeps claim rows forever (I11A_EVENTS_V1 ruling 13), so the
// module owns no state table to purge.
func (c *Child) PurgeMinigameTx(ctx context.Context, t tx.Tx, settledBefore time.Time, limit int) (int64, error) {
	if !c.detailsReady() || t == nil || settledBefore.IsZero() || limit <= 0 {
		return 0, d.ErrInvalid
	}
	return 0, nil
}

func (c *Child) ownsGiftItem(ctx context.Context, q tx.Queryer, playerID identity.PlayerID) (bool, error) {
	stack, found, err := c.Stacks.ReadStackTx(ctx, q, playerID, d.GiftItemID)
	if err != nil {
		return false, err
	}
	return found && stack.Quantity > 0, nil
}

func claimedTiers(claims []appevents.Claim) []int64 {
	out := make([]int64, 0, len(claims))
	for _, claim := range claims {
		if claim.Period != appevents.ClaimPeriodPermanent || claim.Tier < 1 || claim.Tier > d.RowCount {
			continue
		}
		out = append(out, claim.Tier)
	}
	return out
}

func giftSeed(occurrenceID, playerID, tier int64) [32]byte {
	return sha256.Sum256([]byte("events.monthgift.gift/v1:" + strconv.FormatInt(occurrenceID, 10) + ":" +
		strconv.FormatInt(playerID, 10) + ":" + strconv.FormatInt(tier, 10)))
}

func refused(reason string) error {
	return fmt.Errorf("%w: %s", appevents.ErrClaimRejected, reason)
}

var (
	_ appevents.ActivityDetailBuilder      = (*Child)(nil)
	_ appevents.ExactActivityDetailBuilder = (*Child)(nil)
	_ appevents.MinigameChild              = (*Child)(nil)
	_ appevents.CatalogueReadiness         = (*Child)(nil)
)
