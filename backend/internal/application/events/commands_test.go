package events

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/events"
	otadomain "gxb.local/backend/v2/internal/domain/otarelease"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func TestClaimWindowFor(t *testing.T) {
	settings := Settings{ClaimWindow: 24 * time.Hour}
	if got := claimWindowFor(events.Definition{Archetype: events.ArchetypeTieredClaim}, settings); got != 24*time.Hour {
		t.Fatalf("TIERED_CLAIM window = %s, want 24h", got)
	}
	if got := claimWindowFor(events.Definition{Archetype: events.ArchetypeRuleModifier}, settings); got != 24*time.Hour {
		t.Fatalf("RULE_MODIFIER keeps its window, got %s", got)
	}
	if got := claimWindowFor(events.Definition{Archetype: events.ArchetypeDisplay}, settings); got != 0 {
		t.Fatalf("DISPLAY window = %s, want 0", got)
	}
	if got := claimWindowFor(events.Definition{Archetype: events.ArchetypeExchange}, settings); got != 0 {
		t.Fatalf("EXCHANGE window = %s, want 0", got)
	}
	if got := claimWindowFor(events.Definition{Archetype: events.ArchetypeMinigame}, settings); got != 0 {
		t.Fatalf("MINIGAME default window = %s, want 0", got)
	}
	if got := claimWindowFor(events.Definition{Archetype: events.ArchetypeMinigame, ClaimWindowHours: 24}, settings); got != 24*time.Hour {
		t.Fatalf("declared claim window = %s, want 24h", got)
	}
	if got := claimWindowFor(events.Definition{Archetype: events.ArchetypeTieredClaim, ClaimWindowHours: 6}, settings); got != 6*time.Hour {
		t.Fatalf("a declared window overrides the setting, got %s", got)
	}
}

func TestParseDuration(t *testing.T) {
	cases := map[string]time.Duration{
		"1d": 24 * time.Hour, "3d": 72 * time.Hour, "7d": 7 * 24 * time.Hour,
		"14d": 14 * 24 * time.Hour, "30d": 30 * 24 * time.Hour, "36h": 36 * time.Hour, "1h": time.Hour,
	}
	for text, want := range cases {
		got, err := ParseDuration(text)
		if err != nil || got.Permanent || got.Span != want {
			t.Fatalf("%s: got %+v err %v", text, got, err)
		}
	}
	permanent, err := ParseDuration("permanent")
	if err != nil || !permanent.Permanent {
		t.Fatalf("permanent: %+v %v", permanent, err)
	}
	for _, text := range []string{"", "0d", "2d", "0h", "8761h", "-1h", "1.5h", "3 days"} {
		if _, err := ParseDuration(text); !errors.Is(err, ErrInvalidDuration) {
			t.Fatalf("%q must be refused, got %v", text, err)
		}
	}
}

func TestNextDayBoundary(t *testing.T) {
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	want := time.Date(2026, 11, 22, 21, 0, 0, 0, time.UTC)
	if got := NextDayBoundary(now); !got.Equal(want) {
		t.Fatalf("got %s want %s", got, want)
	}
	boundary := want
	if got := NextDayBoundary(boundary); !got.Equal(boundary.Add(24 * time.Hour)) {
		t.Fatalf("at the boundary got %s", got)
	}
}

func TestHookGate(t *testing.T) {
	definition := events.Definition{ActivityID: 1008, Revision: 1, Archetype: events.ArchetypeRuleModifier, Hooks: []events.Hook{{Kind: events.HookCampaignDropMultiplier, Scope: "normal", ItemKinds: []int64{1}, Multiplier: 2}}}
	empty, err := NewHookRegistry()
	if err != nil {
		t.Fatal(err)
	}
	refusal := hookGate(definition, empty)
	if refusal == nil || refusal.Code != CodeHookUnbuilt {
		t.Fatalf("empty registry must refuse EVENT_HOOK_UNBUILT, got %+v", refusal)
	}
	registered, err := NewHookRegistry(events.HookCampaignDropMultiplier)
	if err != nil {
		t.Fatal(err)
	}
	if refusal := hookGate(definition, registered); refusal != nil {
		t.Fatalf("registered hook must pass, got %+v", refusal)
	}
}

func TestCoverageGateListsMissingPaths(t *testing.T) {
	coverage := otadomain.CoversResult{
		Status:             otadomain.CoversMissing,
		MissingClientPaths: []string{"windows/activities/1071/main_grow_up.csb"},
		MissingLazyAssets:  []otadomain.LazyAsset{{Path: "images/activities/1071.png", MD5: "0123456789abcdef0123456789abcdef"}},
		MissingCodeVersion: "1.631.9",
	}
	refusal := coverageGate(coverage)
	if refusal == nil || refusal.Code != CodeClientContentMissed {
		t.Fatalf("got %+v", refusal)
	}
	encoded, err := json.Marshal(refusal.Detail)
	if err != nil {
		t.Fatal(err)
	}
	var detail struct {
		ClientPaths []string `json:"missing_client_paths"`
		Assets      []struct {
			Path string `json:"path"`
		} `json:"missing_lazy_assets"`
		CodeVersion string `json:"missing_code_version"`
	}
	if err := json.Unmarshal(encoded, &detail); err != nil {
		t.Fatal(err)
	}
	if len(detail.ClientPaths) != 1 || len(detail.Assets) != 1 || detail.Assets[0].Path != "images/activities/1071.png" || detail.CodeVersion != "1.631.9" {
		t.Fatalf("detail lost the missing lists: %s", encoded)
	}
	if coverageGate(otadomain.CoversResult{Status: otadomain.CoversCovered}) != nil {
		t.Fatal("COVERED must pass")
	}
}

func TestScopedServers(t *testing.T) {
	if _, err := scopedServers([]int64{1, 2}, "global"); err != nil {
		t.Fatalf("global: %v", err)
	}
	if _, err := scopedServers([]int64{2}, "server:1"); err == nil {
		t.Fatal("a server-scoped command must not schedule another server")
	}
	servers, err := scopedServers([]int64{1, 1, 1}, "server:1")
	if err != nil || len(servers) != 1 {
		t.Fatalf("dedupe: %v %v", servers, err)
	}
	if _, err := scopedServers(nil, "global"); err == nil {
		t.Fatal("an empty server list must be refused")
	}
	if _, err := scopedServers([]int64{1}, "team:1"); err == nil {
		t.Fatal("an invalid scope must be refused")
	}
}

func TestScheduleStart(t *testing.T) {
	now := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	got, err := scheduleStart("", now)
	if err != nil || !got.Equal(time.Date(2026, 11, 22, 21, 0, 0, 0, time.UTC)) {
		t.Fatalf("default start %s %v", got, err)
	}
	custom := "2026-12-01T05:00:00+08:00"
	got, err = scheduleStart(custom, now)
	if err != nil || !got.Equal(time.Date(2026, 11, 30, 21, 0, 0, 0, time.UTC)) {
		t.Fatalf("custom start %s %v", got, err)
	}
	if _, err := scheduleStart("tomorrow", now); err == nil {
		t.Fatal("a non-RFC3339 start must be refused")
	}
}

func TestRefusalCodes(t *testing.T) {
	if stale(7).Code != CodeStale {
		t.Fatal("stale revision must use EVENT_STALE")
	}
	if requireRevision(nil, 1) == nil || requireRevision(int64Ptr(1), 1) != nil || requireRevision(int64Ptr(2), 1) == nil {
		t.Fatal("revision check is wrong")
	}
	if overlapRefusal(1, 2).Code != CodeOverlap {
		t.Fatal("overlap must use EVENT_OVERLAP")
	}
	if refuse := operator.Refuse(CodeGiftUnsupported, "x", nil); refuse.Code != CodeGiftUnsupported {
		t.Fatal("gift refusal code")
	}
}

func int64Ptr(value int64) *int64 { return &value }

// TestScheduleRefusesADefinitionTheModuleListCannotServe reproduces the event
// 1109 state of 2026-11-30: a pre-guard DISPLAY revision owned revision 1, so
// the shipped MINIGAME deploy was refused as immutable and group 12 was
// scheduled against the DISPLAY body. The MID 229 projection drops such a row
// (activity.go Served branch), so the running event never listed.
func TestScheduleRefusesADefinitionTheModuleListCannotServe(t *testing.T) {
	at := time.Date(2026, 11, 30, 14, 0, 0, 0, time.UTC)
	definition := events.Definition{ActivityID: 1109, Revision: 1, Archetype: events.ArchetypeDisplay, DefaultDays: 9}
	hooks, err := NewHookRegistry()
	if err != nil {
		t.Fatal(err)
	}
	modules, err := NewModules(append(CoreModules(), Module{ActivityID: 1109, Archetype: events.ArchetypeMinigame, Minigame: testMinigameChild{}})...)
	if err != nil {
		t.Fatal(err)
	}
	commands := syncCommands(readinessStore{record: DefinitionRecord{ActivityID: 1109, Revision: 1, Body: definition}}, newSyncMemoryAudit(), hooks, syncCoverage{covered: true})
	commands.Modules = modules

	if _, err := commands.scheduleHandler(context.Background(), handlerScope(at), handlerCommand(t, "events.schedule", `{"activity_id":1109,"logical_server_ids":[1],"duration":"7d"}`)); err == nil {
		t.Fatal("a DISPLAY definition for a MINIGAME-owned activity must not schedule")
	} else if refusal := refusalOf(t, err); refusal.Code != CodeDefinitionInvalid {
		t.Fatalf("schedule refusal = %s", refusal.Code)
	}
	scope := handlerScope(at)
	scope.Tx = stubTx{}
	listed, err := commands.definitionListHandler(context.Background(), scope, handlerCommand(t, "events.definition.list", `{}`))
	if err != nil {
		t.Fatal(err)
	}
	result, ok := listed.(definitionListResult)
	if !ok || len(result.Definitions) != 1 || result.Definitions[0].Readiness != ReadinessArchetypeUnserved {
		t.Fatalf("list result = %+v", listed)
	}
}

type testMinigameChild struct{}

func (testMinigameChild) SettleMinigameTx(context.Context, tx.Tx, events.Occurrence, time.Time) error {
	return nil
}

func (testMinigameChild) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

// TestDefinitionArchetypeGate pins the servability law of the MID 229
// projection: a body carrying an archetype the module list does not serve for
// its activity id never lists, so deploy and schedule must both refuse it.
func TestDefinitionArchetypeGate(t *testing.T) {
	modules, err := NewModules(append(CoreModules(), Module{ActivityID: 1109, Archetype: events.ArchetypeMinigame, Minigame: testMinigameChild{}})...)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name       string
		definition events.Definition
		refused    bool
	}{
		{"module archetype matches", events.Definition{ActivityID: 1109, Revision: 1, Archetype: events.ArchetypeMinigame}, false},
		{"display shadows a built event", events.Definition{ActivityID: 1109, Revision: 1, Archetype: events.ArchetypeDisplay}, true},
		{"display for an unowned id", events.Definition{ActivityID: 1099, Revision: 1, Archetype: events.ArchetypeDisplay}, false},
		{"tiered claim for an unowned id", events.Definition{ActivityID: 1099, Revision: 1, Archetype: events.ArchetypeTieredClaim}, false},
		{"core module keeps its archetype", events.Definition{ActivityID: 1008, Revision: 1, Archetype: events.ArchetypeRuleModifier}, false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			refusal := definitionArchetypeGate(testCase.definition, modules)
			if testCase.refused != (refusal != nil) {
				t.Fatalf("refusal = %+v, want refused %v", refusal, testCase.refused)
			}
			if refusal != nil && refusal.Code != CodeDefinitionInvalid {
				t.Fatalf("code = %s, want %s", refusal.Code, CodeDefinitionInvalid)
			}
		})
	}
	hooks, err := NewHookRegistry()
	if err != nil {
		t.Fatal(err)
	}
	readiness, err := EvaluateReadiness(context.Background(), events.Definition{ActivityID: 1109, Revision: 1, Archetype: events.ArchetypeDisplay}, modules, hooks, syncCoverage{covered: true})
	if err != nil {
		t.Fatal(err)
	}
	if readiness.State != ReadinessArchetypeUnserved || readiness.Refusal() == nil {
		t.Fatalf("readiness = %+v, want %s with a refusal", readiness, ReadinessArchetypeUnserved)
	}
}

type stubTx struct{}

func (stubTx) QueryRow(context.Context, string, ...any) tx.Row { return nil }
func (stubTx) Exec(context.Context, string, ...any) (tx.CommandTag, error) {
	return nil, nil
}
func (stubTx) Commit(context.Context) error   { return nil }
func (stubTx) Rollback(context.Context) error { return nil }

func handlerScope(at time.Time) tx.Scope {
	return tx.Scope{Tx: stubTx{}, Operation: operation.Context{StartedAt: at}}
}

func handlerCommand(t *testing.T, name string, payload string) operator.Command {
	t.Helper()
	command, err := operator.NewCommand(name, operator.Envelope{Principal: "root", Role: operator.RoleRoot, Scope: "global", Reason: "unit test", SemanticKey: "unit-" + name}, json.RawMessage(payload))
	if err != nil {
		t.Fatal(err)
	}
	return command
}

func refusalOf(t *testing.T, err error) *operator.Refusal {
	t.Helper()
	var refusal *operator.Refusal
	if !errors.As(err, &refusal) {
		t.Fatalf("want a refusal, got %v", err)
	}
	return refusal
}

func TestScheduleHandlerRefusesNonPositiveActivity(t *testing.T) {
	commands := Commands{}
	command := handlerCommand(t, "events.schedule", `{"activity_id":0,"logical_server_ids":[1],"duration":"1d"}`)
	_, err := commands.scheduleHandler(context.Background(), handlerScope(time.Now().UTC()), command)
	if refusal := refusalOf(t, err); refusal.Code != CodePayloadInvalid {
		t.Fatalf("code = %s, want %s", refusal.Code, CodePayloadInvalid)
	}
}

func TestDefinitionListRefusesNegativeActivity(t *testing.T) {
	commands := Commands{}
	command := handlerCommand(t, "events.definition.list", `{"activity_id":-1}`)
	_, err := commands.definitionListHandler(context.Background(), handlerScope(time.Now().UTC()), command)
	if refusal := refusalOf(t, err); refusal.Code != CodePayloadInvalid {
		t.Fatalf("code = %s, want %s", refusal.Code, CodePayloadInvalid)
	}
}

func TestDecodeMutation(t *testing.T) {
	occurrenceID, groupID, err := decodeMutation([]byte(`{"occurrence_id":7}`))
	if err != nil || occurrenceID != 7 || groupID != 0 {
		t.Fatalf("occurrence: %d %d %v", occurrenceID, groupID, err)
	}
	occurrenceID, groupID, err = decodeMutation([]byte(`{"group_id":9}`))
	if err != nil || occurrenceID != 0 || groupID != 9 {
		t.Fatalf("group: %d %d %v", occurrenceID, groupID, err)
	}
	if _, _, err := decodeMutation([]byte(`{}`)); err == nil {
		t.Fatal("an empty target must be refused")
	}
	if _, _, err := decodeMutation([]byte(`{"occurrence_id":7,"group_id":9}`)); err == nil {
		t.Fatal("both targets must be refused")
	}
	if _, err := decodeOccurrence([]byte(`{"group_id":9}`)); err == nil {
		t.Fatal("cancel must not accept a group id")
	}
}

func TestScheduleHandlerRefusesUnknownScope(t *testing.T) {
	commands := Commands{}
	command := handlerCommand(t, "events.schedule", `{"activity_id":1008,"logical_server_ids":[1],"duration":"1d","scope":"team"}`)
	_, err := commands.scheduleHandler(context.Background(), handlerScope(time.Now().UTC()), command)
	if refusal := refusalOf(t, err); refusal.Code != CodePayloadInvalid {
		t.Fatalf("code = %s, want %s", refusal.Code, CodePayloadInvalid)
	}
}

func TestScheduleGlobalRefusesServerList(t *testing.T) {
	commands := Commands{}
	command := handlerCommand(t, "events.schedule", `{"activity_id":1008,"duration":"1d","scope":"global","logical_server_ids":[1]}`)
	_, err := commands.scheduleHandler(context.Background(), handlerScope(time.Now().UTC()), command)
	if refusal := refusalOf(t, err); refusal.Code != CodePayloadInvalid {
		t.Fatalf("code = %s, want %s", refusal.Code, CodePayloadInvalid)
	}
}

func TestGroupStateFor(t *testing.T) {
	at := time.Date(2026, 11, 23, 12, 0, 0, 0, time.UTC)
	if got := groupStateFor(at.Add(time.Hour), at); got != events.GroupScheduled {
		t.Fatalf("future start state = %s", got)
	}
	if got := groupStateFor(at.Add(-time.Hour), at); got != events.GroupRunning {
		t.Fatalf("started state = %s", got)
	}
}

var errSettingsFault = errors.New("settings read timed out")

type failingSettingsStore struct {
	Store
	occurrence *events.Occurrence
}

func (store failingSettingsStore) LockOccurrenceTx(context.Context, tx.Tx, int64) (*events.Occurrence, error) {
	return store.occurrence, nil
}

func (failingSettingsStore) EnsureSettingsTx(context.Context, tx.Tx, int64, time.Time) (Settings, error) {
	return Settings{}, errSettingsFault
}

type currencyItemCatalogue struct{ unknown int64 }

func (catalogue currencyItemCatalogue) CheckRewardsTx(_ context.Context, _ tx.Queryer, lines []events.RewardLine) error {
	for _, line := range lines {
		if line.Kind == events.RewardKindItem && line.ItemID == catalogue.unknown {
			return economy.ErrUnknownResource
		}
	}
	return nil
}

// TestDeployRefusesACurrencyItemTheCatalogueCannotDebit covers CPO-24
// deploy-time validation: a stored CLEAR item the content cannot resolve would
// fail every player's occurrence-end debit, so deploy must refuse the revision.
func TestDeployRefusesACurrencyItemTheCatalogueCannotDebit(t *testing.T) {
	commands := deployCommandsWith(coreModules(t), newSyncMemoryStore(), &countingContent{revision: "rev-cpo-24"})
	commands.Catalogue = currencyItemCatalogue{unknown: 999999}
	at := time.Date(2026, 12, 6, 4, 0, 0, 0, time.UTC)
	definition, err := events.ParseDefinition([]byte(`{"activity_id":2399,"revision":1,"archetype":"DISPLAY","client_requirements":{},"default_days":3,"currency_carryover":"CLEAR","currency_item_ids":[50001692,999999]}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := commands.Deploy(context.Background(), stubTx{}, "unit-clear-unknown-item", definition, at); err == nil {
		t.Fatal("deploy stored a CLEAR item the catalogue cannot resolve")
	} else if refusal := refusalOf(t, err); refusal.Code != CodeDefinitionInvalid || !strings.Contains(refusal.Message, "catalogue") {
		t.Fatalf("refusal = %+v, want %s naming the catalogue", refusal, CodeDefinitionInvalid)
	}
}

func TestEndNowReturnsSettingsFaultRaw(t *testing.T) {
	at := time.Date(2026, 11, 22, 12, 0, 0, 0, time.UTC)
	endsAt := at.Add(time.Hour)
	claimUntil := at.Add(2 * time.Hour)
	occurrence := &events.Occurrence{ID: 9, LogicalServerID: 1, ActivityID: 1071, StartsAt: at.Add(-time.Hour), EndsAt: &endsAt, ClaimUntil: &claimUntil, Revision: 1}
	commands := Commands{Store: failingSettingsStore{occurrence: occurrence}}
	command := handlerCommand(t, "events.end_now", `{"occurrence_id":9}`)
	command.Envelope.ExpectedRevision = int64Ptr(1)
	_, err := commands.endNowHandler(context.Background(), handlerScope(at), command)
	if err == nil || !errors.Is(err, errSettingsFault) {
		t.Fatalf("want the raw settings fault, got %v", err)
	}
	var refusal *operator.Refusal
	if errors.As(err, &refusal) {
		t.Fatalf("a settings fault must not be a refusal: %+v", refusal)
	}
}

type failingCatalogueCheck struct{ err error }

func (f failingCatalogueCheck) CheckCatalogueTx(context.Context, tx.Queryer, int64, string) error {
	return f.err
}

type stubMinigameHandler struct{}

func (stubMinigameHandler) HandleMinigameTx(context.Context, MutationScope, []byte) ([]byte, error) {
	return nil, nil
}
func (stubMinigameHandler) SettleMinigameTx(context.Context, tx.Tx, events.Occurrence, time.Time) error {
	return nil
}
func (stubMinigameHandler) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

type listReadinessStore struct {
	Store
	records []DefinitionRecord
}

func (s listReadinessStore) ListDefinitionsTx(_ context.Context, _ tx.Queryer, activityID int64, _ int) ([]DefinitionRecord, error) {
	if activityID == 0 {
		return s.records, nil
	}
	var out []DefinitionRecord
	for _, r := range s.records {
		if r.ActivityID == activityID {
			out = append(out, r)
		}
	}
	return out, nil
}

func (s listReadinessStore) LatestDefinitionTx(_ context.Context, _ tx.Queryer, activityID int64) (*DefinitionRecord, error) {
	for _, r := range s.records {
		if r.ActivityID == activityID {
			copyRecord := r
			return &copyRecord, nil
		}
	}
	return nil, nil
}

func TestDefinitionListIsolatesReadinessErrorPerRow(t *testing.T) {
	at := time.Date(2026, 12, 8, 1, 0, 0, 0, time.UTC)
	badID := int64(99201)
	goodID := int64(99202)
	fault := errors.New("catalogue fault:\n\tboom")
	modules, err := NewModules(append(CoreModules(), Module{
		ActivityID: badID,
		Archetype:  events.ArchetypeMinigame,
		Minigame:   stubMinigameHandler{},
		Catalogue:  failingCatalogueCheck{err: fault},
	})...)
	if err != nil {
		t.Fatal(err)
	}
	badDef, err := events.ParseDefinition([]byte(`{"activity_id":99201,"revision":1,"archetype":"MINIGAME","client_requirements":{},"default_days":3}`))
	if err != nil {
		t.Fatal(err)
	}
	goodDef, err := events.ParseDefinition([]byte(`{"activity_id":99202,"revision":1,"archetype":"DISPLAY","client_requirements":{},"default_days":3}`))
	if err != nil {
		t.Fatal(err)
	}
	store := listReadinessStore{records: []DefinitionRecord{
		{ActivityID: badID, Revision: 1, Body: badDef, SHA256: "sha-bad", ContentRevision: strings.Repeat("a", 64), DeployedAt: at},
		{ActivityID: goodID, Revision: 1, Body: goodDef, SHA256: "sha-good", ContentRevision: strings.Repeat("a", 64), DeployedAt: at},
	}}
	commands := deployCommandsWith(modules, store, &countingContent{revision: strings.Repeat("a", 64)})
	commands.Coverage = syncCoverage{covered: true}

	scope := handlerScope(at)
	scope.Tx = stubTx{}
	listed, err := commands.definitionListHandler(context.Background(), scope, handlerCommand(t, "events.definition.list", `{}`))
	if err != nil {
		t.Fatalf("definition.list failed on single bad row: %v", err)
	}
	result := listed.(definitionListResult)
	if len(result.Definitions) != 2 {
		t.Fatalf("definitions len = %d, want 2", len(result.Definitions))
	}
	byID := map[int64]DefinitionSummary{}
	for _, item := range result.Definitions {
		byID[item.ActivityID] = item
	}
	if byID[badID].Readiness != ReadinessError {
		t.Fatalf("bad row readiness = %q, want %q", byID[badID].Readiness, ReadinessError)
	}
	if byID[badID].ReadinessDetail != "catalogue fault: boom" {
		t.Fatalf("bad row detail = %q, want single-line sanitized detail", byID[badID].ReadinessDetail)
	}
	if byID[goodID].Readiness != ReadinessReady || byID[goodID].ReadinessDetail != "" {
		t.Fatalf("good row = %+v, want READY with empty detail", byID[goodID])
	}
	if _, err := commands.schedulableDefinition(context.Background(), stubTx{}, badID); !errors.Is(err, fault) {
		t.Fatalf("schedule gate must keep refusing bad row, got %v", err)
	}
}

func TestBoundedReadinessDetail(t *testing.T) {
	if got := boundedReadinessDetail(nil); got != fallbackReadinessDetail {
		t.Fatalf("nil = %q", got)
	}
	if got := boundedReadinessDetail(errors.New("dial postgres://user:pass@localhost/db")); got != fallbackReadinessDetail {
		t.Fatalf("dsn leak = %q", got)
	}
	if got := boundedReadinessDetail(errors.New("bad password=secret")); got != fallbackReadinessDetail {
		t.Fatalf("password leak = %q", got)
	}
	long := strings.Repeat("é", 200) // 400 UTF-8 bytes
	got := boundedReadinessDetail(errors.New(long))
	if len(got) > maxReadinessDetailBytes || !utf8.ValidString(got) || len(got) == 0 {
		t.Fatalf("bounded utf8 = len %d valid=%v", len(got), utf8.ValidString(got))
	}
}
