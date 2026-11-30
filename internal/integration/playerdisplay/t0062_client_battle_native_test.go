//go:build postgres

package playerdisplay_test

import (
	"bytes"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/combatstore"
	combat "gxb.local/backend/v2/internal/application/combat"
	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func clientBattleFixture(t *testing.T, name string) []byte {
	t.Helper()
	raw, err := os.ReadFile("../../../testdata/client_battle_route/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// clientBattlePlayer seeds one actor root for the job and resolution tests.
func clientBattlePlayer(t *testing.T, p *pg.Pool) int64 {
	t.Helper()
	server := int64(887010 + time.Now().UnixNano()%700)
	exec(t, p, `INSERT INTO logical_servers(logical_server_id,name,first_opened_at,directory_visible,existing_login_allowed,new_character_allowed,next_player_id,max_player_id,state_version,created_at)
VALUES($1,'T0062 client battle',clock_timestamp(),true,true,true,$2,$3,1,clock_timestamp()) ON CONFLICT DO NOTHING`, server, server*100000+25001, (server+1)*100000-1)
	var player int64
	if err := p.Raw().QueryRow(ctx, `UPDATE logical_servers SET next_player_id=next_player_id+1 WHERE logical_server_id=$1 RETURNING next_player_id-1`, server).Scan(&player); err != nil {
		t.Fatal(err)
	}
	account, session, gameplay := uuid(), uuid(), uuid()
	exec(t, p, `INSERT INTO accounts(account_id,account_uid,status,created_at)VALUES($1,$2,'ACTIVE',clock_timestamp())`, account.String(), account.String())
	exec(t, p, `INSERT INTO players(player_id,account_id,logical_server_id,created_at,bootstrap_profile_version)VALUES($1,$2,$3,clock_timestamp(),'t0062-client-battle')`, player, account.String(), server)
	exec(t, p, `INSERT INTO account_sessions(session_id,account_id,auth_profile,issued_at,last_activity_at)VALUES($1,$2,'t0062-client-battle',clock_timestamp()-interval '1 hour',clock_timestamp()-interval '1 hour')`, session.String(), account.String())
	exec(t, p, `INSERT INTO gameplay_contexts(context_id,session_id,account_id,logical_server_id,player_id,context_generation,created_at)VALUES($1,$2,$3,$4,$5,1,clock_timestamp())`, gameplay.String(), session.String(), account.String(), server, player)
	return player
}

type clientBattleAttemptSeed struct {
	ID             ids.UUID
	SnapshotHash   string
	RulesCorpusID  string
	ResolutionHash string
	Terminal       bool
}

// insertClientBattleAttempt stores one bare attempt row. The job tests only
// need the FK target; the resolution replay test stores a full terminal row.
func insertClientBattleAttempt(t *testing.T, p *pg.Pool, player int64, revision string, seed clientBattleAttemptSeed) {
	t.Helper()
	locator := "t0062-" + seed.ID.String()
	exec(t, p, `INSERT INTO combat_locator_roots(domain_kind,authority_scope,domain_locator)VALUES('T0062','t0062',$1) ON CONFLICT DO NOTHING`, locator)
	exec(t, p, `INSERT INTO combat_snapshots(snapshot_hash,content_revision,rules_corpus_id,canonical)VALUES($1,$2,$3,decode('0000','hex')) ON CONFLICT DO NOTHING`, seed.SnapshotHash, revision, seed.RulesCorpusID)
	var resolution, state, status, terminalKind, terminalAt, receipt any
	resolution, state, status = nil, "STAGED", "PENDING"
	if seed.ResolutionHash != "" {
		resolution, state, status = seed.ResolutionHash, "TERMINAL", "READY"
	}
	if seed.Terminal {
		now := time.Now().UTC()
		terminalKind, terminalAt, receipt = "WIN", now, "receipt-"+seed.ID.String()
	}
	exec(t, p, `INSERT INTO combat_attempts(attempt_id,domain_kind,authority_scope,domain_locator,actor_player_id,gameplay_context_id,generation_ref,start_fingerprint,trust_profile_id,trust_profile_version,snapshot_hash,rules_corpus_version,entropy_policy_version,entropy_key_version,resolver_status,state,started_at,result_deadline,state_version,resolution_hash,terminal_kind,terminal_at,semantic_receipt_id)
VALUES($1,'T0062','t0062',$2,$3,$4,$5,repeat('a',64),'SERVER_REPORT_AUTHORITATIVE_V1',1,$6,$7,'HMAC_SHA256_COUNTER_LUA_RANDOM_COMPAT_V1','t0062-key',$8,$9,clock_timestamp(),clock_timestamp()+interval '1 hour',1,$10,$11,$12,$13) ON CONFLICT(attempt_id) DO NOTHING`,
		seed.ID.String(), locator, player, uuid().String(), "t0062-generation-"+locator, seed.SnapshotHash, seed.RulesCorpusID, status, state, resolution, terminalKind, terminalAt, receipt)
}

func clientBattleJob(attempt ids.UUID) d.ClientJob {
	issued := time.Now().UTC().Add(-time.Minute)
	return d.ClientJob{AttemptID: attempt, Mode: "TOP_FLOOR", EngineABI: "GXB_CLIENT_ENGINE_V1",
		CorpusID: strings.Repeat("a", 64), TransformID: "T0062_TRANSFORM_V1", SnapshotHash: strings.Repeat("b", 64),
		PreparedInputHash: strings.Repeat("c", 64), StreamPolicy: "MRG32K3A_CLIENT_V1", Seed: [6]uint32{0, 1, 2, 4294967295, 123456789, 7},
		IssuedAt: issued, Deadline: issued.Add(30 * time.Second), State: d.ClientJobIssued}
}

// lockClientBattleJob reads one job under its row lock in a short read
// transaction, which the adapter requires.
func lockClientBattleJob(t *testing.T, p *pg.Pool, attempt ids.UUID) (d.ClientJob, bool, error) {
	t.Helper()
	transaction, err := p.Begin(ctx, tx.Options{Isolation: tx.ReadCommitted})
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = transaction.Rollback(ctx) }()
	return (combatstore.Store{}).LockClientJobTx(ctx, transaction, attempt)
}

func clientBattleTransaction(t *testing.T, p *pg.Pool) tx.Tx {
	t.Helper()
	transaction, err := p.Begin(ctx, tx.Options{Isolation: tx.ReadCommitted})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = transaction.Rollback(ctx) })
	return transaction
}

// TestT0062ClientBattleSchemaNative proves the fresh migration created the job
// table with the ruling-11 columns, the CASCADE foreign key and the resolution
// evidence version column with a version-1 default.
func TestT0062ClientBattleSchemaNative(t *testing.T) {
	p := pool(t)
	var created bool
	if err := p.Raw().QueryRow(ctx, `SELECT to_regclass('combat_client_jobs') IS NOT NULL`).Scan(&created); err != nil || !created {
		t.Fatalf("combat_client_jobs missing: %v", err)
	}
	for _, column := range []string{"attempt_id", "mode", "engine_abi", "corpus_id", "transform_id", "snapshot_hash", "prepared_input_hash", "stream_policy", "seed", "issued_at", "deadline", "state", "fallback", "decline_reason", "device_id", "engine_ms"} {
		var present bool
		if err := p.Raw().QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_name='combat_client_jobs' AND column_name=$1)`, column).Scan(&present); err != nil || !present {
			t.Fatalf("combat_client_jobs column %s missing: %v", column, err)
		}
	}
	var deleteRule string
	if err := p.Raw().QueryRow(ctx, `SELECT confdeltype FROM pg_constraint WHERE conrelid='combat_client_jobs'::regclass AND contype='f'`).Scan(&deleteRule); err != nil || deleteRule != "c" {
		t.Fatalf("attempt foreign key delete rule %q: %v", deleteRule, err)
	}
	var defaultVersion, nullable string
	if err := p.Raw().QueryRow(ctx, `SELECT column_default,is_nullable FROM information_schema.columns WHERE table_name='combat_resolutions' AND column_name='evidence_version'`).Scan(&defaultVersion, &nullable); err != nil {
		t.Fatal(err)
	}
	if defaultVersion != "1" || nullable != "NO" {
		t.Fatalf("evidence_version default %q nullable %q", defaultVersion, nullable)
	}
}

// TestT0062ClientBattleJobsAdapterNative exercises the store adapter: an ISSUED
// insert, the locked read, each guarded transition and the state checks.
func TestT0062ClientBattleJobsAdapterNative(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	player := clientBattlePlayer(t, p)
	store := combatstore.Store{}
	newAttempt := func(t *testing.T) ids.UUID {
		attempt := uuid()
		insertClientBattleAttempt(t, p, player, revision, clientBattleAttemptSeed{ID: attempt, SnapshotHash: d.ReportHash([]byte("t0062-job-snapshot-" + attempt.String())), RulesCorpusID: strings.Repeat("d", 64)})
		return attempt
	}

	t.Run("upload", func(t *testing.T) {
		attempt := newAttempt(t)
		transaction := clientBattleTransaction(t, p)
		if err := store.InsertClientJobTx(ctx, transaction, clientBattleJob(attempt)); err != nil {
			t.Fatal(err)
		}
		if err := transaction.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		locked, found, err := lockClientBattleJob(t, p, attempt)
		if err != nil || !found {
			t.Fatalf("lock read: %v %v", found, err)
		}
		if locked.Seed != clientBattleJob(attempt).Seed || locked.State != d.ClientJobIssued {
			t.Fatalf("stored job %+v", locked)
		}
		engineMS := int64(1234)
		transaction = clientBattleTransaction(t, p)
		transition := d.ClientJobTransition{From: d.ClientJobIssued, To: d.ClientJobUploaded, DeviceID: "device-a", EngineMS: &engineMS}
		if err := store.TransitionClientJobTx(ctx, transaction, attempt, transition); err != nil {
			t.Fatal(err)
		}
		if err := transaction.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		uploaded, found, err := lockClientBattleJob(t, p, attempt)
		if err != nil || !found || uploaded.State != d.ClientJobUploaded || uploaded.EngineMS != engineMS || uploaded.DeviceID != "device-a" {
			t.Fatalf("uploaded job %+v %v %v", uploaded, found, err)
		}
		transaction = clientBattleTransaction(t, p)
		if err := store.TransitionClientJobTx(ctx, transaction, attempt, transition); !errors.Is(err, d.ErrStale) {
			t.Fatalf("second transition accepted: %v", err)
		}
	})

	t.Run("decline", func(t *testing.T) {
		attempt := newAttempt(t)
		transaction := clientBattleTransaction(t, p)
		if err := store.InsertClientJobTx(ctx, transaction, clientBattleJob(attempt)); err != nil {
			t.Fatal(err)
		}
		engineMS := int64(0)
		if err := store.TransitionClientJobTx(ctx, transaction, attempt, d.ClientJobTransition{From: d.ClientJobIssued, To: d.ClientJobDeclined, Fallback: d.ClientBattleFallbackServer, DeclineReason: d.DeclineTimeout, EngineMS: &engineMS}); err != nil {
			t.Fatal(err)
		}
		if err := transaction.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		declined, _, err := lockClientBattleJob(t, p, attempt)
		if err != nil || declined.State != d.ClientJobDeclined || declined.DeclineReason != d.DeclineTimeout || declined.Fallback != d.ClientBattleFallbackServer {
			t.Fatalf("declined job %+v %v", declined, err)
		}
	})

	t.Run("expire", func(t *testing.T) {
		attempt := newAttempt(t)
		transaction := clientBattleTransaction(t, p)
		if err := store.InsertClientJobTx(ctx, transaction, clientBattleJob(attempt)); err != nil {
			t.Fatal(err)
		}
		if err := store.TransitionClientJobTx(ctx, transaction, attempt, d.ClientJobTransition{From: d.ClientJobIssued, To: d.ClientJobExpired, Fallback: d.ClientBattleFallbackServer}); err != nil {
			t.Fatal(err)
		}
		if err := transaction.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		expired, _, err := lockClientBattleJob(t, p, attempt)
		if err != nil || expired.State != d.ClientJobExpired || expired.Fallback != d.ClientBattleFallbackServer || expired.DeclineReason != "" {
			t.Fatalf("expired job %+v %v", expired, err)
		}
	})

	t.Run("state guard", func(t *testing.T) {
		attempt := newAttempt(t)
		transaction := clientBattleTransaction(t, p)
		if err := store.InsertClientJobTx(ctx, transaction, clientBattleJob(attempt)); err != nil {
			t.Fatal(err)
		}
		engineMS := int64(10)
		if err := store.TransitionClientJobTx(ctx, transaction, attempt, d.ClientJobTransition{From: d.ClientJobIssued, To: d.ClientJobUploaded, EngineMS: &engineMS}); err != nil {
			t.Fatal(err)
		}
		if err := transaction.Commit(ctx); err != nil {
			t.Fatal(err)
		}
		transaction = clientBattleTransaction(t, p)
		if err := store.TransitionClientJobTx(ctx, transaction, attempt, d.ClientJobTransition{From: d.ClientJobIssued, To: d.ClientJobExpired, Fallback: d.ClientBattleFallbackServer}); !errors.Is(err, d.ErrStale) {
			t.Fatalf("a stale source state was accepted: %v", err)
		}
		if err := store.TransitionClientJobTx(ctx, transaction, attempt, d.ClientJobTransition{From: d.ClientJobIssued, To: d.ClientJobUploaded}); !errors.Is(err, d.ErrInvalid) {
			t.Fatalf("upload without engine_ms accepted: %v", err)
		}
	})

	t.Run("checks", func(t *testing.T) {
		attempt := newAttempt(t)
		values := []struct {
			name      string
			statement string
		}{
			{"state", `INSERT INTO combat_client_jobs(attempt_id,mode,engine_abi,corpus_id,transform_id,snapshot_hash,prepared_input_hash,stream_policy,seed,issued_at,deadline,state)VALUES($1,'TOP_FLOOR','GXB_CLIENT_ENGINE_V1',repeat('a',64),'T0062_TRANSFORM_V1',repeat('b',64),repeat('c',64),'MRG32K3A_CLIENT_V1',ARRAY[0,1,2,3,4,5],now()-interval '1 minute',now()+interval '1 minute','BOGUS')`},
			{"declined without reason", `INSERT INTO combat_client_jobs(attempt_id,mode,engine_abi,corpus_id,transform_id,snapshot_hash,prepared_input_hash,stream_policy,seed,issued_at,deadline,state,fallback,engine_ms)VALUES($1,'TOP_FLOOR','GXB_CLIENT_ENGINE_V1',repeat('a',64),'T0062_TRANSFORM_V1',repeat('b',64),repeat('c',64),'MRG32K3A_CLIENT_V1',ARRAY[0,1,2,3,4,5],now()-interval '1 minute',now()+interval '1 minute','DECLINED','SERVER',0)`},
			{"issued with fallback", `INSERT INTO combat_client_jobs(attempt_id,mode,engine_abi,corpus_id,transform_id,snapshot_hash,prepared_input_hash,stream_policy,seed,issued_at,deadline,state,fallback)VALUES($1,'TOP_FLOOR','GXB_CLIENT_ENGINE_V1',repeat('a',64),'T0062_TRANSFORM_V1',repeat('b',64),repeat('c',64),'MRG32K3A_CLIENT_V1',ARRAY[0,1,2,3,4,5],now()-interval '1 minute',now()+interval '1 minute','ISSUED','SERVER')`},
			{"short seed", `INSERT INTO combat_client_jobs(attempt_id,mode,engine_abi,corpus_id,transform_id,snapshot_hash,prepared_input_hash,stream_policy,seed,issued_at,deadline,state)VALUES($1,'TOP_FLOOR','GXB_CLIENT_ENGINE_V1',repeat('a',64),'T0062_TRANSFORM_V1',repeat('b',64),repeat('c',64),'MRG32K3A_CLIENT_V1',ARRAY[0,1,2,3,4],now()-interval '1 minute',now()+interval '1 minute','ISSUED')`},
			{"seed overflow", `INSERT INTO combat_client_jobs(attempt_id,mode,engine_abi,corpus_id,transform_id,snapshot_hash,prepared_input_hash,stream_policy,seed,issued_at,deadline,state)VALUES($1,'TOP_FLOOR','GXB_CLIENT_ENGINE_V1',repeat('a',64),'T0062_TRANSFORM_V1',repeat('b',64),repeat('c',64),'MRG32K3A_CLIENT_V1',ARRAY[0,1,2,3,4,4294967296],now()-interval '1 minute',now()+interval '1 minute','ISSUED')`},
			{"deadline before issue", `INSERT INTO combat_client_jobs(attempt_id,mode,engine_abi,corpus_id,transform_id,snapshot_hash,prepared_input_hash,stream_policy,seed,issued_at,deadline,state)VALUES($1,'TOP_FLOOR','GXB_CLIENT_ENGINE_V1',repeat('a',64),'T0062_TRANSFORM_V1',repeat('b',64),repeat('c',64),'MRG32K3A_CLIENT_V1',ARRAY[0,1,2,3,4,5],now(),now()-interval '1 minute','ISSUED')`},
			{"engine abi", `INSERT INTO combat_client_jobs(attempt_id,mode,engine_abi,corpus_id,transform_id,snapshot_hash,prepared_input_hash,stream_policy,seed,issued_at,deadline,state)VALUES($1,'TOP_FLOOR','GXB_CLIENT_ENGINE',repeat('a',64),'T0062_TRANSFORM_V1',repeat('b',64),repeat('c',64),'MRG32K3A_CLIENT_V1',ARRAY[0,1,2,3,4,5],now()-interval '1 minute',now()+interval '1 minute','ISSUED')`},
			{"uploaded without engine_ms", `INSERT INTO combat_client_jobs(attempt_id,mode,engine_abi,corpus_id,transform_id,snapshot_hash,prepared_input_hash,stream_policy,seed,issued_at,deadline,state)VALUES($1,'TOP_FLOOR','GXB_CLIENT_ENGINE_V1',repeat('a',64),'T0062_TRANSFORM_V1',repeat('b',64),repeat('c',64),'MRG32K3A_CLIENT_V1',ARRAY[0,1,2,3,4,5],now()-interval '1 minute',now()+interval '1 minute','UPLOADED')`},
		}
		for _, value := range values {
			if _, err := p.Raw().Exec(ctx, value.statement, attempt.String()); err == nil {
				t.Fatalf("%s check accepted an invalid row", value.name)
			}
		}
	})
}

// TestT0062ClientBattleResolutionV1ReplayNative stores the pre-upgrade fixture
// bytes as a real record and reads them through the store decoder and the
// service replay path: identical bytes, hash and derived provenance.
func TestT0062ClientBattleResolutionV1ReplayNative(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	player := clientBattlePlayer(t, p)
	raw, report := clientBattleFixture(t, "resolution_v1.json"), clientBattleFixture(t, "report_v1.json")
	fixture, hash, err := d.DecodeResolution(d.ResolutionEvidenceV1, raw)
	if err != nil {
		t.Fatal(err)
	}
	attempt, err := ids.ParseUUID(fixture.AttemptID)
	if err != nil {
		t.Fatal(err)
	}
	exec(t, p, `INSERT INTO combat_report_blobs(report_sha256,encoding,byte_length,report)VALUES($1,$2,$3,$4) ON CONFLICT(report_sha256) DO NOTHING`, d.ReportHash(report), d.ReportEncoding, len(report), report)
	exec(t, p, `INSERT INTO combat_resolutions(resolution_hash,attempt_id,report_sha256,canonical,evidence_version)VALUES($1,$2,$3,$4,$5) ON CONFLICT(resolution_hash) DO NOTHING`, hash, attempt.String(), d.ReportHash(report), raw, d.ResolutionEvidenceV1)
	insertClientBattleAttempt(t, p, player, revision, clientBattleAttemptSeed{ID: attempt, SnapshotHash: fixture.SnapshotHash, RulesCorpusID: fixture.RulesCorpusID, ResolutionHash: hash, Terminal: true})

	stored, storedReport, err := (combatstore.Store{}).ReadResolutionTx(ctx, p, hash)
	if err != nil {
		t.Fatal(err)
	}
	if stored.EvidenceVersion != d.ResolutionEvidenceV1 || stored.AttemptID != fixture.AttemptID || stored.Producer != d.ProducerServerWorkerV1 ||
		stored.StreamPolicy != d.EntropyPolicyVersion || stored.EngineABI != d.EngineABINone {
		t.Fatalf("decoded read model %+v", stored)
	}
	if canonicalHash, canonical, err := stored.CanonicalResolution(d.ResolutionEvidenceV1); err != nil || canonicalHash != hash || !bytes.Equal(canonical, raw) {
		t.Fatalf("decoded canonical bytes moved: %s %v", canonicalHash, err)
	}
	if !bytes.Equal(storedReport, report) {
		t.Fatal("stored report bytes moved")
	}

	service := combat.Service{Store: combatstore.Store{}, Fresh: p}
	resolved, err := service.ResultTx(ctx, p, attempt)
	if err != nil {
		t.Fatal(err)
	}
	if canonicalHash, _, err := resolved.Resolution.CanonicalResolution(d.ResolutionEvidenceV1); err != nil || canonicalHash != hash || !bytes.Equal(resolved.Report, report) {
		t.Fatalf("ResultTx replay %s %v", canonicalHash, err)
	}
	retention := d.Retention{ID: "T0062_REPLAY_RETENTION_V1", Version: 1, Window: time.Hour}
	replayed, available, err := service.ReplayTx(ctx, p, attempt, retention, time.Now())
	if err != nil || !available || replayed.Resolution.EvidenceVersion != d.ResolutionEvidenceV1 {
		t.Fatalf("ReplayTx %v %v", available, err)
	}
}

// TestT0062ClientBattleEvidenceV2StoreNative proves the version-2 read path
// exposes provenance and that a tampered producer, stream policy or engine ABI
// fails the stored-hash check before any value is returned.
func TestT0062ClientBattleEvidenceV2StoreNative(t *testing.T) {
	p := pool(t)
	raw, report := clientBattleFixture(t, "resolution_v1.json"), clientBattleFixture(t, "report_v1.json")
	base, _, err := d.DecodeResolution(d.ResolutionEvidenceV1, raw)
	if err != nil {
		t.Fatal(err)
	}
	base.EvidenceVersion, base.Producer, base.StreamPolicy, base.EngineABI = d.ResolutionEvidenceV2, d.ProducerClientEngineV1, "MRG32K3A_CLIENT_V1", "GXB_CLIENT_ENGINE_V1"
	v2hash, v2raw, err := base.CanonicalResolution(d.ResolutionEvidenceV2)
	if err != nil {
		t.Fatal(err)
	}
	reportSHA := d.ReportHash(report)
	exec(t, p, `INSERT INTO combat_report_blobs(report_sha256,encoding,byte_length,report)VALUES($1,$2,$3,$4) ON CONFLICT(report_sha256) DO NOTHING`, reportSHA, d.ReportEncoding, len(report), report)
	insert := func(t *testing.T, hash string, canonical []byte, version int) {
		t.Helper()
		exec(t, p, `INSERT INTO combat_resolutions(resolution_hash,attempt_id,report_sha256,canonical,evidence_version)VALUES($1,$2,$3,$4,$5) ON CONFLICT(resolution_hash) DO NOTHING`, hash, uuid().String(), reportSHA, canonical, version)
	}
	insert(t, v2hash, v2raw, d.ResolutionEvidenceV2)
	stored, _, err := (combatstore.Store{}).ReadResolutionTx(ctx, p, v2hash)
	if err != nil || stored.EvidenceVersion != d.ResolutionEvidenceV2 || stored.Producer != d.ProducerClientEngineV1 ||
		stored.StreamPolicy != "MRG32K3A_CLIENT_V1" || stored.EngineABI != "GXB_CLIENT_ENGINE_V1" {
		t.Fatalf("version 2 store read %+v %v", stored, err)
	}
	tampers := []struct {
		name   string
		before string
		after  string
	}{
		{"producer", `"producer":"CLIENT_ENGINE_V1"`, `"producer":"SERVER_WORKER_V1"`},
		{"stream_policy", `"stream_policy":"MRG32K3A_CLIENT_V1"`, `"stream_policy":"HMAC_SHA256_COUNTER_LUA_RANDOM_COMPAT_V1"`},
		{"engine_abi", `"engine_abi":"GXB_CLIENT_ENGINE_V1"`, `"engine_abi":"GXB_CLIENT_ENGINE_V2"`},
	}
	for _, tamper := range tampers {
		changed := bytes.Replace(v2raw, []byte(tamper.before), []byte(tamper.after), 1)
		if bytes.Equal(changed, v2raw) {
			t.Fatalf("tamper %s did not change the payload", tamper.name)
		}
		tamperHash := d.ReportHash([]byte("t0062-tamper-" + tamper.name))
		insert(t, tamperHash, changed, d.ResolutionEvidenceV2)
		if _, _, err := (combatstore.Store{}).ReadResolutionTx(ctx, p, tamperHash); !errors.Is(err, d.ErrIntegrity) {
			t.Fatalf("tampered %s accepted: %v", tamper.name, err)
		}
	}
}

// TestT0062ClientBattleMigrationUpgradeNative applies 00208 over a database
// stopped at 00207: the existing resolution keeps its bytes, hash and report
// reference, becomes evidence version 1, and still decodes and joins.
func TestT0062ClientBattleMigrationUpgradeNative(t *testing.T) {
	base := os.Getenv("GXB_I7B6A_DSN")
	if base == "" {
		t.Fatal("exact nativeDSN required")
	}
	dsn, cleanup := disposableNativeDatabase(t, base, "t0062_jobs")
	defer cleanup()
	migrations := migrationsRoot(t)
	runTool(t, "goose", "-dir", migrations, "postgres", dsn, "up-to", "00207")

	raw, report := clientBattleFixture(t, "resolution_v1.json"), clientBattleFixture(t, "report_v1.json")
	fixture, hash, err := d.DecodeResolution(d.ResolutionEvidenceV1, raw)
	if err != nil {
		t.Fatal(err)
	}
	upgrade := openNativePool(t, dsn)
	defer upgrade.Close()
	revision := d.ReportHash([]byte("t0062-upgrade-revision"))
	exec(t, upgrade, `INSERT INTO gxb_content_revisions(revision_id,content_sha256,schema_version,compiler_version,parser_version,manifest)
VALUES($1,decode($1,'hex'),1,'t0062','t0062',jsonb_build_object('revision_id',$1,'schema_version',1,'compiler_version','t0062','parser_version','t0062'))`, revision)
	var player int64
	exec(t, upgrade, `INSERT INTO logical_servers(logical_server_id,name,first_opened_at,directory_visible,existing_login_allowed,new_character_allowed,next_player_id,max_player_id,state_version,created_at)
VALUES(887950,'T0062 upgrade',clock_timestamp(),true,true,true,88795025001,88795099999,1,clock_timestamp())`)
	if err = upgrade.Raw().QueryRow(ctx, `UPDATE logical_servers SET next_player_id=next_player_id+1 WHERE logical_server_id=887950 RETURNING next_player_id-1`).Scan(&player); err != nil {
		t.Fatal(err)
	}
	account := uuid()
	exec(t, upgrade, `INSERT INTO accounts(account_id,account_uid,status,created_at)VALUES($1,$2,'ACTIVE',clock_timestamp())`, account.String(), account.String())
	exec(t, upgrade, `INSERT INTO players(player_id,account_id,logical_server_id,created_at,bootstrap_profile_version)VALUES($1,$2,887950,clock_timestamp(),'t0062-upgrade')`, player, account.String())
	attempt := uuid()
	exec(t, upgrade, `INSERT INTO combat_locator_roots(domain_kind,authority_scope,domain_locator)VALUES('T0062','t0062','t0062-upgrade')`)
	exec(t, upgrade, `INSERT INTO combat_snapshots(snapshot_hash,content_revision,rules_corpus_id,canonical)VALUES($1,$2,$3,decode('0000','hex'))`, fixture.SnapshotHash, revision, fixture.RulesCorpusID)
	exec(t, upgrade, `INSERT INTO combat_report_blobs(report_sha256,encoding,byte_length,report)VALUES($1,$2,$3,$4)`, d.ReportHash(report), d.ReportEncoding, len(report), report)
	exec(t, upgrade, `INSERT INTO combat_resolutions(resolution_hash,attempt_id,report_sha256,canonical)VALUES($1,$2,$3,$4)`, hash, attempt.String(), d.ReportHash(report), raw)
	exec(t, upgrade, `INSERT INTO combat_attempts(attempt_id,domain_kind,authority_scope,domain_locator,actor_player_id,gameplay_context_id,generation_ref,start_fingerprint,trust_profile_id,trust_profile_version,snapshot_hash,rules_corpus_version,entropy_policy_version,entropy_key_version,resolver_status,state,started_at,result_deadline,state_version,resolution_hash,terminal_kind,terminal_at,semantic_receipt_id)
VALUES($1,'T0062','t0062','t0062-upgrade',$2,$3,'t0062-upgrade',repeat('a',64),'SERVER_REPORT_AUTHORITATIVE_V1',1,$4,$5,'HMAC_SHA256_COUNTER_LUA_RANDOM_COMPAT_V1','t0062-key','READY','TERMINAL',clock_timestamp(),clock_timestamp()+interval '1 hour',1,$6,'WIN',clock_timestamp(),'t0062-upgrade-receipt')`,
		attempt.String(), player, uuid().String(), fixture.SnapshotHash, fixture.RulesCorpusID, hash)

	type stored struct {
		Version     int
		Canonical   []byte
		Attempt     string
		ReportSHA   string
		ReportBytes []byte
	}
	read := func(t *testing.T) stored {
		t.Helper()
		var row stored
		if err := upgrade.Raw().QueryRow(ctx, `SELECT r.canonical,r.attempt_id::text,r.report_sha256,b.report FROM combat_resolutions r JOIN combat_report_blobs b ON b.report_sha256=r.report_sha256 WHERE r.resolution_hash=$1`, hash).Scan(&row.Canonical, &row.Attempt, &row.ReportSHA, &row.ReportBytes); err != nil {
			t.Fatal(err)
		}
		var hasVersion bool
		if err := upgrade.Raw().QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM information_schema.columns WHERE table_name='combat_resolutions' AND column_name='evidence_version')`).Scan(&hasVersion); err != nil {
			t.Fatal(err)
		}
		if hasVersion {
			if err := upgrade.Raw().QueryRow(ctx, `SELECT evidence_version FROM combat_resolutions WHERE resolution_hash=$1`, hash).Scan(&row.Version); err != nil {
				t.Fatal(err)
			}
		}
		return row
	}
	before := read(t)
	if !bytes.Equal(before.Canonical, raw) || before.Attempt != attempt.String() || before.ReportSHA != d.ReportHash(report) || !bytes.Equal(before.ReportBytes, report) {
		t.Fatal("pre-upgrade row is not the fixture")
	}
	runTool(t, "goose", "-dir", migrations, "postgres", dsn, "up")
	after := read(t)
	if after.Version != d.ResolutionEvidenceV1 {
		t.Fatalf("existing resolution evidence version %d", after.Version)
	}
	if !bytes.Equal(after.Canonical, before.Canonical) || after.Attempt != before.Attempt || after.ReportSHA != before.ReportSHA || !bytes.Equal(after.ReportBytes, before.ReportBytes) {
		t.Fatal("the migration rewrote the existing resolution")
	}
	var joined int
	if err := upgrade.Raw().QueryRow(ctx, `SELECT count(*) FROM combat_attempts a JOIN combat_resolutions r ON r.resolution_hash=a.resolution_hash WHERE r.resolution_hash=$1`, hash).Scan(&joined); err != nil || joined != 1 {
		t.Fatalf("resolution reference broken: %d %v", joined, err)
	}
	storedResolution, storedReport, err := (combatstore.Store{}).ReadResolutionTx(ctx, upgrade, hash)
	if err != nil {
		t.Fatal(err)
	}
	if storedResolution.EvidenceVersion != d.ResolutionEvidenceV1 || storedResolution.Producer != d.ProducerServerWorkerV1 || !bytes.Equal(storedReport, report) {
		t.Fatalf("upgraded read model %+v", storedResolution)
	}
	if canonicalHash, canonical, err := storedResolution.CanonicalResolution(d.ResolutionEvidenceV1); err != nil || canonicalHash != hash || !bytes.Equal(canonical, raw) {
		t.Fatalf("upgraded canonical bytes moved: %s %v", canonicalHash, err)
	}
}
