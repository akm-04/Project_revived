//go:build postgres

package clientbench_test

import (
	"bytes"
	"compress/zlib"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/combatreference"
	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/combatstore"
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

// T0074's native proof: a bench run on a migrated, content-deployed disposable
// database seeded with settled attempts for TOP_FLOOR and ONE_ON_ONE. The run
// reads the real sample store, rebuilds prepared inputs, records server
// references, pushes at most eight jobs per batch and answers the status read
// with the comparison the operator sees. No attempt, reward or counter changes.

type benchDelivery struct {
	account string
	player  int64
	server  int64
	batches [][]app.BenchJobWire
}

func (delivery *benchDelivery) Target(context.Context, string) (app.BenchTarget, bool, error) {
	return app.BenchTarget{AccountID: delivery.account, PlayerID: delivery.player, LogicalServerID: delivery.server}, true, nil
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
	pool, err := pg.Open(ctx, dsn, pg.PoolSettings{MaxConns: 4, MaxConnLifetime: time.Minute, MaxConnIdleTime: time.Minute, HealthCheckPeriod: time.Second, ApplicationName: "t0074-client-bench"})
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
	_, err = pool.Raw().Exec(ctx, "INSERT INTO logical_servers(logical_server_id,name,first_opened_at,directory_visible,existing_login_allowed,new_character_allowed,next_player_id,max_player_id,state_version,created_at) VALUES($1,'T0074 client bench',clock_timestamp(),true,true,true,$2,$3,1,clock_timestamp())", server, player, (server+1)*100000-1)
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Raw().Exec(ctx, "INSERT INTO accounts(account_id,account_uid,status,created_at) VALUES($1,$2,'ACTIVE',clock_timestamp())", account.String(), "t0074-bench-"+account.String())
	if err != nil {
		t.Fatal(err)
	}
	_, err = pool.Raw().Exec(ctx, "INSERT INTO players(player_id,account_id,logical_server_id,created_at,bootstrap_profile_version) VALUES($1,$2,$3,clock_timestamp(),'t0074-bench')", player, account.String(), server)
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
	_, err := pool.Raw().Exec(ctx, "INSERT INTO combat_attempts(attempt_id,domain_kind,authority_scope,domain_locator,actor_player_id,gameplay_context_id,generation_ref,start_fingerprint,trust_profile_id,trust_profile_version,snapshot_hash,rules_corpus_version,entropy_policy_version,entropy_key_version,resolver_status,state,started_at,result_deadline,state_version,resolution_hash,terminal_kind,terminal_at,semantic_receipt_id) VALUES($1,$2,$3,$4,$5,$6,$7,$8,'SERVER_REPORT_AUTHORITATIVE_V1',1,$9,$10,'HMAC_SHA256_COUNTER_LUA_RANDOM_COMPAT_V1','t0074-bench-key','READY','TERMINAL',$11,$12,1,$13,'WIN',$14,$15)",
		attemptID.String(), family, scope, locator, player, benchUUID(t).String(), "t0074-bench-"+locator, benchRandomHex(t, 32),
		snapshotHash, corpusID, startedAt.UTC(), startedAt.Add(time.Hour).UTC(), resolution, terminal.UTC(), "t0074-receipt-"+locator)
	if err != nil {
		t.Fatal(err)
	}
	return attemptID
}

func benchFlipHash(hash string) string {
	if hash[0] == '0' {
		return "1" + hash[1:]
	}
	return "0" + hash[1:]
}

// deliveryBenchDelivery is the harness channel in the native test: it records
// every pushed batch so the fake phone can post them as real MID 9901 bodies.
type deliveryBenchDelivery struct {
	target app.BenchTarget
	pushes []app.BenchPush
}

func (delivery *deliveryBenchDelivery) Target(context.Context, string) (app.BenchTarget, bool, error) {
	return delivery.target, true, nil
}

func (delivery *deliveryBenchDelivery) Push(_ context.Context, _ app.BenchTarget, push app.BenchPush) error {
	delivery.pushes = append(delivery.pushes, push)
	return nil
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

func deliveryBenchUploadBody(t *testing.T, attemptID, engineABI, corpusID string) map[string]any {
	t.Helper()
	return map[string]any{
		"attempt_id": attemptID, "engine_abi": engineABI, "corpus_id": corpusID, "engine_ms": 120,
		"wall_ms": 140, "setup_ms": 20, "result": "UPLOADED",
		"outcome": map[string]any{"star": 1, "timed_out": false, "frames": 100, "report_error": false},
		"report":  json.RawMessage(`{"winner":1}`), "draws": 3, "reseeds": 0,
	}
}

func deliveryBenchChunks(t *testing.T, jobs []app.BenchJobWire, region int64) [][]byte {
	t.Helper()
	chunks := make([][]byte, 0, (len(jobs)+7)/8)
	for start := 0; start < len(jobs); start += 8 {
		end := min(start+8, len(jobs))
		uploads := make([]any, 0, end-start)
		for _, job := range jobs[start:end] {
			uploads = append(uploads, deliveryBenchUploadBody(t, job.AttemptID, job.EngineABI, job.CorpusID))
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

// TestClientBenchDeliveryNative proves the delivery-throughput mode on a fresh
// database: 50 generated jobs travel as real zlib MID 9901 bodies through the
// production edge, dispatcher and UploadClientResult, every one is STORED, and
// no combat attempt, resolution or route sample is written.
func TestClientBenchDeliveryNative(t *testing.T) {
	pool, ctx := benchPool(t)
	revision := benchActiveRevision(t, ctx, pool)
	server := 970000 + time.Now().UnixNano()%1000
	player, account := benchServerAndAccount(t, ctx, pool, server)
	scope := "server:" + strconv.FormatInt(server, 10)

	topHash, topCorpus := benchInsertSnapshot(t, ctx, pool, benchSnapshot(t, revision, 10001001), revision)
	oneHash, oneCorpus := benchInsertSnapshot(t, ctx, pool, benchSnapshot(t, revision, 10001040), revision)
	now := time.Now().UTC()
	for index := 0; index < 25; index++ {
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
	delivery := &deliveryBenchDelivery{target: app.BenchTarget{
		AccountID: account, PlayerID: player, LogicalServerID: server, ContextID: contextUUID.String(),
	}}
	runs := app.NewClientBenchRuns(now)
	service := app.ClientBenchService{Runner: tx.Runner{DB: pool}, Store: combatstore.Store{}, Prepare: references, Resolver: references, Delivery: delivery, Runs: runs}

	started, err := service.Start(ctx, app.BenchStartRequest{
		AccountID: account, Kind: d.BenchKindDelivery, Jobs: 50,
		Modes: []d.ModeKey{d.ModeTopFloor, d.ModeOneOnOne}, JIT: d.BenchJITOff,
	})
	if err != nil {
		t.Fatalf("start: %v", err)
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
			t.Fatalf("delivery run did not prepare: %+v", status)
		}
		time.Sleep(50 * time.Millisecond)
	}
	if status.State != string(d.BenchReady) || status.Delivery == nil {
		t.Fatalf("delivery run %+v", status)
	}
	if status.Delivery.JobCount != 50 || status.Sent != 50 {
		t.Fatalf("jobs=%d sent=%d", status.Delivery.JobCount, status.Sent)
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

	wires := make([]app.BenchJobWire, 0, 50)
	for _, push := range delivery.pushes {
		wires = append(wires, push.Jobs...)
	}
	if len(wires) != 50 {
		t.Fatalf("pushed %d wire jobs", len(wires))
	}
	chunks := deliveryBenchChunks(t, wires, int64(server))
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
	if status.Delivery.Stored != 50 || status.Delivery.Pending != 0 || !status.Delivery.Complete {
		t.Fatalf("delivery status %+v", status.Delivery)
	}
	if status.Delivery.RequestCount != len(chunks) || status.Delivery.TimeToArrival.Samples != 50 {
		t.Fatalf("requests=%d arrival=%+v", status.Delivery.RequestCount, status.Delivery.TimeToArrival)
	}
	if status.Delivery.TotalWallMS <= 0 || status.Delivery.ResultsPerSecond <= 0 {
		t.Fatalf("throughput wall=%d rate=%f", status.Delivery.TotalWallMS, status.Delivery.ResultsPerSecond)
	}

	// A repeated upload of the same body is IDEMPOTENT and adds no STORED.
	repeat := deliveryBenchPost(t, handler, chunks[0])
	if repeat.Code != http.StatusOK {
		t.Fatalf("repeat status=%d body=%s", repeat.Code, repeat.Body)
	}
	status, err = service.Status(started.BenchID)
	if err != nil {
		t.Fatal(err)
	}
	if status.Delivery.Stored != 50 || status.Delivery.Duplicates == 0 {
		t.Fatalf("repeat status %+v", status.Delivery)
	}

	attemptIDs := make([]string, 0, len(wires))
	for _, wire := range wires {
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
	if !runs.CleanupDelivery(started.BenchID) {
		t.Fatal("delivery cleanup refused the finished run")
	}
}

func TestClientBenchNativeRun(t *testing.T) {
	pool, ctx := benchPool(t)
	revision := benchActiveRevision(t, ctx, pool)
	server := 960000 + time.Now().UnixNano()%1000
	player, account := benchServerAndAccount(t, ctx, pool, server)
	scope := "server:" + strconv.FormatInt(server, 10)

	topHash, topCorpus := benchInsertSnapshot(t, ctx, pool, benchSnapshot(t, revision, 10001001), revision)
	oneHash, oneCorpus := benchInsertSnapshot(t, ctx, pool, benchSnapshot(t, revision, 10001040), revision)

	now := time.Now().UTC()
	benchInsertSettledAttempt(t, ctx, pool, "TOP_FLOOR", scope, player, topHash, topCorpus, now.Add(-3*time.Hour))
	benchInsertSettledAttempt(t, ctx, pool, "TOP_FLOOR", scope, player, topHash, topCorpus, now.Add(-2*time.Hour))
	benchInsertSettledAttempt(t, ctx, pool, "ONE_ON_ONE", "GLOBAL", player, oneHash, oneCorpus, now.Add(-3*time.Hour))
	benchInsertSettledAttempt(t, ctx, pool, "ONE_ON_ONE", "GLOBAL", player, oneHash, oneCorpus, now.Add(-2*time.Hour))

	corpus, err := combatcorpus.Load()
	if err != nil {
		t.Fatal(err)
	}
	references := combatreference.Factory{Corpus: corpus}
	delivery := &benchDelivery{account: account, player: player, server: server}
	runs := app.NewClientBenchRuns(now)
	service := app.ClientBenchService{Runner: tx.Runner{DB: pool}, Store: combatstore.Store{}, Prepare: references, Resolver: references, Delivery: delivery, Runs: runs}

	started, err := service.Start(ctx, app.BenchStartRequest{AccountID: account, PerMode: 2, Modes: []d.ModeKey{d.ModeTopFloor, d.ModeOneOnOne, d.ModeArena}, JIT: d.BenchJITOff})
	if err != nil {
		t.Fatalf("start: %v", err)
	}
	if started.BenchID == "" || !started.ProcessLocal || started.Player != int64(player) {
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
			t.Fatalf("run did not finish: %+v", status)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if status.State != string(d.BenchReady) {
		t.Fatalf("run failed: %+v", status)
	}
	if status.JobCount != 4 || status.Sent != 4 || len(delivery.batches) != 1 || len(delivery.batches[0]) != 4 {
		t.Fatalf("jobs %d sent %d batches %v", status.JobCount, status.Sent, len(delivery.batches))
	}
	run, found := runs.Get(started.BenchID)
	if !found || len(run.References) != 4 || len(run.Wire) != 4 {
		t.Fatalf("run %+v", run)
	}
	for index, wire := range run.Wire {
		if wire.BenchID != started.BenchID || wire.JobIndex != index || wire.Mode == "" || len(wire.PreparedInput) == 0 ||
			!json.Valid(wire.PreparedInput) || wire.Stream.Policy != d.ClientEntropyPolicyVersion || wire.DeadlineUnix <= 0 {
			t.Fatalf("wire %d %+v", index, wire)
		}
	}

	reference := run.References[0]
	matching := d.BenchUpload{
		BenchID: started.BenchID, JobIndex: 0, Result: d.BenchUploaded, Outcome: reference.Outcome,
		ReportSHA256: reference.ReportSHA256, Draws: reference.Draws, Reseeds: reference.Reseeds,
		EngineMS: 1000, WallMS: 1200, Frames: reference.Outcome.Frames, JIT: d.BenchJITOff, Prefix: d.BenchPrefixSRC64, Device: "native test",
	}
	if err = matching.Validate(); err != nil {
		t.Fatalf("matching upload: %v", err)
	}
	if _, err = service.Record(account, matching); err != nil {
		t.Fatalf("record matching: %v", err)
	}
	mismatching := matching
	mismatching.JobIndex = 1
	mismatching.ReportSHA256 = benchFlipHash(reference.ReportSHA256)
	if _, err = service.Record(account, mismatching); err != nil {
		t.Fatalf("record mismatching: %v", err)
	}
	declined := d.BenchUpload{
		BenchID: started.BenchID, JobIndex: 2, Result: d.BenchDeclined, DeclineReason: d.DeclineLoadError,
		EngineMS: 0, WallMS: 1500, JIT: d.BenchJITOff, Prefix: d.BenchPrefixSRC32, Device: "native test",
	}
	if err = declined.Validate(); err != nil {
		t.Fatalf("declined upload: %v", err)
	}
	if _, err = service.Record(account, declined); err != nil {
		t.Fatalf("record declined: %v", err)
	}
	if _, err = service.Record(account, d.BenchUpload{BenchID: started.BenchID, JobIndex: 9}); err == nil {
		t.Fatal("a job index outside the run was recorded")
	}
	if _, err = service.Record("bbbbbbbb-2222-4222-8222-bbbbbbbbbbbb", matching); err == nil {
		t.Fatal("a foreign account recorded an upload")
	}
	// T51 A-258: a changed repeat of a stored index is refused and the stored
	// result stands; a result for a job past its deadline is refused.
	conflicting := matching
	conflicting.ReportSHA256 = benchFlipHash(matching.ReportSHA256)
	if _, err = service.Record(account, conflicting); !errors.Is(err, d.ErrBenchInvalidRequest) {
		t.Fatalf("a conflicting repeat was %v", err)
	}
	if _, err = service.Record(account, matching); err != nil {
		t.Fatalf("an identical retry after the conflict was %v", err)
	}
	runs.Update(started.BenchID, func(run *app.BenchRun) { run.Jobs[3].DeadlineUnix = 1 })
	expired := d.BenchUpload{
		BenchID: started.BenchID, JobIndex: 3, Result: d.BenchDeclined, DeclineReason: d.DeclineTimeout,
		JIT: d.BenchJITOff, Prefix: d.BenchPrefixSRC32, Device: "native test",
	}
	if err = expired.Validate(); err != nil {
		t.Fatalf("expired upload: %v", err)
	}
	if _, err = service.Record(account, expired); !errors.Is(err, d.ErrBenchInvalidRequest) {
		t.Fatalf("a result past its deadline was %v", err)
	}

	status, err = service.Status(started.BenchID)
	if err != nil {
		t.Fatal(err)
	}
	if status.Done != 3 || status.Declined != 1 || status.Pending != 1 || status.Matches != 1 || status.Mismatches != 1 {
		t.Fatalf("overall status %+v", status)
	}
	if len(status.MismatchIndexes) != 1 || status.MismatchIndexes[0] != 1 {
		t.Fatalf("mismatch indexes %v", status.MismatchIndexes)
	}
	if status.ClientEngine.Samples != 2 || status.ClientEngine.MedianMS != 1000 || status.Server.Samples != 2 {
		t.Fatalf("latency %+v %+v", status.ClientEngine, status.Server)
	}
	if len(status.Modes) != 3 || status.Modes[0].Mode != d.ModeTopFloor || status.Modes[1].Mode != d.ModeOneOnOne || status.Modes[2].Mode != d.ModeArena {
		t.Fatalf("modes %+v", status.Modes)
	}
	if !status.Modes[2].NoSample || status.Modes[2].Jobs != 0 || status.Modes[2].Sent != 0 {
		t.Fatalf("a mode without a settled attempt %+v", status.Modes[2])
	}
	if status.Modes[0].Matches != 1 || status.Modes[0].Mismatches != 1 || status.Modes[0].Declined != 0 {
		t.Fatalf("top floor %+v", status.Modes[0])
	}
	if status.Modes[1].Declined != 1 || status.Modes[1].Pending != 1 || status.Modes[1].DeclinedByReason[string(d.DeclineLoadError)] != 1 {
		t.Fatalf("one on one %+v", status.Modes[1])
	}
	if !strings.EqualFold(status.AccountID, account) || status.PlayerID != int64(player) || status.LogicalServer != server {
		t.Fatalf("identity %+v", status)
	}
}
