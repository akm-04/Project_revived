// Package wavee8i1b applies Wave E8I1B's five IAP-pack and VIP commerce
// activities on the shared event foundation: 1174 Katy's Tour Souvenirs and
// 1181 Lily's Pledge and Oath (paid souvenir calendars), 1234 Chenshou's
// Travel Training (paid chapter board with an all-player bonus), 1159 the
// 200-server VIP binding recall (free binding gift plus one paid pack) and
// 1195 the VIP welfare gift. Every details projection reads the shared claim
// ledger, the per-product commerce purchase counter, the campaign clear facts
// and the privilege snapshot; no activity keeps a state table of its own.
// 1234's purchase state is an occurrence-scoped marker in that same claim
// ledger, so a rerun starts un-bought.
package wavee8i1b

import (
	"context"
	"fmt"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/playerdirectory"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee8i1b"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/mail"
	dp "gxb.local/backend/v2/internal/domain/privilege"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Claims reads the shared claim ledger rows of one occurrence and records the
// occurrence-scoped pack purchase marker there.
type Claims interface {
	ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error)
	InsertClaimTx(context.Context, tx.Tx, appevents.Claim) (appevents.Claim, bool, error)
	OccurrenceAwardClaimTx(context.Context, tx.Queryer, int64, int64, string) (bool, error)
	CountOccurrenceAwardClaimsTx(context.Context, tx.Queryer, int64, string) (int64, error)
}

// Gifts expands one gift row of the caller-pinned content revision.
type Gifts interface {
	GiftTxAtRevision(context.Context, tx.Queryer, string, int64) ([]events.RewardLine, bool, error)
	PurchaseGiftTxAtRevision(context.Context, tx.Queryer, string, int64) ([]events.RewardLine, bool, error)
	SkinFragmentGiftLinesTxAtRevision(context.Context, tx.Queryer, string, int64) ([]events.RewardLine, int64, bool, error)
}

// Scalars credits the welfare gift's skin_fragment scalar inside the claim
// transaction, using the I5 owner's canonical lock order (mail namespace 610
// before economy owner 700 before scalar 720, so the subsequent overflow-capable
// GrantLines never inverts 700 -> 610).
type Scalars interface {
	LockMailNamespaceCounterTx(context.Context, tx.Tx, identity.PlayerID, mail.Namespace) error
	LockEconomyOwnerTx(context.Context, tx.Tx, identity.PlayerID) error
	LockScalarTx(context.Context, tx.Tx, identity.PlayerID, string, time.Time) (economy.ScalarBalance, bool, error)
	SaveScalarTx(context.Context, tx.Tx, economy.ScalarBalance, bool) error
}

// Purchases reads the per-product commerce purchase counter for the souvenir
// and VIP recall windows. 1234's zero-diamond pack marks the occurrence in the
// claim ledger instead, so its buy flag and server total follow a rerun.
type Purchases interface {
	PlayerProductLastBuysTx(context.Context, tx.Queryer, identity.PlayerID, []int64) (map[int64]int64, error)
}

// Campaigns reads a committed normal or elite campaign first clear.
type Campaigns interface {
	CampaignFirstClearCommittedTx(context.Context, tx.Queryer, identity.PlayerID, int64) (bool, error)
}

// Privileges is the existing Commerce VIP reader.
type Privileges interface {
	SnapshotTx(context.Context, tx.Queryer, identity.PlayerID, time.Time) (appi5.PrivilegeSnapshot, error)
}

// Profiles reads the canonical player directory profile the recall window
// shows as the bound account.
type Profiles interface {
	ProfileTx(context.Context, tx.Queryer, identity.PlayerID) (playerdirectory.Profile, bool, error)
}

// Occurrences reads the running occurrence of one compiled activity.
type Occurrences interface {
	ActiveOccurrenceTx(context.Context, tx.Queryer, int64, int64, time.Time) (*events.Occurrence, error)
}

// Child is one Wave E8I1B activity.
const skinFragmentKey = "skin_fragment"

type Child struct {
	ActivityID   int64
	Claims       Claims
	Gifts        Gifts
	Purchases    Purchases
	Campaigns    Campaigns
	Privileges   Privileges
	Profiles     Profiles
	Scalars      Scalars
	Occurrences  Occurrences
	Entitlements appevents.Entitlements
}

func (c *Child) detailsReady() bool {
	if c == nil || c.Claims == nil || c.Purchases == nil {
		return false
	}
	switch c.ActivityID {
	case d.KatySouvenirActivityID, d.LilySouvenirActivityID:
		return true
	case d.ChenshouTravelActivityID:
		return c.Campaigns != nil
	case d.VipRecallActivityID:
		return c.Privileges != nil && c.Profiles != nil
	case d.VipFreeGiftActivityID:
		return c.Privileges != nil
	default:
		return false
	}
}

func (c *Child) claimReady() bool {
	if !c.detailsReady() || c.Gifts == nil || c.Entitlements.Claims == nil || c.Entitlements.Grant.Grants == nil {
		return false
	}
	if c.ActivityID == d.VipFreeGiftActivityID {
		return c.Scalars != nil
	}
	return true
}

// DetailsTx builds the MID 229 details object from indexed reads only.
func (c *Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != c.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	switch c.ActivityID {
	case d.KatySouvenirActivityID, d.LilySouvenirActivityID:
		return c.souvenirDetails(ctx, q, playerID, occurrence, at)
	case d.ChenshouTravelActivityID:
		return c.travelDetails(ctx, q, playerID, occurrence, at)
	case d.VipRecallActivityID:
		return c.recallDetails(ctx, q, playerID, occurrence, at)
	case d.VipFreeGiftActivityID:
		return c.vipFreeGiftDetails(ctx, q, playerID, occurrence, at)
	default:
		return nil, appevents.ErrUnavailable
	}
}

// ExactDetailsTx pins the details projection to the occurrence's exact
// definition revision.
func (c *Child) ExactDetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, definition appevents.DefinitionRecord, at time.Time) (map[string]any, error) {
	if definition.ContentRevision == "" {
		return nil, appevents.ErrCatalogueMissing
	}
	if err := c.CheckCatalogueTx(ctx, q, occurrence.ActivityID, definition.ContentRevision); err != nil {
		return nil, err
	}
	return c.DetailsTx(ctx, q, playerID, occurrence, at)
}

// CheckCatalogueTx is the pinned-catalogue gate: every gift a claim or the
// free binding can grant must expand from the caller's exact revision. The
// paid 1159 gifts are expanded by the tap through PurchaseGiftTxAtRevision, so
// they are deliberately outside this free-claim gate.
func (c *Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || q == nil || activityID != c.ActivityID || revision == "" || c.Gifts == nil {
		return appevents.ErrCatalogueMissing
	}
	giftIDs := d.GiftIDs(activityID)
	if len(giftIDs) == 0 {
		return appevents.ErrCatalogueMissing
	}
	for _, giftID := range giftIDs {
		lines, _, found, err := c.Gifts.SkinFragmentGiftLinesTxAtRevision(ctx, q, revision, giftID)
		if err != nil {
			return err
		}
		if !found || len(lines) == 0 {
			return appevents.ErrCatalogueMissing
		}
	}
	return nil
}

// creditSkinFragments adds the welfare row's fragment scalar. The normal mail
// namespace (610) precedes economy owner (700) and scalar (720) so the
// subsequent overflow-capable GrantLines (610 -> 700 -> 722) stays strictly
// monotonic; an absent scalar row is canonical zero.
func (c *Child) creditSkinFragments(ctx context.Context, t tx.Tx, playerID identity.PlayerID, fragments int64, at time.Time) error {
	if fragments <= 0 {
		return nil
	}
	if err := c.Scalars.LockMailNamespaceCounterTx(ctx, t, playerID, mail.Normal); err != nil {
		return err
	}
	if err := c.Scalars.LockEconomyOwnerTx(ctx, t, playerID); err != nil {
		return err
	}
	balance, exists, err := c.Scalars.LockScalarTx(ctx, t, playerID, skinFragmentKey, at.UTC())
	if err != nil {
		return err
	}
	if exists {
		balance, err = balance.Credit(fragments, at.UTC())
		if err != nil {
			return err
		}
	} else {
		balance = economy.ScalarBalance{PlayerID: playerID, ResourceKey: skinFragmentKey, Amount: fragments, StateVersion: 1, UpdatedAt: at.UTC()}
	}
	return c.Scalars.SaveScalarTx(ctx, t, balance, exists)
}

func (c *Child) souvenirDetails(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	souvenir, found := d.SouvenirOf(c.ActivityID)
	if !found {
		return nil, appevents.ErrUnavailable
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, q, int64(playerID), occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	purchased, err := purchasedInWindow(ctx, c.Purchases, q, playerID, occurrence, souvenir.ChargeID)
	if err != nil {
		return nil, err
	}
	dayCount := d.SouvenirDayCount(occurrence.StartsAt, at, int64(len(souvenir.LoginGifts)))
	return d.SouvenirDetails(souvenir, purchased, dayCount, claimedTiers(claims)), nil
}

func (c *Child) travelDetails(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, q, int64(playerID), occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	selfAwarded := make(map[int64]bool, len(claims))
	wholeAwarded := make(map[int64]bool, len(claims))
	for _, claim := range claims {
		if claim.Period != appevents.PermanentPeriod() {
			continue
		}
		if _, found := d.TravelBonusRowOf(claim.Tier); found {
			wholeAwarded[claim.Tier] = true
			continue
		}
		selfAwarded[claim.Tier] = true
	}
	achieved := make(map[int64]bool, len(d.TravelRows()))
	for _, row := range d.TravelRows() {
		cleared, err := c.Campaigns.CampaignFirstClearCommittedTx(ctx, q, playerID, row.CampaignID)
		if err != nil {
			return nil, err
		}
		achieved[row.GiftID] = cleared
	}
	purchased, err := travelPurchased(ctx, c.Claims, q, playerID, occurrence.ID)
	if err != nil {
		return nil, err
	}
	count, err := c.Claims.CountOccurrenceAwardClaimsTx(ctx, q, occurrence.ID, d.TravelPurchaseAwardKey)
	if err != nil {
		return nil, err
	}
	return d.TravelDetails(purchased, achieved, selfAwarded, wholeAwarded, count), nil
}

func (c *Child) recallDetails(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, q, int64(playerID), occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	snapshot, err := c.Privileges.SnapshotTx(ctx, q, playerID, at)
	if err != nil {
		return nil, err
	}
	level := snapshot.VIPLevel
	if claimed := freeRecallLevel(claims); claimed > 0 {
		level = claimed
	}
	charged := false
	if row, found := d.RecallRowOfLevel(level); found {
		if charged, err = playerPurchased(ctx, c.Purchases, q, playerID, row.ChargeID); err != nil {
			return nil, err
		}
	}
	profile, _, err := c.Profiles.ProfileTx(ctx, q, playerID)
	if err != nil {
		return nil, err
	}
	return d.VipRecallDetails(level, freeRecallLevel(claims) > 0, charged, occurrence.LogicalServerID, profile.Name), nil
}

func (c *Child) vipFreeGiftDetails(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, q, int64(playerID), occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	return d.VipFreeGiftDetails(claimedTiers(claims)), nil
}

// ClaimRewardTx answers MID 231. The shared MutationRunner has already
// replayed an exact operation and pinned the occurrence, definition and
// content; the entitlement reservation runs before every fresh lifecycle or
// eligibility gate, so a post-end replay is answered from the stored row.
func (c *Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !c.claimReady() || scope.Tx == nil || request.ActivityID != c.ActivityID || scope.Occurrence.ID <= 0 {
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
	switch c.ActivityID {
	case d.KatySouvenirActivityID, d.LilySouvenirActivityID:
		if !request.HasAward || request.AwardID <= 0 || request.Choice != 0 || request.SubAwardID != 0 || len(request.ChoiceIDs) != 0 {
			return appevents.ClaimResult{}, appevents.ErrClaimMalformed
		}
		return c.claimSouvenir(ctx, scope, request.AwardID)
	case d.ChenshouTravelActivityID:
		if !request.HasAward || request.AwardID <= 0 || request.SubAwardID != 0 || len(request.ChoiceIDs) != 0 || (request.Choice != 1 && request.Choice != 2) {
			return appevents.ClaimResult{}, appevents.ErrClaimMalformed
		}
		return c.claimTravel(ctx, scope, request.AwardID, request.Choice)
	case d.VipRecallActivityID:
		if request.HasAward || request.AwardID != 0 || request.Choice != 0 || request.SubAwardID != 0 || len(request.ChoiceIDs) != 0 {
			return appevents.ClaimResult{}, appevents.ErrClaimMalformed
		}
		return c.claimRecall(ctx, scope)
	case d.VipFreeGiftActivityID:
		if !request.HasAward || request.AwardID <= 0 || request.Choice != 0 || request.SubAwardID != 0 || len(request.ChoiceIDs) != 0 {
			return appevents.ClaimResult{}, appevents.ErrClaimMalformed
		}
		return c.claimVipFreeGift(ctx, scope, request.AwardID)
	default:
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
}

func (c *Child) claimSouvenir(ctx context.Context, scope appevents.MutationScope, day int64) (appevents.ClaimResult, error) {
	souvenir, found := d.SouvenirOf(c.ActivityID)
	if !found || day < 1 || day > int64(len(souvenir.LoginGifts)) {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope,
		appevents.Entitlement{RowID: day, Period: appevents.PermanentPeriod(), Choice: 1},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			if !read.Occurrence.Active(read.DecisionAt) {
				return nil, refused("the activity is not running")
			}
			purchased, err := purchasedInWindow(ctx, c.Purchases, read.Query, read.Actor.PlayerID, read.Occurrence, souvenir.ChargeID)
			if err != nil {
				return nil, err
			}
			dayCount := d.SouvenirDayCount(read.Occurrence.StartsAt, read.DecisionAt, int64(len(souvenir.LoginGifts)))
			if err := d.SouvenirClaimAllowed(souvenir, day, purchased, dayCount, false); err != nil {
				return nil, refused("the row is not claimable")
			}
			return c.giftLines(ctx, read, souvenir.LoginGifts[day-1])
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards}, nil
}

func (c *Child) claimTravel(ctx context.Context, scope appevents.MutationScope, awardID int64, choice int) (appevents.ClaimResult, error) {
	if choice == 1 {
		row, found := d.TravelRowOf(awardID)
		if !found {
			return appevents.ClaimResult{}, appevents.ErrClaimMalformed
		}
		result, err := c.Entitlements.ClaimTx(ctx, scope,
			appevents.Entitlement{RowID: row.GiftID, Period: appevents.PermanentPeriod(), Choice: 1},
			func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
				if !read.Occurrence.Active(read.DecisionAt) {
					return nil, refused("the activity is not running")
				}
				purchased, err := travelPurchased(ctx, c.Claims, read.Query, read.Actor.PlayerID, read.Occurrence.ID)
				if err != nil {
					return nil, err
				}
				achieved, err := c.Campaigns.CampaignFirstClearCommittedTx(ctx, read.Query, read.Actor.PlayerID, row.CampaignID)
				if err != nil {
					return nil, err
				}
				if err := d.TravelPersonalClaimAllowed(row, purchased, achieved, false); err != nil {
					return nil, refused("the chapter row is not claimable")
				}
				return c.giftLines(ctx, read, row.GiftID)
			})
		if err != nil {
			return appevents.ClaimResult{}, err
		}
		return appevents.ClaimResult{Awards: result.Awards}, nil
	}
	row, found := d.TravelBonusRowOf(awardID)
	if !found {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope,
		appevents.Entitlement{RowID: row.ID, Period: appevents.PermanentPeriod(), Choice: 2},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			if !read.Occurrence.Active(read.DecisionAt) {
				return nil, refused("the activity is not running")
			}
			count, err := c.Claims.CountOccurrenceAwardClaimsTx(ctx, read.Query, read.Occurrence.ID, d.TravelPurchaseAwardKey)
			if err != nil {
				return nil, err
			}
			if err := d.TravelWholeClaimAllowed(row, count, false); err != nil {
				return nil, refused("the server reward is not reached")
			}
			return c.giftLines(ctx, read, row.GiftID)
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards}, nil
}

func (c *Child) claimRecall(ctx context.Context, scope appevents.MutationScope) (appevents.ClaimResult, error) {
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	level := freeRecallLevel(claims)
	if level == 0 {
		snapshot, err := c.Privileges.SnapshotTx(ctx, scope.Tx, scope.Actor.PlayerID, scope.TimedOperation.DecisionAt())
		if err != nil {
			return appevents.ClaimResult{}, err
		}
		level = snapshot.VIPLevel
	}
	if _, found := d.RecallRowOfLevel(level); !found {
		return appevents.ClaimResult{}, refused("the VIP level has no binding gift")
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope,
		appevents.Entitlement{RowID: level, Period: appevents.PermanentPeriod(), Choice: 1},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			if !read.Occurrence.Active(read.DecisionAt) {
				return nil, refused("the activity is not running")
			}
			snapshot, err := c.Privileges.SnapshotTx(ctx, read.Query, read.Actor.PlayerID, read.DecisionAt)
			if err != nil {
				return nil, err
			}
			if err := d.VipRecallFreeClaimAllowed(snapshot.VIPLevel, false); err != nil {
				return nil, refused("the VIP level has no binding gift")
			}
			row, _ := d.RecallRowOfLevel(snapshot.VIPLevel)
			return c.giftLines(ctx, read, row.FreeGiftID)
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	charged, err := c.recallCharged(ctx, scope, level)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards, BaseInfo: d.VipRecallBaseInfo(level, true, charged)}, nil
}

func (c *Child) claimVipFreeGift(ctx context.Context, scope appevents.MutationScope, rowID int64) (appevents.ClaimResult, error) {
	row, found := d.VipFreeGiftRowOf(rowID)
	if !found {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope,
		appevents.Entitlement{RowID: row.ID, Period: appevents.PermanentPeriod(), Choice: 1},
		func(ctx context.Context, read appevents.RewardReadScope) ([]events.RewardLine, error) {
			if !read.Occurrence.Active(read.DecisionAt) {
				return nil, refused("the activity is not running")
			}
			snapshot, err := c.Privileges.SnapshotTx(ctx, read.Query, read.Actor.PlayerID, read.DecisionAt)
			if err != nil {
				return nil, err
			}
			if err := d.VipFreeGiftClaimAllowed(row, snapshot.VIPLevel, false); err != nil {
				return nil, refused("the VIP level is not reached")
			}
			lines, skinFragments, found, err := c.Gifts.SkinFragmentGiftLinesTxAtRevision(ctx, read.Query, read.ContentRevision, row.GiftID)
			if err != nil {
				return nil, err
			}
			if !found || len(lines) == 0 {
				return nil, appevents.ErrUnavailable
			}
			if err := c.creditSkinFragments(ctx, scope.Tx, read.Actor.PlayerID, skinFragments, read.DecisionAt); err != nil {
				return nil, err
			}
			return lines, nil
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards}, nil
}

func (c *Child) recallCharged(ctx context.Context, scope appevents.MutationScope, level int64) (bool, error) {
	row, found := d.RecallRowOfLevel(level)
	if !found {
		return false, nil
	}
	return playerPurchased(ctx, c.Purchases, scope.Tx, scope.Actor.PlayerID, row.ChargeID)
}

func (c *Child) giftLines(ctx context.Context, read appevents.RewardReadScope, giftID int64) ([]events.RewardLine, error) {
	lines, found, err := c.Gifts.GiftTxAtRevision(ctx, read.Query, read.ContentRevision, giftID)
	if err != nil {
		return nil, err
	}
	if !found || len(lines) == 0 {
		return nil, appevents.ErrUnavailable
	}
	return lines, nil
}

// SettleMinigameTx settles nothing: every award is a per-player claim.
func (c *Child) SettleMinigameTx(context.Context, tx.Tx, events.Occurrence, time.Time) error {
	return nil
}

// PurgeMinigameTx deletes nothing: the wave keeps no state of its own.
func (c *Child) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

// AllowsNoAwardClaim reports the stock no-award MID 231 shape: 1159 calls
// getActivityReward with a nil award id (Activity1159.lua:87).
func (c *Child) AllowsNoAwardClaim() bool {
	return c != nil && c.ActivityID == d.VipRecallActivityID
}

// Module is one activity's EA-17 registration.
func Module(child *Child) appevents.Module {
	return appevents.Module{
		ActivityID:          child.ActivityID,
		Archetype:           events.ArchetypeMinigame,
		Details:             child,
		Minigame:            child,
		TransactionalClaims: child,
		Catalogue:           child,
	}
}

// Resolver owns the wave's eighteen tap charge ids: two souvenir packs, the
// Chenshou board and the fifteen paid recall packs.
type Resolver struct {
	Occurrences Occurrences
	Claims      Claims
	Purchases   Purchases
	Gifts       Gifts
}

// OwnsCharge reports whether this resolver answers the charge id.
func (r Resolver) OwnsCharge(chargeID int64) bool { return d.OwnsCharge(chargeID) }

// ResolveEventPackTx answers the commerce tap for one wave pack. A recall pack
// is accepted only after the player bound the matching VIP level, grants its
// crystal once as the product's Diamond and lets the tap derive VIP xp from
// the same amount.
func (r Resolver) ResolveEventPackTx(ctx context.Context, t tx.Tx, a identity.ActorContext, chargeID int64, revision string, at time.Time, op operation.Context) (dp.ChargeProduct, []grant.Line, error) {
	if r.Occurrences == nil || r.Claims == nil || r.Purchases == nil || r.Gifts == nil || t == nil || revision == "" || at.IsZero() ||
		!a.PlayerID.Valid() || !a.LogicalServerID.Valid() {
		return dp.ChargeProduct{}, nil, dp.ErrChargeRefused
	}
	if souvenir, found := d.SouvenirOfCharge(chargeID); found {
		return r.resolveSouvenir(ctx, t, a, souvenir, chargeID, revision, at)
	}
	if chargeID == d.TravelPurchaseChargeID {
		return r.resolveTravel(ctx, t, a, chargeID, revision, at)
	}
	if row, found := d.RecallRowOfCharge(chargeID); found {
		return r.resolveRecall(ctx, t, a, row, chargeID, revision, at)
	}
	return dp.ChargeProduct{}, nil, dp.ErrChargeRefused
}

func (r Resolver) resolveSouvenir(ctx context.Context, t tx.Tx, a identity.ActorContext, souvenir d.Souvenir, chargeID int64, revision string, at time.Time) (dp.ChargeProduct, []grant.Line, error) {
	occurrence, err := r.Occurrences.ActiveOccurrenceTx(ctx, t, int64(a.LogicalServerID), souvenir.ActivityID, at)
	if err != nil {
		return dp.ChargeProduct{}, nil, err
	}
	if occurrence == nil || occurrence.State(at) != events.PhaseRunning {
		return dp.ChargeProduct{}, nil, dp.ErrChargeRefused
	}
	purchased, err := purchasedInWindow(ctx, r.Purchases, t, a.PlayerID, *occurrence, chargeID)
	if err != nil {
		return dp.ChargeProduct{}, nil, err
	}
	if err := d.SouvenirPurchaseAllowed(souvenir, occurrence.StartsAt, at, true, purchased); err != nil {
		return dp.ChargeProduct{}, nil, dp.ErrChargeRefused
	}
	lines, found, err := r.Gifts.GiftTxAtRevision(ctx, t, revision, souvenir.PurchaseGiftID)
	if err != nil {
		return dp.ChargeProduct{}, nil, err
	}
	if !found || len(lines) == 0 {
		return dp.ChargeProduct{}, nil, appevents.ErrCatalogueMissing
	}
	nonCrystal, diamond, err := packLines(lines)
	if err != nil {
		return dp.ChargeProduct{}, nil, err
	}
	return dp.ChargeProduct{ID: chargeID, Diamond: diamond}, nonCrystal, nil
}

func (r Resolver) resolveTravel(ctx context.Context, t tx.Tx, a identity.ActorContext, chargeID int64, revision string, at time.Time) (dp.ChargeProduct, []grant.Line, error) {
	occurrence, err := r.Occurrences.ActiveOccurrenceTx(ctx, t, int64(a.LogicalServerID), d.ChenshouTravelActivityID, at)
	if err != nil {
		return dp.ChargeProduct{}, nil, err
	}
	if occurrence == nil || occurrence.State(at) != events.PhaseRunning {
		return dp.ChargeProduct{}, nil, dp.ErrChargeRefused
	}
	purchased, err := travelPurchased(ctx, r.Claims, t, a.PlayerID, occurrence.ID)
	if err != nil {
		return dp.ChargeProduct{}, nil, err
	}
	if purchased {
		return dp.ChargeProduct{}, nil, dp.ErrChargeRefused
	}
	lines, found, err := r.Gifts.GiftTxAtRevision(ctx, t, revision, d.TravelPurchaseGiftID)
	if err != nil {
		return dp.ChargeProduct{}, nil, err
	}
	if !found || len(lines) == 0 {
		return dp.ChargeProduct{}, nil, appevents.ErrCatalogueMissing
	}
	nonCrystal, diamond, err := packLines(lines)
	if err != nil {
		return dp.ChargeProduct{}, nil, err
	}
	// The marker, not the lifetime product counter, is 1234's purchase state:
	// a rerun occurrence starts with no buyer and a zero server total.
	if _, won, err := r.Claims.InsertClaimTx(ctx, t, appevents.Claim{
		PlayerID: int64(a.PlayerID), OccurrenceID: occurrence.ID, Tier: d.TravelPurchaseChargeID,
		Period: d.TravelPurchaseAwardKey, Choice: 1, ClaimedAt: at.UTC(), GrantReceipt: d.TravelPurchaseAwardKey,
	}); err != nil {
		return dp.ChargeProduct{}, nil, err
	} else if !won {
		return dp.ChargeProduct{}, nil, dp.ErrChargeRefused
	}
	return dp.ChargeProduct{ID: chargeID, Diamond: diamond}, nonCrystal, nil
}

func (r Resolver) resolveRecall(ctx context.Context, t tx.Tx, a identity.ActorContext, row d.RecallRow, chargeID int64, revision string, at time.Time) (dp.ChargeProduct, []grant.Line, error) {
	occurrence, err := r.Occurrences.ActiveOccurrenceTx(ctx, t, int64(a.LogicalServerID), d.VipRecallActivityID, at)
	if err != nil {
		return dp.ChargeProduct{}, nil, err
	}
	if occurrence == nil || occurrence.State(at) != events.PhaseRunning {
		return dp.ChargeProduct{}, nil, dp.ErrChargeRefused
	}
	claims, err := r.Claims.ClaimsForPlayerTx(ctx, t, int64(a.PlayerID), occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return dp.ChargeProduct{}, nil, err
	}
	level := freeRecallLevel(claims)
	if level != row.Level {
		return dp.ChargeProduct{}, nil, dp.ErrChargeRefused
	}
	purchased, err := playerPurchased(ctx, r.Purchases, t, a.PlayerID, chargeID)
	if err != nil {
		return dp.ChargeProduct{}, nil, err
	}
	if err := d.VipRecallPurchaseAllowed(row, level, true, true, purchased); err != nil {
		return dp.ChargeProduct{}, nil, dp.ErrChargeRefused
	}
	lines, found, err := r.Gifts.PurchaseGiftTxAtRevision(ctx, t, revision, row.PaidGiftID)
	if err != nil {
		return dp.ChargeProduct{}, nil, err
	}
	if !found || len(lines) == 0 {
		return dp.ChargeProduct{}, nil, appevents.ErrCatalogueMissing
	}
	nonCrystal, diamond, err := packLines(lines)
	if err != nil || diamond != row.Diamond {
		return dp.ChargeProduct{}, nil, appevents.ErrUnavailable
	}
	return dp.ChargeProduct{ID: chargeID, Diamond: diamond}, nonCrystal, nil
}

// claimedTiers maps the permanent claim rows of one occurrence to their tier.
func claimedTiers(claims []appevents.Claim) map[int64]bool {
	out := make(map[int64]bool, len(claims))
	for _, claim := range claims {
		if claim.Period == appevents.PermanentPeriod() {
			out[claim.Tier] = true
		}
	}
	return out
}

// freeRecallLevel returns the level of the bound free claim, zero when none.
func freeRecallLevel(claims []appevents.Claim) int64 {
	for _, claim := range claims {
		if claim.Period != appevents.PermanentPeriod() {
			continue
		}
		if _, found := d.RecallRowOfLevel(claim.Tier); found {
			return claim.Tier
		}
	}
	return 0
}

func purchasedInWindow(ctx context.Context, purchases Purchases, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, chargeID int64) (bool, error) {
	last, err := lastBuy(ctx, purchases, q, playerID, chargeID)
	if err != nil {
		return false, err
	}
	if last <= 0 || last < occurrence.StartsAt.Unix() {
		return false, nil
	}
	if occurrence.EndsAt != nil && last >= occurrence.EndsAt.Unix() {
		return false, nil
	}
	return true, nil
}

// travelPurchased reads 1234's occurrence-scoped purchase marker.
func travelPurchased(ctx context.Context, claims Claims, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64) (bool, error) {
	return claims.OccurrenceAwardClaimTx(ctx, q, occurrenceID, int64(playerID), d.TravelPurchaseAwardKey)
}

func playerPurchased(ctx context.Context, purchases Purchases, q tx.Queryer, playerID identity.PlayerID, chargeID int64) (bool, error) {
	last, err := lastBuy(ctx, purchases, q, playerID, chargeID)
	if err != nil {
		return false, err
	}
	return last > 0, nil
}

func lastBuy(ctx context.Context, purchases Purchases, q tx.Queryer, playerID identity.PlayerID, chargeID int64) (int64, error) {
	lastBuys, err := purchases.PlayerProductLastBuysTx(ctx, q, playerID, []int64{chargeID})
	if err != nil {
		return 0, err
	}
	return lastBuys[chargeID], nil
}

// packLines empties the product's crystal line into Diamond; the tap grants it
// once and the returned lines carry the rest.
//
// copied from iappacks.splitPackLines and fungiblePackLines because the shared
// core does not export them.
func packLines(rewards []events.RewardLine) ([]grant.Line, int64, error) {
	lines := make([]grant.Line, 0, len(rewards))
	diamond := int64(0)
	for _, line := range rewards {
		switch line.Kind {
		case events.RewardKindCurrency:
			if line.ResourceKey == "crystal" {
				diamond += line.Amount
				continue
			}
			lines = append(lines, grant.Line{Kind: grant.ScalarCurrency, ResourceKey: line.ResourceKey, Amount: line.Amount})
		case events.RewardKindItem:
			lines = append(lines, grant.Line{Kind: grant.StackItem, ItemID: line.ItemID, Amount: line.Amount})
		default:
			return nil, 0, appevents.ErrUnavailable
		}
	}
	return lines, diamond, nil
}

func refused(reason string) error {
	return fmt.Errorf("%w: %s", appevents.ErrClaimRejected, reason)
}

var (
	_ appevents.ActivityDetailBuilder      = (*Child)(nil)
	_ appevents.ExactActivityDetailBuilder = (*Child)(nil)
	_ appevents.TransactionalClaims        = (*Child)(nil)
	_ appevents.TransactionalDailyClaims   = (*Child)(nil)
	_ appevents.MinigameChild              = (*Child)(nil)
	_ appevents.CatalogueReadiness         = (*Child)(nil)
)
