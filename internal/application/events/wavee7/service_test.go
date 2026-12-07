package wavee7

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/character"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee7"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	dp "gxb.local/backend/v2/internal/domain/privilege"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type fakeQueryer struct{ tx.Tx }

type fakeOccurrences struct {
	occurrence *events.Occurrence
	activityID int64
}

func (o *fakeOccurrences) ActiveOccurrenceTx(_ context.Context, _ tx.Queryer, _ int64, activityID int64, _ time.Time) (*events.Occurrence, error) {
	o.activityID = activityID
	return o.occurrence, nil
}

type fakePurchases struct {
	counts map[int64]int64
	from   time.Time
	to     time.Time
}

func (p *fakePurchases) PlayerProductCountsTx(_ context.Context, _ tx.Queryer, _ identity.PlayerID, from, to time.Time, chargeIDs []int64) (map[int64]int64, error) {
	p.from, p.to = from, to
	out := make(map[int64]int64, len(chargeIDs))
	for _, id := range chargeIDs {
		out[id] = p.counts[id]
	}
	return out, nil
}

type fakeClaims struct {
	claims []appevents.Claim
}

func (c *fakeClaims) ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error) {
	return c.claims, nil
}

type fakeLevels struct {
	level int64
	found bool
}

func (l fakeLevels) PlayerLevelTx(context.Context, tx.Queryer, identity.PlayerID) (int64, bool, error) {
	return l.level, l.found, nil
}

type fakeSpends struct {
	results []int64
	calls   int
}

func (s *fakeSpends) SpendWindowTx(_ context.Context, _ tx.Queryer, _ identity.PlayerID, _ string, from, to time.Time) (int64, error) {
	if s.calls >= len(s.results) {
		return 0, nil
	}
	value := s.results[s.calls]
	s.calls++
	return value, nil
}

type fakeHeroes struct {
	heroes []character.Hero
}

func (h fakeHeroes) ListHeroesTx(context.Context, tx.Queryer, identity.PlayerID) ([]character.Hero, error) {
	return h.heroes, nil
}

type fakeLifetime struct {
	charge int64
	rooted bool
}

type fakeStones struct {
	stones map[int64]int64
	looked []int64
}

func (s *fakeStones) HeroStoneTx(_ context.Context, _ tx.Queryer, _ string, hero int64) (int64, bool, error) {
	s.looked = append(s.looked, hero)
	stone, found := s.stones[hero]
	return stone, found, nil
}

// recordingSettler keeps the last grant plan so a test can assert the exact
// reward lines a claim or pack hands to the economy.
type recordingSettler struct {
	lines []grant.Line
}

func (s *recordingSettler) SettleGrantTx(_ context.Context, _ tx.Tx, _ identity.ActorContext, plan grant.Plan, _ operation.Context, _ appi5.GrantTxOptions) (appi5.GrantResult, error) {
	s.lines = append([]grant.Line(nil), plan.Lines...)
	return appi5.GrantResult{}, nil
}

// winningEntitlementStore claims every row so the reward callback and the grant
// run instead of replaying a stored reply.
type winningEntitlementStore struct{}

func (winningEntitlementStore) ClaimTx(context.Context, tx.Queryer, int64, int64, int64, string) (*appevents.Claim, error) {
	return nil, nil
}
func (winningEntitlementStore) InsertClaimTx(_ context.Context, _ tx.Tx, claim appevents.Claim) (appevents.Claim, bool, error) {
	return claim, true, nil
}
func (winningEntitlementStore) UpdateClaimReplyTx(context.Context, tx.Tx, appevents.Claim, json.RawMessage) error {
	return nil
}

func (l fakeLifetime) LifetimeChargeTx(context.Context, tx.Queryer, identity.PlayerID) (int64, bool, error) {
	return l.charge, l.rooted, nil
}

type fakeGifts struct {
	lines  []events.RewardLine
	found  bool
	giftID int64
}

func (g *fakeGifts) GiftTxAtRevision(_ context.Context, _ tx.Queryer, _ string, giftID int64) ([]events.RewardLine, bool, error) {
	g.giftID = giftID
	return g.lines, g.found, nil
}

type fakeSettler struct{}

func (fakeSettler) SettleGrantTx(context.Context, tx.Tx, identity.ActorContext, grant.Plan, operation.Context, appi5.GrantTxOptions) (appi5.GrantResult, error) {
	return appi5.GrantResult{}, nil
}

type fakeEntitlementStore struct{}

func (fakeEntitlementStore) ClaimTx(context.Context, tx.Queryer, int64, int64, int64, string) (*appevents.Claim, error) {
	return nil, nil
}
func (fakeEntitlementStore) InsertClaimTx(context.Context, tx.Tx, appevents.Claim) (appevents.Claim, bool, error) {
	return appevents.Claim{}, false, nil
}
func (fakeEntitlementStore) UpdateClaimReplyTx(context.Context, tx.Tx, appevents.Claim, json.RawMessage) error {
	return nil
}

func occurrenceOf(activityID int64, starts, ends time.Time) events.Occurrence {
	return events.Occurrence{ID: 11, LogicalServerID: 1, ActivityID: activityID, StartsAt: starts, EndsAt: &ends}
}

func timedScope(t *testing.T, occurrence events.Occurrence, at time.Time) appevents.MutationScope {
	t.Helper()
	id, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	timed, err := generation.NewTimedOperation(operation.Context{ID: id, StartedAt: at}, at)
	if err != nil {
		t.Fatal(err)
	}
	return appevents.MutationScope{
		Tx: fakeQueryer{}, Actor: identity.ActorContext{PlayerID: 7, LogicalServerID: 1},
		TimedOperation: timed, Occurrence: occurrence, ContentRevision: "revision",
	}
}

func TestLevelChargeDetailsAndResolver(t *testing.T) {
	starts := time.Date(2026, 12, 5, 5, 0, 0, 0, time.UTC)
	at := starts.Add(time.Hour)
	occurrence := occurrenceOf(d.LevelChargeActivityID, starts, starts.Add(30*24*time.Hour))
	purchases := &fakePurchases{counts: map[int64]int64{80004006: 1}}
	child := &LevelCharge{
		Occurrences: &fakeOccurrences{occurrence: &occurrence}, Purchases: purchases,
		Levels: fakeLevels{level: 20, found: true}, Gifts: &fakeGifts{},
		Grant: appevents.ChoiceGrant{Grants: fakeSettler{}},
	}
	details, err := child.DetailsTx(context.Background(), fakeQueryer{}, identity.PlayerID(7), occurrence, at)
	if err != nil {
		t.Fatal(err)
	}
	infos := details["award_infos"].(map[string]any)
	if infos["1"].(map[string]any)["is_awarded"] != int64(1) || infos["2"].(map[string]any)["is_awarded"] != int64(0) {
		t.Fatalf("award_infos = %#v", infos)
	}
	if infos["1"].(map[string]any)["open_time"] != starts.Unix() || infos["3"].(map[string]any)["open_time"] != int64(0) {
		t.Fatalf("open times = %#v", infos)
	}
	if !purchases.from.Equal(starts) || !purchases.to.Equal(at) {
		t.Fatalf("count window = %v..%v", purchases.from, purchases.to)
	}

	// Resolver: row 2 is unbought, the gift carries crystal and an item.
	gifts := &fakeGifts{found: true, lines: []events.RewardLine{
		{Kind: events.RewardKindCurrency, ResourceKey: "crystal", Amount: 50},
		{Kind: events.RewardKindItem, ItemID: 50001015, Amount: 10},
	}}
	child.Gifts = gifts
	actor := identity.ActorContext{PlayerID: 7, LogicalServerID: 1}
	product, lines, err := child.ResolveEventPackTx(context.Background(), fakeQueryer{}, actor, 80004002, "rev", at, operation.Context{})
	if err != nil || product.Diamond != 50 || product.ID != 80004002 {
		t.Fatalf("product = %+v err = %v", product, err)
	}
	if !reflect.DeepEqual(lines, []grant.Line{{Kind: grant.StackItem, ItemID: 50001015, Amount: 10}}) {
		t.Fatalf("lines = %+v", lines)
	}
	if gifts.giftID != 90001764 {
		t.Fatalf("gift = %d", gifts.giftID)
	}
	// The discount id of row 1 is already owned by the details fixture.
	if _, _, err := child.ResolveEventPackTx(context.Background(), fakeQueryer{}, actor, 80004006, "rev", at, operation.Context{}); !errors.Is(err, dp.ErrChargeRefused) {
		t.Fatalf("repeat purchase err = %v", err)
	}
}

func TestLevelChargeResolverEnforcesLevelAndDiscountWindow(t *testing.T) {
	starts := time.Date(2026, 12, 5, 5, 0, 0, 0, time.UTC)
	at := starts.Add(time.Hour)
	occurrence := occurrenceOf(d.LevelChargeActivityID, starts, starts.Add(30*24*time.Hour))
	child := &LevelCharge{
		Occurrences: &fakeOccurrences{occurrence: &occurrence}, Purchases: &fakePurchases{counts: map[int64]int64{}},
		Levels: fakeLevels{level: 20, found: true}, Gifts: &fakeGifts{found: true, lines: []events.RewardLine{
			{Kind: events.RewardKindCurrency, ResourceKey: "crystal", Amount: 50},
			{Kind: events.RewardKindItem, ItemID: 50001015, Amount: 10},
		}},
		Grant: appevents.ChoiceGrant{Grants: fakeSettler{}},
	}
	actor := identity.ActorContext{PlayerID: 7, LogicalServerID: 1}
	resolve := func(chargeID int64, when time.Time) error {
		_, _, err := child.ResolveEventPackTx(context.Background(), fakeQueryer{}, actor, chargeID, "rev", when, operation.Context{})
		return err
	}
	// Row 2 normal charge at level 20 is allowed.
	if err := resolve(80004002, at); err != nil {
		t.Fatalf("normal row 2 err = %v", err)
	}
	// Its discount id is allowed inside the twelve-hour window and at the edge.
	if err := resolve(80004007, at); err != nil {
		t.Fatalf("discount row 2 err = %v", err)
	}
	if err := resolve(80004007, starts.Add(d.LevelChargeDiscountWindow)); err != nil {
		t.Fatalf("discount row 2 at the window edge err = %v", err)
	}
	// One second later the discounted id is not sold any more.
	if err := resolve(80004007, starts.Add(d.LevelChargeDiscountWindow+time.Second)); !errors.Is(err, dp.ErrChargeRefused) {
		t.Fatalf("expired discount err = %v", err)
	}
	// Row 3 requires level 30.
	if err := resolve(80004003, at); !errors.Is(err, dp.ErrChargeRefused) {
		t.Fatalf("under-level normal row 3 err = %v", err)
	}
	if err := resolve(80004008, at); !errors.Is(err, dp.ErrChargeRefused) {
		t.Fatalf("under-level discount row 3 err = %v", err)
	}
}

func TestCultivateResolverRequiresDayPairPrerequisite(t *testing.T) {
	starts := time.Date(2026, 12, 6, 5, 0, 0, 0, time.UTC)
	at := starts.Add(time.Hour)
	occurrence := occurrenceOf(d.CultivateActivityID, starts, starts.Add(30*24*time.Hour))
	purchases := &fakePurchases{counts: map[int64]int64{}}
	child := &Cultivate{
		Occurrences: &fakeOccurrences{occurrence: &occurrence}, Purchases: purchases,
		Heroes:   fakeHeroes{heroes: []character.Hero{{TableID: 1002, Level: 40, Star: 1, PartnerID: 1}}},
		Lifetime: fakeLifetime{charge: 500, rooted: true},
		Stones:   &fakeStones{stones: map[int64]int64{1002: 40001002}},
		Gifts: &fakeGifts{found: true, lines: []events.RewardLine{
			{Kind: events.RewardKindCurrency, ResourceKey: "crystal", Amount: 50},
			{Kind: events.RewardKindItem, ItemID: 50001015, Amount: 10},
		}},
		Grant: appevents.ChoiceGrant{Grants: fakeSettler{}},
	}
	actor := identity.ActorContext{PlayerID: 7, LogicalServerID: 1}
	// Row 3 is the second day-2 pack: refused until row 2 is bought.
	if _, _, err := child.ResolveEventPackTx(context.Background(), fakeQueryer{}, actor, 90003903, "revision", at, operation.Context{}); !errors.Is(err, dp.ErrChargeRefused) {
		t.Fatalf("row 3 before row 2 err = %v", err)
	}
	purchases.counts[90003902] = 1
	if _, _, err := child.ResolveEventPackTx(context.Background(), fakeQueryer{}, actor, 90003903, "revision", at, operation.Context{}); err != nil {
		t.Fatalf("row 3 after row 2 err = %v", err)
	}
	// The day-3 pair follows the same rule.
	if _, _, err := child.ResolveEventPackTx(context.Background(), fakeQueryer{}, actor, 90003905, "revision", at, operation.Context{}); !errors.Is(err, dp.ErrChargeRefused) {
		t.Fatalf("row 5 before row 4 err = %v", err)
	}
}

func TestCultivateDetailsAndClaimGates(t *testing.T) {
	starts := time.Date(2026, 12, 6, 5, 0, 0, 0, time.UTC)
	at := modes.DayBegins(modes.Day(starts) + 6).Add(time.Hour)
	occurrence := occurrenceOf(d.CultivateActivityID, starts, starts.Add(30*24*time.Hour))
	claims := &fakeClaims{claims: []appevents.Claim{{Tier: 1, Period: appevents.ClaimPeriodPermanent}}}
	settler := &recordingSettler{}
	stones := &fakeStones{stones: map[int64]int64{1002: 40001002}}
	child := &Cultivate{
		Occurrences: &fakeOccurrences{occurrence: &occurrence}, Purchases: &fakePurchases{counts: map[int64]int64{90003902: 1}},
		Claims: claims, Spends: &fakeSpends{results: []int64{1500, 4000, 1500, 4000}},
		Heroes:   fakeHeroes{heroes: []character.Hero{{TableID: 1001, Level: 20, Star: 2, PartnerID: 2}, {TableID: 1002, Level: 40, Star: 1, PartnerID: 1}}},
		Lifetime: fakeLifetime{charge: 500, rooted: true}, Stones: stones, Gifts: &fakeGifts{found: true, lines: []events.RewardLine{
			{Kind: events.RewardKindCurrency, ResourceKey: "crystal", Amount: 50},
			{Kind: events.RewardKindItem, ItemID: 50001015, Amount: 10},
		}},
		Grant:        appevents.ChoiceGrant{Grants: settler},
		Entitlements: appevents.Entitlements{Claims: winningEntitlementStore{}, Grant: appevents.ChoiceGrant{Grants: settler}},
	}
	details, err := child.DetailsTx(context.Background(), fakeQueryer{}, identity.PlayerID(7), occurrence, at)
	if err != nil {
		t.Fatal(err)
	}
	if details["day"] != int64(7) || details["hero"] != int64(1002) || details["consume6"] != int64(1500) || details["consume7"] != int64(4000) {
		t.Fatalf("details = %#v", details)
	}
	awards := details["awards"].([]int64)
	if awards[0] != 0 || awards[1] != 1 || awards[9] != 0 {
		t.Fatalf("awards = %#v", awards)
	}

	// The type-1 pack carries the gift and the hero stone of its StoneNums.
	pack, lines, err := child.ResolveEventPackTx(context.Background(), fakeQueryer{}, identity.ActorContext{PlayerID: 7, LogicalServerID: 1}, 90003901, "revision", at, operation.Context{})
	if err != nil || pack.Diamond != 50 || pack.ID != 90003901 {
		t.Fatalf("pack = %+v err = %v", pack, err)
	}
	if !reflect.DeepEqual(lines, []grant.Line{
		{Kind: grant.StackItem, ItemID: 50001015, Amount: 10},
		{Kind: grant.StackItem, ItemID: 40001002, Amount: 100},
	}) {
		t.Fatalf("pack lines = %+v", lines)
	}
	if len(stones.looked) != 1 || stones.looked[0] != 1002 {
		t.Fatalf("pack stone lookup = %v", stones.looked)
	}

	scope := timedScope(t, occurrence, at)
	// Row 10 is claimable: day 7, hero set, 1500 >= 1300 and the first half
	// unclaimed. It reaches the entitlement seam and grants the hero stone too.
	if _, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: d.CultivateActivityID, AwardID: 10, HasAward: true}); err != nil {
		t.Fatalf("row 10 claim err = %v", err)
	}
	if !reflect.DeepEqual(settler.lines, []grant.Line{
		{Kind: grant.ScalarCurrency, ResourceKey: "crystal", Amount: 50},
		{Kind: grant.StackItem, ItemID: 50001015, Amount: 10},
		{Kind: grant.StackItem, ItemID: 40001002, Amount: 20},
	}) {
		t.Fatalf("claim lines = %+v", settler.lines)
	}
	if _, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: d.CultivateActivityID, AwardID: 11, HasAward: true}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("row 11 before row 10 err = %v", err)
	}
	if _, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: d.CultivateActivityID, AwardID: 1, HasAward: true}); !errors.Is(err, appevents.ErrClaimMalformed) {
		t.Fatalf("type 1 claim err = %v", err)
	}
	child.Lifetime = fakeLifetime{rooted: true}
	hero, err := child.heroTx(context.Background(), fakeQueryer{}, 7)
	if err != nil || hero != 0 {
		t.Fatalf("uncharged hero = %d err = %v", hero, err)
	}
}

func TestFundDetailsAndClaimGates(t *testing.T) {
	starts := time.Date(2026, 12, 6, 5, 0, 0, 0, time.UTC)
	at := starts.Add(time.Hour)
	occurrence := occurrenceOf(d.FundNewActivityID, starts, starts.Add(30*24*time.Hour))
	claims := &fakeClaims{claims: []appevents.Claim{{Tier: d.FundRowID(2, 10), Period: appevents.ClaimPeriodPermanent}}}
	child := &FundNew{
		Occurrences: &fakeOccurrences{occurrence: &occurrence},
		Purchases:   &fakePurchases{counts: map[int64]int64{80007019: 1}},
		Claims:      claims, Levels: fakeLevels{level: 20, found: true},
		Entitlements: appevents.Entitlements{Claims: fakeEntitlementStore{}, Grant: appevents.ChoiceGrant{Grants: fakeSettler{}}},
	}
	details, err := child.DetailsTx(context.Background(), fakeQueryer{}, identity.PlayerID(7), occurrence, at)
	if err != nil {
		t.Fatal(err)
	}
	buy := details["is_buy"].([]int64)
	if !reflect.DeepEqual(buy, []int64{0, 1, 0}) {
		t.Fatalf("is_buy = %#v", buy)
	}
	if details["is_awards_2"].([]int64)[0] != 1 {
		t.Fatalf("is_awards_2 = %#v", details["is_awards_2"])
	}

	scope := timedScope(t, occurrence, at)
	// sub_award_id is the 1-based rebate position, not the level.
	if _, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: d.FundNewActivityID, AwardID: 1, Choice: 1, HasAward: true}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("unbought claim err = %v", err)
	}
	if _, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: d.FundNewActivityID, AwardID: 2, Choice: 3, HasAward: true}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("low level claim err = %v", err)
	}
	if _, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: d.FundNewActivityID, AwardID: 2, Choice: 1, HasAward: true}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("repeat claim err = %v", err)
	}
	if _, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: d.FundNewActivityID, AwardID: 2, HasAward: true}); !errors.Is(err, appevents.ErrClaimMalformed) {
		t.Fatalf("missing position err = %v", err)
	}
	if _, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: d.FundNewActivityID, AwardID: 2, Choice: int(d.RebateCount) + 1, HasAward: true}); !errors.Is(err, appevents.ErrClaimMalformed) {
		t.Fatalf("out-of-range position err = %v", err)
	}

	product, lines, err := child.ResolveEventPackTx(context.Background(), fakeQueryer{}, identity.ActorContext{PlayerID: 7, LogicalServerID: 1}, 80007018, "rev", at, operation.Context{})
	if err != nil || product.Diamond != 500 || len(lines) != 0 {
		t.Fatalf("product = %+v lines = %+v err = %v", product, lines, err)
	}
	if _, _, err := child.ResolveEventPackTx(context.Background(), fakeQueryer{}, identity.ActorContext{PlayerID: 7, LogicalServerID: 1}, 80007019, "rev", at, operation.Context{}); !errors.Is(err, dp.ErrChargeRefused) {
		t.Fatalf("repeat fund purchase err = %v", err)
	}
}

func TestFundClaimUsesOneBasedPosition(t *testing.T) {
	starts := time.Date(2026, 12, 6, 5, 0, 0, 0, time.UTC)
	at := starts.Add(time.Hour)
	occurrence := occurrenceOf(d.FundNewActivityID, starts, starts.Add(30*24*time.Hour))
	settler := &recordingSettler{}
	child := &FundNew{
		Occurrences: &fakeOccurrences{occurrence: &occurrence},
		Purchases:   &fakePurchases{counts: map[int64]int64{80007019: 1}},
		Claims:      &fakeClaims{}, Levels: fakeLevels{level: 20, found: true},
		Entitlements: appevents.Entitlements{Claims: winningEntitlementStore{}, Grant: appevents.ChoiceGrant{Grants: settler}},
	}
	scope := timedScope(t, occurrence, at)
	// Position 2 of tier 2 is the level-20 rebate and pays 200 diamonds.
	if _, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: d.FundNewActivityID, AwardID: 2, Choice: 2, HasAward: true}); err != nil {
		t.Fatalf("position 2 claim err = %v", err)
	}
	if !reflect.DeepEqual(settler.lines, []grant.Line{{Kind: grant.ScalarCurrency, ResourceKey: "crystal", Amount: 200}}) {
		t.Fatalf("position 2 lines = %+v", settler.lines)
	}
	// Position 9 is the level-71 rebate: refused at level 20.
	if _, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: d.FundNewActivityID, AwardID: 2, Choice: 9, HasAward: true}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("position 9 claim err = %v", err)
	}
	// The raw level 71 is not a position and must not be accepted.
	if _, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: d.FundNewActivityID, AwardID: 2, Choice: 71, HasAward: true}); !errors.Is(err, appevents.ErrClaimMalformed) {
		t.Fatalf("level as position err = %v", err)
	}
}

type stubResolver struct {
	chargeIDs []int64
	called    bool
}

func (s *stubResolver) OwnsCharge(chargeID int64) bool {
	for _, id := range s.chargeIDs {
		if id == chargeID {
			return true
		}
	}
	return false
}

func (s *stubResolver) ResolveEventPackTx(context.Context, tx.Tx, identity.ActorContext, int64, string, time.Time, operation.Context) (dp.ChargeProduct, []grant.Line, error) {
	s.called = true
	return dp.ChargeProduct{}, nil, nil
}

func TestRouterDispatchesByChargeOwner(t *testing.T) {
	first := &stubResolver{chargeIDs: []int64{80004001}}
	second := &stubResolver{chargeIDs: []int64{90003901}}
	fallback := &stubResolver{}
	router := Router{Resolvers: []PackResolver{first, second}, Fallback: fallback}
	actor := identity.ActorContext{PlayerID: 7, LogicalServerID: 1}
	if _, _, err := router.ResolveEventPackTx(context.Background(), fakeQueryer{}, actor, 90003901, "rev", time.Now(), operation.Context{}); err != nil || !second.called || first.called {
		t.Fatalf("second dispatch: err=%v first=%v second=%v", err, first.called, second.called)
	}
	if _, _, err := router.ResolveEventPackTx(context.Background(), fakeQueryer{}, actor, 1, "rev", time.Now(), operation.Context{}); err != nil || !fallback.called {
		t.Fatalf("fallback: err=%v called=%v", err, fallback.called)
	}
	empty := Router{}
	if _, _, err := empty.ResolveEventPackTx(context.Background(), fakeQueryer{}, actor, 1, "rev", time.Now(), operation.Context{}); !errors.Is(err, dp.ErrChargeRefused) {
		t.Fatalf("no resolver err = %v", err)
	}
}
