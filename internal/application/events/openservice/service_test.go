package openservice

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appgeneration "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/eventopenservice"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type testCatalog struct {
	rows []eventopenservice.Row
}

func (c testCatalog) EventOpenServiceCatalogTx(context.Context, tx.Queryer, string) (eventopenservice.Catalog, error) {
	return eventopenservice.Catalog{SchemaVersion: 1, ContractID: eventopenservice.ContractID, ActivityID: eventopenservice.ActivityID, Rows: c.rows}, nil
}
func (testCatalog) ActiveRevision(context.Context, tx.Queryer) (string, error) {
	return "revision", nil
}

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

type testCharges struct{ amount int64 }

func (c testCharges) PlayerChargeTx(context.Context, tx.Queryer, identity.PlayerID, time.Time, time.Time) (int64, error) {
	return c.amount, nil
}
func (testCharges) ServerChargeTx(context.Context, tx.Queryer, identity.LogicalServerID, time.Time, time.Time) (int64, error) {
	return 0, nil
}
func (testCharges) PlayerChargedTx(context.Context, tx.Queryer, identity.PlayerID, time.Time, time.Time) (bool, error) {
	return false, nil
}
func (testCharges) LifetimeChargeTx(context.Context, tx.Queryer, identity.PlayerID) (int64, bool, error) {
	return 0, false, nil
}

type testFacts struct{ values map[string]int64 }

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

type testLevel struct{ level int64 }

func (l testLevel) PlayerLevelTx(context.Context, tx.Queryer, identity.PlayerID) (int64, bool, error) {
	return l.level, true, nil
}

type testCampaigns struct{ cleared map[int64]bool }

func (c testCampaigns) CampaignFirstClearCommittedTx(_ context.Context, _ tx.Queryer, _ identity.PlayerID, node int64) (bool, error) {
	return c.cleared[node], nil
}

type testStars struct{ stars int64 }

func (s testStars) MainChainStarsTx(context.Context, tx.Queryer, identity.PlayerID, string) (int64, error) {
	return s.stars, nil
}

type testTrophies struct{ count int64 }

func (t testTrophies) TrophyCountForEventTx(context.Context, tx.Queryer, identity.PlayerID, string) (int64, error) {
	return t.count, nil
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

func testRowID(day, label, sequence int64) int64 { return day*1000 + label*100 + sequence }

func testCatalogue() []eventopenservice.Row {
	lines := []eventopenservice.RewardLine{{Kind: eventopenservice.KindItem, ItemID: 50001001, Amount: 1}}
	var rows []eventopenservice.Row
	placements := map[int64][2]int64{2: {1, 2}, 3: {1, 3}, 4: {2, 2}, 5: {2, 3}, 6: {3, 2}, 7: {3, 3}, 8: {4, 3}, 9: {5, 2}, 10: {5, 3}, 11: {6, 2}, 12: {6, 3}, 13: {7, 2}, 14: {7, 3}, 15: {4, 2}}
	for day := int64(1); day <= 7; day++ {
		rows = append(rows, eventopenservice.Row{ID: testRowID(day, 1, 1), Type: 1, Condition: day * 100, Day: day, StartDay: 1, EndDay: 7, GiftID: 1, Lines: lines})
		for kind, place := range placements {
			if place[0] != day {
				continue
			}
			for sequence := int64(1); sequence <= 7; sequence++ {
				rows = append(rows, eventopenservice.Row{ID: testRowID(day, place[1], sequence), Type: kind, Condition: sequence, Day: day, StartDay: 1, EndDay: 7, GiftID: 1, Lines: lines})
			}
		}
	}
	return rows
}

func testChild(claims *testClaims) Child {
	return Child{
		Claims: claims, Content: testCatalog{rows: testCatalogue()},
		Entitlements: appevents.Entitlements{Claims: claims, Grant: appevents.ChoiceGrant{Grants: testGrant{}}},
		Charges:      testCharges{amount: 300}, Facts: testFacts{values: map[string]int64{objectiveKindVendingJuice: 3}},
		Levels: testLevel{level: 10}, Campaigns: testCampaigns{cleared: map[int64]bool{1: true}},
		Stars: testStars{stars: 30}, Trophies: testTrophies{count: 0},
	}
}

func testOccurrence(start time.Time) events.Occurrence {
	end := start.Add(7 * 24 * time.Hour)
	return events.Occurrence{ID: 9001, ActivityID: eventopenservice.ActivityID, StartsAt: start, EndsAt: &end}
}

func testDefinition() appevents.DefinitionRecord {
	return appevents.DefinitionRecord{ActivityID: eventopenservice.ActivityID, ContentRevision: "revision"}
}

func idsOf(details map[string]any, key string) []int64 {
	raw, ok := details[key].([]string)
	if !ok {
		return nil
	}
	out := make([]int64, 0, len(raw))
	for _, s := range raw {
		v, err := strconv.ParseInt(s, 10, 64)
		if err == nil {
			out = append(out, v)
		}
	}
	return out
}

func TestDayCount(t *testing.T) {
	start := time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)
	if got := DayCount(start, start.Add(2*time.Hour)); got != 1 {
		t.Fatalf("same day = %d", got)
	}
	if got := DayCount(start, start.Add(24*time.Hour)); got != 2 {
		t.Fatalf("next day = %d", got)
	}
	if got := DayCount(start, start.Add(30*24*time.Hour)); got != 7 {
		t.Fatalf("clamp = %d", got)
	}
}

func TestDetailsPartition(t *testing.T) {
	start := time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)
	at := start.Add(2 * 24 * time.Hour)
	child := testChild(&testClaims{})
	details, err := child.ExactDetailsTx(context.Background(), testTx{}, identity.PlayerID(7), testOccurrence(start), testDefinition(), at)
	if err != nil {
		t.Fatal(err)
	}
	if got := details["day_count"]; got != int64(3) {
		t.Fatalf("day_count = %v", got)
	}
	if got := details["server_time"]; got != at.Unix() {
		t.Fatalf("server_time = %v", got)
	}
	done := map[int64]bool{}
	for _, id := range idsOf(details, "done_ids") {
		done[id] = true
	}
	for _, want := range []int64{1101, 2101, 3101, 1201, 1301, 1302, 1303} {
		if !done[want] {
			t.Fatalf("task %d is not done: %v", want, done)
		}
	}
	if done[4101] || done[7201] {
		t.Fatalf("locked or incomplete task is done: %v", done)
	}
	undo := map[int64]int64{}
	for _, raw := range details["undo_details"].([]map[string]any) {
		undo[raw["id"].(int64)] = raw["count"].(int64)
	}
	if undo[4101] != 300 || undo[7201] != 10 {
		t.Fatalf("undo details = %v", undo)
	}
	if got := idsOf(details, "got_ids"); len(got) != 0 {
		t.Fatalf("got_ids = %v", got)
	}
}

func TestClaimReplayAndRefusal(t *testing.T) {
	start := time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)
	at := start.Add(2 * 24 * time.Hour)
	claims := &testClaims{}
	child := testChild(claims)
	op := operation.Context{ID: ids.UUID{1}, StartedAt: at}
	timed, err := appgeneration.NewTimedOperation(op, at)
	if err != nil {
		t.Fatal(err)
	}
	scope := appevents.MutationScope{
		Tx: testTx{}, Actor: identity.ActorContext{PlayerID: 7}, TimedOperation: timed,
		Occurrence: testOccurrence(start), Definition: testDefinition(), ContentRevision: "revision", GrantOperation: op,
	}
	result, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: eventopenservice.ActivityID, AwardID: 1101, HasAward: true})
	if err != nil || len(result.Awards) == 0 {
		t.Fatalf("claim 1101 = %#v, %v", result, err)
	}
	if _, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: eventopenservice.ActivityID, AwardID: 1101, HasAward: true}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("second claim = %v", err)
	}
	if _, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: eventopenservice.ActivityID, AwardID: 4101, HasAward: true}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("locked claim = %v", err)
	}
	if _, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: eventopenservice.ActivityID, AwardID: 1202, HasAward: true}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("unmet claim = %v", err)
	}
	if _, err := child.ClaimRewardTx(context.Background(), scope, appevents.RewardRequest{ActivityID: eventopenservice.ActivityID, AwardID: 9999, HasAward: true}); !errors.Is(err, appevents.ErrClaimRejected) {
		t.Fatalf("unknown claim = %v", err)
	}
}

func TestType12SumsWinsAndSweeps(t *testing.T) {
	start := time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)
	at := start.Add(5 * 24 * time.Hour)
	child := testChild(&testClaims{})
	child.Facts = testFacts{values: map[string]int64{objectiveKindCampaignNormalWin: 6, objective.CampaignSweepKind: 5}}
	scope := readScope{ctx: context.Background(), q: testTx{}, player: 7, occurrence: testOccurrence(start), revision: "revision", at: at}
	progress, err := child.typeProgress(scope)
	if err != nil {
		t.Fatal(err)
	}
	if progress[12] != 11 {
		t.Fatalf("type 12 = %d, want 11", progress[12])
	}
}

func TestModuleRegistersMinigameChild(t *testing.T) {
	child := testChild(&testClaims{})
	modules, err := appevents.NewModules(append(appevents.CoreModules(), Module(child))...)
	if err != nil {
		t.Fatal(err)
	}
	archetype, served := modules.Served(eventopenservice.ActivityID)
	if !served || archetype != events.ArchetypeMinigame {
		t.Fatalf("served = %v/%v", served, archetype)
	}
	if modules.Minigame(eventopenservice.ActivityID) == nil || modules.Details(eventopenservice.ActivityID) == nil {
		t.Fatal("module ports are not registered")
	}
	start := time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)
	if err := child.SettleMinigameTx(context.Background(), testTx{}, testOccurrence(start), start); err != nil {
		t.Fatal("settle", err)
	}
	if purged, err := child.PurgeMinigameTx(context.Background(), testTx{}, start, 100); err != nil || purged != 0 {
		t.Fatalf("purge = %d, %v", purged, err)
	}
}
