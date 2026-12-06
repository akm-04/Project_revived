// Package wavee9a applies Wave E9A's four crystal shop windows on the shared
// event foundation: 1028 New Year Gift Packs, 1031 Skin Sale, 1039 Spring
// Festival Packs and 1046 Sakura Sale. Each child serves exact MID 229 details
// from the claim ledger and owns its pricing MID 231 arm; the grant and debit
// settle through ChoiceGrant.SettlePurchaseTx in one transaction.
package wavee9a

import (
	"context"
	"fmt"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee9a"
	"gxb.local/backend/v2/internal/domain/identity"
	itemsenergy "gxb.local/backend/v2/internal/domain/itemsenergy"
	"gxb.local/backend/v2/internal/foundation/payload"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Claims is the shared claim ledger: the bounded per-award aggregate for
// purchases, the bounded player page for a stored reply, the server-wide TEAM
// count and the replay lookup.
type Claims interface {
	ClaimCountsByAwardTx(context.Context, tx.Queryer, int64, int64) (map[int64]int64, error)
	ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error)
	CountOccurrenceTierPlayersTx(context.Context, tx.Queryer, int64, string, []int64) (int64, error)
}

// Gifts expands one gift row of the caller-pinned content revision. A row with
// a random drop group is rolled from the entitlement stream once.
type Gifts interface {
	GiftLinesTxAtRevision(context.Context, tx.Queryer, string, int64, itemsenergy.UniformSource) ([]events.RewardLine, bool, error)
}

// Privileges is the existing Commerce VIP reader.
type Privileges interface {
	SnapshotTx(context.Context, tx.Queryer, identity.PlayerID, time.Time) (appi5.PrivilegeSnapshot, error)
}

// Child is one Wave E9A activity.
type Child struct {
	ActivityID   int64
	Claims       Claims
	Gifts        Gifts
	Privileges   Privileges
	Levels       appevents.LevelReader
	Entitlements appevents.Entitlements
}

func (c Child) detailsReady() bool {
	if c.Claims == nil || c.Gifts == nil {
		return false
	}
	if _, found := d.RuleOf(c.ActivityID); !found {
		return false
	}
	if c.ActivityID == d.NewYearActivityID && c.Levels == nil {
		return false
	}
	if c.ActivityID == d.SpringFestivalActivityID || c.ActivityID == d.SakuraSellActivityID {
		return c.Privileges != nil
	}
	return true
}

func (c Child) claimReady() bool {
	return c.detailsReady() && c.Entitlements.Claims != nil && c.Entitlements.Grant.Grants != nil
}

// DetailsTx is the module's map-shaped details arm. 1031 answers an array, so
// the directory selects ExactAnyDetailsTx for every child and this method only
// serves the object-shaped windows (1028, 1039, 1046).
func (c Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	built, err := c.ExactAnyDetailsTx(ctx, q, playerID, occurrence, appevents.DefinitionRecord{}, at)
	if err != nil {
		return nil, err
	}
	details, ok := built.(map[string]any)
	if !ok {
		return nil, appevents.ErrUnavailable
	}
	return details, nil
}

// ExactAnyDetailsTx builds the MID 229 details from indexed reads, including
// 1031's array. The directory serves it only after ExactDefinitionTx has proved
// the occurrence's exact revision and pin; it never writes and never advances
// shared state.
func (c Child) ExactAnyDetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, _ appevents.DefinitionRecord, at time.Time) (any, error) {
	if !c.detailsReady() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != c.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	counts, err := c.Claims.ClaimCountsByAwardTx(ctx, q, int64(playerID), occurrence.ID)
	if err != nil {
		return nil, err
	}
	buyNums := d.CountsByAward(c.ActivityID, counts)
	serverNums := make([]int64, len(buyNums))
	if c.ActivityID == d.NewYearActivityID {
		if serverNums, err = c.serverCounts(ctx, q, occurrence); err != nil {
			return nil, err
		}
	}
	return d.Details(c.ActivityID, buyNums, serverNums, buyNums[0] > 0)
}

// ClaimRewardTx serves the MID 231 purchase. The shared MutationRunner has
// already replayed an exact operation, so this method first answers the claim
// ledger (a repeat after the occurrence ended still replays) and only then
// applies the row rules.
func (c Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !c.claimReady() || scope.Tx == nil || request.ActivityID != c.ActivityID {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	if !request.HasAward || request.AwardID <= 0 || request.Choice != 0 || request.SubAwardID != 0 || len(request.ChoiceIDs) != 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || scope.Occurrence.ID <= 0 || scope.Occurrence.ActivityID != c.ActivityID {
		return appevents.ClaimResult{}, refused("the activity is not running")
	}
	rule, _ := d.RuleOf(c.ActivityID)
	if _, found := rule.RowOf(request.AwardID); !found {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	counts, err := c.Claims.ClaimCountsByAwardTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if scope.Occurrence.State(at) != events.PhaseRunning {
		if awards, found, err := c.storedAwards(ctx, scope, request.AwardID); err != nil {
			return appevents.ClaimResult{}, err
		} else if found {
			return appevents.ClaimResult{Awards: awards}, nil
		}
		return appevents.ClaimResult{}, refused("the activity is not running")
	}
	buyNums := d.CountsByAward(c.ActivityID, counts)
	serverNums := make([]int64, len(buyNums))
	if c.ActivityID == d.NewYearActivityID {
		if serverNums, err = c.serverCounts(ctx, scope.Tx, scope.Occurrence); err != nil {
			return appevents.ClaimResult{}, err
		}
	}
	playerLevel := int64(0)
	if c.ActivityID == d.NewYearActivityID {
		level, found, err := c.Levels.PlayerLevelTx(ctx, scope.Tx, scope.Actor.PlayerID)
		if err != nil {
			return appevents.ClaimResult{}, err
		}
		if !found {
			return appevents.ClaimResult{}, refused("the player level is unavailable")
		}
		playerLevel = level
	}
	vipLevel := int64(0)
	if c.Privileges != nil {
		snapshot, err := c.Privileges.SnapshotTx(ctx, scope.Tx, scope.Actor.PlayerID, at)
		if err != nil {
			return appevents.ClaimResult{}, err
		}
		vipLevel = snapshot.VIPLevel
	}
	purchase, err := d.CheckPurchase(c.ActivityID, request.AwardID, playerLevel, vipLevel, buyNums, serverNums)
	if err != nil {
		return appevents.ClaimResult{}, refused(err.Error())
	}
	if purchase.Owned {
		awards, found, err := c.storedAwards(ctx, scope, request.AwardID)
		if err != nil {
			return appevents.ClaimResult{}, err
		}
		if !found {
			return appevents.ClaimResult{}, refused("the row is already owned")
		}
		return appevents.ClaimResult{Awards: awards}, nil
	}
	if d.UnsupportedGift(purchase.Row.GiftID) {
		return appevents.ClaimResult{}, fmt.Errorf("%w: %w", appevents.ErrClaimRejected, d.ErrUnsupportedGift)
	}
	period := appevents.PermanentPeriod()
	if purchase.Periodic {
		period = d.PurchasePeriod(purchase.Ordinal)
	}
	cost := appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: purchase.Row.Cost()}}}
	result, err := c.Entitlements.ClaimPurchaseTx(ctx, scope, appevents.Entitlement{
		RowID: purchase.Row.ID, Period: period, Choice: 1,
	}, cost, func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
		if read.DecisionAt.IsZero() || scope.Occurrence.State(read.DecisionAt) != events.PhaseRunning {
			return nil, refused("the activity is not running")
		}
		return c.giftLines(ctx, read, purchase.Row.GiftID)
	})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards}, nil
}

func (c Child) serverCounts(ctx context.Context, q tx.Queryer, occurrence events.Occurrence) ([]int64, error) {
	rule, _ := d.RuleOf(c.ActivityID)
	out := make([]int64, len(rule.Rows))
	for index, row := range rule.Rows {
		if row.LimitType != d.LimitTeam {
			continue
		}
		count, err := c.Claims.CountOccurrenceTierPlayersTx(ctx, q, occurrence.ID, appevents.PermanentPeriod(), []int64{row.ID})
		if err != nil {
			return nil, err
		}
		out[index] = count
	}
	return out, nil
}

func (c Child) giftLines(ctx context.Context, read appevents.RewardReadScope, giftID int64) ([]events.RewardLine, error) {
	lines, found, err := c.Gifts.GiftLinesTxAtRevision(ctx, read.Query, read.ContentRevision, giftID, read.Stream)
	if err != nil {
		return nil, err
	}
	if !found || len(lines) == 0 {
		return nil, appevents.ErrClaimRejected
	}
	return lines, nil
}

// CheckCatalogueTx is the pinned-readiness gate: every gift a row can grant
// must expand from the caller's exact content revision.
func (c Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c.Gifts == nil || q == nil || activityID != c.ActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	for _, giftID := range d.GiftIDs(activityID) {
		// 1028's two summon gifts have an UNKNOWN gacha outcome; every other
		// row still has to expand from the caller's exact revision.
		if d.UnsupportedGift(giftID) {
			continue
		}
		lines, found, err := c.Gifts.GiftLinesTxAtRevision(ctx, q, revision, giftID, combat.NewStream([32]byte{byte(giftID)}))
		if err != nil {
			return err
		}
		if !found || len(lines) == 0 {
			return appevents.ErrCatalogueMissing
		}
	}
	return nil
}

// SettleMinigameTx settles nothing: every purchase grants at once and an
// unclaimed row expires with the occurrence.
func (c Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if !c.detailsReady() || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != c.ActivityID {
		return appevents.ErrUnavailable
	}
	return nil
}

// PurgeMinigameTx deletes nothing: the children keep no state of their own.
func (Child) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

// AllowsNoAwardClaim reports the stock MID 231 shape: every window sends the
// row id as award_id.
func (Child) AllowsNoAwardClaim() bool { return false }

// Module is one activity's entry in the composition root's module list.
func Module(child Child) appevents.Module {
	return appevents.Module{
		ActivityID:          child.ActivityID,
		Archetype:           events.ArchetypeMinigame,
		Details:             child,
		Minigame:            child,
		TransactionalClaims: child,
		Catalogue:           child,
	}
}

// storedAwards answers the awards of an earlier claim of one row. A player's
// claim history is paged, but only an owned row needs this reply, and an owned
// row is a TEAM or skin row that holds at most one claim.
func (c Child) storedAwards(ctx context.Context, scope appevents.MutationScope, awardID int64) ([]map[string]any, bool, error) {
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, false, err
	}
	return latestAwards(claims, awardID)
}

func latestAwards(claims []appevents.Claim, tier int64) ([]map[string]any, bool, error) {
	var newest *appevents.Claim
	for index := range claims {
		claim := &claims[index]
		if claim.Tier != tier || len(claim.AwardBody) == 0 {
			continue
		}
		if newest == nil || claim.ClaimedAt.After(newest.ClaimedAt) {
			newest = claim
		}
	}
	if newest == nil {
		return nil, false, nil
	}
	var reply struct {
		Awards []map[string]any `json:"awards"`
	}
	if err := payload.Decode("player_event_claims", newest.PayloadVersion, newest.AwardBody, &reply); err != nil {
		return nil, false, err
	}
	if reply.Awards == nil {
		reply.Awards = []map[string]any{}
	}
	return reply.Awards, true, nil
}

func refused(reason string) error {
	return fmt.Errorf("%w: %s", appevents.ErrClaimRejected, reason)
}

var (
	_ appevents.ActivityDetailBuilder         = Child{}
	_ appevents.ExactAnyActivityDetailBuilder = Child{}
	_ appevents.TransactionalClaims           = Child{}
	_ appevents.MinigameChild                 = Child{}
	_ appevents.CatalogueReadiness            = Child{}
)
