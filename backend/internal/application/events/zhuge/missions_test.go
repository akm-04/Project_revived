package zhuge

import (
	"context"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/character"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/zhuge"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/objective"
	n "gxb.local/backend/v2/internal/domain/statinputs"
	rules "gxb.local/backend/v2/internal/domain/statrules"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type notebookFacts struct {
	sums        map[string]int64
	domainSums  map[string]int64
	maxima      map[string]int64
	sumCalls    []string
	domainCalls []string
	maxCalls    []string
	domains     []string
	from, to    time.Time
}

func (f *notebookFacts) SumFactDeltaTx(_ context.Context, _ tx.Queryer, _ identity.PlayerID, kind string, from, to time.Time) (int64, error) {
	f.sumCalls = append(f.sumCalls, kind)
	f.from, f.to = from, to
	return f.sums[kind], nil
}

func (f *notebookFacts) SumFactDeltaByDomainsTx(_ context.Context, _ tx.Queryer, _ identity.PlayerID, kind string, domains []string, from, to time.Time) (int64, error) {
	f.domainCalls = append(f.domainCalls, kind)
	f.domains = append([]string(nil), domains...)
	f.from, f.to = from, to
	return f.domainSums[kind], nil
}

func (f *notebookFacts) MaxFactValueTx(_ context.Context, _ tx.Queryer, _ identity.PlayerID, kind string, from, to time.Time) (int64, error) {
	f.maxCalls = append(f.maxCalls, kind)
	f.from, f.to = from, to
	return f.maxima[kind], nil
}

func (f *notebookFacts) CountFactsTx(context.Context, tx.Queryer, identity.PlayerID, string, time.Time, time.Time) (int64, error) {
	return 0, nil
}

type notebookSpends struct {
	values       map[string]int64
	resourceArgs []string
	from, to     time.Time
}

func (s *notebookSpends) SpendWindowTx(_ context.Context, _ tx.Queryer, _ identity.PlayerID, resource string, from, to time.Time) (int64, error) {
	s.resourceArgs = append(s.resourceArgs, resource)
	s.from, s.to = from, to
	return s.values[resource], nil
}

type notebookGains struct {
	values           map[string]int64
	resourceSums     map[string]int64
	resourceArgs     []string
	resourcesArg     []string
	resourceSetCalls int
	from, to         time.Time
}

func (g *notebookGains) GainWindowTx(_ context.Context, _ tx.Queryer, _ identity.PlayerID, resource string, from, to time.Time) (int64, error) {
	g.resourceArgs = append(g.resourceArgs, resource)
	g.from, g.to = from, to
	return g.values[resource], nil
}

func (g *notebookGains) GainResourcesWindowTx(_ context.Context, _ tx.Queryer, _ identity.PlayerID, resources []string, from, to time.Time) (int64, error) {
	g.resourceSetCalls++
	g.resourcesArg = append([]string(nil), resources...)
	g.from, g.to = from, to
	total := int64(0)
	for _, resource := range resources {
		total += g.resourceSums[resource]
	}
	return total, nil
}

func notebookFixture() (*notebookFacts, *notebookSpends, *notebookGains) {
	facts := &notebookFacts{
		sums: map[string]int64{
			objective.DailyQuestMedalKind: 120,
			"EQUIPMENT_ENCHANTED":         5,
			"CAMPAIGN_NORMAL_WIN":         1,
			"CAMPAIGN_SUPER_WIN":          2,
			"CAMPAIGN_TRIAL_WIN":          3,
			"CAMPAIGN_CHALLENGE_WIN":      4,
			objective.CampaignSweepKind:   5,
		},
		domainSums: map[string]int64{objective.PVPWinKind: 3},
		maxima:     map[string]int64{objective.ChampionStageClearKind: 10},
	}
	spends := &notebookSpends{values: map[string]int64{
		appevents.TemporalSpendResource("energy"): 300,
		appevents.ScalarSpendResource("crystal"):  200,
	}}
	gains := &notebookGains{
		values: map[string]int64{
			appevents.ScalarGainResource("mana"):     10000,
			appevents.TemporalGainResource("energy"): 240,
		},
		resourceSums: map[string]int64{appevents.ItemGainResource(41001): 40},
	}
	return facts, spends, gains
}

func TestNotebookMissionsReadFoundationLedgers(t *testing.T) {
	facts, spends, gains := notebookFixture()
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	occurrence := events.Occurrence{StartsAt: time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)}
	service := Service{Facts: facts, Spends: spends, Gains: gains, ScrollItemIDs: []int64{41001}}

	got, err := service.notebookMissions(context.Background(), nil, identity.PlayerID(7), &occurrence, "rev", at, nil)
	if err != nil {
		t.Fatal(err)
	}
	want := []int64{10000, 3, 15, 120, 5, 240, 300, 10, 200, 40}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("mission %d = %d, want %d (all %v)", index+1, got[index], want[index], got)
		}
	}
	wantFrom := occurrence.StartsAt
	wantTo := time.Date(2026, 12, 5, 21, 0, 0, 0, time.UTC)
	if !facts.from.Equal(wantFrom) || !facts.to.Equal(wantTo) {
		t.Fatalf("fact window = %v..%v, want %v..%v", facts.from, facts.to, wantFrom, wantTo)
	}
	if len(facts.domainCalls) != 1 || facts.domainCalls[0] != objective.PVPWinKind ||
		len(facts.domains) != 2 || facts.domains[0] != "top-floor" || facts.domains[1] != "one-on-one" {
		t.Fatalf("pvp domain read = %v %v", facts.domainCalls, facts.domains)
	}
	if len(facts.maxCalls) != 1 || facts.maxCalls[0] != objective.ChampionStageClearKind {
		t.Fatalf("champion read must be high-water, calls = %v", facts.maxCalls)
	}
	if len(gains.resourcesArg) != 1 || gains.resourcesArg[0] != appevents.ItemGainResource(41001) {
		t.Fatalf("scroll resources = %v", gains.resourcesArg)
	}
}

func TestNotebookMissionsKeepsStoredProgress(t *testing.T) {
	facts, spends, gains := notebookFixture()
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	occurrence := events.Occurrence{StartsAt: at.Add(-48 * time.Hour)}
	service := Service{Facts: facts, Spends: spends, Gains: gains, ScrollItemIDs: []int64{41001}}
	stored := make([]int64, d.NoteMissionRows)
	stored[0] = 50000
	stored[7] = 12

	got, err := service.notebookMissions(context.Background(), nil, identity.PlayerID(7), &occurrence, "rev", at, stored)
	if err != nil {
		t.Fatal(err)
	}
	if got[0] != 50000 {
		t.Fatalf("stored mana progress was lost: %d", got[0])
	}
	if got[7] != 12 {
		t.Fatalf("stored champion high-water was lost: %d", got[7])
	}
	wantFrom := time.Date(2026, 12, 4, 21, 0, 0, 0, time.UTC)
	if !facts.from.Equal(wantFrom) {
		t.Fatalf("window start = %v, want the game day start %v", facts.from, wantFrom)
	}
}

// notebookStore is the Details read the projection under test makes.
type notebookStore struct {
	state d.State
	found bool
}

func (s notebookStore) ReadZhugeStateTx(context.Context, tx.Queryer, identity.PlayerID, int64) (d.State, int64, bool, error) {
	return s.state, 0, s.found, nil
}

func (notebookStore) LockZhugeStateTx(_ context.Context, _ tx.Tx, _ identity.PlayerID, _ int64, state d.State, _ time.Time) (d.State, int64, error) {
	return state, 0, nil
}

func (notebookStore) SaveZhugeStateTx(context.Context, tx.Tx, identity.PlayerID, int64, d.State, int64, time.Time) error {
	return nil
}

func (notebookStore) PurgeZhugeSettledTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

func (notebookStore) ZhugeLadderTx(context.Context, tx.Queryer, int64, int) ([]d.LadderRow, error) {
	return nil, nil
}

type notebookContent struct{ catalog d.Catalog }

func (c notebookContent) ActiveRevision(context.Context, tx.Queryer) (string, error) {
	return "rev", nil
}

func (c notebookContent) EventZhugeCatalogTx(context.Context, tx.Queryer, string) (d.Catalog, error) {
	return c.catalog, nil
}

func (notebookContent) StatCatalogTx(context.Context, tx.Queryer, string) (rules.Catalog, error) {
	return rules.Catalog{}, nil
}

func (notebookContent) StatInputCatalogTx(context.Context, tx.Queryer, string) (n.Catalog, error) {
	return n.Catalog{}, nil
}

func (notebookContent) HeroPieceMappingsTx(context.Context, tx.Queryer, string) ([]character.HeroPieceMapping, error) {
	return nil, nil
}

func (notebookContent) HeroKindsTx(context.Context, tx.Queryer, string, []int64) (map[int64]character.HeroKind, error) {
	return nil, nil
}

type notebookQueryer struct{}

func (notebookQueryer) QueryRow(context.Context, string, ...any) tx.Row { return notebookRow{} }

type notebookRow struct{}

func (notebookRow) Scan(...any) error { return nil }

func TestDetailsProjectLiveNotebookMissions(t *testing.T) {
	facts, spends, gains := notebookFixture()
	at := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	catalog := d.Catalog{Misc: map[string]string{"zhuge_teleport_hp": "10000000"}}
	details := Details{
		Store: notebookStore{}, Content: notebookContent{catalog: catalog},
		Facts: facts, Spends: spends, Gains: gains, ScrollItemIDs: []int64{41001},
	}
	occurrence := events.Occurrence{ID: 9, StartsAt: at.Add(-time.Hour)}

	body, err := details.DetailsTx(context.Background(), notebookQueryer{}, identity.PlayerID(7), occurrence, at)
	if err != nil {
		t.Fatal(err)
	}
	base, ok := body["base_info"].(map[string]any)
	if !ok {
		t.Fatalf("base_info = %#v", body["base_info"])
	}
	missions, ok := base["missions"].([]any)
	if !ok || len(missions) != d.NoteMissionRows {
		t.Fatalf("missions = %#v", base["missions"])
	}
	if missions[0] != int64(10000) || missions[8] != int64(200) {
		t.Fatalf("missions = %v", missions)
	}
}

func TestNotebookWindowTurnsAtFiveGMT8(t *testing.T) {
	gmt8 := time.FixedZone("GMT+8", 8*3600)
	before := time.Date(2026, 12, 5, 4, 59, 59, 0, gmt8)
	after := time.Date(2026, 12, 5, 5, 0, 0, 0, gmt8)

	fromBefore, toBefore := notebookWindow(events.Occurrence{}, before)
	fromAfter, toAfter := notebookWindow(events.Occurrence{}, after)
	if !fromAfter.Equal(fromBefore.Add(24*time.Hour)) || !toAfter.Equal(toBefore.Add(24*time.Hour)) {
		t.Fatalf("the notebook window did not turn at 05:00 GMT+8: %v..%v then %v..%v", fromBefore, toBefore, fromAfter, toAfter)
	}
	if !fromAfter.Equal(after.UTC()) {
		t.Fatalf("the new window starts at %v, want %v", fromAfter, after.UTC())
	}
}
