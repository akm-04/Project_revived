//go:build postgres

package operatorapi_test

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/http"
	"os"
	"strings"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/operatorapi"
	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/operatorstore"
	"gxb.local/backend/v2/internal/adapters/postgres/summonstore"
	"gxb.local/backend/v2/internal/application/operator"
	appsummon "gxb.local/backend/v2/internal/application/summon"
	d "gxb.local/backend/v2/internal/domain/summon"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func summonTuningPool(t *testing.T) *pg.Pool {
	t.Helper()
	dsn := os.Getenv("GXB_T0006_DSN")
	if dsn == "" {
		t.Skip("GXB_T0006_DSN required (createdb + goose -dir migrations <dsn> up)")
	}
	pool, err := pg.Open(context.Background(), dsn, pg.PoolSettings{MaxConns: 4, MaxConnLifetime: time.Hour, MaxConnIdleTime: time.Minute, HealthCheckPeriod: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	preserveOverlaySingleton(t, pool, "summon_tuning")
	return pool
}

func summonTuningHandler(t *testing.T, pool *pg.Pool) operatorapi.Handler {
	t.Helper()
	commands := appsummon.TuningCommands{Store: summonstore.Store{}, Content: contentstore.Store{Queryer: pool}}
	reads := appsummon.TuningReadService{Runner: tx.Runner{DB: pool}, Operations: operation.Factory{Clock: clock.System{}}, Store: summonstore.Store{}}
	module, err := commands.Module().BindCommands(commands.Handlers())
	if err != nil {
		t.Fatal(err)
	}
	module, err = module.BindReads(map[string]operator.ReadHandler{
		appsummon.ReadTuningGet:       operatorapi.SummonTuningCurrent(reads),
		appsummon.ReadTuningStatus:    operatorapi.SummonTuningCurrent(reads),
		appsummon.ReadTuningRevisions: operatorapi.SummonTuningRevisions(reads),
	})
	if err != nil {
		t.Fatal(err)
	}
	registry, err := operator.NewRegistry(module)
	if err != nil {
		t.Fatal(err)
	}
	bus := operator.Bus{Runner: tx.Runner{DB: pool}, Clock: clock.System{}, Store: operatorstore.Store{}, Handlers: registry.Handlers()}
	return operatorapi.Handler{Bus: bus, Token: "secret", Reads: registry.Reads(), Modules: registry.Modules()}
}

func summonTuningStatus(t *testing.T, handler operatorapi.Handler) appsummon.TuningResult {
	t.Helper()
	recorder := nativeGet(t, handler, "/operator/v1/reads/"+appsummon.ReadTuningGet)
	if recorder.Code != http.StatusOK {
		t.Fatalf("get: %d %s", recorder.Code, recorder.Body)
	}
	var status appsummon.TuningResult
	if err := json.Unmarshal(recorder.Body.Bytes(), &status); err != nil {
		t.Fatalf("get body=%s: %v", recorder.Body, err)
	}
	return status
}

func summonTuningIsFactory(document d.Tuning) bool {
	return document.Version == 1 && document.Partner == 0 && document.SmallSuperChance == 0 && len(document.Main) == 0 && document.JuicePerPull == nil
}

// resetSummonTuning leaves the overlay at the factory document for the next test.
func resetSummonTuning(t *testing.T, handler operatorapi.Handler) appsummon.TuningResult {
	t.Helper()
	status := summonTuningStatus(t, handler)
	if summonTuningIsFactory(status.Document) {
		return status
	}
	revision := status.Revision
	recorder := nativePost(t, handler, appsummon.CommandTuningReset, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native factory", SemanticKey: newKey(t), ExpectedRevision: &revision}, map[string]any{}))
	if recorder.Code != http.StatusOK {
		t.Fatalf("reset: %d %s", recorder.Code, recorder.Body)
	}
	return summonTuningStatus(t, handler)
}

func summonTuningDocument(chance int64) map[string]any {
	return map[string]any{
		"version":                      1,
		"small_super_chance_per_10000": chance,
		"partner_id":                   int64(10001001),
	}
}

func TestSummonTuningModuleCatalogueCarriesTheWritersAndReads(t *testing.T) {
	pool := summonTuningPool(t)
	handler := summonTuningHandler(t, pool)
	recorder := nativeGet(t, handler, "/operator/v1/modules")
	if recorder.Code != http.StatusOK {
		t.Fatalf("modules: %d %s", recorder.Code, recorder.Body)
	}
	var body struct {
		Modules []operator.Module `json:"modules"`
	}
	if err := json.Unmarshal(recorder.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	for _, module := range body.Modules {
		if module.ID != "tuning" {
			continue
		}
		commands := map[string]bool{}
		for _, command := range module.Commands {
			commands[command.Name] = true
		}
		reads := map[string]bool{}
		for _, read := range module.Reads {
			reads[read.Name] = true
		}
		for _, name := range []string{appsummon.CommandTuningSet, appsummon.CommandTuningRestore, appsummon.CommandTuningReset} {
			if !commands[name] {
				t.Fatalf("tuning module lost command %q", name)
			}
		}
		for _, name := range []string{appsummon.ReadTuningGet, appsummon.ReadTuningStatus, appsummon.ReadTuningRevisions} {
			if !reads[name] {
				t.Fatalf("tuning module lost read %q", name)
			}
		}
		return
	}
	t.Fatal("the tuning module is not in the CLI/GUI catalogue")
}

func TestSummonTuningSetReplayStaleScopeKeepLastGoodAndRestore(t *testing.T) {
	pool := summonTuningPool(t)
	handler := summonTuningHandler(t, pool)
	t.Cleanup(func() { resetSummonTuning(t, handler) })
	status := resetSummonTuning(t, handler)

	revision := status.Revision
	envelope := nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native set", SemanticKey: newKey(t), ExpectedRevision: &revision}
	body := nativeBody(t, envelope, summonTuningDocument(5000))
	first := nativePost(t, handler, appsummon.CommandTuningSet, body)
	if first.Code != http.StatusOK {
		t.Fatalf("set: %d %s", first.Code, first.Body)
	}
	var applied struct {
		State  string `json:"state"`
		Result struct {
			Revision int64 `json:"revision"`
		} `json:"result"`
	}
	if err := json.Unmarshal(first.Body.Bytes(), &applied); err != nil {
		t.Fatal(err)
	}
	if applied.State != operator.StateApplied || applied.Result.Revision != revision+1 {
		t.Fatalf("set reply=%s", first.Body)
	}

	var payloadText string
	var payloadVersion int16
	if err := pool.Raw().QueryRow(context.Background(), `SELECT payload::text,payload_version FROM summon_tuning WHERE singleton`).Scan(&payloadText, &payloadVersion); err != nil {
		t.Fatalf("summon_tuning read: %v", err)
	}
	var stored d.Tuning
	if err := json.Unmarshal([]byte(payloadText), &stored); err != nil {
		t.Fatalf("summon_tuning payload=%s: %v", payloadText, err)
	}
	if payloadVersion != 1 || stored.Version != 1 || stored.SmallSuperChance != 5000 || stored.Partner != 10001001 {
		t.Fatalf("summon_tuning version=%d document=%+v", payloadVersion, stored)
	}
	gameplay, found, err := (summonstore.Store{}).TuningTx(context.Background(), pool)
	if err != nil || !found {
		t.Fatalf("summonstore TuningTx found=%v err=%v", found, err)
	}
	if gameplay.Version != 1 || gameplay.SmallSuperChance != 5000 || gameplay.Partner != 10001001 {
		t.Fatalf("summonstore read = %+v", gameplay)
	}

	replay := nativePost(t, handler, appsummon.CommandTuningSet, body)
	if replay.Code != http.StatusOK || !strings.Contains(replay.Body.String(), `"replayed":true`) {
		t.Fatalf("replay: %d %s", replay.Code, replay.Body)
	}
	if got := summonTuningStatus(t, handler); got.Revision != revision+1 || got.Document.Partner != 10001001 {
		t.Fatalf("status after replay=%+v", got)
	}

	conflict := nativePost(t, handler, appsummon.CommandTuningSet, nativeBody(t, envelope, summonTuningDocument(5001)))
	if conflict.Code != http.StatusConflict || routeCode(t, conflict.Body.Bytes()) != operator.CodeKeyReused {
		t.Fatalf("key reuse: %d %s", conflict.Code, conflict.Body)
	}

	staleRevision := revision
	stale := nativePost(t, handler, appsummon.CommandTuningSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "stale", SemanticKey: newKey(t), ExpectedRevision: &staleRevision}, summonTuningDocument(5002)))
	if stale.Code != http.StatusConflict || routeCode(t, stale.Body.Bytes()) != operator.CodeRevisionStale {
		t.Fatalf("stale: %d %s", stale.Code, stale.Body)
	}

	missing := nativePost(t, handler, appsummon.CommandTuningSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "missing", SemanticKey: newKey(t)}, summonTuningDocument(5003)))
	if missing.Code != http.StatusConflict || routeCode(t, missing.Body.Bytes()) != appsummon.CodeTuningRevisionRequired {
		t.Fatalf("missing revision: %d %s", missing.Code, missing.Body)
	}

	local := nativePost(t, handler, appsummon.CommandTuningSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "server:1", Reason: "local", SemanticKey: newKey(t), ExpectedRevision: &revision}, summonTuningDocument(5004)))
	if local.Code != http.StatusConflict || routeCode(t, local.Body.Bytes()) != appsummon.CodeTuningScopeNotGlobal {
		t.Fatalf("server scope: %d %s", local.Code, local.Body)
	}

	current := summonTuningStatus(t, handler)
	currentRevision := current.Revision
	unknownField := summonTuningDocument(5005)
	unknownField["extra"] = true
	refused := nativePost(t, handler, appsummon.CommandTuningSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "unknown field", SemanticKey: newKey(t), ExpectedRevision: &currentRevision}, unknownField))
	if refused.Code != http.StatusConflict || routeCode(t, refused.Body.Bytes()) != appsummon.CodeTuningPayloadInvalid {
		t.Fatalf("unknown field: %d %s", refused.Code, refused.Body)
	}

	invalidVersion := map[string]any{"version": 2, "partner_id": int64(10001001)}
	refused = nativePost(t, handler, appsummon.CommandTuningSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "invalid version", SemanticKey: newKey(t), ExpectedRevision: &currentRevision}, invalidVersion))
	if refused.Code != http.StatusConflict || routeCode(t, refused.Body.Bytes()) != appsummon.CodeTuningPayloadInvalid {
		t.Fatalf("invalid version: %d %s", refused.Code, refused.Body)
	}

	catalogInvalid := map[string]map[string]any{
		"unknown hero":     {"version": 1, "partner_id": 99999999},
		"unknown featured": {"version": 1, "medium_featured_cohort": []any{99999999}},
	}
	for name, payload := range catalogInvalid {
		refused = nativePost(t, handler, appsummon.CommandTuningSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: name, SemanticKey: newKey(t), ExpectedRevision: &currentRevision}, payload))
		if refused.Code != http.StatusConflict || routeCode(t, refused.Body.Bytes()) != appsummon.CodeTuningPayloadInvalid {
			t.Fatalf("%s: %d %s", name, refused.Code, refused.Body)
		}
	}

	after := summonTuningStatus(t, handler)
	if after.Revision != current.Revision || after.Document.Partner != 10001001 || after.Document.SmallSuperChance != 5000 {
		t.Fatalf("an invalid payload changed the overlay: %+v", after)
	}

	// A catalog change can make a historical revision invalid; restore must
	// refuse it and leave the history head untouched.
	invalidRevision := after.Revision + 1
	invalidHistory := `{"version":1,"partner_id":99999999}`
	if _, err := pool.Raw().Exec(context.Background(), `INSERT INTO operator_tuning_history(overlay,revision,payload,payload_version,command_key,applied_command,applied_at) VALUES('summon',$1,$2::jsonb,1,$3,'tuning.summon.set',now())`, invalidRevision, invalidHistory, newKey(t)); err != nil {
		t.Fatalf("catalog-invalid history insert: %v", err)
	}
	refused = nativePost(t, handler, appsummon.CommandTuningRestore, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "catalog-invalid restore", SemanticKey: newKey(t), ExpectedRevision: &invalidRevision}, map[string]int64{"revision": invalidRevision}))
	if refused.Code != http.StatusConflict || routeCode(t, refused.Body.Bytes()) != appsummon.CodeTuningPayloadInvalid {
		t.Fatalf("catalog-invalid restore: %d %s", refused.Code, refused.Body)
	}
	var head int64
	if err := pool.Raw().QueryRow(context.Background(), `SELECT max(revision) FROM operator_tuning_history WHERE overlay='summon'`).Scan(&head); err != nil {
		t.Fatalf("history head: %v", err)
	}
	if head != invalidRevision {
		t.Fatalf("a refused restore appended revision %d", head)
	}

	// The factory reset writes a new revision; restore brings the earlier set back.
	factory := resetSummonTuning(t, handler)
	restored := nativePost(t, handler, appsummon.CommandTuningRestore, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native restore", SemanticKey: newKey(t), ExpectedRevision: &factory.Revision}, map[string]int64{"revision": revision + 1}))
	if restored.Code != http.StatusOK {
		t.Fatalf("restore: %d %s", restored.Code, restored.Body)
	}
	restoredStatus := summonTuningStatus(t, handler)
	if restoredStatus.Revision != factory.Revision+1 || restoredStatus.RestoredFrom != revision+1 {
		t.Fatalf("restored status=%+v", restoredStatus)
	}
	if restoredStatus.Document.Partner != 10001001 || restoredStatus.Document.SmallSuperChance != 5000 {
		t.Fatalf("restore did not write the old document: %+v", restoredStatus.Document)
	}

	unknown := nativePost(t, handler, appsummon.CommandTuningRestore, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native unknown", SemanticKey: newKey(t), ExpectedRevision: &restoredStatus.Revision}, map[string]int64{"revision": 999999}))
	if unknown.Code != http.StatusConflict || routeCode(t, unknown.Body.Bytes()) != appsummon.CodeTuningRevisionUnknown {
		t.Fatalf("unknown revision: %d %s", unknown.Code, unknown.Body)
	}
}

func TestSummonTuningRevisionsReadNewestFirstWithTheStoredDigest(t *testing.T) {
	pool := summonTuningPool(t)
	handler := summonTuningHandler(t, pool)
	t.Cleanup(func() { resetSummonTuning(t, handler) })
	status := resetSummonTuning(t, handler)

	revision := status.Revision
	set := nativePost(t, handler, appsummon.CommandTuningSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native history", SemanticKey: newKey(t), ExpectedRevision: &revision}, summonTuningDocument(5000)))
	if set.Code != http.StatusOK {
		t.Fatalf("set: %d %s", set.Code, set.Body)
	}
	recorder := nativeGet(t, handler, "/operator/v1/reads/"+appsummon.ReadTuningRevisions+"?limit=2")
	if recorder.Code != http.StatusOK {
		t.Fatalf("revisions read: %d %s", recorder.Code, recorder.Body)
	}
	var result appsummon.TuningRevisionsResult
	if err := json.Unmarshal(recorder.Body.Bytes(), &result); err != nil {
		t.Fatalf("revisions body=%s: %v", recorder.Body, err)
	}
	if len(result.Revisions) != 2 || result.Revisions[0].Revision != revision+1 || result.Revisions[1].Revision != revision {
		t.Fatalf("revisions are not the two newest first: %+v", result.Revisions)
	}
	if result.Revisions[0].Command != appsummon.CommandTuningSet || len(result.Revisions[0].Digest) != 64 {
		t.Fatalf("newest row=%+v", result.Revisions[0])
	}

	var payloadText, digest string
	if err := pool.Raw().QueryRow(context.Background(), `SELECT payload::text,payload_sha256 FROM operator_tuning_history WHERE overlay='summon' AND revision=$1`, revision+1).Scan(&payloadText, &digest); err != nil {
		t.Fatalf("history row read: %v", err)
	}
	sum := sha256.Sum256([]byte(payloadText))
	if hex.EncodeToString(sum[:]) != digest || digest != result.Revisions[0].Digest {
		t.Fatalf("history digest does not cover the stored payload")
	}

	badLimit := nativeGet(t, handler, "/operator/v1/reads/"+appsummon.ReadTuningRevisions+"?limit=101")
	if badLimit.Code != http.StatusConflict || routeCode(t, badLimit.Body.Bytes()) != operator.CodeReadInvalid {
		t.Fatalf("limit 101: %d %s", badLimit.Code, badLimit.Body)
	}
}

func TestSummonTuningSetDaySequenceAndTiersRoundTrip(t *testing.T) {
	pool := summonTuningPool(t)
	handler := summonTuningHandler(t, pool)
	t.Cleanup(func() { resetSummonTuning(t, handler) })
	status := resetSummonTuning(t, handler)
	revision := status.Revision
	payload := map[string]any{
		"version":                              1,
		"medium_featured_order":                "manual",
		"medium_featured_schedule":             []int64{10001034, 10001041, 10001034},
		"medium_featured_schedule_start":       "2026-12-01",
		"small_ten_super_chance_per_10000":     int64(100),
		"medium_ten_super_chance_per_10000":    int64(2000),
		"medium_ten_featured_chance_per_10000": int64(700),
		"hero_star_weights":                    map[string]int64{"1": 1000, "2": 3000, "3": 6000},
		"ten_hero_star_weights":                map[string]int64{"1": 0, "2": 0, "3": 10000},
		"small_ten_guarantee":                  "none",
		"medium_ten_guarantee":                 "item",
		"magic_fragment_weights":               map[string]int64{"5": 5000, "10": 3000, "25": 1500, "50": 500},
	}
	envelope := nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "native day sequence and tiers", SemanticKey: newKey(t), ExpectedRevision: &revision}
	set := nativePost(t, handler, appsummon.CommandTuningSet, nativeBody(t, envelope, payload))
	if set.Code != http.StatusOK {
		t.Fatalf("set: %d %s", set.Code, set.Body)
	}
	got := summonTuningStatus(t, handler)
	document := got.Document
	if got.Revision != revision+1 || document.MediumFeaturedOrder != "manual" || len(document.MediumFeaturedSchedule) != 3 || document.MediumFeaturedSchedule[1] != 10001041 || document.MediumFeaturedScheduleStart != "2026-12-01" {
		t.Fatalf("day sequence status=%+v", got)
	}
	if document.SmallTenSuperChance != 100 || document.MediumTenSuperChance != 2000 || document.MediumTenFeaturedChance != 700 {
		t.Fatalf("ten chances=%+v", document)
	}
	if document.HeroStarWeights["2"] != 3000 || document.TenHeroStarWeights["3"] != 10000 || document.SmallTenGuarantee != "none" || document.MediumTenGuarantee != "item" {
		t.Fatalf("tiers=%+v", document)
	}
	if document.MagicFragmentWeights["5"] != 5000 || len(document.MagicFragmentWeights) != 4 {
		t.Fatalf("magic weights=%+v", document.MagicFragmentWeights)
	}

	badRevision := got.Revision
	bad := map[string]any{"version": 1, "medium_featured_order": "manual", "medium_featured_schedule": []int64{99999999}, "medium_featured_schedule_start": "2026-12-01"}
	refused := nativePost(t, handler, appsummon.CommandTuningSet, nativeBody(t, nativeEnvelope{Principal: "root", Role: "root", Scope: "global", Reason: "outside cohort", SemanticKey: newKey(t), ExpectedRevision: &badRevision}, bad))
	if refused.Code != http.StatusConflict || routeCode(t, refused.Body.Bytes()) != appsummon.CodeTuningPayloadInvalid {
		t.Fatalf("outside cohort: %d %s", refused.Code, refused.Body)
	}
	if after := summonTuningStatus(t, handler); after.Revision != got.Revision {
		t.Fatalf("a refused schedule wrote revision %d", after.Revision)
	}
}
