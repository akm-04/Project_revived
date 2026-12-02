//go:build postgres

package playerdisplay_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	cb "gxb.local/backend/v2/internal/application/combat"
	appzhuge "gxb.local/backend/v2/internal/application/events/zhuge"
	il "gxb.local/backend/v2/internal/application/illusion"
	oc "gxb.local/backend/v2/internal/application/occult"
	cd "gxb.local/backend/v2/internal/domain/combat"
	dzhuge "gxb.local/backend/v2/internal/domain/events/zhuge"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	di "gxb.local/backend/v2/internal/domain/illusion"
	doc "gxb.local/backend/v2/internal/domain/occult"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
)

func deferredNativeJob(mode cd.ModeKey) cd.ClientJob {
	return cd.ClientJob{
		AttemptID:         ids.UUID{1},
		Mode:              string(mode),
		EngineABI:         "GXB_CLIENT_ENGINE_V1",
		CorpusID:          "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		TransformID:       "resolver-input/v1",
		SnapshotHash:      "1123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		PreparedInputHash: "2123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef",
		StreamPolicy:      cd.ClientEntropyPolicyVersion,
		Seed:              [6]uint32{1, 2, 3, 4, 5, 6},
		Deadline:          time.Unix(1_800_000_000, 0).UTC(),
	}
}

func assertNativeDeferral(t *testing.T, err error, mode cd.ModeKey) {
	t.Helper()
	if !errors.Is(err, cd.ErrClientBattleRequired) {
		t.Fatalf("deferral lost: %v", err)
	}
	var carried *cd.ClientBattleRequiredError
	if !errors.As(err, &carried) || len(carried.Jobs) != 1 || carried.Jobs[0] != deferredNativeJob(mode) {
		t.Fatalf("deferral jobs lost: %+v", carried)
	}
}

type deferredIllusionCombat struct{ il.Combat }

func (deferredIllusionCombat) Resolve(context.Context, operation.Context, ids.UUID) (cb.Resolved, error) {
	return cb.Resolved{}, fmt.Errorf("illusion: %w", &cd.ClientBattleRequiredError{Jobs: []cd.ClientJob{deferredNativeJob(cd.ModeIllusionTeam)}})
}

// ResolveForClientBattle is the room start's request path (T0097); the fixture
// returns the same deferral so this test keeps proving preservation, not the
// gate.
func (deferredIllusionCombat) ResolveForClientBattle(context.Context, operation.Context, ids.UUID, cb.ClientBattleDecision) (cb.Resolved, error) {
	return cb.Resolved{}, fmt.Errorf("illusion: %w", &cd.ClientBattleRequiredError{Jobs: []cd.ClientJob{deferredNativeJob(cd.ModeIllusionTeam)}})
}

// TestT0064IllusionTeamPreservesClientBattleDeferral drives the real 1358 flow
// with a Combat port that returns the typed deferral: the error reaches the
// service boundary unchanged and the staged attempt is neither closed nor
// settled.
func TestT0064IllusionTeamPreservesClientBattleDeferral(t *testing.T) {
	p := pool(t)
	server := rankingServer(t, p)
	clock := illusionTime(t)
	s := illusionService(t, p, clock, illusionPrivileges{level: 3}, illusionGuildSource{})
	s.Combat = deferredIllusionCombat{s.Combat}
	a, _ := illusionTeamOwner(t, p, server, 10001002)
	b, _ := illusionTeamOwner(t, p, server, 10001003, 10001004)
	c, _ := illusionTeamOwner(t, p, server, 10001005, 10001006)
	revision := installed(t, p)
	definition, err := (contentstore.Store{Queryer: p}).PetAcquisitionTx(ctx, p, revision, 10010001)
	if err != nil {
		t.Fatal(err)
	}
	grantGenuine(t, p, a, revision, "illusion master pet", []grant.Line{
		{Kind: grant.StackItem, ItemID: definition.EggItemID, Amount: 1},
		{Kind: grant.ScalarCurrency, ResourceKey: "crystal", Amount: 10000}})
	pets := genuinePetService(p)
	ricky := must(pets.Summon(ctx, a, 10010001, op()))(t, "pet summon")
	must(pets.CleanCD(ctx, a, ricky.PetID, op()))(t, "pet hatch")

	created, err := s.CreateRoom(ctx, a, op())
	if err != nil {
		t.Fatal("create room", err)
	}
	roomID := illusionRoomID(t, created)
	for _, member := range []identity.ActorContext{b, c} {
		if _, err = s.EnterRoom(ctx, member, roomID, op()); err != nil {
			t.Fatal("join", err)
		}
	}
	if _, err = s.Prepare(ctx, a, op()); err != nil {
		t.Fatal("master 1351", err)
	}
	for _, step := range []struct {
		actor identity.ActorContext
		pick  il.PartnerRequest
	}{
		{a, il.PartnerRequest{Heroes: []int64{}, PetID: 10010001}},
		{a, il.PartnerRequest{Heroes: []int64{10001002}, PetID: 10010001}},
		{b, il.PartnerRequest{Heroes: []int64{10001003, 10001004}}},
		{c, il.PartnerRequest{Heroes: []int64{10001005, 10001006}}},
	} {
		if _, err = s.SetPartner(ctx, step.actor, step.pick, op()); err != nil {
			t.Fatal("pick", err)
		}
	}
	for _, member := range []identity.ActorContext{a, b, c} {
		if _, err = s.Ready(ctx, member, op()); err != nil {
			t.Fatal("1357", err)
		}
	}

	if _, err = s.StartTeam(ctx, a, op()); !errors.Is(err, cd.ErrClientBattleRequired) {
		t.Fatalf("deferral lost: %v", err)
	}
	assertNativeDeferral(t, err, cd.ModeIllusionTeam)
	if errors.Is(err, cd.ErrResolverPermanent) || errors.Is(err, di.ErrUnavailable) {
		t.Fatalf("deferral classified as %v", err)
	}
	locator := fmt.Sprintf("room:%d", roomID)
	if terminal := scalar(t, p, "SELECT count(*) FROM combat_attempts WHERE domain_kind='ILLUSION' AND domain_locator=$1 AND state='TERMINAL'", locator); terminal != 0 {
		t.Fatalf("closed attempts %d", terminal)
	}
	if state := illusionRoomState(t, p, roomID); state.AttemptID == "" {
		t.Fatal("room lost its live attempt")
	}
	if _, err = s.StartTeam(ctx, a, op()); !errors.Is(err, cd.ErrClientBattleRequired) {
		t.Fatalf("a re-send created a new outcome: %v", err)
	}
	if attempts := scalar(t, p, "SELECT count(*) FROM combat_attempts WHERE domain_kind='ILLUSION' AND domain_locator=$1", locator); attempts != 1 {
		t.Fatalf("attempts after the re-send %d", attempts)
	}
}

type deferredOccultCombat struct{ oc.Combat }

func (deferredOccultCombat) Resolve(context.Context, operation.Context, ids.UUID) (cb.Resolved, error) {
	return cb.Resolved{}, fmt.Errorf("occult: %w", &cd.ClientBattleRequiredError{Jobs: []cd.ClientJob{deferredNativeJob(cd.ModeOccultTeam)}})
}

// ResolveForClientBattle is the team start's request path (T0097); same
// deferral, so this test keeps proving preservation, not the gate.
func (deferredOccultCombat) ResolveForClientBattle(context.Context, operation.Context, ids.UUID, cb.ClientBattleDecision) (cb.Resolved, error) {
	return cb.Resolved{}, fmt.Errorf("occult: %w", &cd.ClientBattleRequiredError{Jobs: []cd.ClientJob{deferredNativeJob(cd.ModeOccultTeam)}})
}

// TestT0064OccultTeamPreservesClientBattleDeferral drives the real 2377 flow
// with a Combat port that returns the typed deferral: the error reaches the
// service boundary unchanged and the staged attempt is neither closed nor
// settled.
func TestT0064OccultTeamPreservesClientBattleDeferral(t *testing.T) {
	p := pool(t)
	server := rankingServer(t, p)
	a, aPicks := occultTeamOwner(t, p, server, 2, 10001002)
	b, bPicks := occultTeamOwner(t, p, server, 2, 10001003)
	c, cPicks := occultTeamOwner(t, p, server, 2, 10001004)
	clock := &leagueClock{at: time.Now().UTC().Add(time.Minute)}
	s := occultMode(t, p, clock)
	s.Combat = deferredOccultCombat{s.Combat}

	created, err := s.CreateTeam(ctx, a, 2, op())
	if err != nil {
		t.Fatal(err)
	}
	roomID := occultRoomID(t, created)
	for _, member := range []identity.ActorContext{b, c} {
		if _, err = s.JoinRoom(ctx, member, roomID, op()); err != nil {
			t.Fatal("join", err)
		}
	}
	if _, err = s.StartChallenge(ctx, a, op()); err != nil {
		t.Fatal("challenge", err)
	}
	if _, err = s.TeamInvite(ctx, a, 20002, 1, op()); err != nil {
		t.Fatal("invite fight", err)
	}
	for _, member := range []identity.ActorContext{b, c} {
		if _, err = s.TeamAccept(ctx, member, 20002, 1, true, op()); err != nil {
			t.Fatal("accept", err)
		}
	}
	for _, entry := range []struct {
		actor identity.ActorContext
		pick  int64
	}{{a, aPicks[0]}, {b, bPicks[0]}, {c, cPicks[0]}} {
		if _, err = s.TeamSelect(ctx, entry.actor, oc.FormationRequest{CampaignID: 20002, SubID: 1, PartnerID: entry.pick, Position: 1}, op()); err != nil {
			t.Fatalf("select player %d hero %d: %v", entry.actor.PlayerID, entry.pick, err)
		}
	}
	for _, member := range []identity.ActorContext{a, b, c} {
		if _, err = s.TeamPrepare(ctx, member, 20002, 1, op()); err != nil {
			t.Fatal("prepare", err)
		}
	}

	if _, err = s.StartTeamFight(ctx, a, 20002, 1, op()); !errors.Is(err, cd.ErrClientBattleRequired) {
		t.Fatalf("deferral lost: %v", err)
	}
	assertNativeDeferral(t, err, cd.ModeOccultTeam)
	if errors.Is(err, cd.ErrResolverPermanent) || errors.Is(err, doc.ErrUnavailable) {
		t.Fatalf("deferral classified as %v", err)
	}
	locator := fmt.Sprintf("room:%d", roomID)
	if terminal := scalar(t, p, "SELECT count(*) FROM combat_attempts WHERE domain_kind='OCCULT' AND domain_locator=$1 AND state='TERMINAL'", locator); terminal != 0 {
		t.Fatalf("closed attempts %d", terminal)
	}
	if state := occultRoomState(t, p, roomID); state.Team == nil || state.Team.AttemptID == "" {
		t.Fatal("stage lost its live attempt")
	}
	if _, err = s.StartTeamFight(ctx, a, 20002, 1, op()); !errors.Is(err, cd.ErrClientBattleRequired) {
		t.Fatalf("a re-send created a new outcome: %v", err)
	}
	if attempts := scalar(t, p, "SELECT count(*) FROM combat_attempts WHERE domain_kind='OCCULT' AND domain_locator=$1", locator); attempts != 1 {
		t.Fatalf("attempts after the re-send %d", attempts)
	}
}

type deferredZhugeCombat struct{ appzhuge.CombatPort }

func (deferredZhugeCombat) Resolve(context.Context, operation.Context, ids.UUID) (cb.Resolved, error) {
	return cb.Resolved{}, fmt.Errorf("zhuge: %w", &cd.ClientBattleRequiredError{Jobs: []cd.ClientJob{deferredNativeJob(cd.ModeZhugeEnemy)}})
}

// ResolveForClientBattle answers the request path's explicit decision with the
// same typed deferral, so this fixture proves preservation, not the gate.
func (deferredZhugeCombat) ResolveForClientBattle(context.Context, operation.Context, ids.UUID, cb.ClientBattleDecision) (cb.Resolved, error) {
	return cb.Resolved{}, fmt.Errorf("zhuge: %w", &cd.ClientBattleRequiredError{Jobs: []cd.ClientJob{deferredNativeJob(cd.ModeZhugeEnemy)}})
}

// TestT0064ZhugeBattlePreservesClientBattleDeferral drives the real 2198 type 7
// flow with a Combat port that returns the typed deferral: the error reaches
// the service boundary unchanged and the staged attempt is neither closed nor
// settled.
func TestT0064ZhugeBattlePreservesClientBattleDeferral(t *testing.T) {
	p := pool(t)
	revision := zhugeActiveBundle(t, p)
	service, claims, modules := zhugeNativeDependencies(t, p)
	service.Combat = deferredZhugeCombat{CombatPort: combatService(t, p)}
	service.BattleCounts = libraryService(p, p)
	occurrence := zhugeNativeOccurrence(t, p, zhugeNativeServer, modules)
	a := bornActorOn(t, p, zhugeNativeServer)
	zhugeNativeLevel(t, p, a)
	bornHero(t, p, a, revision, 10001008, 10001008)
	fixture := zhugeNativeFixtureFor(t, p, a, service, claims, modules)
	catalog := zhugeCatalog(t)
	var cell, eventID, dialogID int64
	for attempt := 0; attempt < 12 && cell == 0; attempt++ {
		requireZhugeReply(t, 2182, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2182, map[string]any{})))
		requireZhugeReply(t, 2176, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2176, map[string]any{"partner_ids": "10001008"})))
		state := zhugeStoredState(t, p, a, occurrence)
		cell, eventID, dialogID = zhugeBattleCell(t, state, catalog)
		if cell == 0 {
			continue
		}
		requireZhugeReply(t, 2181, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2181, map[string]any{"index": cell})))
	}
	if cell == 0 {
		t.Fatal("twelve generated maps carried no type 7 maze event")
	}
	requireZhugeReply(t, 2197, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2197, map[string]any{"index": cell, "event_id": eventID, "dialog_id": dialogID})))
	request := appzhuge.EndDialogRequest{EventID: eventID, DialogID: dialogID, Index: cell,
		Params: dzhuge.EndDialogParams{Team: []int64{10001008}, PetID: 0}}
	before := scalar(t, p, "SELECT count(*) FROM combat_attempts WHERE domain_kind='ZHUGE_ENEMY'")
	closedBefore := scalar(t, p, "SELECT count(*) FROM combat_attempts WHERE domain_kind='ZHUGE_ENEMY' AND state='TERMINAL'")
	_, err := service.EndDialog(ctx, a, request, op())
	if !errors.Is(err, cd.ErrClientBattleRequired) {
		t.Fatalf("deferral lost: %v", err)
	}
	assertNativeDeferral(t, err, cd.ModeZhugeEnemy)
	if errors.Is(err, cd.ErrResolverPermanent) || errors.Is(err, dzhuge.ErrUnavailable) {
		t.Fatalf("deferral classified as %v", err)
	}
	if terminal := scalar(t, p, "SELECT count(*) FROM combat_attempts WHERE domain_kind='ZHUGE_ENEMY' AND state='TERMINAL'"); terminal != closedBefore {
		t.Fatalf("closed attempts %d, before %d", terminal, closedBefore)
	}
	if attempts := scalar(t, p, "SELECT count(*) FROM combat_attempts WHERE domain_kind='ZHUGE_ENEMY'"); attempts != before+1 {
		t.Fatalf("attempts %d, before %d", attempts, before)
	}
	if _, err = service.EndDialog(ctx, a, request, op()); !errors.Is(err, cd.ErrClientBattleRequired) {
		t.Fatalf("a re-send created a new outcome: %v", err)
	}
	if attempts := scalar(t, p, "SELECT count(*) FROM combat_attempts WHERE domain_kind='ZHUGE_ENEMY'"); attempts != before+1 {
		t.Fatalf("attempts after the re-send %d, before %d", attempts, before)
	}
}
