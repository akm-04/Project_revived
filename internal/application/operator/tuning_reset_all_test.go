package operator

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"gxb.local/backend/v2/internal/foundation/tx"
)

func tuningResetAllEnvelope() Envelope {
	return Envelope{Principal: "root", Role: RoleRoot, Scope: "global", Reason: "reset every tuning overlay", SemanticKey: "reset-all-key"}
}

func tuningResetAllCommand(t *testing.T, payload string) Command {
	t.Helper()
	command, err := NewCommand(CommandTuningResetAll, tuningResetAllEnvelope(), json.RawMessage(payload))
	if err != nil {
		t.Fatal(err)
	}
	return command
}

func tuningResetAllReader(revision int64) TuningRevisionReader {
	return func(context.Context, tx.Queryer) (int64, error) {
		return revision, nil
	}
}

func tuningResetAllHandlers(overlays []string, transaction *tuningSavepointTransaction, refusing string) map[string]Handler {
	handlers := make(map[string]Handler, len(overlays))
	for _, overlay := range overlays {
		overlay := overlay
		handlers[tuningCommandPrefix+overlay+tuningResetSuffix] = func(_ context.Context, scope tx.Scope, command Command) (any, error) {
			fake, ok := scope.Tx.(*tuningSavepointTransaction)
			if !ok {
				return nil, errors.New("the test transaction is missing")
			}
			fake.calls = append(fake.calls, overlay)
			if overlay == refusing {
				return nil, Refuse("TUNING_"+strings.ToUpper(overlay)+"_REFUSED", "the overlay refused", nil)
			}
			fake.journal[overlay] = true
			return map[string]any{"revision": int64(4)}, nil
		}
	}
	return handlers
}

func tuningResetAllReads(overlays []string) map[string]TuningRevisionReader {
	reads := make(map[string]TuningRevisionReader, len(overlays))
	for _, overlay := range overlays {
		reads[overlay] = tuningResetAllReader(3)
	}
	return reads
}

func tuningResetAllModule(t *testing.T, overlays []string, transaction *tuningSavepointTransaction, refusing string) TuningResetAll {
	t.Helper()
	set, err := NewTuningResetAll(tuningResetAllHandlers(overlays, transaction, refusing), tuningResetAllReads(overlays), nil)
	if err != nil {
		t.Fatal(err)
	}
	return set
}

func testTuningScope(transaction *tuningSavepointTransaction) tx.Scope {
	return tx.Scope{Tx: transaction}
}

func TestNewTuningResetAllFailsWhenASetHasNoReset(t *testing.T) {
	resets := map[string]Handler{
		"tuning.shop.set":   handlerStub(),
		"tuning.shop.reset": handlerStub(),
		"tuning.summon.set": handlerStub(),
	}
	reads := tuningResetAllReads([]string{"shop", "summon"})
	if _, err := NewTuningResetAll(resets, reads, nil); err == nil {
		t.Fatal("a set without a reset was accepted")
	}
}

func TestNewTuningResetAllRequiresARevisionReader(t *testing.T) {
	resets := map[string]Handler{
		"tuning.shop.set":   handlerStub(),
		"tuning.shop.reset": handlerStub(),
	}
	if _, err := NewTuningResetAll(resets, nil, nil); err == nil {
		t.Fatal("a reset without a revision reader was accepted")
	}
	set, err := NewTuningResetAll(resets, tuningResetAllReads([]string{"shop"}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(set.overlays) != 1 || set.overlays[0] != "shop" {
		t.Fatalf("overlays = %v", set.overlays)
	}
}

func TestNewTuningResetAllSortsTheDerivedOverlays(t *testing.T) {
	overlays := []string{"summon", "mail", "shop"}
	transaction := newTuningSavepointTransaction()
	set := tuningResetAllModule(t, overlays, transaction, "")
	if strings.Join(set.overlays, ",") != "mail,shop,summon" {
		t.Fatalf("overlays = %v", set.overlays)
	}
}

func TestTuningResetAllRefusesABadConfirm(t *testing.T) {
	transaction := newTuningSavepointTransaction()
	set := tuningResetAllModule(t, []string{"mail", "shop"}, transaction, "")
	_, err := set.resetAllHandler(context.Background(), testTuningScope(transaction), tuningResetAllCommand(t, `{"confirm":"reset all tunings"}`))
	var refusal *Refusal
	if !errors.As(err, &refusal) || refusal.Code != CodeTuningResetAllInvalid {
		t.Fatalf("err = %v", err)
	}
	if len(transaction.calls) != 0 {
		t.Fatalf("a bad confirm ran %v", transaction.calls)
	}
	_, err = set.resetAllHandler(context.Background(), testTuningScope(transaction), tuningResetAllCommand(t, `{"confirm":"RESET ALL TUNINGS","extra":true}`))
	if !errors.As(err, &refusal) || refusal.Code != CodeTuningResetAllInvalid {
		t.Fatalf("unknown field err = %v", err)
	}
}

func TestTuningResetAllRefusesBadOnlyLists(t *testing.T) {
	for name, payload := range map[string]string{
		"empty":     `{"confirm":"RESET ALL TUNINGS","only":[]}`,
		"duplicate": `{"confirm":"RESET ALL TUNINGS","only":["shop","shop"]}`,
		"unknown":   `{"confirm":"RESET ALL TUNINGS","only":["ghost"]}`,
	} {
		transaction := newTuningSavepointTransaction()
		set := tuningResetAllModule(t, []string{"mail", "shop"}, transaction, "")
		_, err := set.resetAllHandler(context.Background(), testTuningScope(transaction), tuningResetAllCommand(t, payload))
		var refusal *Refusal
		if !errors.As(err, &refusal) || refusal.Code != CodeTuningResetAllInvalid {
			t.Fatalf("%s: err = %v", name, err)
		}
		if len(transaction.calls) != 0 {
			t.Fatalf("%s: ran %v", name, transaction.calls)
		}
	}
}

func TestTuningResetAllRunsEveryOverlayInAlphabeticalOrder(t *testing.T) {
	transaction := newTuningSavepointTransaction()
	set := tuningResetAllModule(t, []string{"summon", "shop", "mail"}, transaction, "")
	result, err := set.resetAllHandler(context.Background(), testTuningScope(transaction), tuningResetAllCommand(t, `{"confirm":"RESET ALL TUNINGS"}`))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(transaction.calls, ",") != "mail,shop,summon" {
		t.Fatalf("calls = %v", transaction.calls)
	}
	applied, ok := result.(TuningResetAllResult)
	if !ok || applied.OverlaysReset != 3 {
		t.Fatalf("result = %#v", result)
	}
	for index, overlay := range []string{"mail", "shop", "summon"} {
		row := applied.Overlays[index]
		if row.Overlay != overlay || row.Command != tuningCommandPrefix+overlay+tuningResetSuffix || row.RevisionBefore != 3 || row.RevisionAfter != 4 {
			t.Fatalf("row %d = %+v", index, row)
		}
	}
}

func TestTuningResetAllOnlyRunsTheNamedOverlaysInAlphabeticalOrder(t *testing.T) {
	transaction := newTuningSavepointTransaction()
	set := tuningResetAllModule(t, []string{"summon", "shop", "mail"}, transaction, "")
	result, err := set.resetAllHandler(context.Background(), testTuningScope(transaction), tuningResetAllCommand(t, `{"confirm":"RESET ALL TUNINGS","only":["summon","mail"]}`))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(transaction.calls, ",") != "mail,summon" {
		t.Fatalf("calls = %v", transaction.calls)
	}
	if applied, ok := result.(TuningResetAllResult); !ok || applied.OverlaysReset != 2 {
		t.Fatalf("result = %#v", result)
	}
}

func TestTuningResetAllRollsBackAppliedOverlaysWhenOneRefuses(t *testing.T) {
	transaction := newTuningSavepointTransaction()
	set := tuningResetAllModule(t, []string{"mail", "shop", "summon"}, transaction, "shop")
	_, err := set.resetAllHandler(context.Background(), testTuningScope(transaction), tuningResetAllCommand(t, `{"confirm":"RESET ALL TUNINGS"}`))
	var refusal *Refusal
	if !errors.As(err, &refusal) || refusal.Code != "TUNING_SHOP_REFUSED" {
		t.Fatalf("err = %v", err)
	}
	if strings.Join(transaction.calls, ",") != "mail,shop" {
		t.Fatalf("calls after the refusal = %v", transaction.calls)
	}
	if len(transaction.journal) != 0 {
		t.Fatalf("an applied overlay survived the refusal: %v", transaction.journal)
	}
	if len(transaction.savepoints) != 0 {
		t.Fatalf("savepoints left open: %v", transaction.savepoints)
	}
}

func TestTuningResetAllRefusesAHandBuiltNonGlobalScope(t *testing.T) {
	transaction := newTuningSavepointTransaction()
	set := tuningResetAllModule(t, []string{"shop"}, transaction, "")
	envelope := tuningResetAllEnvelope()
	envelope.Scope = "server:1"
	command, err := NewCommand(CommandTuningResetAll, envelope, json.RawMessage(`{"confirm":"RESET ALL TUNINGS"}`))
	if err != nil {
		t.Fatal(err)
	}
	_, err = set.resetAllHandler(context.Background(), testTuningScope(transaction), command)
	var refusal *Refusal
	if !errors.As(err, &refusal) || refusal.Code != CodeTuningResetAllScopeNotGlobal {
		t.Fatalf("err = %v", err)
	}
}

func TestTuningResetAllModuleDeclaresTheOneCommand(t *testing.T) {
	transaction := newTuningSavepointTransaction()
	module := tuningResetAllModule(t, []string{"shop"}, transaction, "").Module()
	if module.ID != "tuning" || module.Role != RoleRoot || len(module.Commands) != 1 {
		t.Fatalf("module = %+v", module)
	}
	command := module.Commands[0]
	if command.Name != CommandTuningResetAll || command.Class != ClassLive {
		t.Fatalf("command = %+v", command)
	}
	if len(command.Fields) != 2 || command.Fields[0].Name != "confirm" || command.Fields[1].Name != "only" {
		t.Fatalf("fields = %+v", command.Fields)
	}
	if !command.Fields[0].Required || command.Fields[1].Required {
		t.Fatalf("field required flags = %+v", command.Fields)
	}
}

func TestTuningResetAllAfterCommitRunsEachHookOnce(t *testing.T) {
	transaction := newTuningSavepointTransaction()
	hookCalls := map[string]int{}
	set, err := NewTuningResetAll(
		tuningResetAllHandlers([]string{"mail", "shop"}, transaction, ""),
		tuningResetAllReads([]string{"mail", "shop"}),
		map[string]func(context.Context) error{
			"mail": func(context.Context) error { hookCalls["mail"]++; return nil },
			"shop": func(context.Context) error { hookCalls["shop"]++; return nil },
		},
	)
	if err != nil {
		t.Fatal(err)
	}
	if err := set.AfterCommit(context.Background(), []string{"shop", "mail"}); err != nil {
		t.Fatal(err)
	}
	if hookCalls["mail"] != 1 || hookCalls["shop"] != 1 {
		t.Fatalf("hook calls = %v", hookCalls)
	}
}

type tuningSavepointTransaction struct {
	journal    map[string]bool
	savepoints map[string]map[string]bool
	calls      []string
}

func newTuningSavepointTransaction() *tuningSavepointTransaction {
	return &tuningSavepointTransaction{journal: map[string]bool{}, savepoints: map[string]map[string]bool{}}
}

func (transaction *tuningSavepointTransaction) QueryRow(context.Context, string, ...any) tx.Row {
	return nil
}

func (transaction *tuningSavepointTransaction) Exec(_ context.Context, statement string, _ ...any) (tx.CommandTag, error) {
	switch {
	case strings.HasPrefix(statement, "SAVEPOINT "):
		name := strings.TrimPrefix(statement, "SAVEPOINT ")
		snapshot := make(map[string]bool, len(transaction.journal))
		for overlay, applied := range transaction.journal {
			snapshot[overlay] = applied
		}
		transaction.savepoints[name] = snapshot
	case strings.HasPrefix(statement, "ROLLBACK TO SAVEPOINT "):
		name := strings.TrimPrefix(statement, "ROLLBACK TO SAVEPOINT ")
		transaction.journal = transaction.savepoints[name]
	case strings.HasPrefix(statement, "RELEASE SAVEPOINT "):
		name := strings.TrimPrefix(statement, "RELEASE SAVEPOINT ")
		delete(transaction.savepoints, name)
	}
	return tuningCommandTag{}, nil
}

func (transaction *tuningSavepointTransaction) Commit(context.Context) error   { return nil }
func (transaction *tuningSavepointTransaction) Rollback(context.Context) error { return nil }

type tuningCommandTag struct{}

func (tuningCommandTag) RowsAffected() int64 { return 0 }
