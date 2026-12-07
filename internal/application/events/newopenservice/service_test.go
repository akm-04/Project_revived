package newopenservice

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appgeneration "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/character"
	"gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type testClaims struct {
	rows []appevents.Claim
}

func (c *testClaims) ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error) {
	return append([]appevents.Claim(nil), c.rows...), nil
}

func (c *testClaims) ClaimTx(_ context.Context, _ tx.Queryer, playerID, occurrenceID, tier int64, period string) (*appevents.Claim, error) {
	for index := range c.rows {
		row := c.rows[index]
		if row.PlayerID == playerID && row.OccurrenceID == occurrenceID && row.Tier == tier && row.Period == period {
			return &row, nil
		}
	}
	return nil, nil
}

func (c *testClaims) InsertClaimTx(_ context.Context, _ tx.Tx, claim appevents.Claim) (appevents.Claim, bool, error) {
	c.rows = append(c.rows, claim)
	return claim, true, nil
}

func (c *testClaims) UpdateClaimReplyTx(_ context.Context, _ tx.Tx, claim appevents.Claim, body json.RawMessage) error {
	for index := range c.rows {
		if c.rows[index].Tier == claim.Tier {
			c.rows[index].AwardBody = body
		}
	}
	return nil
}

type testGifts struct {
	lines map[int64][]events.RewardLine
}

func (g testGifts) GiftTxAtRevision(_ context.Context, _ tx.Queryer, _ string, giftID int64) ([]events.RewardLine, bool, error) {
	lines, found := g.lines[giftID]
	return lines, found, nil
}

type testFacts struct {
	values map[string]int64
}

func (f testFacts) SumFactDeltaTx(_ context.Context, _ tx.Queryer, _ identity.PlayerID, kind string, _, _ time.Time) (int64, error) {
	return f.values[kind], nil
}

func (f testFacts) SumFactDeltaByDomainsTx(_ context.Context, _ tx.Queryer, _ identity.PlayerID, kind string, _ []string, _, _ time.Time) (int64, error) {
	return f.values[kind], nil
}

func (testFacts) MaxFactValueTx(context.Context, tx.Queryer, identity.PlayerID, string, time.Time, time.Time) (int64, error) {
	return 0, nil
}

func (testFacts) CountFactsTx(context.Context, tx.Queryer, identity.PlayerID, string, time.Time, time.Time) (int64, error) {
	return 0, nil
}

type testSpends struct {
	amount int64
}

func (s testSpends) SpendWindowTx(context.Context, tx.Queryer, identity.PlayerID, string, time.Time, time.Time) (int64, error) {
	return s.amount, nil
}

type testLevels struct {
	level int64
}

func (l testLevels) PlayerLevelTx(context.Context, tx.Queryer, identity.PlayerID) (int64, bool, error) {
	return l.level, true, nil
}

type testCampaigns struct {
	cleared map[int64]bool
}

func (c testCampaigns) CampaignFirstClearCommittedTx(_ context.Context, _ tx.Queryer, _ identity.PlayerID, node int64) (bool, error) {
	return c.cleared[node], nil
}

type testGains struct{ amount int64 }

func (g testGains) GainWindowTx(context.Context, tx.Queryer, identity.PlayerID, string, time.Time, time.Time) (int64, error) {
	return 0, nil
}

func (g testGains) GainResourcesWindowTx(context.Context, tx.Queryer, identity.PlayerID, []string, time.Time, time.Time) (int64, error) {
	return g.amount, nil
}

type testHeroes struct{ heroes []character.Hero }

func (h testHeroes) ListHeroesTx(context.Context, tx.Queryer, identity.PlayerID) ([]character.Hero, error) {
	return h.heroes, nil
}

type testForce struct{ force int64 }

func (f testForce) MaxHeroForceTx(context.Context, tx.Queryer, identity.PlayerID, string, time.Time, []int64) (int64, error) {
	return f.force, nil
}

type testTower struct{ floor int64 }

func (t testTower) MaxFloorTx(context.Context, tx.Queryer, identity.PlayerID) (int64, error) {
	return t.floor, nil
}

type testLogins struct{ days int64 }

func (l testLogins) LoginDaysTx(context.Context, tx.Queryer, identity.PlayerID, int64) (int64, error) {
	return l.days, nil
}

type testContent struct {
	revision string
	pieces   []character.HeroPieceMapping
}

func (c testContent) ActiveRevision(context.Context, tx.Queryer) (string, error) {
	return c.revision, nil
}

func (c testContent) HeroPieceMappingsTx(context.Context, tx.Queryer, string) ([]character.HeroPieceMapping, error) {
	return c.pieces, nil
}

// domainCheckingFacts proves the Top Floor counter names only its own modes.
type domainCheckingFacts struct {
	testFacts
	gotDomains *[]string
}

func (f domainCheckingFacts) SumFactDeltaByDomainsTx(_ context.Context, _ tx.Queryer, _ identity.PlayerID, kind string, domains []string, _, _ time.Time) (int64, error) {
	*f.gotDomains = append([]string(nil), domains...)
	return f.values[kind], nil
}

type testGrant struct{}

func (testGrant) SettleGrantTx(context.Context, tx.Tx, identity.ActorContext, grant.Plan, operation.Context, appi5.GrantTxOptions) (appi5.GrantResult, error) {
	return appi5.GrantResult{}, nil
}

type testTx struct{}

func (testTx) QueryRow(context.Context, string, ...any) tx.Row             { panic("unused query") }
func (testTx) Exec(context.Context, string, ...any) (tx.CommandTag, error) { panic("unused exec") }
func (testTx) Commit(context.Context) error                                { return nil }
func (testTx) Rollback(context.Context) error                              { return nil }

func testGiftLines() map[int64][]events.RewardLine {
	lines := map[int64][]events.RewardLine{}
	for _, mission := range missions {
		lines[mission.GiftID] = []events.RewardLine{{Kind: events.RewardKindItem, ItemID: 50001001, Amount: 1}}
	}
	for _, gift := range milestones {
		lines[gift.GiftID] = []events.RewardLine{{Kind: events.RewardKindItem, ItemID: 50001001, Amount: 3}}
	}
	return lines
}

func testChild(claims *testClaims) Child {
	return Child{
		Claims: claims, Gifts: testGifts{lines: testGiftLines()},
		Entitlements: appevents.Entitlements{Claims: claims, Grant: appevents.ChoiceGrant{Grants: testGrant{}}},
		Facts: testFacts{values: map[string]int64{
			objectiveKindStaminaPurchased:   6,
			objectiveKindVendingSmall:       20,
			objectiveKindHeroSkillUpgraded:  100,
			objectiveKindEquipmentEnchanted: 5,
			objective.PVPFightKind:          10,
			objective.MarchFinishedKind:     1,
		}},
		Spends: testSpends{amount: 2000}, Gains: testGains{amount: 300}, Levels: testLevels{level: 30},
		Campaigns: testCampaigns{cleared: map[int64]bool{600020: true}},
		Heroes:    testHeroes{heroes: testHeroes15()}, Force: testForce{force: 2500},
		Tower: testTower{floor: 10}, Logins: testLogins{days: 2},
		Content: testContent{revision: "revision", pieces: []character.HeroPieceMapping{{ItemID: 50001001}}},
	}
}

// testHeroes15 is one 5-star Blue, two more Blue, two 3-star and ten low heroes.
func testHeroes15() []character.Hero {
	heroes := make([]character.Hero, 0, 15)
	heroes = append(heroes, character.Hero{PartnerID: 1, Star: 5, Color: 4})
	heroes = append(heroes, character.Hero{PartnerID: 2, Star: 4, Color: 5})
	heroes = append(heroes, character.Hero{PartnerID: 3, Star: 4, Color: 6})
	heroes = append(heroes, character.Hero{PartnerID: 4, Star: 3, Color: 2})
	heroes = append(heroes, character.Hero{PartnerID: 5, Star: 3, Color: 1})
	for partner := int64(6); partner <= 15; partner++ {
		heroes = append(heroes, character.Hero{PartnerID: partner, Star: 2, Color: 1})
	}
	return heroes
}

func testOccurrence(start time.Time) events.Occurrence {
	end := start.Add(7 * 24 * time.Hour)
	return events.Occurrence{ID: 9001, ActivityID: ActivityID, StartsAt: start, EndsAt: &end}
}

func testMutationScope(t *testing.T, claims *testClaims, start time.Time, at time.Time) appevents.MutationScope {
	t.Helper()
	op := operation.Context{ID: ids.UUID{1}, StartedAt: at}
	timed, err := appgeneration.NewTimedOperation(op, at)
	if err != nil {
		t.Fatal(err)
	}
	return appevents.MutationScope{
		Tx: testTx{}, Actor: identity.ActorContext{PlayerID: 7}, TimedOperation: timed,
		Occurrence: testOccurrence(start), ContentRevision: "revision", GrantOperation: op,
	}
}

func findMission(t *testing.T, details map[string]any, missionID int64) map[string]any {
	t.Helper()
	list, ok := details["mission_list"].([]map[string]any)
	if !ok {
		t.Fatalf("mission_list = %#v", details["mission_list"])
	}
	for _, row := range list {
		if row["mission_id"] == missionID {
			return row
		}
	}
	t.Fatalf("mission %d is not listed", missionID)
	return nil
}

// TestTablesMatchClientSource pins every row of
// data/tables/activity_openserver_new.lua and activity_openserver_gift_new.lua
// so a transposed day, type, requirement or gift id fails the build.
func TestTablesMatchClientSource(t *testing.T) {
	wantMissions := [MissionCount]Mission{
		{1001, 1, 10, 1, 90034201},
		{1002, 1, 2, 1, 90034202},
		{1003, 1, 14, 10, 90034203},
		{1004, 1, 1, 30, 90034204},
		{1005, 1, 16, 5, 90034229},
		{2001, 2, 10, 2, 90034205},
		{2002, 2, 5, 50, 90034206},
		{2003, 2, 15, 5, 90034207},
		{2004, 2, 12, 600020, 90034208},
		{2005, 2, 17, 1, 90034230},
		{3001, 3, 10, 3, 90034209},
		{3002, 3, 2, 3, 90034210},
		{3003, 3, 14, 20, 90034211},
		{3004, 3, 3, 3, 90034212},
		{3005, 3, 18, 5, 90034231},
		{4001, 4, 10, 4, 90034213},
		{4002, 4, 5, 100, 90034214},
		{4003, 4, 15, 10, 90034215},
		{4004, 4, 1, 40, 90034216},
		{4005, 4, 19, 1000, 90034232},
		{5001, 5, 10, 5, 90034217},
		{5002, 5, 2, 6, 90034218},
		{5003, 5, 8, 2000, 90034219},
		{5004, 5, 9, 10, 90034220},
		{5005, 5, 20, 3, 90034233},
		{6001, 6, 10, 6, 90034221},
		{6002, 6, 6, 300, 90034222},
		{6003, 6, 15, 20, 90034223},
		{6004, 6, 13, 600028, 90034224},
		{6005, 6, 21, 15, 90034234},
		{7001, 7, 10, 7, 90034225},
		{7002, 7, 9, 20, 90034226},
		{7003, 7, 6, 500, 90034227},
		{7004, 7, 1, 50, 90034228},
		{7005, 7, 7, 1, 90034235},
	}
	wantMilestones := [MilestoneCount]MilestoneGift{
		{1, 7, 90034101},
		{2, 14, 90034102},
		{3, 21, 90034103},
		{4, 28, 90034104},
		{5, 35, 90034105},
	}
	var gotMissions [MissionCount]Mission
	copy(gotMissions[:], Missions())
	if gotMissions != wantMissions {
		t.Fatalf("mission table = %#v", gotMissions)
	}
	var gotMilestones [MilestoneCount]MilestoneGift
	copy(gotMilestones[:], Milestones())
	if gotMilestones != wantMilestones {
		t.Fatalf("milestone table = %#v", gotMilestones)
	}
}

func TestDetailsShape(t *testing.T) {
	start := time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)
	at := start.Add(24 * time.Hour)
	claims := &testClaims{rows: []appevents.Claim{
		{PlayerID: 7, OccurrenceID: 9001, Tier: 1001, Period: appevents.ClaimPeriodPermanent},
		{PlayerID: 7, OccurrenceID: 9001, Tier: 1, Period: appevents.ClaimPeriodPermanent},
	}}
	details, err := testChild(claims).ExactDetailsTx(context.Background(), testTx{}, identity.PlayerID(7), testOccurrence(start),
		appevents.DefinitionRecord{ActivityID: ActivityID, ContentRevision: "revision"}, at)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(details["mission_list"].([]map[string]any)); got != MissionCount {
		t.Fatalf("mission_list length = %d", got)
	}
	if got := details["base_info"].(map[string]any)["finish_count"]; got != int64(1) {
		t.Fatalf("finish_count = %v", got)
	}
	awards := details["base_info"].(map[string]any)["gift_awards"].([]int64)
	if len(awards) != MilestoneCount || awards[0] != 1 || awards[1] != 0 {
		t.Fatalf("gift_awards = %v", awards)
	}
	if got := details["day_count"]; got != int64(2) {
		t.Fatalf("day_count = %v", got)
	}
	if got := details["now_time"]; got != at.Unix() {
		t.Fatalf("now_time = %v", got)
	}
	if got := details["start_time"]; got != start.Unix() {
		t.Fatalf("start_time = %v", got)
	}
	for missionID, want := range map[int64]int64{
		1001: 2,  // login days
		1002: 6,  // stamina purchases
		1003: 20, // small vending
		1005: 10, // Top Floor only
		2005: 1,  // finished March stages
		2004: 600020,
		3004: 3,    // Blue girls
		5003: 2500, // strongest hero force
		5004: 10,   // Sky Tower floor
		6002: 300,  // hero scrolls
		7005: 1,    // 5-star girls
	} {
		if row := findMission(t, details, missionID); row["count"] != want {
			t.Fatalf("mission %d = %#v, want count %d", missionID, row, want)
		}
	}
	if row := findMission(t, details, 6005); row["count"] != int64(15) {
		t.Fatalf("all-girl mission 6005 = %#v", row)
	}
	if row := findMission(t, details, 5005); row["count"] != int64(5) {
		t.Fatalf("3-star mission 5005 = %#v", row)
	}
	if row := findMission(t, details, 6004); row["count"] != int64(0) {
		t.Fatalf("uncleared campaign mission 6004 = %#v", row)
	}
	if row := findMission(t, details, 2003); row["count"] != int64(0) {
		t.Fatalf("unproduced medium vending mission 2003 = %#v", row)
	}
	if mission := findMission(t, details, 1003); mission["is_award"] != int64(0) {
		t.Fatalf("unclaimed mission 1003 = %#v", mission)
	}
	if row := findMission(t, details, 1001); row["is_award"] != int64(1) {
		t.Fatalf("claimed mission 1001 = %#v", row)
	}
}

// TestTypeProgressUsesProducerReads proves the medium vending counter, the
// seven-day login cap and the Top Floor domain filter.
func TestTypeProgressUsesProducerReads(t *testing.T) {
	start := time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)
	at := start.Add(24 * time.Hour)
	child := testChild(&testClaims{})
	child.Logins = testLogins{days: 9}
	child.Facts = domainCheckingFacts{
		testFacts: testFacts{values: map[string]int64{
			objectiveKindVendingMedium:       12,
			objective.PVPFightKind:           7,
			objective.MarchFinishedKind:      2,
			objective.ChampionStageClearKind: 5,
		}},
		gotDomains: new([]string),
	}
	details, err := child.ExactDetailsTx(context.Background(), testTx{}, identity.PlayerID(7), testOccurrence(start),
		appevents.DefinitionRecord{ActivityID: ActivityID, ContentRevision: "revision"}, at)
	if err != nil {
		t.Fatal(err)
	}
	if row := findMission(t, details, 2003); row["count"] != int64(12) {
		t.Fatalf("medium vending = %#v", row)
	}
	if row := findMission(t, details, 2005); row["count"] != int64(2) {
		t.Fatalf("march finished = %#v", row)
	}
	if row := findMission(t, details, 7001); row["count"] != int64(7) {
		t.Fatalf("login cap = %#v", row)
	}
	if row := findMission(t, details, 1005); row["count"] != int64(7) {
		t.Fatalf("top-floor PVP = %#v", row)
	}
	if got := *child.Facts.(domainCheckingFacts).gotDomains; !slices.Equal(got, topFloorDomains) {
		t.Fatalf("top floor domains = %v", got)
	}
}

func TestMissionClaimRefusals(t *testing.T) {
	start := time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)
	at := start.Add(24 * time.Hour)
	claims := &testClaims{}
	child := testChild(claims)
	scope := testMutationScope(t, claims, start, at)

	result, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: ActivityID, AwardID: 1, Choice: 1003, HasAward: true})
	if err != nil || len(result.Awards) == 0 {
		t.Fatalf("claim 1003 = %#v, %v", result, err)
	}
	if _, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: ActivityID, AwardID: 1, Choice: 1003, HasAward: true}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("duplicate claim = %v", err)
	}
	if _, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: ActivityID, AwardID: 1, Choice: 7001, HasAward: true}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("future-day claim = %v", err)
	}
	if _, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: ActivityID, AwardID: 1, Choice: 2003, HasAward: true}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("unreached claim = %v", err)
	}
	if _, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: ActivityID, AwardID: 3, Choice: 1003, HasAward: true}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("invalid award_id = %v", err)
	}
	if _, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: ActivityID, AwardID: 1, HasAward: true}); !errors.Is(err, appevents.ErrClaimMalformed) {
		t.Fatalf("missing sub_award_id = %v", err)
	}
}

func TestMilestoneClaimRefusals(t *testing.T) {
	start := time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)
	at := start.Add(24 * time.Hour)
	claims := &testClaims{}
	child := testChild(claims)
	scope := testMutationScope(t, claims, start, at)

	if _, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: ActivityID, AwardID: 2, Choice: 1, HasAward: true}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("unreached milestone = %v", err)
	}
	for _, missionID := range []int64{1001, 1003, 1004, 1005, 2001, 2002, 2004} {
		if _, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: ActivityID, AwardID: 1, Choice: int(missionID), HasAward: true}); err != nil {
			t.Fatalf("mission %d: %v", missionID, err)
		}
	}
	result, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: ActivityID, AwardID: 2, Choice: 1, HasAward: true})
	if err != nil || len(result.Awards) == 0 {
		t.Fatalf("milestone 1 = %#v, %v", result, err)
	}
	if _, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: ActivityID, AwardID: 2, Choice: 1, HasAward: true}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("duplicate milestone = %v", err)
	}
	if _, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: ActivityID, AwardID: 2, Choice: 2, HasAward: true}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("unreached second milestone = %v", err)
	}
}

func TestCatalogueAndModule(t *testing.T) {
	child := testChild(&testClaims{})
	modules, err := appevents.NewModules(append(appevents.CoreModules(), Module(child))...)
	if err != nil {
		t.Fatal(err)
	}
	archetype, served := modules.Served(ActivityID)
	if !served || archetype != events.ArchetypeMinigame {
		t.Fatalf("served = %v/%v", served, archetype)
	}
	if modules.Minigame(ActivityID) == nil || modules.Details(ActivityID) == nil {
		t.Fatal("module ports are not registered")
	}
	if err := child.CheckCatalogueTx(context.Background(), testTx{}, ActivityID, "revision"); err != nil {
		t.Fatal("catalogue", err)
	}
}
