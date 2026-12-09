//go:build postgres

package clientbench_test

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/combatreference"
	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/combatstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	app "gxb.local/backend/v2/internal/application/combat"
	"gxb.local/backend/v2/internal/content/combatcorpus"
	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
	"gxb.local/backend/v2/internal/protocol/httpedge"
	"gxb.local/backend/v2/internal/protocol/limits"
)

// CLIENT_BENCH_V2 native proof: one run on a migrated, content-deployed
// disposable database seeded with settled attempts. The run reads the real
// sample store, rebuilds prepared inputs, records server references, pushes
// real client battle jobs and answers the status read with the MATCH/DIVERGED
// comparison the operator sees. One job is forced to diverge, so the evidence
// path runs too. No attempt, reward, resolution or route sample is written.

type benchDelivery struct {
	account string
	player  int64
	server  int64
	context string
	batches [][]app.BenchJobWire
}

func (delivery *benchDelivery) Target(context.Context, app.BenchTargetQuery) (app.BenchTarget, bool, error) {
	return app.BenchTarget{AccountID: delivery.account, PlayerID: delivery.player, LogicalServerID: delivery.server, ContextID: delivery.context}, true, nil
}

func (delivery *benchDelivery) Push(_ context.Context, _ app.BenchTarget, push app.BenchPush) error {
	delivery.batches = append(delivery.batches, append([]app.BenchJobWire(nil), push.Jobs...))
	return nil
}

func benchPool(t *testing.T) (*pg.Pool, context.Context) {
	t.Helper()
	dsn := os.Getenv("GXB_I7B6A_DSN")
	if dsn == "" {
		t.Skip("GXB_I7B6A_DSN with a migrated and content-deployed disposable database is required")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Minute)
	t.Cleanup(cancel)
	pool, err := pg.Open(ctx, dsn, pg.PoolSettings{MaxConns: 4, MaxConnLifetime: time.Minute, MaxConnIdleTime: time.Minute, HealthCheckPeriod: time.Second, ApplicationName: "t0138-client-bench"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	return pool, ctx
}

func benchActiveRevision(t *testing.T, ctx context.Context, pool *pg.Pool) string {
	t.Helper()
	var revision string
	if err := pool.Raw().QueryRow(ctx, "SELECT revision_id FROM gxb_content_activation WHERE slot='content'").Scan(&revision); err != nil {
		t.Fatalf("content-deployed database required: %v", err)
	}
	return revision
}

func benchServerAndAccount(t *testing.T, ctx context.Context, pool *pg.Pool, server int64) (int64, string) {
	t.Helper()
	player := server*100000 + 71001
	account, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Raw().Exec(ctx, "INSERT INTO logical_servers(logical_server_id,name,first_opened_at,directory_visible,existing_login_allowed,new_character_allowed,next_player_id,max_player_id,state_version,created_at) VALUES($1,'T0138 client bench',clock_timestamp(),true,true,true,$2,$3,1,clock_timestamp())", server, player, (server+1)*100000-1)
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Raw().Exec(ctx, "INSERT INTO accounts(account_id,account_uid,status,created_at) VALUES($1,$2,'ACTIVE',clock_timestamp())", account.String(), "t0138-bench-"+account.String())
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Raw().Exec(ctx, "INSERT INTO players(player_id,account_id,logical_server_id,created_at,bootstrap_profile_version) VALUES($1,$2,$3,clock_timestamp(),'t0138-bench')", player, account.String(), server)
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Raw().Exec(ctx, "INSERT INTO player_directory_profiles(player_id,name,created_at,updated_at) VALUES($1,'Bench Hero',clock_timestamp(),clock_timestamp())", player)
	if err != nil {
		t.Fatal(err)
	}
	return player, account.String()
}

func benchHero(t *testing.T, tableID int64) d.Actor {
	t.Helper()
	params, err := d.CanonicalJSON(map[string]any{
		"player_id": 0, "partner_id": tableID, "table_id": tableID, "star": 3, "lev": 20, "color": 2,
		"skin_ids": map[string]any{}, "current_skin_id": 0, "illusion_skin_id": -1, "spirit_equip": []any{}, "spirit_item": []any{},
		"practice_attr": []any{0, 0, 0}, "equips": []any{0, 0, 0, 0, 0, 0}, "fumos": []any{0, 0, 0, 0, 0, 0}, "skills": []any{1, 1, 1, 1, 1, 1},
	})
	if err != nil {
		t.Fatal(err)
	}
	corpus, err := combatcorpus.Load()
	if err != nil {
		t.Fatal(err)
	}
	class, _, _ := corpus.FighterClass("partner", tableID)
	return d.Actor{Origin: d.Template, Kind: d.HeroActor, Identity: tableID, TableID: tableID, FighterClass: class, Params: params}
}

func benchSnapshot(t *testing.T, revision string, tableA int64) d.Snapshot {
	t.Helper()
	corpus, err := combatcorpus.Load()
	if err != nil {
		t.Fatal(err)
	}
	return d.Snapshot{
		Schema: d.SnapshotSchema, ProducerProfile: d.ProducerProfileID, Contract: d.ContractID,
		ContentRevision: revision, CorpusID: corpus.ID(), SourceArchiveSHA256: corpus.SourceArchiveSHA256(),
		TrustProfile: d.TrustProfileID, EntropyPolicy: d.EntropyPolicyVersion, AdapterPolicy: d.AdapterPolicyVersion,
		CollectionPolicy: d.CollectionPolicy, DecidedAt: time.Unix(1700000000, 0).UTC(),
		Battle:  d.Battle{CampaignType: 1, TeamA: []d.Actor{benchHero(t, tableA)}, WavesB: [][]d.Actor{{benchHero(t, 10001002)}}},
		Players: []d.PlayerContext{},
	}
}

func benchRandomHex(t *testing.T, count int) string {
	t.Helper()
	raw := make([]byte, count)
	if _, err := rand.Read(raw); err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(raw)
}

func benchUUID(t *testing.T) ids.UUID {
	t.Helper()
	id, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func benchInsertSnapshot(t *testing.T, ctx context.Context, pool *pg.Pool, snapshot d.Snapshot, revision string) (string, string) {
	t.Helper()
	raw, hash, err := snapshot.Canonical()
	if err != nil {
		t.Fatal(err)
	}
	corpus, err := combatcorpus.Load()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = pool.Raw().Exec(ctx, "INSERT INTO combat_snapshots(snapshot_hash,content_revision,rules_corpus_id,canonical) VALUES($1,$2,$3,$4) ON CONFLICT(snapshot_hash) DO NOTHING", hash, revision, corpus.ID(), raw); err != nil {
		t.Fatal(err)
	}
	return hash, corpus.ID()
}

func benchInsertSettledAttempt(t *testing.T, ctx context.Context, pool *pg.Pool, family, scope string, player int64, snapshotHash, corpusID string, startedAt time.Time) ids.UUID {
	t.Helper()
	attemptID := benchUUID(t)
	locator := family + "-" + benchRandomHex(t, 6)
	if _, err := pool.Raw().Exec(ctx, "INSERT INTO combat_locator_roots(domain_kind,authority_scope,domain_locator) VALUES($1,$2,$3)", family, scope, locator); err != nil {
		t.Fatal(err)
	}
	report := benchRandomHex(t, 32)
	if _, err := pool.Raw().Exec(ctx, "INSERT INTO combat_report_blobs(report_sha256,encoding,byte_length,report) VALUES($1,'JSON',2,decode('0000','hex'))", report); err != nil {
		t.Fatal(err)
	}
	resolution := benchRandomHex(t, 32)
	if _, err := pool.Raw().Exec(ctx, "INSERT INTO combat_resolutions(resolution_hash,attempt_id,report_sha256,canonical) VALUES($1,$2,$3,decode('0000','hex'))", resolution, attemptID.String(), report); err != nil {
		t.Fatal(err)
	}
	terminal := startedAt.Add(30 * time.Second)
	_, err := pool.Raw().Exec(ctx, "INSERT INTO combat_attempts(attempt_id,domain_kind,authority_scope,domain_locator,actor_player_id,gameplay_context_id,generation_ref,start_fingerprint,trust_profile_id,trust_profile_version,snapshot_hash,rules_corpus_version,entropy_policy_version,entropy_key_version,resolver_status,state,started_at,result_deadline,state_version,resolution_hash,terminal_kind,terminal_at,semantic_receipt_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,'SERVER_REPORT_AUTHORITATIVE_V1',1,$9,$10,'HMAC_SHA256_COUNTER_LUA_RANDOM_COMPAT_V1','t0138-bench-key','READY','TERMINAL',$11,$12,1,$13,'WIN',$14,$15)",
		attemptID.String(), family, scope, locator, player, benchUUID(t).String(), "t0138-bench-"+locator, benchRandomHex(t, 32),
		snapshotHash, corpusID, startedAt.UTC(), startedAt.Add(time.Hour).UTC(), resolution, terminal.UTC(), "t0138-receipt-"+locator)
	if err != nil {
		t.Fatal(err)
	}
	return attemptID
}

type deliveryBenchAuthority struct{ actor identity.ActorContext }

func (authority deliveryBenchAuthority) ResolveGameplayBearer(context.Context, string, time.Time) (identity.ActorContext, error) {
	return authority.actor, nil
}

func deliveryBenchHandler(t *testing.T, actor identity.ActorContext, runs *app.ClientBenchRuns, samples *app.RouteSamples) httpedge.Handler {
	t.Helper()
	admission, err := httpedge.NewAdmission(4)
	if err != nil {
		t.Fatal(err)
	}
	router := httpedge.NewRouter()
	dispatcher := stockruntime.ClientBattleUploadDispatcher{
		Authority: deliveryBenchAuthority{actor: actor},
		Service:   app.Service{Bench: runs, Samples: samples},
	}
	if err = router.Register(9901, dispatcher); err != nil {
		t.Fatal(err)
	}
	return httpedge.Handler{Limits: limits.Default(), Admission: admission, Operations: operation.Factory{Clock: clock.System{}}, Router: router}
}

// deliveryBenchPost sends one zlib multipart MID 9901 body, the transport the
// shipped overlay uses.
func deliveryBenchPost(t *testing.T, handler httpedge.Handler, payload []byte) *httptest.ResponseRecorder {
	t.Helper()
	var compressed bytes.Buffer
	writer := zlib.NewWriter(&compressed)
	if _, err := writer.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	part, err := form.CreateFormField("payload")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = part.Write(compressed.Bytes()); err != nil {
		t.Fatal(err)
	}
	if err = form.Close(); err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/", &body)
	request.Header.Set("Content-Type", form.FormDataContentType())
	response := httptest.NewRecorder()
	handler.ServeHTTP(response, request)
	return response
}

// deliveryBenchUploadBody renders the phone's answer to one job from the
// server reference, so every job matches unless divergent is set.
func deliveryBenchUploadBody(t *testing.T, wire app.BenchJobWire, reference d.BenchReference, divergent bool) map[string]any {
	t.Helper()
	report := reference.Report
	if divergent || len(report) == 0 {
		report = []byte(`{"diverged":true}`)
	}
	var raw json.RawMessage
	if json.Valid(report) && len(report) > 1 && report[0] == '{' {
		raw = json.RawMessage(report)
	} else {
		encoded, err := json.Marshal(string(report))
		if err != nil {
			t.Fatal(err)
		}
		raw = encoded
	}
	return map[string]any{
		"attempt_id": wire.AttemptID, "engine_abi": wire.EngineABI, "corpus_id": wire.CorpusID,
		"engine_ms": 120, "wall_ms": 140, "setup_ms": 20, "result": "UPLOADED",
		"outcome": map[string]any{
			"star": reference.Outcome.Star, "timed_out": reference.Outcome.TimedOut,
			"frames": reference.Outcome.Frames, "report_error": reference.Outcome.ReportError,
		},
		"report": raw, "draws": reference.Draws, "reseeds": reference.Reseeds,
	}
}

func deliveryBenchChunks(t *testing.T, wires []app.BenchJobWire, references []d.BenchReference, divergence int, region int64) [][]byte {
	t.Helper()
	chunks := make([][]byte, 0, (len(wires)+7)/8)
	for start := 0; start < len(wires); start += 8 {
		end := min(start+8, len(wires))
		uploads := make([]any, 0, end-start)
		for index := start; index < end; index++ {
			uploads = append(uploads, deliveryBenchUploadBody(t, wires[index], references[index], index == divergence))
		}
		envelope := map[string]any{
			"mid": 9901, "token": "bearer", "region": region, "v_": "1.0", "app_v": "1.0", "platform": 2,
			"uploads": uploads,
		}
		raw, err := json.Marshal(envelope)
		if err != nil {
			t.Fatal(err)
		}
		chunks = append(chunks, raw)
	}
	return chunks
}

// TestClientBenchNativeRun is CLIENT_BENCH_V2 on a fresh database: 20 real
// client battle jobs travel as real zlib MID 9901 bodies through the production
// edge, dispatcher and UploadClientResult. Nineteen match the server reference
// and one diverges, which writes replay evidence. No combat attempt,
// resolution or route sample is written, and the run answers from history after
// a restart.
func TestClientBenchNativeRun(t *testing.T) {
	pool, ctx := benchPool(t)
	revision := benchActiveRevision(t, ctx, pool)
	server := 970000 + time.Now().UnixNano()%1000
	player, account := benchServerAndAccount(t, ctx, pool, server)
	scope := "server:" + strconv.FormatInt(server, 10)

	topHash, topCorpus := benchInsertSnapshot(t, ctx, pool, benchSnapshot(t, revision, 10001001), revision)
	oneHash, oneCorpus := benchInsertSnapshot(t, ctx, pool, benchSnapshot(t, revision, 10001040), revision)
	now := time.Now().UTC()
	for index := 0; index < 20; index++ {
		benchInsertSettledAttempt(t, ctx, pool, "TOP_FLOOR", scope, player, topHash, topCorpus, now.Add(-time.Duration(index+1)*time.Hour))
		benchInsertSettledAttempt(t, ctx, pool, "ONE_ON_ONE", "GLOBAL", player, oneHash, oneCorpus, now.Add(-time.Duration(index+1)*time.Hour))
	}

	var resolutionsBefore int64
	if err := pool.Raw().QueryRow(ctx, "SELECT count(*) FROM combat_resolutions").Scan(&resolutionsBefore); err != nil {
		t.Fatal(err)
	}

	corpus, err := combatcorpus.Load()
	if err != nil {
		t.Fatal(err)
	}
	references := combatreference.Factory{Corpus: corpus}
	contextUUID := benchUUID(t)
	delivery := &benchDelivery{account: account, player: player, server: server, context: contextUUID.String()}
	root := t.TempDir()
	runs := app.NewClientBenchRuns(now)
	runs.Evidence = app.BenchEvidenceStore{Root: filepath.Join(root, "bench-evidence")}
	runs.History = app.BenchHistoryStore{Root: filepath.Join(root, "bench-runs"), EvidenceRoot: filepath.Join(root, "bench-evidence")}
	service := app.ClientBenchService{
		Runner: tx.Runner{DB: pool}, Store: combatstore.Store{}, Prepare: references, Resolver: references,
		Delivery: delivery, Directory: i4store.PlayerDirectoryReader{}, Runs: runs, Evidence: runs.Evidence,
	}

	started, err := service.Start(ctx, app.BenchStartRequest{
		PlayerID: player, ServerID: server, Battles: 20,
		Modes: []d.ModeKey{d.ModeTopFloor, d.ModeOneOnOne}, JIT: d.BenchJITOff,
	})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if started.BenchID == "" || !started.ProcessLocal || started.Player != player || started.Battles != 20 || started.PlayerName != "Bench Hero" {
		t.Fatalf("started %+v", started)
	}

	deadline := time.Now().Add(3 * time.Minute)
	var status app.ClientBenchStatus
	for {
		status, err = service.Status(started.BenchID)
		if err != nil {
			t.Fatalf("status: %v", err)
		}
		if status.State == string(d.BenchReady) || status.State == string(d.BenchFailed) {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("run did not prepare: %+v", status)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if status.State != string(d.BenchReady) || status.Delivery == nil {
		t.Fatalf("run %+v", status)
	}
	if status.Battles != 20 || status.PlayerName != "Bench Hero" || status.EngineABI != d.ClientEngineABI {
		t.Fatalf("labels %+v", status)
	}
	if status.Delivery.JobCount != 20 || status.Sent != 20 {
		t.Fatalf("jobs=%d sent=%d", status.Delivery.JobCount, status.Sent)
	}
	if len(delivery.batches) != 3 || len(delivery.batches[0]) != 8 || len(delivery.batches[1]) != 8 || len(delivery.batches[2]) != 4 {
		t.Fatalf("batches %v", len(delivery.batches))
	}

	run, found := runs.Get(started.BenchID)
	if !found || len(run.Wire) != 20 || len(run.References) != 20 {
		t.Fatalf("run %+v", run)
	}
	wires := make([]app.BenchJobWire, 0, 20)
	for _, batch := range delivery.batches {
		wires = append(wires, batch...)
	}
	if len(wires) != 20 {
		t.Fatalf("pushed %d wire jobs", len(wires))
	}
	for index, wire := range wires {
		if wire.BenchID != started.BenchID || wire.JobIndex != index || wire.Mode == "" || len(wire.PreparedInput) == 0 ||
			!json.Valid(wire.PreparedInput) || wire.Stream.Policy != d.ClientEntropyPolicyVersion || wire.DeadlineUnix <= 0 {
			t.Fatalf("wire %d %+v", index, wire)
		}
	}

	actorAccount, err := ids.ParseUUID(account)
	if err != nil {
		t.Fatal(err)
	}
	accountID, err := identity.AccountIDFrom(actorAccount)
	if err != nil {
		t.Fatal(err)
	}
	contextID, err := identity.ContextIDFrom(contextUUID)
	if err != nil {
		t.Fatal(err)
	}
	actor := identity.ActorContext{
		AccountID: accountID, ContextID: contextID, PlayerID: identity.PlayerID(player), LogicalServerID: identity.LogicalServerID(server),
	}
	samples := app.NewRouteSamples(now)
	handler := deliveryBenchHandler(t, actor, runs, samples)

	const divergence = 13
	chunks := deliveryBenchChunks(t, wires, run.References, divergence, int64(server))
	for _, chunk := range chunks {
		response := deliveryBenchPost(t, handler, chunk)
		if response.Code != http.StatusOK {
			t.Fatalf("chunk status=%d body=%s", response.Code, response.Body)
		}
		var body struct {
			Results []struct {
				AttemptID string `json:"attempt_id"`
				State     string `json:"state"`
			} `json:"results"`
		}
		if err = json.Unmarshal(response.Body.Bytes(), &body); err != nil {
			t.Fatalf("body %q: %v", response.Body, err)
		}
		if len(body.Results) == 0 {
			t.Fatalf("chunk without results: %s", response.Body)
		}
		for _, result := range body.Results {
			if result.State != "STORED" {
				t.Fatalf("result %s state=%s", result.AttemptID, result.State)
			}
		}
	}

	status, err = service.Status(started.BenchID)
	if err != nil {
		t.Fatal(err)
	}
	if status.Delivery.Stored != 20 || status.Delivery.Pending != 0 || !status.Delivery.Complete {
		t.Fatalf("delivery status %+v", status.Delivery)
	}
	if status.State != string(d.BenchDone) || status.FinishedAt.IsZero() {
		t.Fatalf("the finished run is not DONE: state=%s finished=%v", status.State, status.FinishedAt)
	}
	if status.Matches != 19 || status.Mismatches != 1 || len(status.MismatchIndexes) != 1 || status.MismatchIndexes[0] != divergence {
		t.Fatalf("comparison %+v", status.ClientBenchAggregate)
	}
	if status.Delivery.Matches != 19 || status.Delivery.Diverged != 1 {
		t.Fatalf("delivery comparison %+v", status.Delivery)
	}
	if len(status.Evidence) != 1 || status.Evidence[0].JobIndex != divergence {
		t.Fatalf("evidence refs %+v", status.Evidence)
	}
	if _, err = os.Stat(service.Evidence.Path(started.BenchID, divergence)); err != nil {
		t.Fatalf("evidence file missing: %v", err)
	}
	if status.ClientEngine.Samples != 20 || status.ClientEngine.MeanMS != 120 || status.Server.MedianMS <= 0 {
		t.Fatalf("engine timings %+v %+v", status.ClientEngine, status.Server)
	}
	if status.Delivery.RequestCount != len(chunks) || status.Delivery.TotalWallMS <= 0 || status.Delivery.ResultsPerSecond <= 0 {
		t.Fatalf("throughput %+v", status.Delivery)
	}
	if status.Delivery.PhoneWall.Samples != 20 || status.Delivery.PhoneWall.MeanMS != 140 ||
		status.Delivery.PhoneSetup.MeanMS != 20 || status.Delivery.OutsideEngine.MeanMS != 0 {
		t.Fatalf("phone timing wall=%+v setup=%+v outside=%+v", status.Delivery.PhoneWall, status.Delivery.PhoneSetup, status.Delivery.OutsideEngine)
	}
	if status.Delivery.Jobs[0].WallMS != 140 || status.Delivery.Jobs[0].SetupMS != 20 || status.Delivery.Jobs[0].ServerMS <= 0 {
		t.Fatalf("timing row %+v", status.Delivery.Jobs[0])
	}

	// A repeated upload of the same body is IDEMPOTENT and changes no count.
	repeat := deliveryBenchPost(t, handler, chunks[0])
	if repeat.Code != http.StatusOK {
		t.Fatalf("repeat status=%d body=%s", repeat.Code, repeat.Body)
	}
	status, err = service.Status(started.BenchID)
	if err != nil {
		t.Fatal(err)
	}
	if status.Delivery.Stored != 20 || status.Delivery.Duplicates == 0 {
		t.Fatalf("repeat status %+v", status.Delivery)
	}

	run, _ = runs.Get(started.BenchID)
	attemptIDs := make([]string, 0, len(run.Wire))
	for _, wire := range run.Wire {
		attemptIDs = append(attemptIDs, wire.AttemptID)
	}
	var attempts, resolutionsAfter int64
	if err = pool.Raw().QueryRow(ctx, "SELECT count(*) FROM combat_attempts WHERE attempt_id = ANY($1::uuid[])", attemptIDs).Scan(&attempts); err != nil {
		t.Fatal(err)
	}
	if err = pool.Raw().QueryRow(ctx, "SELECT count(*) FROM combat_resolutions").Scan(&resolutionsAfter); err != nil {
		t.Fatal(err)
	}
	if attempts != 0 || resolutionsAfter != resolutionsBefore {
		t.Fatalf("bench wrote combat rows: attempts=%d resolutions %d->%d", attempts, resolutionsBefore, resolutionsAfter)
	}
	if snapshot := samples.Snapshot(time.Now().UTC(), time.Hour); len(snapshot.ResolveDurations) != 0 || len(snapshot.AdmissionRefusals) != 0 {
		t.Fatalf("bench wrote route samples: %+v", snapshot)
	}

	// The finished run is history: a restarted process answers its status.
	restarted := app.NewClientBenchRuns(time.Now().UTC())
	restarted.History = runs.History
	restarted.Evidence = runs.Evidence
	restartedService := app.ClientBenchService{Runs: restarted, Evidence: restarted.Evidence}
	persisted, err := restartedService.Status(started.BenchID)
	if err != nil {
		t.Fatalf("persisted status: %v", err)
	}
	if persisted.ProcessLocal || persisted.Matches != 19 || persisted.Mismatches != 1 || persisted.PlayerName != "Bench Hero" || persisted.State != string(d.BenchDone) {
		t.Fatalf("persisted %+v", persisted)
	}
	history, err := restartedService.History()
	if err != nil || len(history) != 1 || history[0].BenchID != started.BenchID || history[0].Diverged != 1 || history[0].State != string(d.BenchDone) {
		t.Fatalf("history %+v err %v", history, err)
	}
	if !runs.CleanupDelivery(started.BenchID) {
		t.Fatal("delivery cleanup refused the finished run")
	}
	if !strings.EqualFold(status.AccountID, account) || status.PlayerID != player || status.LogicalServer != server {
		t.Fatalf("identity %+v", status)
	}
}
