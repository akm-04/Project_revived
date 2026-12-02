//go:build postgres

package playerdisplay_test

// T0097: CLIENT_BATTLE_ROUTE_V3 wave-2b rooms, section 4. Each mode is driven
// through its real room request: the initiator's start defers with one job, the
// other members' requests never receive one, the real resolver output uploads,
// the stock re-send settles once, and the job's deadline fallback to SERVER is
// durable. ILLUSION_TEAM and ADVENTURE_COOP register no transform; OCCULT_TEAM
// registers MEMOIR_CARRY_V1, which the host differential proves separately.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/combatstore"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	appadventure "gxb.local/backend/v2/internal/application/adventure"
	appcombat "gxb.local/backend/v2/internal/application/combat"
	gen "gxb.local/backend/v2/internal/application/generation"
	il "gxb.local/backend/v2/internal/application/illusion"
	oc "gxb.local/backend/v2/internal/application/occult"
	da "gxb.local/backend/v2/internal/domain/adventure"
	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	di "gxb.local/backend/v2/internal/domain/illusion"
	doc "gxb.local/backend/v2/internal/domain/occult"
	"gxb.local/backend/v2/internal/foundation/ids"
)

// t0097Driver is the production combat service behind a mode's Combat port, so
// the upload goes through the same MID 9901 path the stock request uses.
func t0097Driver(t *testing.T, value any) appcombat.Service {
	t.Helper()
	driver, ok := value.(appcombat.Service)
	if !ok {
		t.Fatalf("combat service is %T", value)
	}
	return driver
}

// t0097UploadAndSettle uploads the real resolver output of the issued job and
// proves the stock re-send settles once on the server path.
func t0097UploadAndSettle(t *testing.T, p *pg.Pool, driver appcombat.Service, header context.Context, actor identity.ActorContext, job cd.ClientJob) appcombat.ClientUpload {
	t.Helper()
	uploaded := t0069UploadFromResolver(t, p, job, false)
	if state, err := driver.UploadClientResult(header, actor, actor.ContextID.UUID(), uploaded); err != nil || state != appcombat.ClientUploadStored {
		t.Fatalf("upload state=%q err=%v", state, err)
	}
	if state, err := driver.UploadClientResult(header, actor, actor.ContextID.UUID(), uploaded); err != nil || state != appcombat.ClientUploadIdempotent {
		t.Fatalf("lost-ack replay state=%q err=%v", state, err)
	}
	resolved := t0066ReadAttempt(t, p, job.AttemptID)
	stored, report, err := (combatstore.Store{}).ReadResolutionTx(ctx, p, resolved.ResolutionHash)
	if err != nil || stored.Producer != cd.ProducerClientEngineV1 || string(report) != string(uploaded.Report) {
		t.Fatalf("stored client resolution %+v err=%v report_equal=%v", stored, err, string(report) == string(uploaded.Report))
	}
	return uploaded
}

// t0097NoJob proves a member's request is not the client issue path.
func t0097NoJob(t *testing.T, err error) {
	t.Helper()
	if appcombat.IsClientBattleRequired(err) {
		t.Fatalf("a non-initiator request received a job: %v", err)
	}
}

// t0097Attempts counts the attempts one room froze; a re-send must reuse it.
func t0097Attempts(t *testing.T, p *pg.Pool, kind, locator string) int64 {
	t.Helper()
	return scalar(t, p, "SELECT count(*) FROM combat_attempts WHERE domain_kind=$1 AND domain_locator=$2", kind, locator)
}

// t0097Settlements counts one attempt's member settlement rows.
func t0097Settlements(t *testing.T, p *pg.Pool, attempt string) int64 {
	t.Helper()
	return scalar(t, p, "SELECT count(*) FROM combat_member_settlements WHERE attempt_id=$1", attempt)
}

// t0097BenchSample proves the settled attempt of a newly flagged mode is a
// sample the phone bench reads: same family and the authority scope the room
// actually froze (CLIENT_BATTLE_ROUTE_V3 amendment 2026-12-01).
func t0097BenchSample(t *testing.T, p *pg.Pool, family string, attempt cd.Attempt) {
	t.Helper()
	samples, err := (combatstore.Store{}).BenchSettledAttemptsTx(ctx, p, family, attempt.Locator.AuthorityScope, 8)
	if err != nil {
		t.Fatalf("bench samples: %v", err)
	}
	for _, sample := range samples {
		if sample.AttemptID == attempt.ID {
			return
		}
	}
	t.Fatalf("the bench sample reader returned no %s sample for %s", family, attempt.ID)
}

// t0097ExpireDeadline moves an issued job past its deadline. The mode's clock
// is ahead of the database clock in every fixture, so the reconciler scan sees
// it due while Resolve still decides the fence against the database clock.
func t0097ExpireDeadline(t *testing.T, p *pg.Pool, attempt ids.UUID) {
	t.Helper()
	exec(t, p, "UPDATE combat_client_jobs SET issued_at=clock_timestamp()-interval '2 minutes',deadline=clock_timestamp()-interval '1 second' WHERE attempt_id=$1", attempt.String())
}

// t0097Reconcile runs one production reconciler tick; the mode's own clock and
// schedule are what production uses.
func t0097Reconcile(t *testing.T, provider gen.ReconcileProvider) {
	t.Helper()
	timed, err := gen.NewTimedOperation(op(), time.Now().UTC())
	if err != nil {
		t.Fatal(err)
	}
	if _, err = provider.Reconcile(ctx, timed, 50); err != nil {
		t.Fatalf("%s reconcile: %v", provider.Name(), err)
	}
}

// t0097FrozenMembers reads the roster START froze, in seat order.
func t0097FrozenMembers(t *testing.T, p *pg.Pool, attempt ids.UUID) []int64 {
	t.Helper()
	var raw string
	if err := p.QueryRow(ctx, "SELECT COALESCE(jsonb_agg(member_player_id ORDER BY seat),'[]'::jsonb)::text FROM combat_attempt_members WHERE attempt_id=$1", attempt.String()).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	members := []int64{}
	if err := json.Unmarshal([]byte(raw), &members); err != nil {
		t.Fatal(err)
	}
	return members
}

// t0097RoomServer is the logical server a room froze.
func t0097RoomServer(t *testing.T, p *pg.Pool, roomID int64) identity.LogicalServerID {
	t.Helper()
	return identity.LogicalServerID(scalar(t, p, "SELECT logical_server_id FROM shared_rooms WHERE room_id=$1", roomID))
}

// t0097FallbackResolution proves the reconciler resolved the attempt through
// the server worker and kept the durable SERVER fallback.
func t0097FallbackResolution(t *testing.T, p *pg.Pool, attempt cd.Attempt) {
	t.Helper()
	if attempt.State != cd.Terminal || attempt.TrustProfile != cd.ServerIssuedClientOrServer {
		t.Fatalf("completed attempt %+v", attempt)
	}
	stored, _, err := (combatstore.Store{}).ReadResolutionTx(ctx, p, attempt.ResolutionHash)
	if err != nil || stored.Producer != cd.ProducerServerWorkerV1 {
		t.Fatalf("fallback resolution %+v err=%v", stored, err)
	}
}

// t0097CorpusID is the deployed client corpus the header declares.
// ---------- ILLUSION_TEAM ----------

type t0097Illusion struct {
	pool   *pg.Pool
	mode   il.Mode
	driver appcombat.Service
	actor  identity.ActorContext
	member identity.ActorContext
	roomID int64
}

func newT0097Illusion(t *testing.T) *t0097Illusion {
	t.Helper()
	p := pool(t)
	server := rankingServer(t, p)
	clock := illusionTime(t)
	s := illusionService(t, p, clock, illusionPrivileges{level: 3}, illusionGuildSource{})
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
		t.Fatal(err)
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
	return &t0097Illusion{pool: p, mode: s, driver: t0097Driver(t, s.Combat), actor: a, member: b, roomID: roomID}
}

func (f *t0097Illusion) start(header context.Context) error {
	_, err := f.mode.StartTeam(header, f.actor, op())
	return err
}

func (f *t0097Illusion) state(t *testing.T) di.RoomState {
	t.Helper()
	return illusionRoomState(t, f.pool, f.roomID)
}

// TestT0097IllusionTeamClientBattleNative is section 4 on the real MID 1358
// start: the master defers with one job, a NEW operation id re-delivers it, the
// member's request never carries one, and the settled re-send answers the
// uploaded report to the master and to the member.
func TestT0097IllusionTeamClientBattleNative(t *testing.T) {
	f := newT0097Illusion(t)
	t0069SlowClientRoute(t, f.pool)
	t0075ServerRouteAtEnd(t, f.pool)
	header := t0075HeaderContext(t)
	deferred := t0069Deferral(t, f.start(header))
	job := deferred.Jobs[0]
	if job.Mode != string(cd.ModeIllusionTeam) || job.TransformID != cd.NoBattleTransform {
		t.Fatalf("job %+v", job)
	}
	attempt := t0066ReadAttempt(t, f.pool, job.AttemptID)
	t0075FreezesClientAttempt(t, f.pool, attempt)
	if state := f.state(t); state.AttemptID != job.AttemptID.String() || state.ReportID != "" {
		t.Fatalf("room state %+v", state)
	}
	if again := t0069Deferral(t, f.start(header)); again.Jobs[0] != job {
		t.Fatal("a NEW operation id re-send did not re-deliver the job")
	}
	// A seated member's request is not the initiator's: it never carries a job
	// and never stages or settles a second attempt.
	_, memberErr := f.mode.StartTeam(header, f.member, op())
	t0097NoJob(t, memberErr)
	if rows := t0069JobCount(t, f.pool, attempt.ID); rows != 1 {
		t.Fatalf("the member's request stored %d jobs", rows)
	}
	if attempts := t0097Attempts(t, f.pool, "ILLUSION", "room:"+fmt.Sprint(f.roomID)); attempts != 1 {
		t.Fatalf("the member's request staged %d attempts", attempts)
	}
	if _, err := f.driver.Resolve(ctx, op(), attempt.ID); !errors.Is(err, cd.ErrNotReady) {
		t.Fatalf("a background caller answered %v", err)
	}
	t0069ServerRoute(t, f.pool)
	if still := t0069Deferral(t, f.start(header)); still.Jobs[0] != job {
		t.Fatal("a SERVER tuning cancelled the issued job")
	}
	t0069SlowClientRoute(t, f.pool)
	uploaded := t0097UploadAndSettle(t, f.pool, f.driver, header, f.actor, job)
	fight, err := f.mode.StartTeam(header, f.actor, op())
	if err != nil {
		t.Fatalf("stock re-send: %v", err)
	}
	// The mode's own report table stores a jsonb document, so the stock reply is
	// the same report, not necessarily the same bytes as the uploaded text.
	if !sameReport(t, reportContent(t, fight), string(uploaded.Report)) {
		t.Fatal("the settled re-send did not answer the uploaded report")
	}
	state := f.state(t)
	if state.AttemptID != job.AttemptID.String() || state.ReportID != job.AttemptID.String() {
		t.Fatalf("settled room state %+v", state)
	}
	if attempts := t0097Attempts(t, f.pool, "ILLUSION", "room:"+fmt.Sprint(f.roomID)); attempts != 1 {
		t.Fatalf("settlement staged %d attempts", attempts)
	}
	if settlements := t0097Settlements(t, f.pool, state.AttemptID); settlements != 3 {
		t.Fatalf("member settlements %d, want 3", settlements)
	}
	// The member reads the same stored report through 1362.
	stored, err := f.mode.GetReport(ctx, f.member, state.ReportID, op())
	if err != nil || !sameReport(t, reportContent(t, stored), string(uploaded.Report)) {
		t.Fatalf("member 1362 read %v", err)
	}
	// A settled re-send keeps the counters.
	if _, err = f.mode.StartTeam(header, f.actor, op()); err != nil {
		t.Fatalf("settled re-send: %v", err)
	}
	if settlements := t0097Settlements(t, f.pool, state.AttemptID); settlements != 3 {
		t.Fatalf("a settled re-send settled %d times", settlements)
	}
	t0097BenchSample(t, f.pool, "ILLUSION", attempt)
}

// TestT0097IllusionTeamInitiatorLeavesNative proves the initiator leaving the
// room mid-job drops nothing on the floor: the room closes, no member can reach
// the attempt, and past the job deadline the persisted decision falls back to
// SERVER under the attempt's own deadline.
func TestT0097IllusionTeamInitiatorLeavesNative(t *testing.T) {
	f := newT0097Illusion(t)
	t0069SlowClientRoute(t, f.pool)
	t0075ServerRouteAtEnd(t, f.pool)
	header := t0075HeaderContext(t)
	deferred := t0069Deferral(t, f.start(header))
	job := deferred.Jobs[0]
	attempt := t0066ReadAttempt(t, f.pool, job.AttemptID)
	t0075FreezesClientAttempt(t, f.pool, attempt)
	if _, err := f.mode.ExitRoom(ctx, f.actor, op()); err != nil {
		t.Fatal("initiator leave", err)
	}
	if status := scalar(t, f.pool, "SELECT count(*) FROM shared_rooms WHERE room_id=$1 AND status='CLOSED'", f.roomID); status != 1 {
		t.Fatal("the initiator's leave did not close the room")
	}
	memberErr := func() error {
		_, err := f.mode.StartTeam(header, f.member, op())
		return err
	}()
	t0097NoJob(t, memberErr)
	if rows := t0069JobCount(t, f.pool, attempt.ID); rows != 1 {
		t.Fatalf("a member's request after the leave stored %d jobs", rows)
	}
	// A new player cannot take the closed room's seat, so no replacement ever
	// receives the frozen job.
	newcomer, _ := illusionTeamOwner(t, f.pool, t0097RoomServer(t, f.pool, f.roomID))
	if _, err := f.mode.EnterRoom(ctx, newcomer, f.roomID, op()); err == nil {
		t.Fatal("a new member joined the closed room")
	}
	if rows := t0069JobCount(t, f.pool, attempt.ID); rows != 1 {
		t.Fatalf("the new member's request stored %d jobs", rows)
	}
	// No request arrives: the deadline passes and the mode reconciler owns the
	// terminal fallback and the frozen roster's settlement.
	t0097ExpireDeadline(t, f.pool, attempt.ID)
	t0097Reconcile(t, il.Reconciler{Service: f.mode})
	resolved := t0066ReadAttempt(t, f.pool, attempt.ID)
	t0097FallbackResolution(t, f.pool, resolved)
	expired := t0066Job(t, f.pool, attempt.ID)
	if expired.State != cd.ClientJobExpired || expired.Fallback != cd.ClientBattleFallbackServer {
		t.Fatalf("expired job %+v", expired)
	}
	frozen := t0097FrozenMembers(t, f.pool, attempt.ID)
	if len(frozen) != 3 {
		t.Fatalf("frozen roster %v", frozen)
	}
	if settlements := t0097Settlements(t, f.pool, attempt.ID.String()); settlements != 3 {
		t.Fatalf("the reconciler settled %d frozen members", settlements)
	}
	if results := scalar(t, f.pool, "SELECT count(*) FROM illusion_occurrence_results WHERE player_id=ANY($1::bigint[])", frozen); results != 3 {
		t.Fatalf("the reconciler credited %d frozen members", results)
	}
	// A second tick changes nothing.
	t0097Reconcile(t, il.Reconciler{Service: f.mode})
	if settlements := t0097Settlements(t, f.pool, attempt.ID.String()); settlements != 3 {
		t.Fatalf("a second tick settled %d members", settlements)
	}
	if results := scalar(t, f.pool, "SELECT count(*) FROM illusion_occurrence_results WHERE player_id=ANY($1::bigint[])", frozen); results != 3 {
		t.Fatalf("a second tick credited %d members", results)
	}
}

// ---------- ADVENTURE_COOP ----------

type t0097Coop struct {
	pool    *pg.Pool
	mode    appadventure.Mode
	driver  appcombat.Service
	actor   identity.ActorContext
	member  identity.ActorContext
	roomID  int64
	startAt func() (map[string]any, error)
}

func newT0097Coop(t *testing.T) *t0097Coop {
	t.Helper()
	p := pool(t)
	server := rankingServer(t, p)
	a, aPicks := adventureOwner(t, p, server, 100, 10001001, 10001002)
	b, bPicks := adventureOwner(t, p, server, 100, 10001003, 10001004)
	c, cPicks := adventureOwner(t, p, server, 100, 10001005, 10001006)
	clock := &leagueClock{at: time.Now().UTC().Add(2 * time.Minute)}
	mode := adventureTestMode(t, p, clock, adventureOpponents{})
	opContext := opPinned(installed(t, p))
	opContext.StartedAt = clock.at
	now := clock.at
	putAdventureOccurrence(t, p, a.PlayerID, da.EventIllusion, da.IllusionHiddenBoss, now, now.Add(2*time.Hour), "t0097-coop")
	created, err := mode.CreateCoop(ctx, a, opContext)
	if err != nil {
		t.Fatal("create coop", err)
	}
	roomID := adventureRoomIDFrom(created)
	for _, member := range []struct {
		actor identity.ActorContext
		key   string
	}{{b, "t0097-coop-b"}, {c, "t0097-coop-c"}} {
		putAdventureOccurrence(t, p, member.actor.PlayerID, da.EventIllusion, da.IllusionHiddenBoss, now, now.Add(2*time.Hour), member.key)
		if _, err = mode.EnterCoop(ctx, member.actor, roomID, opContext); err != nil {
			t.Fatal("coop join", err)
		}
	}
	if _, err = mode.EnterTeamFight(ctx, a, opContext); err != nil {
		t.Fatal("enter team fight", err)
	}
	for _, member := range []struct {
		actor identity.ActorContext
		picks []int64
	}{{a, aPicks}, {b, bPicks}, {c, cPicks}} {
		for position, hero := range member.picks {
			if _, err = mode.SelectCoop(ctx, member.actor, appadventure.PickRequest{PartnerID: hero, Position: int64(position + 1)}, opContext); err != nil {
				t.Fatal("select", err)
			}
		}
	}
	for _, member := range []identity.ActorContext{a, b, c} {
		if _, err = mode.PrepareCoop(ctx, member, opContext); err != nil {
			t.Fatal("prepare coop", err)
		}
	}
	return &t0097Coop{pool: p, mode: mode, driver: t0097Driver(t, mode.Combat), actor: a, member: b, roomID: roomID,
		startAt: func() (map[string]any, error) {
			return mode.StartCoop(ctx, a, op())
		}}
}

func (f *t0097Coop) start(header context.Context) error {
	_, err := f.mode.StartCoop(header, f.actor, op())
	return err
}

func (f *t0097Coop) state(t *testing.T) da.RoomState {
	t.Helper()
	var raw string
	if err := f.pool.QueryRow(ctx, "SELECT payload::text FROM shared_rooms WHERE room_id=$1", f.roomID).Scan(&raw); err != nil {
		t.Fatal(err)
	}
	state, err := da.LoadRoomState([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	return state
}

// TestT0097AdventureCoopClientBattleNative is section 4 on the real MID 2411
// start: the master defers with one job, a NEW operation id re-delivers it, a
// member's request never carries one, and the settled re-send answers the
// uploaded report once for all three members.
func TestT0097AdventureCoopClientBattleNative(t *testing.T) {
	f := newT0097Coop(t)
	t0069SlowClientRoute(t, f.pool)
	t0075ServerRouteAtEnd(t, f.pool)
	header := t0075HeaderContext(t)
	deferred := t0069Deferral(t, f.start(header))
	job := deferred.Jobs[0]
	if job.Mode != string(cd.ModeAdventureCoop) || job.TransformID != cd.NoBattleTransform {
		t.Fatalf("job %+v", job)
	}
	attempt := t0066ReadAttempt(t, f.pool, job.AttemptID)
	t0075FreezesClientAttempt(t, f.pool, attempt)
	if again := t0069Deferral(t, f.start(header)); again.Jobs[0] != job {
		t.Fatal("a NEW operation id re-send did not re-deliver the job")
	}
	_, memberErr := f.mode.StartCoop(header, f.member, op())
	t0097NoJob(t, memberErr)
	if rows := t0069JobCount(t, f.pool, attempt.ID); rows != 1 {
		t.Fatalf("the member's request stored %d jobs", rows)
	}
	locator := "room:" + fmt.Sprint(f.roomID)
	if attempts := t0097Attempts(t, f.pool, "ADVENTURE_ILLUSION", locator); attempts != 1 {
		t.Fatalf("the member's request staged %d attempts", attempts)
	}
	if _, err := f.driver.Resolve(ctx, op(), attempt.ID); !errors.Is(err, cd.ErrNotReady) {
		t.Fatalf("a background caller answered %v", err)
	}
	t0069ServerRoute(t, f.pool)
	if still := t0069Deferral(t, f.start(header)); still.Jobs[0] != job {
		t.Fatal("a SERVER tuning cancelled the issued job")
	}
	t0069SlowClientRoute(t, f.pool)
	uploaded := t0097UploadAndSettle(t, f.pool, f.driver, header, f.actor, job)
	response, err := f.startAt()
	if err != nil {
		t.Fatalf("stock re-send: %v", err)
	}
	reply, _ := response["battle_report"].(string)
	if !sameReport(t, reply, string(uploaded.Report)) {
		t.Fatal("the settled co-op reply did not carry the uploaded report")
	}
	state := f.state(t)
	if state.AttemptID != job.AttemptID.String() || state.ReportID != job.AttemptID.String() {
		t.Fatalf("settled room state %+v", state)
	}
	if attempts := t0097Attempts(t, f.pool, "ADVENTURE_ILLUSION", locator); attempts != 1 {
		t.Fatalf("settlement staged %d attempts", attempts)
	}
	if settlements := t0097Settlements(t, f.pool, state.AttemptID); settlements != 3 {
		t.Fatalf("member settlements %d, want 3", settlements)
	}
	if mails := scalar(t, f.pool, "SELECT count(*) FROM mail_records WHERE source_kind='ADVENTURE_ILLUSION' AND source_key=$1", state.ReportID); mails != 3 {
		t.Fatalf("member mails %d, want 3", mails)
	}
	// The member reads the same stored report through 1362.
	stored, err := f.mode.GetReport(ctx, f.member, state.ReportID, op())
	if err != nil || !sameReport(t, reportContent(t, stored), string(uploaded.Report)) {
		t.Fatalf("member 1362 read %v", err)
	}
	if _, err = f.startAt(); err != nil {
		t.Fatalf("settled re-send: %v", err)
	}
	if settlements := t0097Settlements(t, f.pool, state.AttemptID); settlements != 3 {
		t.Fatalf("a settled re-send settled %d times", settlements)
	}
	if mails := scalar(t, f.pool, "SELECT count(*) FROM mail_records WHERE source_kind='ADVENTURE_ILLUSION' AND source_key=$1", state.ReportID); mails != 3 {
		t.Fatal("a settled re-send mailed again")
	}
	t0097BenchSample(t, f.pool, "ADVENTURE_ILLUSION", attempt)
}

// TestT0097AdventureCoopInitiatorLeavesNative is the wave-2b leave rule on the
// real room: the master's leave closes it, no member reaches the attempt, and
// the job expires into the durable SERVER fallback at its deadline.
func TestT0097AdventureCoopInitiatorLeavesNative(t *testing.T) {
	f := newT0097Coop(t)
	t0069SlowClientRoute(t, f.pool)
	t0075ServerRouteAtEnd(t, f.pool)
	header := t0075HeaderContext(t)
	deferred := t0069Deferral(t, f.start(header))
	job := deferred.Jobs[0]
	attempt := t0066ReadAttempt(t, f.pool, job.AttemptID)
	t0075FreezesClientAttempt(t, f.pool, attempt)
	if _, err := f.mode.ExitCoop(ctx, f.actor, op()); err != nil {
		t.Fatal("initiator leave", err)
	}
	if status := scalar(t, f.pool, "SELECT count(*) FROM shared_rooms WHERE room_id=$1 AND status='CLOSED'", f.roomID); status != 1 {
		t.Fatal("the initiator's leave did not close the room")
	}
	if _, err := f.mode.StartCoop(header, f.member, op()); !errors.Is(err, da.ErrRefused) {
		t.Fatalf("a member reached the closed room's attempt: %v", err)
	}
	// The closed room admits no replacement, so no new member receives the job.
	newcomer, _ := adventureOwner(t, f.pool, t0097RoomServer(t, f.pool, f.roomID), 100)
	if _, err := f.mode.EnterCoop(ctx, newcomer, f.roomID, op()); err == nil {
		t.Fatal("a new member joined the closed room")
	}
	if rows := t0069JobCount(t, f.pool, attempt.ID); rows != 1 {
		t.Fatalf("the new member's request stored %d jobs", rows)
	}
	// No request arrives: the deadline passes and the mode reconciler owns the
	// terminal fallback, the frozen roster's settlement and their mail.
	t0097ExpireDeadline(t, f.pool, attempt.ID)
	t0097Reconcile(t, appadventure.Reconciler{Service: f.mode})
	resolved := t0066ReadAttempt(t, f.pool, attempt.ID)
	t0097FallbackResolution(t, f.pool, resolved)
	expired := t0066Job(t, f.pool, attempt.ID)
	if expired.State != cd.ClientJobExpired || expired.Fallback != cd.ClientBattleFallbackServer {
		t.Fatalf("expired job %+v", expired)
	}
	frozen := t0097FrozenMembers(t, f.pool, attempt.ID)
	if len(frozen) != 3 {
		t.Fatalf("frozen roster %v", frozen)
	}
	if settlements := t0097Settlements(t, f.pool, attempt.ID.String()); settlements != 3 {
		t.Fatalf("the reconciler settled %d frozen members", settlements)
	}
	if mails := scalar(t, f.pool, "SELECT count(*) FROM mail_records WHERE source_kind='ADVENTURE_ILLUSION' AND source_key=$1", attempt.ID.String()); mails != 3 {
		t.Fatalf("the reconciler mailed %d frozen members", mails)
	}
	if reports := scalar(t, f.pool, "SELECT count(*) FROM adventure_reports WHERE report_id=$1", attempt.ID.String()); reports != 1 {
		t.Fatalf("the reconciler stored %d reports", reports)
	}
	// A second tick changes nothing.
	t0097Reconcile(t, appadventure.Reconciler{Service: f.mode})
	if settlements := t0097Settlements(t, f.pool, attempt.ID.String()); settlements != 3 {
		t.Fatalf("a second tick settled %d members", settlements)
	}
	if mails := scalar(t, f.pool, "SELECT count(*) FROM mail_records WHERE source_kind='ADVENTURE_ILLUSION' AND source_key=$1", attempt.ID.String()); mails != 3 {
		t.Fatalf("a second tick mailed %d members", mails)
	}
}

// ---------- OCCULT_TEAM ----------

type t0097Occult struct {
	pool    *pg.Pool
	mode    oc.Mode
	driver  appcombat.Service
	actor   identity.ActorContext
	member  identity.ActorContext
	roomID  int64
	clock   *leagueClock
	startAt func(header context.Context) (map[string]any, error)
}

func newT0097Occult(t *testing.T) *t0097Occult {
	t.Helper()
	p := pool(t)
	server := rankingServer(t, p)
	a, aPicks := occultTeamOwner(t, p, server, 2, 10001002)
	b, bPicks := occultTeamOwner(t, p, server, 2, 10001003)
	c, cPicks := occultTeamOwner(t, p, server, 2, 10001004)
	clock := &leagueClock{at: time.Now().UTC().Add(time.Minute)}
	s := occultMode(t, p, clock)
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
			t.Fatalf("select player %d: %v", entry.actor.PlayerID, err)
		}
	}
	for _, member := range []identity.ActorContext{a, b, c} {
		if _, err = s.TeamPrepare(ctx, member, 20002, 1, op()); err != nil {
			t.Fatal("prepare", err)
		}
	}
	return &t0097Occult{pool: p, mode: s, driver: t0097Driver(t, s.Combat), actor: a, member: b, roomID: roomID, clock: clock,
		startAt: func(header context.Context) (map[string]any, error) {
			return s.StartTeamFight(header, a, 20002, 1, op())
		}}
}

func (f *t0097Occult) start(header context.Context) error {
	_, err := f.startAt(header)
	return err
}

// TestT0097OccultTeamClientBattleNative is section 4 on the real MID 2377
// start: the frozen start player defers with one job carrying MEMOIR_CARRY_V1,
// a NEW operation id re-delivers it, the other members' requests never carry
// one, and the settled re-send answers the uploaded report once.
func TestT0097OccultTeamClientBattleNative(t *testing.T) {
	f := newT0097Occult(t)
	t0069SlowClientRoute(t, f.pool)
	t0075ServerRouteAtEnd(t, f.pool)
	header := t0075HeaderContext(t)
	tickets := occultTickets(t, f.pool, f.actor.PlayerID)
	deferred := t0069Deferral(t, f.start(header))
	job := deferred.Jobs[0]
	if job.Mode != string(cd.ModeOccultTeam) || job.TransformID != "MEMOIR_CARRY_V1" {
		t.Fatalf("job %+v", job)
	}
	attempt := t0066ReadAttempt(t, f.pool, job.AttemptID)
	t0075FreezesClientAttempt(t, f.pool, attempt)
	if state := occultRoomState(t, f.pool, f.roomID); state.Team == nil || state.Team.AttemptID != job.AttemptID.String() {
		t.Fatalf("stage state %+v", state.Team)
	}
	if again := t0069Deferral(t, f.start(header)); again.Jobs[0] != job {
		t.Fatal("a NEW operation id re-send did not re-deliver the job")
	}
	if occultTickets(t, f.pool, f.actor.PlayerID) != tickets {
		t.Fatal("the fight start or its re-send debited a ticket")
	}
	_, memberErr := f.mode.StartTeamFight(header, f.member, 20002, 1, op())
	t0097NoJob(t, memberErr)
	if rows := t0069JobCount(t, f.pool, attempt.ID); rows != 1 {
		t.Fatalf("the member's request stored %d jobs", rows)
	}
	locator := "room:" + fmt.Sprint(f.roomID)
	if attempts := t0097Attempts(t, f.pool, "OCCULT", locator); attempts != 1 {
		t.Fatalf("the member's request staged %d attempts", attempts)
	}
	if _, err := f.driver.Resolve(ctx, op(), attempt.ID); !errors.Is(err, cd.ErrNotReady) {
		t.Fatalf("a background caller answered %v", err)
	}
	t0069ServerRoute(t, f.pool)
	if still := t0069Deferral(t, f.start(header)); still.Jobs[0] != job {
		t.Fatal("a SERVER tuning cancelled the issued job")
	}
	t0069SlowClientRoute(t, f.pool)
	uploaded := t0097UploadAndSettle(t, f.pool, f.driver, header, f.actor, job)
	fight, err := f.startAt(header)
	if err != nil {
		t.Fatalf("stock re-send: %v", err)
	}
	if !sameReport(t, occultTeamReport(t, fight), string(uploaded.Report)) {
		t.Fatal("the settled team reply did not carry the uploaded report")
	}
	state := occultRoomState(t, f.pool, f.roomID)
	if state.Team == nil || state.Team.ReportKey != job.AttemptID.String() {
		t.Fatalf("settled stage state %+v", state.Team)
	}
	if attempts := t0097Attempts(t, f.pool, "OCCULT", locator); attempts != 1 {
		t.Fatalf("settlement staged %d attempts", attempts)
	}
	if settlements := t0097Settlements(t, f.pool, state.Team.AttemptID); settlements != 3 {
		t.Fatalf("member settlements %d, want 3", settlements)
	}
	if occultTickets(t, f.pool, f.actor.PlayerID) != tickets {
		t.Fatal("settlement debited a ticket")
	}
	stored, err := f.mode.TeamReport(ctx, f.member, state.Team.ReportKey, op())
	if err != nil || !sameReport(t, occultStoredReport(t, stored), string(uploaded.Report)) {
		t.Fatalf("member 2382 read %v", err)
	}
	if _, err = f.startAt(header); err != nil {
		t.Fatalf("settled re-send: %v", err)
	}
	if settlements := t0097Settlements(t, f.pool, state.Team.AttemptID); settlements != 3 {
		t.Fatalf("a settled re-send settled %d times", settlements)
	}
	t0097BenchSample(t, f.pool, "OCCULT", attempt)
}

// TestT0097OccultTeamInitiatorLeavesNative is the wave-2b leave rule on the
// real team: the start player leaving frees the stage, no other member reaches
// the attempt, and its job expires into the durable SERVER fallback.
func TestT0097OccultTeamInitiatorLeavesNative(t *testing.T) {
	f := newT0097Occult(t)
	t0069SlowClientRoute(t, f.pool)
	t0075ServerRouteAtEnd(t, f.pool)
	header := t0075HeaderContext(t)
	deferred := t0069Deferral(t, f.start(header))
	job := deferred.Jobs[0]
	attempt := t0066ReadAttempt(t, f.pool, job.AttemptID)
	t0075FreezesClientAttempt(t, f.pool, attempt)
	if _, err := f.mode.QuitFight(ctx, f.actor, op()); err != nil {
		t.Fatal("initiator leave", err)
	}
	if _, err := f.mode.StartTeamFight(header, f.member, 20002, 1, op()); !errors.Is(err, doc.ErrRefused) {
		t.Fatalf("a member reached the left start player's attempt: %v", err)
	}
	// A started team admits only returning members, so a new player never takes
	// a seat and never receives the frozen job.
	newcomer, _ := occultOwner(t, f.pool, t0097RoomServer(t, f.pool, f.roomID), 0)
	if _, err := f.mode.JoinRoom(ctx, newcomer, f.roomID, op()); err == nil {
		t.Fatal("a new member joined the started team")
	}
	if rows := t0069JobCount(t, f.pool, attempt.ID); rows != 1 {
		t.Fatalf("the new member's request stored %d jobs", rows)
	}
	frozen := t0097FrozenMembers(t, f.pool, attempt.ID)
	if len(frozen) != 3 {
		t.Fatalf("frozen roster %v", frozen)
	}
	// No request arrives: the deadline passes and the mode reconciler owns the
	// terminal fallback and the frozen roster's settlement.
	t0097ExpireDeadline(t, f.pool, attempt.ID)
	t0097Reconcile(t, oc.Reconciler{Service: f.mode})
	resolved := t0066ReadAttempt(t, f.pool, attempt.ID)
	t0097FallbackResolution(t, f.pool, resolved)
	expired := t0066Job(t, f.pool, attempt.ID)
	if expired.State != cd.ClientJobExpired || expired.Fallback != cd.ClientBattleFallbackServer {
		t.Fatalf("expired job %+v", expired)
	}
	if settlements := t0097Settlements(t, f.pool, attempt.ID.String()); settlements != 3 {
		t.Fatalf("the reconciler settled %d frozen members", settlements)
	}
	if reports := scalar(t, f.pool, "SELECT count(*) FROM occult_reports WHERE report_id=$1", attempt.ID.String()); reports != 1 {
		t.Fatalf("the reconciler stored %d reports", reports)
	}
	if members := scalar(t, f.pool, "SELECT count(*) FROM combat_attempt_members WHERE attempt_id=$1 AND member_player_id=$2", attempt.ID.String(), int64(newcomer.PlayerID)); members != 0 {
		t.Fatal("the new member entered the frozen roster")
	}
	// A second tick changes nothing.
	t0097Reconcile(t, oc.Reconciler{Service: f.mode})
	if settlements := t0097Settlements(t, f.pool, attempt.ID.String()); settlements != 3 {
		t.Fatalf("a second tick settled %d members", settlements)
	}
	if reports := scalar(t, f.pool, "SELECT count(*) FROM occult_reports WHERE report_id=$1", attempt.ID.String()); reports != 1 {
		t.Fatalf("a second tick stored %d reports", reports)
	}
}
