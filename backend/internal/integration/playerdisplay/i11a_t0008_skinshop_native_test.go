//go:build postgres

package playerdisplay_test

import (
	"context"
	"errors"
	"testing"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/characterstore"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/adapters/postgres/skinshopstore"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	gen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	appskinshop "gxb.local/backend/v2/internal/application/skinshop"
	"gxb.local/backend/v2/internal/domain/identity"
	d "gxb.local/backend/v2/internal/domain/skinshop"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
	"gxb.local/backend/v2/internal/protocol/httpedge"
)

func t0008Dispatcher(p *pg.Pool, a identity.ActorContext, authority gen.TimeAuthority) stockruntime.SkinShopDispatcher {
	content := contentstore.Store{Queryer: p}
	values := i5store.Store{Queryer: p}
	runner := tx.Runner{DB: p}
	receipts := kernelstore.Store{}
	privileges := privilegeProvider(p)
	i5svc := appi5.Service{Runner: runner, Store: values, Content: content, Privileges: privileges,
		Functions: appi5.PetStarterFunctionAnnouncements{}, Directory: i4store.DirectoryLevelProjection{},
		Backpack: values, Receipts: receipts, ReceiptRead: kernelstore.Reader{Queryer: p}}
	service := appskinshop.Service{
		Timed:       gen.TimedRunner{Binder: gen.Binder{Time: authority}, Runner: runner},
		Fresh:       p,
		Content:     content,
		Store:       skinshopstore.Store{},
		Fence:       values,
		Players:     i4store.PlayerRootLocker{},
		Exchange:    i5svc,
		Grant:       i5svc,
		Scalars:     values,
		Balances:    values,
		Heroes:      characterstore.Store{},
		Receipts:    receipts,
		ReceiptRead: kernelstore.Reader{Queryer: p},
	}
	return stockruntime.SkinShopDispatcher{Authority: playtestAuthority{actor: a}, Service: service}
}

func t0008WriteOverlay(t *testing.T, p *pg.Pool, document d.Overlay) {
	t.Helper()
	if err := document.Validate(d.DefaultCatalog()); err != nil {
		t.Fatalf("overlay invalid: %v", err)
	}
	runner := tx.Runner{DB: p}
	store := skinshopstore.Store{}
	_, err := runner.Run(ctx, op(), appskinshop.Profile(), tx.Options{Isolation: tx.Serializable}, tx.RetryPolicy{MaxAttempts: 3}, nil, func(txctx context.Context, scope tx.Scope) error {
		current, found, readErr := store.TuningCurrentTx(txctx, scope.Tx, true)
		if readErr != nil {
			return readErr
		}
		if !found {
			return errors.New("factory skinshop revision is absent")
		}
		document.Revision = current.Revision + 1
		return store.InsertTuningRevisionTx(txctx, scope.Tx, appskinshop.TuningRevision{
			Revision:   document.Revision,
			Document:   document,
			CommandKey: "t0008-native",
			Command:    appskinshop.CommandTuningSet,
			AppliedAt:  scope.Operation.StartedAt.UTC(),
		})
	})
	if err != nil {
		t.Fatalf("write overlay: %v", err)
	}
}

func t0008Dispatch(t *testing.T, dispatcher stockruntime.SkinShopDispatcher, a identity.ActorContext, mid uint16, params map[string]any, at operation.Context) httpedge.Response {
	t.Helper()
	request := playtestRequest(a, mid, params)
	request.Envelope.Operation = at
	return dispatcher.Dispatch(ctx, request)
}

func t0008StackAmount(t *testing.T, p *pg.Pool, a identity.ActorContext, itemID int64) int64 {
	t.Helper()
	var quantity int64
	if err := p.QueryRow(ctx, "SELECT COALESCE((SELECT quantity FROM player_item_stacks WHERE player_id=$1 AND item_id=$2),0)", int64(a.PlayerID), itemID).Scan(&quantity); err != nil {
		t.Fatal(err)
	}
	return quantity
}

func t0008Awards(t *testing.T, response httpedge.Response) []map[string]any {
	t.Helper()
	raw, ok := response.Body["awards"].([]map[string]any)
	if !ok {
		t.Fatalf("reply has no awards array: %#v", response.Body)
	}
	return raw
}

func t0008SkinIDs(t *testing.T, response httpedge.Response) map[string]any {
	t.Helper()
	rows, ok := response.Body["skin_ids"].(map[string]any)
	if !ok {
		t.Fatalf("reply has no skin_ids map: %#v", response.Body)
	}
	return rows
}

func TestT0008SkinShopNative(t *testing.T) {
	p := pool(t)
	installed(t, p)
	a := bornActor(t, p)
	authority := pg.AuthoritativeTime{Queryer: p}
	dispatcher := t0008Dispatcher(p, a, authority)

	i911cScalar(t, p, a, "crystal", 50000)

	info := t0008Dispatch(t, dispatcher, a, 2980, map[string]any{}, op())
	if info.HTTPStatus != 200 {
		t.Fatalf("MID 2980 status %d body %#v", info.HTTPStatus, info.Body)
	}
	visible, ok := info.Body["visible_ids"].([]int64)
	if !ok || len(visible) != 32 || info.Body["mode"] != "stock_only" {
		t.Fatalf("factory info = %#v", info.Body)
	}

	buy := op()
	response := t0008Dispatch(t, dispatcher, a, 2981, map[string]any{"id": int64(1), "sub_type": int64(2)}, buy)
	if response.HTTPStatus != 200 {
		t.Fatalf("MID 2981 status %d body %#v", response.HTTPStatus, response.Body)
	}
	awards := t0008Awards(t, response)
	if len(awards) != 1 || awards[0]["table_id"] != int64(50001096) {
		t.Fatalf("row 1 awards = %#v", awards)
	}
	if got := t0008SkinIDs(t, response)["40001047"]; got != int64(-1) {
		t.Fatalf("row 1 skin_ids = %#v", response.Body["skin_ids"])
	}
	if got := i911cScalarAmount(t, p, a, "crystal"); got != 50000-3888 {
		t.Fatalf("crystal after row 1 = %d", got)
	}
	if got := t0008StackAmount(t, p, a, 50001096); got != 1 {
		t.Fatalf("row 1 skin item = %d", got)
	}

	replay := t0008Dispatch(t, dispatcher, a, 2981, map[string]any{"id": int64(1), "sub_type": int64(2)}, buy)
	if replay.HTTPStatus != 200 {
		t.Fatalf("replay status %d body %#v", replay.HTTPStatus, replay.Body)
	}
	if got := i911cScalarAmount(t, p, a, "crystal"); got != 50000-3888 {
		t.Fatalf("replay double-charged crystal: %d", got)
	}

	again := t0008Dispatch(t, dispatcher, a, 2981, map[string]any{"id": int64(1), "sub_type": int64(2)}, op())
	if again.HTTPStatus != 409 || again.Body["error_code"] != int64(35035) {
		t.Fatalf("already-owned status %d body %#v", again.HTTPStatus, again.Body)
	}

	allSkins := d.FactoryOverlay()
	allSkins.Mode = d.ModeAllSkins
	t0008WriteOverlay(t, p, allSkins)

	info = t0008Dispatch(t, dispatcher, a, 2980, map[string]any{}, op())
	if got, ok := info.Body["visible_ids"].([]int64); !ok || len(got) != 262 {
		t.Fatalf("all_skins info visible = %#v", info.Body["visible_ids"])
	}

	i911cScalar(t, p, a, "skin_fragment", 10)
	i911cScalar(t, p, a, "skin_coin", 1000)
	split := t0008Dispatch(t, dispatcher, a, 2981, map[string]any{"id": int64(33), "sub_type": int64(10)}, op())
	if split.HTTPStatus != 200 {
		t.Fatalf("split purchase status %d body %#v", split.HTTPStatus, split.Body)
	}
	awards = t0008Awards(t, split)
	if len(awards) != 1 || awards[0]["table_id"] != int64(50000000) {
		t.Fatalf("row 33 awards = %#v", awards)
	}
	if got := t0008SkinIDs(t, split)["40001144"]; got != int64(-1) {
		t.Fatalf("row 33 skin_ids = %#v", split.Body["skin_ids"])
	}
	if got := i911cScalarAmount(t, p, a, "skin_fragment"); got != 0 {
		t.Fatalf("fragment after split = %d, want 0", got)
	}
	if got := i911cScalarAmount(t, p, a, "skin_coin"); got != 1000-150 {
		t.Fatalf("skin coin after split = %d, want 850", got)
	}

	manual := d.FactoryOverlay()
	manual.Mode = d.ModeManual
	manual.Pinned = []int64{1}
	t0008WriteOverlay(t, p, manual)
	hidden := t0008Dispatch(t, dispatcher, a, 2981, map[string]any{"id": int64(33), "sub_type": int64(10)}, op())
	if hidden.HTTPStatus != 409 || hidden.Body["error_code"] != int64(35028) {
		t.Fatalf("hidden row status %d body %#v", hidden.HTTPStatus, hidden.Body)
	}

	badSubType := t0008Dispatch(t, dispatcher, a, 2981, map[string]any{"id": int64(1), "sub_type": int64(3)}, op())
	if badSubType.HTTPStatus != 409 {
		t.Fatalf("wrong currency status %d body %#v", badSubType.HTTPStatus, badSubType.Body)
	}
	if _, ok := badSubType.Body["awards"]; ok {
		t.Fatalf("wrong currency returned awards: %#v", badSubType.Body)
	}
}
