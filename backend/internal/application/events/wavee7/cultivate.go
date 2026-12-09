package wavee7

import (
	"context"
	"fmt"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/character"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee7"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	dp "gxb.local/backend/v2/internal/domain/privilege"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Cultivate is event 1156's module: MID 229 details, the type-2 MID 231 claim
// and the tap resolver for the nine type-1 packs.
type Cultivate struct {
	Occurrences Occurrences
	Purchases   Purchases
	Claims      Claims
	Spends      Spends
	Heroes      Heroes
	Lifetime    LifetimeCharges
	// Stones resolves the client hero stone 1156 advertises as StoneNums.
	Stones HeroStones
	Gifts  Gifts
	Grant  appevents.ChoiceGrant
	// Entitlements reserves and grants the type-2 claim rows.
	Entitlements appevents.Entitlements
}

func (c *Cultivate) detailsReady() bool {
	return c != nil && c.Purchases != nil && c.Claims != nil && c.Spends != nil && c.Heroes != nil && c.Lifetime != nil
}

func (c *Cultivate) claimReady() bool {
	return c.detailsReady() && c.Stones != nil && c.Gifts != nil && c.Entitlements.Claims != nil && c.Entitlements.Grant.Grants != nil
}

func (c *Cultivate) resolverReady() bool {
	return c != nil && c.Occurrences != nil && c.Purchases != nil && c.Heroes != nil && c.Lifetime != nil &&
		c.Stones != nil && c.Gifts != nil && c.Grant.Grants != nil
}

func (c *Cultivate) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	return c.ExactDetailsTx(ctx, q, playerID, occurrence, appevents.DefinitionRecord{}, at)
}

// ExactDetailsTx builds the MID 229 object from indexed reads only.
func (c *Cultivate) ExactDetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, _ appevents.DefinitionRecord, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != d.CultivateActivityID {
		return nil, d.ErrInvalid
	}
	return c.detailsTx(ctx, q, playerID, occurrence, at)
}

func (c *Cultivate) detailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	day := cultivateDay(occurrence.StartsAt, at)
	hero, err := c.heroTx(ctx, q, playerID)
	if err != nil {
		return nil, err
	}
	awards, err := c.awardsTx(ctx, q, playerID, occurrence, at)
	if err != nil {
		return nil, err
	}
	consume6, consume7, err := c.consumeTx(ctx, q, playerID, occurrence, at)
	if err != nil {
		return nil, err
	}
	return d.CultivateDetails(day, hero, awards, consume6, consume7)
}

// awardsTx reads the thirteen flags: type-1 rows from the paid ledger, type-2
// rows from the shared claim ledger.
func (c *Cultivate) awardsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) ([]bool, error) {
	counts, err := paidCountsTx(ctx, q, c.Purchases, playerID, occurrence, at, d.CultivateChargeIDs())
	if err != nil {
		return nil, err
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, q, int64(playerID), occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	claimed := make(map[int64]bool, len(claims))
	for _, claim := range claims {
		if claim.Period == appevents.ClaimPeriodPermanent {
			claimed[claim.Tier] = true
		}
	}
	awards := make([]bool, d.CultivateRowCount)
	for _, row := range d.CultivateRows() {
		if row.Type == 1 {
			awards[row.ID-1] = counts[row.ChargeID] > 0
			continue
		}
		awards[row.ID-1] = claimed[row.ID]
	}
	return awards, nil
}

// heroTx picks the server-side cultivation hero. The stock client has no
// selection request and the original rule is UNKNOWN, so the deterministic
// proxy is the highest-level owned hero once the player has ever charged.
func (c *Cultivate) heroTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID) (int64, error) {
	charge, rooted, err := c.Lifetime.LifetimeChargeTx(ctx, q, playerID)
	if err != nil {
		return 0, err
	}
	if !rooted || charge <= 0 {
		return 0, nil
	}
	heroes, err := c.Heroes.ListHeroesTx(ctx, q, playerID)
	if err != nil {
		return 0, err
	}
	best := character.Hero{}
	found := false
	for _, hero := range heroes {
		if !found || hero.Level > best.Level ||
			(hero.Level == best.Level && hero.Star > best.Star) ||
			(hero.Level == best.Level && hero.Star == best.Star && hero.PartnerID < best.PartnerID) {
			best, found = hero, true
		}
	}
	if !found {
		return 0, nil
	}
	return best.TableID, nil
}

// consumeTx counts diamonds spent during event days 6 and 7. The client shows
// one counter per open day; the window is that game day inside the occurrence.
func (c *Cultivate) consumeTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (int64, int64, error) {
	resource := appevents.ScalarSpendResource("crystal")
	firstDay := modes.Day(occurrence.StartsAt)
	day7Start := modes.DayBegins(firstDay + 6)
	consume6, err := c.Spends.SpendWindowTx(ctx, q, playerID, resource, modes.DayBegins(firstDay+5), day7Start)
	if err != nil {
		return 0, 0, err
	}
	consume7, err := c.Spends.SpendWindowTx(ctx, q, playerID, resource, day7Start, at)
	if err != nil {
		return 0, 0, err
	}
	return consume6, consume7, nil
}

// cultivateDay is the 1..7 event day counted from the occurrence start.
func cultivateDay(start, at time.Time) int64 {
	day := modes.Day(at) - modes.Day(start) + 1
	if day < 1 {
		day = 1
	}
	if day > 7 {
		day = 7
	}
	return day
}

// ClaimRewardTx serves the MID 231 claim of one type-2 row.
func (c *Cultivate) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !c.claimReady() || request.ActivityID != d.CultivateActivityID || !request.HasAward {
		return appevents.ClaimResult{}, appevents.ErrClaimRejected
	}
	if request.Choice != 0 || len(request.ChoiceIDs) > 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	at := scope.TimedOperation.DecisionAt()
	if scope.Occurrence.State(at) != events.PhaseRunning {
		return appevents.ClaimResult{}, appevents.ErrClaimRejected
	}
	row, found := d.CultivateRowOf(request.AwardID)
	if !found || row.Type != 2 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	day := cultivateDay(scope.Occurrence.StartsAt, at)
	hero, err := c.heroTx(ctx, scope.Tx, scope.Actor.PlayerID)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	awards, err := c.awardsTx(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence, at)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	consume6, consume7, err := c.consumeTx(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence, at)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	consumed := consume6
	if row.Day == 7 {
		consumed = consume7
	}
	if err := d.CultivateClaimAllowed(row, awards, day, hero, consumed); err != nil {
		return appevents.ClaimResult{}, claimRefused(err)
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
			if row.StoneNums <= 0 {
				return lines, nil
			}
			stone, found, err := c.heroStoneTx(ctx, read.Query, read.ContentRevision, hero)
			if err != nil {
				return nil, err
			}
			if !found {
				return nil, claimRefused(fmt.Errorf("the cultivation hero has no stone"))
			}
			return append(lines, events.RewardLine{Kind: events.RewardKindItem, ItemID: stone, Amount: row.StoneNums}), nil
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	base, err := c.detailsTx(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence, at)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards, BaseInfo: base}, nil
}

func (c *Cultivate) OwnsCharge(chargeID int64) bool {
	_, found := d.CultivateRowOfCharge(chargeID)
	return found
}

// ResolveEventPackTx answers the commerceprivilege tap for one type-1 pack.
func (c *Cultivate) ResolveEventPackTx(ctx context.Context, t tx.Tx, actor identity.ActorContext, chargeID int64, revision string, at time.Time, op operation.Context) (dp.ChargeProduct, []grant.Line, error) {
	row, found := d.CultivateRowOfCharge(chargeID)
	if !c.resolverReady() || !found || t == nil || revision == "" || at.IsZero() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return dp.ChargeProduct{}, nil, dp.ErrChargeRefused
	}
	occurrence, err := c.Occurrences.ActiveOccurrenceTx(ctx, t, int64(actor.LogicalServerID), d.CultivateActivityID, at)
	if err != nil {
		return dp.ChargeProduct{}, nil, err
	}
	if !running(occurrence, at) {
		return dp.ChargeProduct{}, nil, dp.ErrChargeRefused
	}
	pair, paired := d.CultivatePairOf(row)
	chargeIDs := []int64{row.ChargeID}
	if paired {
		chargeIDs = append(chargeIDs, pair.ChargeID)
	}
	counts, err := paidCountsTx(ctx, t, c.Purchases, actor.PlayerID, *occurrence, at, chargeIDs)
	if err != nil {
		return dp.ChargeProduct{}, nil, err
	}
	if counts[row.ChargeID] > 0 {
		return dp.ChargeProduct{}, nil, dp.ErrChargeRefused
	}
	if paired && counts[pair.ChargeID] == 0 {
		return dp.ChargeProduct{}, nil, dp.ErrChargeRefused
	}
	crystal, lines, err := packGrantTx(ctx, c.Gifts, c.Grant, t, actor, op, revision, row.GiftID)
	if err != nil {
		return dp.ChargeProduct{}, nil, err
	}
	if row.StoneNums > 0 {
		hero, err := c.heroTx(ctx, t, actor.PlayerID)
		if err != nil {
			return dp.ChargeProduct{}, nil, err
		}
		stone, found, err := c.heroStoneTx(ctx, t, revision, hero)
		if err != nil {
			return dp.ChargeProduct{}, nil, err
		}
		if !found {
			return dp.ChargeProduct{}, nil, dp.ErrChargeRefused
		}
		lines = append(lines, grant.Line{Kind: grant.StackItem, ItemID: stone, Amount: row.StoneNums})
	}
	return dp.ChargeProduct{ID: chargeID, Diamond: crystal}, lines, nil
}

// heroStoneTx resolves the selected hero's client stone item on the pinned
// revision. A missing hero or stone is reported as absent, never as zero.
func (c *Cultivate) heroStoneTx(ctx context.Context, q tx.Queryer, revision string, hero int64) (int64, bool, error) {
	if hero <= 0 || revision == "" {
		return 0, false, nil
	}
	return c.Stones.HeroStoneTx(ctx, q, revision, hero)
}

// CheckCatalogueTx is the module's pinned-readiness gate.
func (c *Cultivate) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || c.Gifts == nil || q == nil || activityID != d.CultivateActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	for _, row := range d.CultivateRows() {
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

// SettleMinigameTx settles nothing: unclaimed rows expire with the occurrence.
func (c *Cultivate) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if !c.detailsReady() || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != d.CultivateActivityID {
		return d.ErrInvalid
	}
	return nil
}

// PurgeMinigameTx deletes nothing: the family keeps no state of its own.
func (c *Cultivate) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

func claimRefused(err error) error {
	return fmt.Errorf("%w: %v", appevents.ErrClaimRejected, err)
}

var (
	_ appevents.ActivityDetailBuilder      = (*Cultivate)(nil)
	_ appevents.ExactActivityDetailBuilder = (*Cultivate)(nil)
	_ appevents.TransactionalClaims        = (*Cultivate)(nil)
	_ appevents.MinigameChild              = (*Cultivate)(nil)
	_ appevents.CatalogueReadiness         = (*Cultivate)(nil)
	_ PackResolver                         = (*Cultivate)(nil)
)
