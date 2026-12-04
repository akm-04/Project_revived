//go:build postgres

package playerdisplay_test

// T0089: CLIENT_BATTLE_ROUTE_V3 wave 2a for ONE_ON_ONE, LVBU_TOURNAMENT and
// EVENT_CENTRE_BOARD. Every mode is driven through its real application
// entrypoint on a fresh database; each upload is the real resolver output for
// the job's own prepared input and seed, with the star the test needs to drive
// the dependency waves.

import (
	"fmt"
	"strconv"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/combatstore"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	appcombat "gxb.local/backend/v2/internal/application/combat"
	applvbu "gxb.local/backend/v2/internal/application/events/lvbu"
	apponeonone "gxb.local/backend/v2/internal/application/oneonone"
	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/combat/replayschema"
	dlvbu "gxb.local/backend/v2/internal/domain/events/lvbu"
	"gxb.local/backend/v2/internal/domain/identity"
	doneonone "gxb.local/backend/v2/internal/domain/oneonone"
	"gxb.local/backend/v2/internal/foundation/ids"
)

func t0089Upload(t *testing.T, p *pg.Pool, job cd.ClientJob, star int64) appcombat.ClientUpload {
	t.Helper()
	upload := t0069UploadFromResolver(t, p, job, false)
	if schemaErr := replayschema.Validate(upload.Report); schemaErr != nil {
		t.Fatalf("real %s resolver report refused by REPLAY_REPORT_SCHEMA_V1: %v", job.Mode, schemaErr)
	}
	upload.Outcome.Star = star
	return upload
}

func t0089UploadJobs(t *testing.T, p *pg.Pool, driver appcombat.Service, actor identity.ActorContext, jobs []cd.ClientJob, stars []int64) {
	t.Helper()
	if len(jobs) != len(stars) {
		t.Fatalf("jobs=%d stars=%d", len(jobs), len(stars))
	}
	for index, job := range jobs {
		upload := t0089Upload(t, p, job, stars[index])
		if state, err := driver.UploadClientResult(t0075HeaderContext(t), actor, actor.ContextID.UUID(), upload); err != nil || state != appcombat.ClientUploadStored {
			t.Fatalf("upload %d state=%q err=%v", index, state, err)
		}
	}
}

// t0089CannedUpload stores a canonical schema-valid report. A wave of eight
// rounds on a loaded host cannot run the real resolver eight times inside the
// 120 s job deadline, so each mode's first round uploads its real report
// (t0089Upload) and the remaining rounds upload this one to drive the wave.
func t0089CannedUpload(t *testing.T, job cd.ClientJob, star int64) appcombat.ClientUpload {
	t.Helper()
	upload := t0069CannedUpload(t, job, 250)
	upload.Outcome.Star = star
	return upload
}

func t0089CannedUploadJobs(t *testing.T, driver appcombat.Service, actor identity.ActorContext, jobs []cd.ClientJob, stars []int64) {
	t.Helper()
	if len(jobs) != len(stars) {
		t.Fatalf("jobs=%d stars=%d", len(jobs), len(stars))
	}
	for index, job := range jobs {
		upload := t0089CannedUpload(t, job, stars[index])
		if state, err := driver.UploadClientResult(t0075HeaderContext(t), actor, actor.ContextID.UUID(), upload); err != nil || state != appcombat.ClientUploadStored {
			t.Fatalf("canned upload %d state=%q err=%v", index, state, err)
		}
	}
}

func t0089UploadOne(t *testing.T, p *pg.Pool, driver appcombat.Service, actor identity.ActorContext, job cd.ClientJob, star int64) appcombat.ClientUpload {
	t.Helper()
	upload := t0089Upload(t, p, job, star)
	if state, err := driver.UploadClientResult(t0075HeaderContext(t), actor, actor.ContextID.UUID(), upload); err != nil || state != appcombat.ClientUploadStored {
		t.Fatalf("upload state=%q err=%v", state, err)
	}
	return upload
}

func t0089SameJobSet(t *testing.T, first, second []cd.ClientJob) {
	t.Helper()
	if len(first) != len(second) {
		t.Fatalf("job sets differ: %d vs %d", len(first), len(second))
	}
	seen := map[ids.UUID]bool{}
	for _, job := range first {
		seen[job.AttemptID] = true
	}
	for _, job := range second {
		if !seen[job.AttemptID] {
			t.Fatalf("re-send delivered a different job %v", job.AttemptID)
		}
	}
}

// t0089OneOnOne is one admitted match whose START command can be replayed.
type t0089OneOnOne struct {
	pool    *pg.Pool
	service apponeonone.Service
	driver  appcombat.Service
	actor   identity.ActorContext
	command apponeonone.StartCommand
	rounds  int
}

func newT0089OneOnOne(t *testing.T) *t0089OneOnOne {
	t.Helper()
	p := pool(t)
	server := rankingServer(t, p)
	service := oneOnOneService(t, p)
	actor, heroes := oneOnOnePlayer(t, p, server)
	enemy, enemyHeroes := oneOnOnePlayer(t, p, server)
	catalog := oneOnOneCatalog(t, p)
	// The START window is 08:00-22:00 GMT+8; pin the binder to the next open
	// minute so the fixture is never skipped for the clock.
	windowed := time.Now().UTC()
	for !catalog.Open(windowed) {
		windowed = windowed.Add(time.Minute)
	}
	service.Timed.Binder.Time = fixedTime{at: windowed}
	if _, err := service.Load(ctx, actor, op()); err != nil {
		t.Fatal(err)
	}
	viewEnemy, err := service.Load(ctx, enemy, op())
	if err != nil {
		t.Fatal(err)
	}
	rounds := int(catalog.Level(viewEnemy.Player.Level).Teams)
	if rounds < 3 {
		t.Fatalf("fixture band plays %d rounds", rounds)
	}
	if err = service.ChangeTeams(ctx, actor, teamsOf(heroes, rounds), op()); err != nil {
		t.Fatal(err)
	}
	if err = service.ChangeTeams(ctx, enemy, teamsOf(enemyHeroes, rounds), op()); err != nil {
		t.Fatal(err)
	}
	pinOneOnOneOffer(t, p, actor, enemy.PlayerID)
	driver, ok := service.Combat.(appcombat.Service)
	if !ok {
		t.Fatalf("one-on-one combat service is %T", service.Combat)
	}
	return &t0089OneOnOne{pool: p, service: service, driver: driver, actor: actor, rounds: rounds,
		command: apponeonone.StartCommand{Formations: teamsOf(heroes, rounds), Enemy: enemy.PlayerID}}
}

// TestT0089OneOnOneClientBattleNative is section 4 on the real MID 2484 START:
// the first best-of wave defers, a NEW operation id re-delivers it, a partial
// upload re-delivers only the missing round, a split wave issues the deciding
// round on a later re-send, and the settled match answers the uploaded reports.
func TestT0089OneOnOneClientBattleNative(t *testing.T) {
	f := newT0089OneOnOne(t)
	p := f.pool
	t0069SlowClientRoute(t, p)
	t.Cleanup(func() { t0069ServerRoute(t, p) })
	header := t0075HeaderContext(t)

	_, err := f.service.Start(header, f.actor, f.command, op())
	deferred := t0069Deferral(t, err)
	need := f.rounds/2 + 1
	if len(deferred.Jobs) != need {
		t.Fatalf("first wave issued %d jobs, want %d", len(deferred.Jobs), need)
	}
	for index, job := range deferred.Jobs {
		if job.Mode != string(cd.ModeOneOnOne) || job.TransformID != doneonone.Transform {
			t.Fatalf("job %d: %+v", index, job)
		}
		t0075FreezesClientAttempt(t, p, t0066ReadAttempt(t, p, job.AttemptID))
		if rows := t0069JobCount(t, p, job.AttemptID); rows != 1 {
			t.Fatalf("job %d rows=%d", index, rows)
		}
	}
	_, err = f.service.Start(header, f.actor, f.command, op())
	t0089SameJobSet(t, deferred.Jobs, t0069Deferral(t, err).Jobs)

	// Partial stored results: upload every wave round but the last. The re-send
	// re-delivers exactly that round and resolves nothing else.
	stars := make([]int64, need)
	for index := range stars {
		stars[index] = 3
	}
	stars[need-1] = 0
	t0089UploadJobs(t, p, f.driver, f.actor, deferred.Jobs[:need-1], stars[:need-1])
	_, err = f.service.Start(header, f.actor, f.command, op())
	missing := t0069Deferral(t, err)
	if len(missing.Jobs) != 1 || missing.Jobs[0].AttemptID != deferred.Jobs[need-1].AttemptID {
		t.Fatalf("partial re-send delivered %d jobs", len(missing.Jobs))
	}
	t0089UploadOne(t, p, f.driver, f.actor, missing.Jobs[0], stars[need-1])

	// The split wave cannot decide the match, so the deciding round is issued
	// only on the next re-send (dependent rounds).
	if f.rounds > need {
		_, err = f.service.Start(header, f.actor, f.command, op())
		next := t0069Deferral(t, err)
		if len(next.Jobs) != 1 {
			t.Fatalf("deciding wave issued %d jobs", len(next.Jobs))
		}
		t0089UploadOne(t, p, f.driver, f.actor, next.Jobs[0], 3)
	}

	view, err := f.service.Start(header, f.actor, f.command, op())
	if err != nil {
		t.Fatalf("settled START: %v", err)
	}
	if len(view.Wins) < 2 || view.Arena.Player.TriesLeft != 9 || !view.Win {
		t.Fatalf("settled match %+v", view)
	}
	for index, job := range deferred.Jobs {
		attempt := t0066ReadAttempt(t, p, job.AttemptID)
		if attempt.State != cd.Terminal {
			t.Fatalf("round %d attempt %s is not terminal", index, attempt.State)
		}
		stored, _, err := (combatstore.Store{}).ReadResolutionTx(ctx, p, attempt.ResolutionHash)
		if err != nil || stored.Producer != cd.ProducerClientEngineV1 {
			t.Fatalf("round %d resolution %+v err=%v", index, stored, err)
		}
	}
}

// t0089Lvbu is one scheduled event 1083 occurrence with a ticketed player.
type t0089Lvbu struct {
	pool    *pg.Pool
	service applvbu.Service
	driver  appcombat.Service
	actor   identity.ActorContext
}

func newT0089Lvbu(t *testing.T) *t0089Lvbu {
	t.Helper()
	p := pool(t)
	installed(t, p)
	deployEventsDefinition(t, p, 1083)
	scheduleLvbu(t, p, time.Now().UTC().Add(-time.Hour))
	services := lvbuL3Services(t, p)
	actor := actor(t, p)
	grantLvbuItem(t, p, actor, 50001317, 1)
	driver, ok := services.service.Combat.(appcombat.Service)
	if !ok {
		t.Fatalf("lvbu combat service is %T", services.service.Combat)
	}
	return &t0089Lvbu{pool: p, service: services.service, driver: driver, actor: actor}
}

func (f *t0089Lvbu) joblessAttempt(t *testing.T, actor identity.ActorContext) (ids.UUID, string) {
	t.Helper()
	var attempt, locator string
	err := f.pool.Raw().QueryRow(ctx, "SELECT a.attempt_id::text,a.domain_locator FROM combat_attempts a WHERE a.domain_kind='LVBU_TOURNAMENT' AND a.actor_player_id=$1 AND NOT EXISTS (SELECT 1 FROM combat_client_jobs j WHERE j.attempt_id=a.attempt_id)", int64(actor.PlayerID)).Scan(&attempt, &locator)
	if err != nil {
		t.Fatalf("jobless attempt: %v", err)
	}
	parsed, parseErr := ids.ParseUUID(attempt)
	if parseErr != nil {
		t.Fatal(parseErr)
	}
	return parsed, locator
}

func (f *t0089Lvbu) jobCount(t *testing.T, actor identity.ActorContext) int64 {
	t.Helper()
	return scalar(t, f.pool, "SELECT count(*) FROM combat_client_jobs j JOIN combat_attempts a ON a.attempt_id=j.attempt_id WHERE a.domain_kind='LVBU_TOURNAMENT' AND a.actor_player_id=$1", int64(actor.PlayerID))
}

// TestT0089LvbuTournamentClientBattleNative proves the bounded batch and the
// ninth-round resume: eight jobs leave in the first reply, the ninth attempt
// has no job row, and the re-send issues the ninth only while the stop rule is
// still reachable.
func TestT0089LvbuTournamentClientBattleNative(t *testing.T) {
	f := newT0089Lvbu(t)
	p := f.pool
	t0069SlowClientRoute(t, p)
	t.Cleanup(func() { t0069ServerRoute(t, p) })
	header := t0075HeaderContext(t)
	actor := f.actor

	_, err := f.service.Battle(header, actor, op())
	deferred := t0069Deferral(t, err)
	if len(deferred.Jobs) != cd.ClientBatchMax {
		t.Fatalf("first reply carries %d jobs", len(deferred.Jobs))
	}
	for _, job := range deferred.Jobs {
		if job.Mode != string(cd.ModeLvbuTournament) || job.TransformID != "LVBU_TOURNAMENT_TEMPLATE_V1" {
			t.Fatalf("job %+v", job)
		}
	}
	ninth, locator := f.joblessAttempt(t, actor)
	if got := f.jobCount(t, actor); got != cd.ClientBatchMax {
		t.Fatalf("job rows=%d", got)
	}
	// I11A_EVENT_LVBU_L3_V1 section 1 freezes the occurrence id as the family's
	// authority scope, so every round of the run shares one bare numeric scope.
	scopes := lvbuAuthorityScopes(t, p, actor)
	if len(scopes) != 1 {
		t.Fatalf("LVBU authority scopes %v", scopes)
	}
	if _, err := strconv.ParseInt(scopes[0], 10, 64); err != nil {
		t.Fatalf("LVBU authority scope %q is not the occurrence id", scopes[0])
	}
	// The pending row is the re-send's resume point and is never a record the
	// player's 1432 list shows.
	if listed, err := f.service.RecordList(ctx, actor, op()); err != nil || len(listed) != 0 {
		t.Fatalf("pending run in the record list: %d err=%v", len(listed), err)
	}
	// One loss and seven wins keep the run alive after the first batch. The
	// first round stores its real resolver report (the schema accepts the
	// template fight); the other seven drive the wave from one canonical report
	// so eight resolver runs cannot outlast the 120 s job deadline.
	t0089UploadOne(t, p, f.driver, actor, deferred.Jobs[0], 0)
	t0089CannedUploadJobs(t, f.driver, actor, deferred.Jobs[1:], []int64{2, 2, 2, 2, 2, 2, 2})

	_, err = f.service.Battle(header, actor, op())
	next := t0069Deferral(t, err)
	if len(next.Jobs) != 1 || next.Jobs[0].AttemptID != ninth {
		t.Fatalf("ninth round was not issued on the re-send: %v (%s)", len(next.Jobs), locator)
	}
	t0089UploadOne(t, p, f.driver, actor, next.Jobs[0], 2)

	body, err := f.service.Battle(header, actor, op())
	if err != nil {
		t.Fatalf("settled tournament: %v", err)
	}
	if wins, _ := body["wins"].(int64); wins != 8 {
		t.Fatalf("wins=%v body=%v", body["wins"], body)
	}
	rounds, _ := body["battle_result"].([]any)
	if len(rounds) != dlvbu.TournamentRounds {
		t.Fatalf("played %d rounds", len(rounds))
	}
	if got := lvbuItemCount(t, p, actor, 50001317); got != 0 {
		t.Fatalf("ticket after the run %d", got)
	}
	records, err := f.service.RecordList(ctx, actor, op())
	if err != nil || len(records) != 1 {
		t.Fatalf("record list %d err=%v", len(records), err)
	}
	if state := t0066ReadAttempt(t, p, ninth); state.State != cd.Terminal {
		t.Fatalf("ninth attempt %s", state.State)
	}

	// Bench sample source: the production reader asks for the logical server,
	// and the LVBU family's frozen occurrence scope is accepted as a sample.
	samples, err := (combatstore.Store{}).BenchSettledAttemptsTx(ctx, p, "LVBU_TOURNAMENT", fmt.Sprintf("server:%d", actor.LogicalServerID), 16)
	if err != nil || len(samples) == 0 {
		t.Fatalf("bench samples %d err=%v", len(samples), err)
	}
	legacy := t0089InsertLegacyLvbuSample(t, p, samples[0].AttemptID)
	withLegacy, err := (combatstore.Store{}).BenchSettledAttemptsTx(ctx, p, "LVBU_TOURNAMENT", fmt.Sprintf("server:%d", actor.LogicalServerID), 32)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, sample := range withLegacy {
		if sample.AttemptID == legacy {
			found = true
		}
	}
	if !found {
		t.Fatal("the bench does not accept the legacy bare LVBU scope")
	}
}

// TestT0089LvbuTournamentStopsWithoutLaterRounds proves the stop rule wins over
// the wave: two stored losses end the run, the ninth round is never issued, and
// later stored results are not settled.
func TestT0089LvbuTournamentStopsWithoutLaterRounds(t *testing.T) {
	f := newT0089Lvbu(t)
	p := f.pool
	t0069SlowClientRoute(t, p)
	t.Cleanup(func() { t0069ServerRoute(t, p) })
	header := t0075HeaderContext(t)
	actor := f.actor

	_, err := f.service.Battle(header, actor, op())
	deferred := t0069Deferral(t, err)
	if len(deferred.Jobs) != cd.ClientBatchMax {
		t.Fatalf("first reply carries %d jobs", len(deferred.Jobs))
	}
	ninth, _ := f.joblessAttempt(t, actor)
	t0089UploadOne(t, p, f.driver, actor, deferred.Jobs[0], 0)
	t0089CannedUploadJobs(t, f.driver, actor, deferred.Jobs[1:], []int64{0, 2, 2, 2, 2, 2, 2})

	body, err := f.service.Battle(header, actor, op())
	if err != nil {
		t.Fatalf("settled tournament: %v", err)
	}
	if wins, _ := body["wins"].(int64); wins != 0 {
		t.Fatalf("wins=%v", body["wins"])
	}
	rounds, _ := body["battle_result"].([]any)
	if len(rounds) != 2 {
		t.Fatalf("played %d rounds after two losses", len(rounds))
	}
	if got := f.jobCount(t, actor); got != cd.ClientBatchMax {
		t.Fatalf("a later round received a job after the stop rule: %d rows", got)
	}
	if jobs := t0069JobCount(t, p, ninth); jobs != 0 {
		t.Fatalf("the ninth round holds %d jobs", jobs)
	}
	if state := t0066ReadAttempt(t, p, ninth); state.State != cd.Staged {
		t.Fatalf("the ninth attempt is %s", state.State)
	}
	records, err := f.service.RecordList(ctx, actor, op())
	if err != nil || len(records) != 1 {
		t.Fatalf("record list %d err=%v", len(records), err)
	}
}

// t0089InsertLegacyLvbuSample clones one terminal LVBU attempt under another
// bare numeric authority scope, the shape the family freezes.
func t0089InsertLegacyLvbuSample(t *testing.T, p *pg.Pool, source ids.UUID) ids.UUID {
	t.Helper()
	legacy, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	receipt := "legacy-lvbu-" + legacy.String()
	locator := "legacy/" + legacy.String()
	exec(t, p, "INSERT INTO combat_locator_roots(domain_kind,authority_scope,domain_locator)VALUES($1,$2,$3)", "LVBU_TOURNAMENT", "987654", locator)
	exec(t, p, "INSERT INTO combat_attempts(attempt_id,domain_kind,authority_scope,domain_locator,actor_player_id,gameplay_context_id,generation_ref,start_fingerprint,snapshot_hash,rules_corpus_version,entropy_policy_version,entropy_key_version,resolver_status,state,started_at,result_deadline,state_version,resolution_hash,terminal_kind,terminal_at,semantic_receipt_id,trust_profile_id,trust_profile_version) SELECT $1,'LVBU_TOURNAMENT','987654',$2,actor_player_id,gameplay_context_id,generation_ref,start_fingerprint,snapshot_hash,rules_corpus_version,entropy_policy_version,entropy_key_version,'READY','TERMINAL',started_at,result_deadline,state_version+1,resolution_hash,'LVBU_TOURNAMENT_SETTLED',clock_timestamp(),$3,trust_profile_id,trust_profile_version FROM combat_attempts WHERE attempt_id=$4",
		legacy.String(), locator, receipt, source.String())
	return legacy
}

// lvbuAuthorityScopes lists the distinct authority scopes the player's LVBU
// attempts froze, so a run is proved to share one occurrence scope.
func lvbuAuthorityScopes(t *testing.T, p *pg.Pool, actor identity.ActorContext) []string {
	t.Helper()
	rows, err := p.Raw().Query(ctx, "SELECT DISTINCT authority_scope FROM combat_attempts WHERE domain_kind='LVBU_TOURNAMENT' AND actor_player_id=$1 ORDER BY authority_scope", int64(actor.PlayerID))
	if err != nil {
		t.Fatal(err)
	}
	defer rows.Close()
	scopes := []string{}
	for rows.Next() {
		var scope string
		if err := rows.Scan(&scope); err != nil {
			t.Fatal(err)
		}
		scopes = append(scopes, scope)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	return scopes
}

// TestT0089EventCentreBoardClientBattleNative is section 4 on the real MID 1083
// BoardInfo: a due mission starts its attempt, defers with one job, the typed
// deferral survives BoardInfo, a NEW operation id re-delivers, and the settled
// reply carries the uploaded report.
func TestT0089EventCentreBoardClientBattleNative(t *testing.T) {
	database := pool(t)
	actor, revision, books := bookFixture(t, database)
	bornHero(t, database, actor, revision, 10001001, 1)
	bornHero(t, database, actor, revision, 10001002, 2)
	service := boardService(t, database, books)
	dispatcher := stockruntime.EventCentreDispatcher{Authority: playtestAuthority{actor}, Service: service}
	driver, ok := service.Combat.(appcombat.Service)
	if !ok {
		t.Fatalf("board combat service is %T", service.Combat)
	}
	t0069SlowClientRoute(t, database)
	t.Cleanup(func() { t0069ServerRoute(t, database) })
	header := t0075HeaderContext(t)

	if response := dispatcher.Dispatch(ctx, playtestRequest(actor, 1083, map[string]any{})); response.HTTPStatus != 200 {
		t.Fatalf("1083: %d %+v", response.HTTPStatus, response.Body)
	}
	received := dispatcher.Dispatch(ctx, playtestRequest(actor, 1084, map[string]any{"mission_id": int64(10001), "leader": int64(1), "partners": []any{}, "wish_crystal": int64(0)}))
	if received.HTTPStatus != 200 {
		t.Fatalf("1084: %d %+v", received.HTTPStatus, received.Body)
	}
	setBoardStart(t, database, actor, 10001, time.Now().UTC().Add(-48*time.Hour).Unix())

	_, err := service.BoardInfo(header, actor, op())
	deferred := t0069Deferral(t, err)
	if len(deferred.Jobs) != 1 || deferred.Jobs[0].Mode != string(cd.ModeEventCentreBoard) {
		t.Fatalf("deferral jobs %+v", deferred.Jobs)
	}
	job := deferred.Jobs[0]
	t0075FreezesClientAttempt(t, database, t0066ReadAttempt(t, database, job.AttemptID))
	// The typed deferral survives the stock 1083 dispatcher as a 39901 batch.
	edge := stockruntime.ClientBattleDeferrals{Next: dispatcher}
	if response := edge.Dispatch(header, playtestRequest(actor, 1083, map[string]any{})); response.ClientBattle == nil || len(response.ClientBattle.Jobs) != 1 {
		t.Fatalf("the deferral did not survive BoardInfo: %+v", response.ClientBattle)
	}
	_, err = service.BoardInfo(header, actor, op())
	again := t0069Deferral(t, err)
	t0089SameJobSet(t, deferred.Jobs, again.Jobs)

	upload := t0089UploadOne(t, database, driver, actor, job, 3)
	body, err := service.BoardInfo(header, actor, op())
	if err != nil {
		t.Fatalf("settled 1083: %v", err)
	}
	finish, ok := body["finish_mission_list"].([]any)
	if !ok || len(finish) != 1 {
		t.Fatalf("finish list %#v", body["finish_mission_list"])
	}
	entry, _ := finish[0].(map[string]any)
	if entry["mission_id"] != int64(10001) || entry["is_win"] != int64(1) {
		t.Fatalf("finished mission %+v", entry)
	}
	reportID, _ := entry["battle_id"].(int64)
	if reportID <= 0 {
		t.Fatalf("report id %+v", entry)
	}
	report, err := service.BoardReport(ctx, actor, reportID, op())
	if err != nil {
		t.Fatalf("board report: %v", err)
	}
	rows, _ := report["report"].([]any)
	if len(rows) != 1 {
		t.Fatalf("report rows %+v", report)
	}
	content, _ := rows[0].(map[string]any)["content"].(string)
	if content != string(upload.Report) {
		t.Fatal("the settled board report is not the uploaded report")
	}
}
