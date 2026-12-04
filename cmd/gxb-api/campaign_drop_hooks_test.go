//go:build postgres

package main

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	domainevents "gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type campaignHookReader struct {
	payloads []json.RawMessage
	server   int64
	kind     string
}

func (reader *campaignHookReader) ActiveHooksTx(_ context.Context, _ tx.Queryer, server int64, _ time.Time, kind string) ([]json.RawMessage, error) {
	reader.server, reader.kind = server, kind
	return reader.payloads, nil
}

type campaignHookQueryer struct{}

func (campaignHookQueryer) QueryRow(context.Context, string, ...any) tx.Row { return nil }

func TestCampaignDropHooksReadsThroughHookQuery(t *testing.T) {
	registry, err := appevents.NewHookRegistry(domainevents.HookCampaignDropMultiplier)
	if err != nil {
		t.Fatal(err)
	}
	reader := &campaignHookReader{payloads: []json.RawMessage{json.RawMessage(`{"hook":"campaign.drop_multiplier","scope":"normal","item_kinds":[1,3],"multiplier":2}`)}}
	hooks := campaignDropHooks{Hooks: appevents.HookQuery{Registry: registry, Reader: reader}}
	decoded, err := hooks.DropHooksTx(context.Background(), campaignHookQueryer{}, 4, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if len(decoded) != 1 || decoded[0].Scope != "normal" || decoded[0].Multiplier != 2 || len(decoded[0].ItemKinds) != 2 {
		t.Fatalf("decoded = %+v", decoded)
	}
	if reader.server != 4 || reader.kind != domainevents.HookCampaignDropMultiplier {
		t.Fatalf("read = server %d kind %q", reader.server, reader.kind)
	}
}

func TestCampaignDropHooksFailsClosedOnUnregisteredKind(t *testing.T) {
	registry, err := appevents.NewHookRegistry()
	if err != nil {
		t.Fatal(err)
	}
	hooks := campaignDropHooks{Hooks: appevents.HookQuery{Registry: registry, Reader: &campaignHookReader{}}}
	_, err = hooks.DropHooksTx(context.Background(), campaignHookQueryer{}, 4, time.Now())
	if !errors.Is(err, appevents.ErrHookKindUnregistered) {
		t.Fatalf("err = %v, want ErrHookKindUnregistered", err)
	}
}
