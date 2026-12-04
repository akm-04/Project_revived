package events

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	domainevents "gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type activeHookCall struct {
	server int64
	at     time.Time
	kind   string
}

type fakeActiveHookReader struct {
	payloads []json.RawMessage
	err      error
	calls    []activeHookCall
}

func (reader *fakeActiveHookReader) ActiveHooksTx(_ context.Context, _ tx.Queryer, server int64, at time.Time, kind string) ([]json.RawMessage, error) {
	reader.calls = append(reader.calls, activeHookCall{server: server, at: at, kind: kind})
	return reader.payloads, reader.err
}

// windowedHookReader applies the store's documented RUNNING law to one hook:
// starts_at <= at AND (ends_at IS NULL OR ends_at > at).
type windowedHookReader struct {
	payload json.RawMessage
	starts  time.Time
	ends    *time.Time
}

func (reader windowedHookReader) ActiveHooksTx(_ context.Context, _ tx.Queryer, _ int64, at time.Time, _ string) ([]json.RawMessage, error) {
	running := !at.Before(reader.starts) && (reader.ends == nil || reader.ends.After(at))
	if !running {
		return nil, nil
	}
	return []json.RawMessage{reader.payload}, nil
}

func dropHookRegistry(t *testing.T) HookRegistry {
	t.Helper()
	registry, err := NewHookRegistry(domainevents.HookCampaignDropMultiplier)
	if err != nil {
		t.Fatal(err)
	}
	return registry
}

const dropHookPayload = `{"hook":"campaign.drop_multiplier","scope":"elite","item_kinds":[1,2],"multiplier":2}`

func TestActiveHookTxRefusesUnregisteredKind(t *testing.T) {
	reader := &fakeActiveHookReader{}
	registry, err := NewHookRegistry()
	if err != nil {
		t.Fatal(err)
	}
	_, err = registry.ActiveHookTx(context.Background(), reader, stubTx{}, 1, domainevents.HookCampaignDropMultiplier, time.Now())
	if !errors.Is(err, ErrHookKindUnregistered) {
		t.Fatalf("err = %v, want ErrHookKindUnregistered", err)
	}
	if len(reader.calls) != 0 {
		t.Fatalf("an unregistered kind reached the store: %+v", reader.calls)
	}
}

func TestActiveHookTxEmptySetIsNonNil(t *testing.T) {
	reader := &fakeActiveHookReader{payloads: []json.RawMessage{}}
	hooks, err := dropHookRegistry(t).ActiveHookTx(context.Background(), reader, stubTx{}, 1, domainevents.HookCampaignDropMultiplier, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if hooks == nil || len(hooks) != 0 {
		t.Fatalf("hooks = %#v, want a non-nil empty slice", hooks)
	}
}

func TestActiveHookTxDecodesTypedHookAndForwardsUTC(t *testing.T) {
	at := time.Date(2026, 12, 4, 9, 30, 0, 0, time.FixedZone("CST", 8*60*60))
	reader := &fakeActiveHookReader{payloads: []json.RawMessage{json.RawMessage(dropHookPayload)}}
	hooks, err := dropHookRegistry(t).ActiveHookTx(context.Background(), reader, stubTx{}, 7, domainevents.HookCampaignDropMultiplier, at)
	if err != nil {
		t.Fatal(err)
	}
	if len(hooks) != 1 {
		t.Fatalf("hooks = %+v", hooks)
	}
	hook := hooks[0]
	if hook.Kind != domainevents.HookCampaignDropMultiplier || hook.Scope != "elite" || hook.Multiplier != 2 || len(hook.ItemKinds) != 2 {
		t.Fatalf("hook = %+v", hook)
	}
	if len(reader.calls) != 1 || reader.calls[0].server != 7 || reader.calls[0].kind != domainevents.HookCampaignDropMultiplier {
		t.Fatalf("call = %+v", reader.calls)
	}
	if !reader.calls[0].at.Equal(at) || reader.calls[0].at.Location() != time.UTC {
		t.Fatalf("at = %s (%s), want the same instant in UTC", reader.calls[0].at, reader.calls[0].at.Location())
	}
}

func TestActiveHookTxRejectsMismatchedDecodedKind(t *testing.T) {
	payload := json.RawMessage(`{"hook":"campaign.quiz_open","multiplier":2}`)
	reader := &fakeActiveHookReader{payloads: []json.RawMessage{payload}}
	_, err := dropHookRegistry(t).ActiveHookTx(context.Background(), reader, stubTx{}, 1, domainevents.HookCampaignDropMultiplier, time.Now())
	if err == nil {
		t.Fatal("a hook decoded under the wrong kind was accepted")
	}
}

func TestActiveHookTxRunningVersusClaimWindowBoundary(t *testing.T) {
	starts := time.Date(2026, 12, 4, 8, 0, 0, 0, time.UTC)
	ends := starts.Add(time.Hour)
	reader := windowedHookReader{payload: json.RawMessage(dropHookPayload), starts: starts, ends: &ends}
	registry := dropHookRegistry(t)

	running, err := registry.ActiveHookTx(context.Background(), reader, stubTx{}, 1, domainevents.HookCampaignDropMultiplier, starts.Add(30*time.Minute))
	if err != nil || len(running) != 1 {
		t.Fatalf("RUNNING at = %+v, %v", running, err)
	}
	claimWindow, err := registry.ActiveHookTx(context.Background(), reader, stubTx{}, 1, domainevents.HookCampaignDropMultiplier, ends)
	if err != nil {
		t.Fatal(err)
	}
	if len(claimWindow) != 0 {
		t.Fatalf("CLAIM_WINDOW boundary returned %+v", claimWindow)
	}
}

func TestActiveHookTxReturnsPermanentHook(t *testing.T) {
	reader := windowedHookReader{payload: json.RawMessage(dropHookPayload), starts: time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)}
	hooks, err := dropHookRegistry(t).ActiveHookTx(context.Background(), reader, stubTx{}, 1, domainevents.HookCampaignDropMultiplier, time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC))
	if err != nil || len(hooks) != 1 {
		t.Fatalf("permanent hook = %+v, %v", hooks, err)
	}
}

func TestActiveHookTxRejectsInvalidInputs(t *testing.T) {
	registry := dropHookRegistry(t)
	reader := &fakeActiveHookReader{}
	valid := time.Now()
	cases := []struct {
		name   string
		ctx    context.Context
		reader ActiveHookReader
		q      tx.Queryer
		server int64
		kind   string
		at     time.Time
	}{
		{"nil context", nil, reader, stubTx{}, 1, domainevents.HookCampaignDropMultiplier, valid},
		{"nil reader", context.Background(), nil, stubTx{}, 1, domainevents.HookCampaignDropMultiplier, valid},
		{"nil queryer", context.Background(), reader, nil, 1, domainevents.HookCampaignDropMultiplier, valid},
		{"zero server", context.Background(), reader, stubTx{}, 0, domainevents.HookCampaignDropMultiplier, valid},
		{"blank kind", context.Background(), reader, stubTx{}, 1, "  ", valid},
		{"zero at", context.Background(), reader, stubTx{}, 1, domainevents.HookCampaignDropMultiplier, time.Time{}},
	}
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			_, err := registry.ActiveHookTx(test.ctx, test.reader, test.q, test.server, test.kind, test.at)
			if !errors.Is(err, ErrUnavailable) {
				t.Fatalf("err = %v, want ErrUnavailable", err)
			}
		})
	}
	if len(reader.calls) != 0 {
		t.Fatalf("invalid input reached the store: %+v", reader.calls)
	}
}

func TestHookQueryActiveHookTx(t *testing.T) {
	reader := &fakeActiveHookReader{payloads: []json.RawMessage{json.RawMessage(dropHookPayload)}}
	query := HookQuery{Registry: dropHookRegistry(t), Reader: reader}
	hooks, err := query.ActiveHookTx(context.Background(), stubTx{}, 3, domainevents.HookCampaignDropMultiplier, time.Now())
	if err != nil || len(hooks) != 1 {
		t.Fatalf("hooks = %+v, %v", hooks, err)
	}
	if len(reader.calls) != 1 || reader.calls[0].server != 3 {
		t.Fatalf("call = %+v", reader.calls)
	}
}
