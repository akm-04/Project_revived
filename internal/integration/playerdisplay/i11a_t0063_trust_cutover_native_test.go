//go:build postgres

package playerdisplay_test

import (
	"context"
	"encoding/json"
	"os"
	"strings"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/combatstore"
	appcombat "gxb.local/backend/v2/internal/application/combat"
	apptopfloor "gxb.local/backend/v2/internal/application/topfloor"
	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/foundation/ids"
)

// t0063RetryableWorker keeps the attempt STAGED: Resolve fails retryably, the
// mode's START transaction has already committed, and no resolution is stored.
type t0063RetryableWorker struct{ appcombat.Worker }

func (t0063RetryableWorker) Resolve(context.Context, []byte, string, [32]byte) (appcombat.WorkerOutput, error) {
	return appcombat.WorkerOutput{}, cd.ErrResolverRetryable
}

// t0063FlaggedModes copies the production registry and flags only the named
// modes, the native-test registration CLIENT_BATTLE_ROUTE_V3 ruling 9 allows.
func t0063FlaggedModes(keys ...cd.ModeKey) func(cd.ModeKey) (cd.ModeRegistration, bool) {
	flagged := make(map[cd.ModeKey]bool, len(keys))
	for _, key := range keys {
		flagged[key] = true
	}
	return func(key cd.ModeKey) (cd.ModeRegistration, bool) {
		registration, found := cd.LookupMode(key)
		if found && flagged[key] {
			registration.ClientCapable = true
		}
		return registration, found
	}
}

// t0063UnflaggedCombat pins a mode's registration to the pre-flag tuple, so a
// fixture attempt is genuinely opened before the capability flip.
func t0063UnflaggedCombat(t *testing.T, current apptopfloor.Combat, keys ...cd.ModeKey) appcombat.Service {
	t.Helper()
	service, ok := current.(appcombat.Service)
	if !ok {
		t.Fatalf("combat service is %T", current)
	}
	unflagged := make(map[cd.ModeKey]bool, len(keys))
	for _, key := range keys {
		unflagged[key] = true
	}
	service.Modes = func(key cd.ModeKey) (cd.ModeRegistration, bool) {
		registration, found := cd.LookupMode(key)
		if found && unflagged[key] {
			registration.ClientCapable = false
		}
		return registration, found
	}
	return service
}

func t0063FlaggedCombat(t *testing.T, current apptopfloor.Combat, keys ...cd.ModeKey) appcombat.Service {
	t.Helper()
	service, ok := current.(appcombat.Service)
	if !ok {
		t.Fatalf("combat service is %T", current)
	}
	service.Modes = t0063FlaggedModes(keys...)
	return service
}

func t0063AttemptRow(t *testing.T, p *pg.Pool, player int64, domainKind string) (string, string, string) {
	t.Helper()
	var id, trust, policy string
	if err := p.QueryRow(ctx, `SELECT attempt_id::text,trust_profile_id,entropy_policy_version FROM combat_attempts WHERE actor_player_id=$1 AND domain_kind=$2 ORDER BY started_at DESC LIMIT 1`, player, domainKind).Scan(&id, &trust, &policy); err != nil {
		t.Fatal(err)
	}
	return id, trust, policy
}

func t0063SnapshotFields(t *testing.T, p *pg.Pool, attemptID string) (string, string, string) {
	t.Helper()
	var trust, policy, producer string
	if err := p.QueryRow(ctx, `SELECT convert_from(s.canonical,'UTF8')::jsonb->>'trust_profile',convert_from(s.canonical,'UTF8')::jsonb->>'entropy_policy',convert_from(s.canonical,'UTF8')::jsonb->>'producer_profile'
		FROM combat_attempts a JOIN combat_snapshots s ON s.snapshot_hash=a.snapshot_hash WHERE a.attempt_id=$1`, attemptID).Scan(&trust, &policy, &producer); err != nil {
		t.Fatal(err)
	}
	return trust, policy, producer
}

func t0063ReplayProducer(t *testing.T, service appcombat.Service, p *pg.Pool, attemptID string) string {
	t.Helper()
	id, err := ids.ParseUUID(attemptID)
	if err != nil {
		t.Fatal(err)
	}
	resolved, found, err := service.ReplayTx(ctx, p, id, *cd.MustMode(cd.ModeTopFloor).Retention, time.Now().UTC())
	if err != nil || !found {
		t.Fatalf("replay attempt %s found=%v err=%v", attemptID, found, err)
	}
	return resolved.Producer()
}

// A TOP_FLOOR attempt opened before the flag keeps its ServerReport/HMAC trust
// and settles through the real re-entering builder after the flag.
func TestT0063TrustCutoverTopFloorNative(t *testing.T) {
	p := pool(t)
	defer p.Close()
	server := rankingServer(t, p)
	base := topFloorService(t, p)
	driver, ok := base.Combat.(appcombat.Service)
	if !ok {
		t.Fatalf("combat service is %T", base.Combat)
	}

	a, _, ref := topFloorPlayer(t, p, server)
	view, err := base.Load(ctx, a, op())
	if err != nil {
		t.Fatal(err)
	}
	if err = base.SaveDefense(ctx, a, []int64{ref.PartnerID}, 0, op()); err != nil {
		t.Fatal("saved defense", err)
	}
	command := apptopfloor.StartCommand{Formation: []int64{ref.PartnerID}, Enemy: view.Enemies[0].Occupant.TableID()}

	stalled := base
	stalled.Combat = stalledCombat{t0063UnflaggedCombat(t, base.Combat, cd.ModeTopFloor)}
	if first, err := stalled.Start(ctx, a, command, op()); err != nil || first.Report != nil {
		t.Fatalf("stalled START report=%v err=%v", first.Report, err)
	}
	oldID, trust, policy := t0063AttemptRow(t, p, int64(a.PlayerID), "TOP_FLOOR")
	if trust != cd.TrustProfileID || policy != cd.EntropyPolicyVersion {
		t.Fatalf("pre-flag attempt trust=%s policy=%s", trust, policy)
	}
	if snapshotTrust, snapshotPolicy, _ := t0063SnapshotFields(t, p, oldID); snapshotTrust != cd.TrustProfileID || snapshotPolicy != cd.EntropyPolicyVersion {
		t.Fatalf("pre-flag snapshot trust=%s policy=%s", snapshotTrust, snapshotPolicy)
	}
	tickets := scalar(t, p, `SELECT tickets_left FROM top_floor_players WHERE player_id=$1`, int64(a.PlayerID))

	flagged := base
	flagged.Combat = t0063FlaggedCombat(t, base.Combat, cd.ModeTopFloor)
	settled, err := flagged.Start(ctx, a, command, op())
	if err != nil || settled.Report == nil {
		t.Fatalf("flagged re-entry report=%v err=%v", settled.Report, err)
	}
	replayedID, replayedTrust, replayedPolicy := t0063AttemptRow(t, p, int64(a.PlayerID), "TOP_FLOOR")
	if replayedID != oldID || replayedTrust != cd.TrustProfileID || replayedPolicy != cd.EntropyPolicyVersion {
		t.Fatalf("re-entry attempt=%s trust=%s policy=%s, want %s %s %s", replayedID, replayedTrust, replayedPolicy, oldID, cd.TrustProfileID, cd.EntropyPolicyVersion)
	}
	if got := scalar(t, p, `SELECT tickets_left FROM top_floor_players WHERE player_id=$1`, int64(a.PlayerID)); got != tickets {
		t.Fatalf("re-entry charged a ticket: %d want %d", got, tickets)
	}
	if got := scalar(t, p, `SELECT count(*) FROM top_floor_records WHERE owner_player_id=$1`, int64(a.PlayerID)); got != 1 {
		t.Fatalf("re-entry settled %d records", got)
	}
	if producer := t0063ReplayProducer(t, driver, p, oldID); producer != cd.ProducerServerWorkerV1 {
		t.Fatalf("legacy resolution producer = %q", producer)
	}
}

// An old RESOLUTION_READY attempt is loaded, not rewritten, by the flagged
// builder and settles on its original SERVER/HMAC path.
func TestT0063TrustCutoverTopFloorReadyNative(t *testing.T) {
	p := pool(t)
	defer p.Close()
	server := rankingServer(t, p)
	base := topFloorService(t, p)
	driver, ok := base.Combat.(appcombat.Service)
	if !ok {
		t.Fatalf("combat service is %T", base.Combat)
	}
	a, _, ref := topFloorPlayer(t, p, server)
	view, err := base.Load(ctx, a, op())
	if err != nil {
		t.Fatal(err)
	}
	if err = base.SaveDefense(ctx, a, []int64{ref.PartnerID}, 0, op()); err != nil {
		t.Fatal("saved defense", err)
	}
	command := apptopfloor.StartCommand{Formation: []int64{ref.PartnerID}, Enemy: view.Enemies[0].Occupant.TableID()}
	stalled := base
	stalled.Combat = stalledCombat{t0063UnflaggedCombat(t, base.Combat, cd.ModeTopFloor)}
	if _, err = stalled.Start(ctx, a, command, op()); err != nil {
		t.Fatal(err)
	}
	oldID, trust, policy := t0063AttemptRow(t, p, int64(a.PlayerID), "TOP_FLOOR")
	id, err := ids.ParseUUID(oldID)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := driver.Resolve(ctx, op(), id)
	if err != nil || stored.Attempt.State != cd.ResolutionReady {
		t.Fatalf("direct resolve state=%s err=%v", stored.Attempt.State, err)
	}
	tickets := scalar(t, p, `SELECT tickets_left FROM top_floor_players WHERE player_id=$1`, int64(a.PlayerID))
	flagged := base
	flagged.Combat = t0063FlaggedCombat(t, base.Combat, cd.ModeTopFloor)
	settled, err := flagged.Start(ctx, a, command, op())
	if err != nil || settled.Report == nil || string(settled.Report) != string(stored.Report) {
		t.Fatalf("re-entry report matches=%v err=%v", settled.Report != nil, err)
	}
	replayedID, replayedTrust, replayedPolicy := t0063AttemptRow(t, p, int64(a.PlayerID), "TOP_FLOOR")
	if replayedID != oldID || replayedTrust != trust || replayedPolicy != policy {
		t.Fatalf("re-entry attempt=%s trust=%s policy=%s", replayedID, replayedTrust, replayedPolicy)
	}
	if got := scalar(t, p, `SELECT tickets_left FROM top_floor_players WHERE player_id=$1`, int64(a.PlayerID)); got != tickets {
		t.Fatalf("re-entry charged a ticket: %d want %d", got, tickets)
	}
}

// A new attempt of a flagged mode freezes the server-issued trust and MRG on
// both the snapshot and the attempt row; the snapshot producer stays separate.
func TestT0063TrustCutoverNewAttemptNative(t *testing.T) {
	p := pool(t)
	defer p.Close()
	server := rankingServer(t, p)
	base := topFloorService(t, p)
	driver, ok := base.Combat.(appcombat.Service)
	if !ok {
		t.Fatalf("combat service is %T", base.Combat)
	}
	driver.Modes = t0063FlaggedModes(cd.ModeTopFloor)
	flagged := base
	flagged.Combat = driver

	a, _, ref := topFloorPlayer(t, p, server)
	view, err := flagged.Load(ctx, a, op())
	if err != nil {
		t.Fatal(err)
	}
	if err = flagged.SaveDefense(ctx, a, []int64{ref.PartnerID}, 0, op()); err != nil {
		t.Fatal("saved defense", err)
	}
	command := apptopfloor.StartCommand{Formation: []int64{ref.PartnerID}, Enemy: view.Enemies[0].Occupant.TableID()}
	fight, err := flagged.Start(ctx, a, command, op())
	if err != nil || fight.Report == nil {
		t.Fatalf("flagged START report=%v err=%v", fight.Report, err)
	}
	id, trust, policy := t0063AttemptRow(t, p, int64(a.PlayerID), "TOP_FLOOR")
	if trust != cd.ServerIssuedClientOrServer.ID || policy != cd.ClientEntropyPolicyVersion {
		t.Fatalf("new attempt trust=%s policy=%s", trust, policy)
	}
	snapshotTrust, snapshotPolicy, snapshotProducer := t0063SnapshotFields(t, p, id)
	if snapshotTrust != cd.ServerIssuedClientOrServer.ID || snapshotPolicy != cd.ClientEntropyPolicyVersion {
		t.Fatalf("new snapshot trust=%s policy=%s", snapshotTrust, snapshotPolicy)
	}
	if snapshotProducer != cd.ProducerProfileID {
		t.Fatalf("snapshot producer = %q, want the frozen input producer %q", snapshotProducer, cd.ProducerProfileID)
	}
	if producer := t0063ReplayProducer(t, driver, p, id); producer != cd.ProducerServerWorkerV1 {
		t.Fatalf("server resolution producer = %q", producer)
	}
	recordID := scalar(t, p, `SELECT record_id FROM top_floor_records WHERE owner_player_id=$1 ORDER BY record_id DESC LIMIT 1`, int64(a.PlayerID))
	replay, err := flagged.RecordReplay(ctx, recordID)
	if err != nil {
		t.Fatal(err)
	}
	if replay.Producer != cd.ProducerServerWorkerV1 {
		t.Fatalf("history/defender-log producer = %q", replay.Producer)
	}
}

// t0063InsertAttempt inserts one migration fixture attempt with the given
// trust, policy and state; the caller supplies the frozen identity.
func t0063InsertAttempt(p *pg.Pool, attemptID string, player int64, snapshot, rules, trust, policy, resolverStatus, state, replay string, supersedes any, terminalKind, terminalAt, receipt, resolutionHash any) error {
	if _, err := p.Raw().Exec(ctx, `INSERT INTO combat_locator_roots(domain_kind,authority_scope,domain_locator)VALUES('T0063_MIGRATION','fixture',$1)`, attemptID); err != nil {
		return err
	}
	_, err := p.Raw().Exec(ctx, `INSERT INTO combat_attempts(attempt_id,domain_kind,authority_scope,domain_locator,actor_player_id,gameplay_context_id,generation_ref,start_fingerprint,trust_profile_id,trust_profile_version,snapshot_hash,rules_corpus_version,entropy_policy_version,entropy_key_version,resolver_status,state,started_at,result_deadline,state_version,resolution_hash,terminal_kind,terminal_at,semantic_receipt_id,supersedes_attempt_id,replay_response)
		VALUES($1,'T0063_MIGRATION','fixture',$2,$3,$4,$5,$6,$7,1,$8,$9,$10,'t0063-key',$11,$12,clock_timestamp()-interval '1 hour',clock_timestamp()+interval '1 hour',1,$13,$14,$15,$16,$17,$18)`,
		attemptID, attemptID, player, uuid().String(), "T0063_MIGRATION/"+attemptID, fingerprint("t0063-start-"+attemptID), trust, snapshot, rules, policy, resolverStatus, state, resolutionHash, terminalKind, terminalAt, receipt, supersedes, replay)
	return err
}

func t0063MigrationAttempt(t *testing.T, p *pg.Pool, attemptID string, player int64, snapshot, rules, trust, policy, resolverStatus, state, replay string, supersedes any, terminalKind, terminalAt, receipt, resolutionHash any) {
	t.Helper()
	if err := t0063InsertAttempt(p, attemptID, player, snapshot, rules, trust, policy, resolverStatus, state, replay, supersedes, terminalKind, terminalAt, receipt, resolutionHash); err != nil {
		t.Fatal(err)
	}
}

func TestT0063TrustCutoverMigrationNative(t *testing.T) {
	baseDSN := os.Getenv("GXB_I7B6A_DSN")
	if baseDSN == "" {
		t.Fatal("native DSN required")
	}
	dsn, cleanup := disposableNativeDatabase(t, baseDSN, "t0063")
	t.Cleanup(cleanup)
	runTool(t, "goose", "-dir", migrationsRoot(t), "postgres", dsn, "up-to", "00208")
	p := openNativePool(t, dsn)
	t.Cleanup(p.Close)

	server := rankingServer(t, p)
	a, _ := playerRoot(t, p, server)
	r5dFixtureCombatContext(t, p)
	snapshot, rules := fingerprint("r5d-migration-snapshot"), fingerprint("r5d-migration-rules")
	report := []byte(`{"fighter":{}}`)
	resolution := cd.Resolution{AttemptID: "", SnapshotHash: snapshot, RulesCorpusID: rules, Outcome: cd.Outcome{Star: 1, Frames: 10}, ReportSHA256: cd.ReportHash(report), ReportBytes: int64(len(report)), ReportEncoding: cd.ReportEncoding}

	oldStage, oldSettled := uuid().String(), uuid().String()
	t0063MigrationAttempt(t, p, oldStage, int64(a.PlayerID), snapshot, rules, cd.TrustProfileID, cd.EntropyPolicyVersion, "PENDING", "STAGED", "STORED_REPORT", nil, nil, nil, nil, nil)
	resolution.AttemptID = oldSettled
	raw, err := json.Marshal(resolution)
	if err != nil {
		t.Fatal(err)
	}
	resolutionHash := cd.ReportHash(raw)
	reportHash := cd.ReportHash(report)
	exec(t, p, `INSERT INTO combat_report_blobs(report_sha256,encoding,byte_length,report)VALUES($1,$2,$3,$4)`, reportHash, cd.ReportEncoding, len(report), report)
	exec(t, p, `INSERT INTO combat_resolutions(resolution_hash,attempt_id,report_sha256,canonical)VALUES($1,$2,$3,$4)`, resolutionHash, oldSettled, reportHash, raw)
	terminalAt := time.Now().UTC().Truncate(time.Second)
	t0063MigrationAttempt(t, p, oldSettled, int64(a.PlayerID), snapshot, rules, cd.TrustProfileID, cd.EntropyPolicyVersion, "READY", "TERMINAL", "STORED_REPORT", nil, "SETTLED", terminalAt, "t0063-receipt", resolutionHash)

	runTool(t, "goose", "-dir", migrationsRoot(t), "postgres", dsn, "up")
	if applied := scalar(t, p, `SELECT count(*) FROM goose_db_version WHERE version_id=208 AND is_applied`); applied != 1 {
		t.Fatalf("migration 208 applied %d times", applied)
	}

	for _, fixture := range []struct{ id, wantState, wantResolution string }{{oldStage, "STAGED", ""}, {oldSettled, "TERMINAL", resolutionHash}} {
		id, err := ids.ParseUUID(fixture.id)
		if err != nil {
			t.Fatal(err)
		}
		stored, found, err := (combatstore.Store{}).ReadAttemptTx(ctx, p, id)
		if err != nil || !found {
			t.Fatalf("old attempt %s found=%v err=%v", fixture.id, found, err)
		}
		if stored.TrustProfile.ID != cd.TrustProfileID || stored.State != cd.AttemptState(fixture.wantState) || stored.ResolutionHash != fixture.wantResolution {
			t.Fatalf("old attempt %s changed: trust=%s state=%s resolution=%s", fixture.id, stored.TrustProfile.ID, stored.State, stored.ResolutionHash)
		}
	}
	storedResolution, storedReport, err := (combatstore.Store{}).ReadResolutionTx(ctx, p, resolutionHash)
	if err != nil || storedResolution.AttemptID != oldSettled || string(storedReport) != string(report) {
		t.Fatalf("old terminal evidence changed: %+v %v", storedResolution, err)
	}

	newAttempt := uuid().String()
	t0063MigrationAttempt(t, p, newAttempt, int64(a.PlayerID), snapshot, rules, cd.ServerIssuedClientOrServer.ID, cd.ClientEntropyPolicyVersion, "PENDING", "STAGED", "STORED_REPORT", nil, nil, nil, nil, nil)

	refused := []struct {
		name string
		run  func() error
		want string
	}{
		{"server NOT_REQUIRED", func() error {
			return t0063InsertAttempt(p, uuid().String(), int64(a.PlayerID), snapshot, rules, cd.ServerIssuedClientOrServer.ID, cd.ClientEntropyPolicyVersion, "NOT_REQUIRED", "STAGED", "OK", nil, nil, nil, nil, nil)
		}, "combat_attempts_server_resolution"},
		{"supersede chain", func() error {
			return t0063InsertAttempt(p, uuid().String(), int64(a.PlayerID), snapshot, rules, cd.ServerIssuedClientOrServer.ID, cd.ClientEntropyPolicyVersion, "PENDING", "STAGED", "STORED_REPORT", oldStage, nil, nil, nil, nil)
		}, "combat_attempts_supersede_chain"},
		{"superseded terminal", func() error {
			return t0063InsertAttempt(p, uuid().String(), int64(a.PlayerID), snapshot, rules, cd.ServerIssuedClientOrServer.ID, cd.ClientEntropyPolicyVersion, "PERMANENT_FAILED", "TERMINAL", "STORED_REPORT", nil, "SUPERSEDED", terminalAt, "t0063-superseded", nil)
		}, "combat_attempts_superseded_kind"},
		{"unknown profile", func() error {
			return t0063InsertAttempt(p, uuid().String(), int64(a.PlayerID), snapshot, rules, "CLIENT_GUESS_V1", cd.EntropyPolicyVersion, "NOT_REQUIRED", "STAGED", "OK", nil, nil, nil, nil, nil)
		}, "combat_attempts_trust_profile_id_check"},
	}
	for _, testCase := range refused {
		err := testCase.run()
		if err == nil || !strings.Contains(err.Error(), testCase.want) {
			t.Fatalf("%s: err=%v, want %s", testCase.name, err, testCase.want)
		}
	}
}

// A ZHUGE 2198 stage opened before the flag is re-entered with a new operation
// id after the flag: START replays the frozen ServerReport/HMAC attempt, no
// counter or cost is applied twice, and the settlement uses the legacy path.
// The same holds for an attempt already RESOLUTION_READY.
func TestT0063TrustCutoverZhugeNative(t *testing.T) {
	p := pool(t)
	defer p.Close()
	revision := zhugeActiveBundle(t, p)
	service, claims, modules := zhugeNativeDependencies(t, p)
	base := combatService(t, p)
	service.Combat = base
	service.BattleCounts = libraryService(p, p)
	occurrence := zhugeNativeOccurrence(t, p, zhugeNativeServer, modules)
	a := bornActorOn(t, p, zhugeNativeServer)
	zhugeNativeLevel(t, p, a)
	bornHero(t, p, a, revision, 10001008, 10001008)
	fixture := zhugeNativeFixtureFor(t, p, a, service, claims, modules)
	catalog := zhugeCatalog(t)

	findCell := func() (int64, int64, int64) {
		for attempt := 0; attempt < 12; attempt++ {
			requireZhugeReply(t, 2182, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2182, map[string]any{})))
			requireZhugeReply(t, 2176, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2176, map[string]any{"partner_ids": "10001008"})))
			cell, eventID, dialogID := zhugeBattleCell(t, zhugeStoredState(t, p, a, occurrence), catalog)
			if cell != 0 {
				return cell, eventID, dialogID
			}
		}
		t.Fatal("twelve generated maps carried no type 7 maze event")
		return 0, 0, 0
	}
	battleParams := func(cell, eventID, dialogID int64) map[string]any {
		return map[string]any{"index": cell, "event_id": eventID, "dialog_id": dialogID, "params": map[string]any{"team_str": "10001008", "pet_id": int64(0)}}
	}
	battleCount := func() int64 {
		return scalar(t, p, `SELECT COALESCE((SELECT count FROM library_hero_battle_counts WHERE player_id=$1 AND partner_id=$2),0)`, int64(a.PlayerID), int64(10001008))
	}

	stalled := base
	stalled.Worker = t0063RetryableWorker{base.Worker}
	stalledService := service
	stalledService.Combat = stalled
	stalledFixture := zhugeNativeFixtureFor(t, p, a, stalledService, claims, modules)
	flagged := base
	flagged.Modes = t0063FlaggedModes(cd.ModeZhugeEnemy)
	flaggedService := service
	flaggedService.Combat = flagged
	flaggedFixture := zhugeNativeFixtureFor(t, p, a, flaggedService, claims, modules)

	cell, eventID, dialogID := findCell()
	requireZhugeReply(t, 2197, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2197, map[string]any{"index": cell, "event_id": eventID, "dialog_id": dialogID})))
	stalledRequest := playtestRequest(a, 2198, battleParams(cell, eventID, dialogID))
	if response := stalledFixture.zhuge.Dispatch(ctx, stalledRequest); response.HTTPStatus == 200 {
		t.Fatalf("stalled 2198 answered 200: %#v", response.Body)
	}
	oldID, trust, policy := t0063AttemptRow(t, p, int64(a.PlayerID), "ZHUGE_ENEMY")
	if trust != cd.TrustProfileID || policy != cd.EntropyPolicyVersion {
		t.Fatalf("pre-flag zhuge attempt trust=%s policy=%s", trust, policy)
	}
	if battleCount() != 0 {
		t.Fatal("a stalled battle counted before settlement")
	}

	retryRequest := playtestRequest(a, 2198, battleParams(cell, eventID, dialogID))
	first := requireZhugeReply(t, 2198, flaggedFixture.zhuge.Dispatch(ctx, retryRequest))
	if report, _ := first["battle_report"].(string); report == "" {
		t.Fatalf("flagged re-entry report = %#v", first["battle_report"])
	}
	replayedID, replayedTrust, replayedPolicy := t0063AttemptRow(t, p, int64(a.PlayerID), "ZHUGE_ENEMY")
	if replayedID != oldID || replayedTrust != cd.TrustProfileID || replayedPolicy != cd.EntropyPolicyVersion {
		t.Fatalf("re-entry attempt=%s trust=%s policy=%s, want %s %s %s", replayedID, replayedTrust, replayedPolicy, oldID, cd.TrustProfileID, cd.EntropyPolicyVersion)
	}
	if battleCount() != 1 {
		t.Fatalf("re-entry counted %d battles, want 1", battleCount())
	}
	requireZhugeReply(t, 2198, flaggedFixture.zhuge.Dispatch(ctx, retryRequest))
	if battleCount() != 1 {
		t.Fatalf("a replayed operation counted %d battles", battleCount())
	}

	// The same stage already RESOLUTION_READY loads the stored report instead
	// of rerunning entropy, then settles once.
	cell, eventID, dialogID = findCell()
	requireZhugeReply(t, 2197, fixture.zhuge.Dispatch(ctx, playtestRequest(a, 2197, map[string]any{"index": cell, "event_id": eventID, "dialog_id": dialogID})))
	if response := stalledFixture.zhuge.Dispatch(ctx, playtestRequest(a, 2198, battleParams(cell, eventID, dialogID))); response.HTTPStatus == 200 {
		t.Fatalf("stalled second 2198 answered 200: %#v", response.Body)
	}
	readyID, trust, policy := t0063AttemptRow(t, p, int64(a.PlayerID), "ZHUGE_ENEMY")
	if readyID == oldID || trust != cd.TrustProfileID || policy != cd.EntropyPolicyVersion {
		t.Fatalf("second pre-flag attempt=%s trust=%s policy=%s", readyID, trust, policy)
	}
	ready, err := base.Resolve(ctx, op(), mustParseUUID(t, readyID))
	if err != nil || ready.Attempt.State != cd.ResolutionReady {
		t.Fatalf("direct resolve state=%s err=%v", ready.Attempt.State, err)
	}
	second := requireZhugeReply(t, 2198, flaggedFixture.zhuge.Dispatch(ctx, playtestRequest(a, 2198, battleParams(cell, eventID, dialogID))))
	if report, _ := second["battle_report"].(string); report != string(ready.Report) {
		t.Fatal("a RESOLUTION_READY attempt did not replay its stored report")
	}
	replayedReadyID, replayedTrust, replayedPolicy := t0063AttemptRow(t, p, int64(a.PlayerID), "ZHUGE_ENEMY")
	if replayedReadyID != readyID || replayedTrust != cd.TrustProfileID || replayedPolicy != cd.EntropyPolicyVersion {
		t.Fatalf("ready re-entry attempt=%s trust=%s policy=%s", replayedReadyID, replayedTrust, replayedPolicy)
	}
	if battleCount() != 2 {
		t.Fatalf("two settlements counted %d battles", battleCount())
	}
}

func mustParseUUID(t *testing.T, raw string) ids.UUID {
	t.Helper()
	id, err := ids.ParseUUID(raw)
	if err != nil {
		t.Fatal(err)
	}
	return id
}
