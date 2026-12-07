package topfloortuning

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type tuningFakeTx struct{ tx.Tx }

type tuningFakeStore struct {
	current   TuningRevision
	found     bool
	revisions map[int64]TuningRevision
	inserted  []TuningRevision
}

func (fake *tuningFakeStore) TuningRevisionCurrentTx(context.Context, tx.Queryer, bool) (TuningRevision, bool, error) {
	return fake.current, fake.found, nil
}

func (fake *tuningFakeStore) TuningRevisionTx(_ context.Context, _ tx.Queryer, revision int64) (TuningRevision, bool, error) {
	row, found := fake.revisions[revision]
	return row, found, nil
}

func (fake *tuningFakeStore) TuningRevisionHistoryTx(context.Context, tx.Queryer, int) ([]TuningRevision, error) {
	return nil, nil
}

func (fake *tuningFakeStore) InsertTuningRevisionTx(_ context.Context, _ tx.Tx, row TuningRevision) error {
	fake.inserted = append(fake.inserted, row)
	return nil
}

func tuningTestScope() tx.Scope {
	return tx.Scope{Tx: tuningFakeTx{}, Operation: operation.Context{StartedAt: time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC)}}
}

func tuningTestCommand(name, scope string, revision *int64, payload string) operator.Command {
	return operator.Command{
		ModuleCommand: name,
		Envelope: operator.Envelope{
			Principal: "root", Role: operator.RoleRoot, Scope: scope,
			Reason: "unit test", SemanticKey: "topfloor-tuning-key", ExpectedRevision: revision,
		},
		Payload: json.RawMessage(payload),
	}
}

func tuningTestRevision(value int64) *int64 { return &value }

func tuningTestRefusal(t *testing.T, err error) string {
	t.Helper()
	var refusal *operator.Refusal
	if !errors.As(err, &refusal) {
		t.Fatalf("want a typed refusal, got %v", err)
	}
	return refusal.Code
}

func TestTopFloorTuningSetRefusesInvalidDocuments(t *testing.T) {
	store := &tuningFakeStore{found: true, current: TuningRevision{Revision: 4, Document: FactoryTuning()}}
	handler := TuningCommands{Store: store}.Handlers()[CommandTuningSet]
	scope := tuningTestScope()
	tooManyRows := TuningDocument{Version: 1}
	for index := 0; index <= MaxTuningBanRows; index++ {
		tooManyRows.Bans = append(tooManyRows.Bans, TuningBanRow{ModeID: 1, RotationNumber: int64(index + 1), BannedTableIDs: []int64{1}})
	}
	tooManyRowsRaw, err := json.Marshal(tooManyRows)
	if err != nil {
		t.Fatal(err)
	}
	tooManyIDs := make([]int64, 0, MaxTuningBanIDs+1)
	for index := 0; index <= MaxTuningBanIDs; index++ {
		tooManyIDs = append(tooManyIDs, int64(index+1))
	}
	tooManyIDsRaw, err := json.Marshal(TuningDocument{Version: 1, Bans: []TuningBanRow{{ModeID: 1, RotationNumber: 1, BannedTableIDs: tooManyIDs}}})
	if err != nil {
		t.Fatal(err)
	}
	payloads := map[string]string{
		"unknown field":    `{"version":1,"bans":[],"extra":true}`,
		"wrong version":    `{"version":2,"bans":[]}`,
		"mode zero":        `{"version":1,"bans":[{"mode_id":0,"rotation_number":1,"banned_table_ids":[1]}]}`,
		"mode seven":       `{"version":1,"bans":[{"mode_id":7,"rotation_number":1,"banned_table_ids":[1]}]}`,
		"rotation zero":    `{"version":1,"bans":[{"mode_id":1,"rotation_number":0,"banned_table_ids":[1]}]}`,
		"rotation too big": fmt.Sprintf(`{"version":1,"bans":[{"mode_id":1,"rotation_number":%d,"banned_table_ids":[1]}]}`, MaxTuningRotationNumber+1),
		"empty ids":        `{"version":1,"bans":[{"mode_id":1,"rotation_number":1,"banned_table_ids":[]}]}`,
		"zero id":          `{"version":1,"bans":[{"mode_id":1,"rotation_number":1,"banned_table_ids":[0]}]}`,
		"duplicate id":     `{"version":1,"bans":[{"mode_id":1,"rotation_number":1,"banned_table_ids":[2,2]}]}`,
		"duplicate pair":   `{"version":1,"bans":[{"mode_id":1,"rotation_number":1,"banned_table_ids":[1]},{"mode_id":1,"rotation_number":1,"banned_table_ids":[2]}]}`,
		"trailing data":    `{"version":1,"bans":[]}{"x":1}`,
		"not an object":    `[]`,
	}
	for name, payload := range payloads {
		_, err := handler(context.Background(), scope, tuningTestCommand(CommandTuningSet, "global", tuningTestRevision(4), payload))
		if code := tuningTestRefusal(t, err); code != CodeTuningPayloadInvalid {
			t.Fatalf("%s: refusal = %q, want %q", name, code, CodeTuningPayloadInvalid)
		}
	}
	for name, raw := range map[string][]byte{"too many rows": tooManyRowsRaw, "too many ids": tooManyIDsRaw} {
		_, err := handler(context.Background(), scope, tuningTestCommand(CommandTuningSet, "global", tuningTestRevision(4), string(raw)))
		if code := tuningTestRefusal(t, err); code != CodeTuningPayloadInvalid {
			t.Fatalf("%s: refusal = %q, want %q", name, code, CodeTuningPayloadInvalid)
		}
	}
	if len(store.inserted) != 0 {
		t.Fatalf("an invalid document wrote %d revisions", len(store.inserted))
	}
}

func TestTopFloorTuningSetNormalisesRowsForAStableDigest(t *testing.T) {
	store := &tuningFakeStore{found: true, current: TuningRevision{Revision: 4, Document: FactoryTuning()}}
	handler := TuningCommands{Store: store}.Handlers()[CommandTuningSet]
	payload := `{"version":1,"bans":[{"mode_id":3,"rotation_number":2,"banned_table_ids":[9,3]},{"mode_id":1,"rotation_number":5,"banned_table_ids":[8]},{"mode_id":1,"rotation_number":2,"banned_table_ids":[7,1]}]}`
	result, err := handler(context.Background(), tuningTestScope(), tuningTestCommand(CommandTuningSet, "global", tuningTestRevision(4), payload))
	if err != nil {
		t.Fatal(err)
	}
	applied := result.(TuningResult)
	want := []TuningBanRow{
		{ModeID: 1, RotationNumber: 2, BannedTableIDs: []int64{1, 7}},
		{ModeID: 1, RotationNumber: 5, BannedTableIDs: []int64{8}},
		{ModeID: 3, RotationNumber: 2, BannedTableIDs: []int64{3, 9}},
	}
	if len(applied.Document.Bans) != len(want) {
		t.Fatalf("normalised rows = %+v", applied.Document.Bans)
	}
	for index := range want {
		got := applied.Document.Bans[index]
		if got.ModeID != want[index].ModeID || got.RotationNumber != want[index].RotationNumber || !slices.Equal(got.BannedTableIDs, want[index].BannedTableIDs) {
			t.Fatalf("row %d = %+v, want %+v", index, got, want[index])
		}
	}
	if applied.Revision != 5 || len(store.inserted) != 1 || store.inserted[0].Revision != 5 {
		t.Fatalf("set result = %+v inserted = %+v", applied, store.inserted)
	}
}

func TestTopFloorTuningSetRequiresGlobalScopeAndExpectedRevision(t *testing.T) {
	store := &tuningFakeStore{found: true, current: TuningRevision{Revision: 4, Document: FactoryTuning()}}
	handler := TuningCommands{Store: store}.Handlers()[CommandTuningSet]
	scope := tuningTestScope()
	payload := `{"version":1,"bans":[{"mode_id":1,"rotation_number":1,"banned_table_ids":[1]}]}`
	if _, err := handler(context.Background(), scope, tuningTestCommand(CommandTuningSet, "server:1", tuningTestRevision(4), payload)); tuningTestRefusal(t, err) != CodeTuningScopeNotGlobal {
		t.Fatalf("server scope refusal = %q", tuningTestRefusal(t, err))
	}
	if _, err := handler(context.Background(), scope, tuningTestCommand(CommandTuningSet, "global", nil, payload)); tuningTestRefusal(t, err) != CodeTuningRevisionRequired {
		t.Fatalf("missing revision refusal = %q", tuningTestRefusal(t, err))
	}
	if _, err := handler(context.Background(), scope, tuningTestCommand(CommandTuningSet, "global", tuningTestRevision(3), payload)); tuningTestRefusal(t, err) != operator.CodeRevisionStale {
		t.Fatalf("stale refusal = %q", tuningTestRefusal(t, err))
	}
	if len(store.inserted) != 0 {
		t.Fatalf("a refused set wrote %d revisions", len(store.inserted))
	}
}

func TestTopFloorTuningRestoreWritesTheOldDocumentAsNextRevision(t *testing.T) {
	old := TuningDocument{Version: 1, Bans: []TuningBanRow{{ModeID: 2, RotationNumber: 3, BannedTableIDs: []int64{9, 4}}}}
	store := &tuningFakeStore{
		found:     true,
		current:   TuningRevision{Revision: 6, Document: FactoryTuning()},
		revisions: map[int64]TuningRevision{3: {Revision: 3, Document: old}, 4: {Revision: 4, Document: TuningDocument{Version: 1, Bans: []TuningBanRow{{ModeID: 7, RotationNumber: 1, BannedTableIDs: []int64{1}}}}}},
	}
	handler := TuningCommands{Store: store}.Handlers()[CommandTuningRestore]
	scope := tuningTestScope()
	result, err := handler(context.Background(), scope, tuningTestCommand(CommandTuningRestore, "global", tuningTestRevision(6), `{"revision":3}`))
	if err != nil {
		t.Fatal(err)
	}
	applied := result.(TuningResult)
	if applied.Revision != 7 || applied.RestoredFrom != 3 || len(applied.Document.Bans) != 1 || !slices.Equal(applied.Document.Bans[0].BannedTableIDs, []int64{4, 9}) {
		t.Fatalf("restore result = %+v", applied)
	}
	if _, err = handler(context.Background(), scope, tuningTestCommand(CommandTuningRestore, "global", tuningTestRevision(6), `{"revision":999}`)); tuningTestRefusal(t, err) != CodeTuningRevisionUnknown {
		t.Fatalf("unknown restore refusal = %q", tuningTestRefusal(t, err))
	}
	if _, err = handler(context.Background(), scope, tuningTestCommand(CommandTuningRestore, "global", tuningTestRevision(6), `{"revision":4}`)); tuningTestRefusal(t, err) != CodeTuningPayloadInvalid {
		t.Fatalf("invalid stored restore refusal = %q", tuningTestRefusal(t, err))
	}
}

func TestTopFloorTuningResetWritesFactoryDocument(t *testing.T) {
	store := &tuningFakeStore{found: true, current: TuningRevision{Revision: 9, Document: TuningDocument{Version: 1, Bans: []TuningBanRow{{ModeID: 1, RotationNumber: 1, BannedTableIDs: []int64{1}}}}}}
	handler := TuningCommands{Store: store}.Handlers()[CommandTuningReset]
	result, err := handler(context.Background(), tuningTestScope(), tuningTestCommand(CommandTuningReset, "global", tuningTestRevision(9), `{}`))
	if err != nil {
		t.Fatal(err)
	}
	applied := result.(TuningResult)
	if applied.Revision != 10 || len(applied.Document.Bans) != 0 {
		t.Fatalf("reset result = %+v", applied)
	}
}
