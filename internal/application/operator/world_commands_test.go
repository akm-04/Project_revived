package operator

import (
	"context"
	"errors"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/guildcore"
	"gxb.local/backend/v2/internal/application/guildview"
	"gxb.local/backend/v2/internal/domain/adventure"
	"gxb.local/backend/v2/internal/domain/identity"
	d "gxb.local/backend/v2/internal/domain/worldboss"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func commandOperation() (tx.Scope, error) {
	id, err := ids.NewUUID()
	if err != nil {
		return tx.Scope{}, err
	}
	return tx.Scope{Tx: inventoryTx{}, Operation: operation.Context{ID: id, StartedAt: time.Unix(1_800_000_000, 0).UTC()}}, nil
}

type fakeGuildPoints struct {
	result guildcore.ActivityPointsResult
	err    error
	gotID  int64
	gotPts int64
	gotExp *int64
	calls  int
}

func (fake *fakeGuildPoints) SetActivityPointsTx(_ context.Context, _ tx.Tx, guildID, points int64, expected *int64, _ time.Time, _ ids.UUID) (guildcore.ActivityPointsResult, error) {
	fake.calls++
	fake.gotID, fake.gotPts, fake.gotExp = guildID, points, expected
	return fake.result, fake.err
}

func TestGuildSetPointsHandlerCallsTheOwner(t *testing.T) {
	setter := &fakeGuildPoints{result: guildcore.ActivityPointsResult{GuildID: 7, Points: 500, PreviousPoints: 100, Revision: 4}}
	revision := int64(3)
	scope, _ := commandOperation()
	result, err := GuildSetPointsHandler(setter)(context.Background(), scope, Command{Envelope: Envelope{ExpectedRevision: &revision}, Payload: []byte(`{"guild_id":7,"points":500}`)})
	if err != nil {
		t.Fatal(err)
	}
	if setter.calls != 1 || setter.gotID != 7 || setter.gotPts != 500 || setter.gotExp == nil || *setter.gotExp != 3 {
		t.Fatalf("owner saw %+v", setter)
	}
	if got, ok := result.(guildcore.ActivityPointsResult); !ok || got.Points != 500 {
		t.Fatalf("result %#v", result)
	}
}

func TestGuildSetPointsHandlerMapsRefusals(t *testing.T) {
	scope, _ := commandOperation()
	cases := []struct {
		err  error
		code string
	}{
		{guildcore.ErrGuildNotFound, CodeGuildNotFound},
		{guildcore.ErrGuildRetired, CodeGuildRetired},
		{guildcore.ErrActivityPointsOutOfRange, CodeGuildPointsRange},
		{guildcore.ErrActivityPointsBelowUnfolded, CodeGuildPointsBelowEarned},
		{&guildcore.StaleActivityPointsError{Current: 9}, CodeRevisionStale},
	}
	for _, item := range cases {
		_, err := GuildSetPointsHandler(&fakeGuildPoints{err: item.err})(context.Background(), scope, Command{Payload: []byte(`{"guild_id":7,"points":500}`)})
		var refusal *Refusal
		if !errors.As(err, &refusal) || refusal.Code != item.code {
			t.Fatalf("%v mapped to %v", item.err, err)
		}
	}
}

type fakeAdventure struct {
	active   map[int64]struct{}
	inserted []adventure.Occurrence
	woken    identity.PlayerID
}

func (fake *fakeAdventure) ActiveTypesTx(context.Context, tx.Queryer, identity.PlayerID, time.Time) (map[int64]struct{}, error) {
	return fake.active, nil
}

func (fake *fakeAdventure) InsertOccurrenceTx(_ context.Context, _ tx.Tx, occurrence adventure.Occurrence) (bool, error) {
	fake.inserted = append(fake.inserted, occurrence)
	return true, nil
}

func (fake *fakeAdventure) WakeAdventureNotice(_ context.Context, _ tx.Execer, player identity.PlayerID) error {
	fake.woken = player
	return nil
}

func TestAdventureTriggerHandlerForcesOneOccurrence(t *testing.T) {
	fake := &fakeAdventure{active: map[int64]struct{}{adventure.EventDefense: {}}}
	scope, _ := commandOperation()
	_, err := AdventureTriggerHandler(fake, fake)(context.Background(), scope, Command{Payload: []byte(`{"player_id":100007,"adventure_id":10003}`)})
	if err != nil {
		t.Fatal(err)
	}
	if len(fake.inserted) != 1 || fake.inserted[0].EventType != adventure.EventShop || fake.inserted[0].PlayerID != 100007 || fake.woken != 100007 {
		t.Fatalf("inserted %+v woken %d", fake.inserted, fake.woken)
	}
}

func TestAdventureTriggerHandlerChoosesAnIdleEvent(t *testing.T) {
	fake := &fakeAdventure{active: map[int64]struct{}{adventure.EventDefense: {}, adventure.EventFavor: {}, adventure.EventShop: {}, adventure.EventBattle: {}, adventure.EventSummon: {}}}
	scope, _ := commandOperation()
	if _, err := AdventureTriggerHandler(fake, nil)(context.Background(), scope, Command{Payload: []byte(`{"player_id":100007}`)}); err != nil {
		t.Fatal(err)
	}
	if len(fake.inserted) != 1 || fake.inserted[0].EventType != adventure.EventIllusion {
		t.Fatalf("inserted %+v", fake.inserted)
	}
}

func TestAdventureTriggerHandlerRefuses(t *testing.T) {
	scope, _ := commandOperation()
	cases := []struct {
		payload string
		active  map[int64]struct{}
		code    string
	}{
		{`{"player_id":100007,"adventure_id":99}`, nil, CodeAdventureUnknown},
		{`{"player_id":100007,"adventure_id":10002}`, nil, CodeAdventureFavor},
		{`{"player_id":100007,"adventure_id":10003}`, map[int64]struct{}{adventure.EventShop: {}}, CodeAdventureActive},
	}
	for _, item := range cases {
		_, err := AdventureTriggerHandler(&fakeAdventure{active: item.active}, nil)(context.Background(), scope, Command{Payload: []byte(item.payload)})
		var refusal *Refusal
		if !errors.As(err, &refusal) || refusal.Code != item.code {
			t.Fatalf("%s mapped to %v", item.payload, err)
		}
	}
}

type fakeWorldBossCycles struct {
	servers []int64
	mode    string
	bossIDs []int64
	changes []d.CycleChange
	err     error
}

func (fake *fakeWorldBossCycles) SetCycleTx(_ context.Context, _ tx.Tx, servers []int64, mode string, bossIDs []int64, _ time.Time) ([]d.CycleChange, error) {
	fake.servers, fake.mode, fake.bossIDs = servers, mode, bossIDs
	return fake.changes, fake.err
}

func TestWorldBossSetCycleHandlerExpandsAllServers(t *testing.T) {
	setter := &fakeWorldBossCycles{changes: []d.CycleChange{{ServerID: 1, CurrentBoss: 10012}}}
	scope, _ := commandOperation()
	_, err := WorldBossSetCycleHandler(setter, fakeServerDirectory{servers: []OperatorServer{{ServerID: 2}, {ServerID: 1}}})(context.Background(), scope, Command{Payload: []byte(`{"all":true,"mode":"current_boss","boss_ids":[10012]}`)})
	if err != nil {
		t.Fatal(err)
	}
	if len(setter.servers) != 2 || setter.servers[0] != 1 || setter.servers[1] != 2 || setter.mode != "current_boss" {
		t.Fatalf("owner saw %+v", setter)
	}
}

func TestWorldBossSetCycleHandlerValidatesMode(t *testing.T) {
	scope, _ := commandOperation()
	cases := []string{
		`{"server":1,"mode":"fixed_cycle","boss_ids":[]}`,
		`{"server":1,"mode":"current_boss","boss_ids":[10011,10012]}`,
		`{"server":1,"mode":"default","boss_ids":[10011]}`,
		`{"all":true,"server":1,"mode":"default"}`,
	}
	for _, payload := range cases {
		_, err := WorldBossSetCycleHandler(&fakeWorldBossCycles{}, fakeServerDirectory{})(context.Background(), scope, Command{Payload: []byte(payload)})
		var refusal *Refusal
		if !errors.As(err, &refusal) || refusal.Code != CodePayloadInvalid {
			t.Fatalf("%s mapped to %v", payload, err)
		}
	}
}

type fakeGuildDirectory struct {
	rows   []guildview.OperatorGuildRow
	total  int64
	offset int
	limit  int
	search string
	server int64
}

func (fake *fakeGuildDirectory) OperatorGuildPageTx(_ context.Context, _ tx.Queryer, server identity.LogicalServerID, search string, offset, limit int) ([]guildview.OperatorGuildRow, int64, error) {
	fake.server, fake.search, fake.offset, fake.limit = int64(server), search, offset, limit
	return fake.rows, fake.total, nil
}

func TestGuildListServiceReadsOnePageAndJoinsLeaderNames(t *testing.T) {
	directory := &fakeGuildDirectory{total: 230, rows: []guildview.OperatorGuildRow{{GuildID: 1, Name: "Alpha", Level: 32, Members: 4, Leader: 100001, ActivityPoints: 700}}}
	names := &fakePlayerNames{names: map[int64]string{100001: "Leader"}}
	service := GuildListService{Runner: tx.Runner{DB: inventoryRunner{}}, Operations: operationForInventoryTest(), Guilds: directory, Names: names}
	page, err := service.List(context.Background(), 1, "alp", 3)
	if err != nil {
		t.Fatal(err)
	}
	if directory.server != 1 || directory.search != "alp" || directory.offset != 200 || directory.limit != GuildListPageSize {
		t.Fatalf("owner saw %+v", directory)
	}
	if page.Total != 230 || page.Page != 3 || len(page.Guilds) != 1 || page.Guilds[0].LeaderName != "Leader" || page.Guilds[0].ActivityPoints != 700 {
		t.Fatalf("page %+v", page)
	}
}
