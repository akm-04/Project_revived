//go:build postgres

package playerdisplay_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i4store"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	"gxb.local/backend/v2/internal/application/activitydirectory"
	appevents "gxb.local/backend/v2/internal/application/events"
	appwavee10g "gxb.local/backend/v2/internal/application/events/wavee10g"
	"gxb.local/backend/v2/internal/domain/events/wavee10g"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

var waveE10GActivityIDs = []int64{wavee10g.Activity1064ID, wavee10g.Activity1186ID}

func waveE10GModules(t *testing.T, p *postgres.Pool) (appevents.Modules, *appwavee10g.Child, *appwavee10g.Child) {
	t.Helper()
	child := func(activityID int64) *appwavee10g.Child {
		return &appwavee10g.Child{
			ActivityID: activityID, Claims: eventstore.Store{}, Gifts: eventstore.ContentGifts{},
			Facts: eventstore.Store{}, Gains: i5store.Store{Queryer: p}, Spends: i5store.Store{Queryer: p},
			Content:      contentstore.Store{Queryer: p},
			Entitlements: appevents.Entitlements{Claims: eventstore.Store{}, Grant: extensionEntitlements(p).Grant},
		}
	}
	first := child(wavee10g.Activity1064ID)
	second := child(wavee10g.Activity1186ID)
	modules, err := appevents.NewModules(append(appevents.CoreModules(),
		appwavee10g.Module(first), appwavee10g.Module(second))...)
	if err != nil {
		t.Fatal(err)
	}
	return modules, first, second
}

func waveE10GActivity(t *testing.T, p *postgres.Pool, a identity.ActorContext, modules appevents.Modules) stockruntime.ActivityDispatcher {
	t.Helper()
	registrations := appevents.ActivityRegistrations(eventstore.Store{}, p, nil, modules, waveE10GActivityIDs)
	registry, err := activitydirectory.NewRegistry(registrations, nil)
	if err != nil {
		t.Fatal(err)
	}
	runtime := activitydirectory.Runtime{Directory: activitydirectory.Directory{Registry: registry}, Time: postgres.AuthoritativeTime{Queryer: p}}
	return stockruntime.ActivityDispatcher{Authority: playtestAuthority{a}, Service: runtime, Reads: tx.Runner{DB: p}, Levels: i4store.PlayerDirectoryReader{}}
}

// waveE10GFund writes one production gain, spend or fact ledger row so the
// five mission producers have a deterministic counter.
func waveE10GFund(t *testing.T, p *postgres.Pool, a identity.ActorContext, table, resource, kind string, amount int64, at time.Time) {
	t.Helper()
	switch table {
	case "gain":
		exec(t, p, `INSERT INTO player_gain_events(player_id,resource,at,amount,state_version)
			VALUES($1,$2,$3,$4,(SELECT COALESCE(MAX(state_version),0)+1 FROM player_gain_events WHERE player_id=$1 AND resource=$2))`,
			int64(a.PlayerID), resource, at.UTC(), amount)
	case "spend":
		exec(t, p, `INSERT INTO player_spend_events(player_id,resource,at,amount,state_version)
			VALUES($1,$2,$3,$4,(SELECT COALESCE(MAX(state_version),0)+1 FROM player_spend_events WHERE player_id=$1 AND resource=$2))`,
			int64(a.PlayerID), resource, at.UTC(), amount)
	case "fact":
		transaction, err := p.Begin(ctx, tx.Options{})
		if err != nil {
			t.Fatal(err)
		}
		row := appevents.PlayerFactRow{
			PlayerID: a.PlayerID, FactKey: "wavee10g:" + uuid().String(), Kind: kind,
			SourceDomain: "i5.native", SourceBusinessKey: "wavee10g-native", Delta: amount, OccurredAt: at.UTC(),
		}
		row.Value = amount
		if _, err := (eventstore.Store{}).InsertPlayerFactTx(ctx, transaction, row); err != nil {
			_ = transaction.Rollback(ctx)
			t.Fatalf("fact %s: %v", kind, err)
		}
		if err := transaction.Commit(ctx); err != nil {
			t.Fatal(err)
		}
	default:
		t.Fatalf("unknown ledger %q", table)
	}
}

func waveE10GDetails(t *testing.T, dispatcher stockruntime.WaveE10GLoadDispatcher, a identity.ActorContext, mid uint16) map[string]any {
	t.Helper()
	response := dispatcher.Dispatch(ctx, playtestRequestOp(a, mid, map[string]any{}, op()))
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("%d: %d %#v", mid, response.HTTPStatus, response.Body)
	}
	replyconformance.Check(t, mid, response.Body)
	details, ok := response.Body["details"].(map[string]any)
	if !ok {
		t.Fatalf("%d details = %#v", mid, response.Body)
	}
	return details
}

func waveE10GPut(t *testing.T, dispatcher stockruntime.WaveE10GPutDispatcher, a identity.ActorContext, mid uint16, jigsawID int64, op operation.Context) (map[string]any, []byte) {
	t.Helper()
	response := dispatcher.Dispatch(ctx, playtestRequestOp(a, mid, map[string]any{"jigsaw_id": jigsawID}, op))
	if response.HTTPStatus != http.StatusOK {
		t.Fatalf("%d put %d: %d %#v", mid, jigsawID, response.HTTPStatus, response.Body)
	}
	replyconformance.Check(t, mid, response.Body)
	raw, err := json.Marshal(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response.Body, raw
}

func waveE10GVector(t *testing.T, value any) []int64 {
	t.Helper()
	switch typed := value.(type) {
	case []int64:
		return typed
	case []any:
		out := make([]int64, 0, len(typed))
		for _, element := range typed {
			out = append(out, waveE10BNumber(t, element))
		}
		return out
	default:
		t.Fatalf("not a vector: %#v", value)
		return nil
	}
}

func waveE10GWantVector(t *testing.T, value any, want []int64, label string) {
	t.Helper()
	got := waveE10GVector(t, value)
	if len(got) != len(want) {
		t.Fatalf("%s = %v, want %v", label, got, want)
	}
	for index := range want {
		if got[index] != want[index] {
			t.Fatalf("%s = %v, want %v", label, got, want)
		}
	}
}

func waveE10GListLength(value any) int {
	reflected := reflect.ValueOf(value)
	switch reflected.Kind() {
	case reflect.Slice, reflect.Array:
		return reflected.Len()
	default:
		return 0
	}
}

func waveE10GCells(t *testing.T, value any) []map[string]any {
	t.Helper()
	reflected := reflect.ValueOf(value)
	if reflected.Kind() != reflect.Slice {
		t.Fatalf("not a list: %#v", value)
	}
	out := make([]map[string]any, 0, reflected.Len())
	for index := 0; index < reflected.Len(); index++ {
		cell, ok := reflected.Index(index).Interface().(map[string]any)
		if !ok {
			t.Fatalf("cell %d = %#v", index, reflected.Index(index).Interface())
		}
		out = append(out, cell)
	}
	return out
}

func waveE10GWantAwards(t *testing.T, body map[string]any, want map[int64]int64, label string) {
	t.Helper()
	got := map[int64]int64{}
	for _, award := range waveE10GCells(t, body["awards"]) {
		got[waveE10BNumber(t, award["table_id"])] += waveE10BNumber(t, award["item_num"])
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("%s awards = %v, want %v", label, got, want)
	}
}

// TestEventWaveE10GNative drives both anniversary jigsaw activities through the
// real operator deploy, the real content revision, the gain/spend/fact ledgers
// and the shared claim ledger. It covers column unlock, full puzzle unlock,
// MID 231 reward claims and same-operation replay of the placement.
func TestEventWaveE10GNative(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	for _, activityID := range waveE10GActivityIDs {
		extensionReset(t, p, activityID)
	}
	a := bornActor(t, p)
	modules, first, second := waveE10GModules(t, p)
	start := time.Now().UTC().Add(-10 * 24 * time.Hour)
	longStart := time.Now().UTC().Add(-500 * 24 * time.Hour)
	waveE8D1DeployAndSchedule(t, p, modules, wavee10g.Activity1064ID, "30d", start)
	waveE8D1DeployAndSchedule(t, p, modules, wavee10g.Activity1186ID, "permanent", longStart)
	service := extensionClaims(t, p, modules)
	mutations := service.Mutations
	first.Mutations = &mutations
	second.Mutations = &mutations
	activity := waveE10GActivity(t, p, a, modules)
	load := func(child *appwavee10g.Child) stockruntime.WaveE10GLoadDispatcher {
		return stockruntime.WaveE10GLoadDispatcher{Activity: activity, Events: appwavee10g.Module(child)}
	}
	load1064, load1186 := load(first), load(second)
	put := func(child *appwavee10g.Child) stockruntime.WaveE10GPutDispatcher {
		return stockruntime.WaveE10GPutDispatcher{Authority: playtestAuthority{a}, Service: child}
	}
	put1064, put1186 := put(first), put(second)
	reward := stockruntime.ActivityRewardDispatcher{Authority: playtestAuthority{a}, Service: service}

	// --- seed the five producers inside the occurrence window ---------------
	for index, itemID := range []int64{50001570, 50001571, 50001572, 50001573, 50001574} {
		waveE10GFund(t, p, a, "gain", appevents.ItemGainResource(itemID), "", 1, start.Add(time.Duration(index+1)*time.Hour))
	}
	pieces, err := (contentstore.Store{Queryer: p}).HeroPieceMappingsTx(ctx, p, revision)
	if err != nil || len(pieces) == 0 {
		t.Fatalf("hero piece mappings: %v (%d)", err, len(pieces))
	}
	waveE10GFund(t, p, a, "gain", appevents.ItemGainResource(pieces[0].ItemID), "", 500, start.Add(time.Hour))
	waveE10GFund(t, p, a, "fact", "", objective.PVPFightKind, 50, start.Add(time.Hour))
	waveE10GFund(t, p, a, "spend", appevents.ScalarSpendResource("crystal"), "", 12000, start.Add(time.Hour))
	firstDay := modes.Day(time.Now().UTC()) - 5
	for day := firstDay; day < firstDay+5; day++ {
		waveE10GFund(t, p, a, "fact", "", objective.DailyQuestMedalKind, 90, modes.DayBegins(day).Add(time.Hour))
	}

	details := waveE10GDetails(t, load1064, a, stockruntime.LoadJigsawInfoMID)
	infos := waveE10GCells(t, details["jig_infos"])
	if len(infos) != int(wavee10g.PieceCount) {
		t.Fatalf("1064 jig_infos = %d", len(infos))
	}
	if got, want := waveE10BNumber(t, infos[0]["count"]), int64(1); got != want {
		t.Fatalf("piece 1 count = %d, want %d", got, want)
	}
	if got, want := waveE10BNumber(t, infos[4]["count"]), int64(20); got != want {
		t.Fatalf("piece 5 displayed count = %d, want %d", got, want)
	}
	if got := waveE10BNumber(t, infos[19]["count"]); got != 10000 {
		t.Fatalf("piece 20 displayed count = %d, want 10000", got)
	}
	if got := waveE10BNumber(t, infos[15]["count"]); got != 5 {
		t.Fatalf("medal day count = %d, want 5", got)
	}
	waveE10GWantVector(t, details["can_award"], []int64{0, 0, 0, 0, 0, 0}, "1064 fresh can_award")
	waveE10GWantVector(t, details["is_awards"], []int64{0, 0, 0, 0, 0, 0}, "1064 fresh is_awards")

	// --- column unlock: row 1 is pieces 1,5,9,13,17 --------------------------
	placed := map[int64]bool{}
	for _, jigsawID := range []int64{1, 5, 9, 13, 17} {
		body, _ := waveE10GPut(t, put1064, a, stockruntime.PutJigsawMID, jigsawID, op())
		placed[jigsawID] = true
		if waveE10GListLength(body["awards"]) != 0 {
			t.Fatalf("1064 put %d awards = %#v", jigsawID, body["awards"])
		}
	}
	details = waveE10GDetails(t, load1064, a, stockruntime.LoadJigsawInfoMID)
	waveE10GWantVector(t, details["can_award"], []int64{1, 0, 0, 0, 0, 0}, "1064 column can_award")

	// Same operation replays the stored placement reply; a new operation on a
	// placed piece is a refusal.
	pieceOp := op()
	_, raw := waveE10GPut(t, put1064, a, stockruntime.PutJigsawMID, 2, pieceOp)
	placed[2] = true
	_, replayRaw := waveE10GPut(t, put1064, a, stockruntime.PutJigsawMID, 2, pieceOp)
	if !bytes.Equal(raw, replayRaw) {
		t.Fatalf("1064 placement replay drifted: %s vs %s", raw, replayRaw)
	}
	if response := put1064.Dispatch(ctx, playtestRequestOp(a, stockruntime.PutJigsawMID, map[string]any{"jigsaw_id": int64(2)}, op())); response.HTTPStatus != http.StatusConflict {
		t.Fatalf("1064 placed piece twice = %d %#v", response.HTTPStatus, response.Body)
	}
	if response := put1064.Dispatch(ctx, playtestRequestOp(a, stockruntime.PutJigsawMID, map[string]any{"jigsaw_id": int64(21)}, op())); response.HTTPStatus != http.StatusBadRequest {
		t.Fatalf("1064 unknown piece = %d %#v", response.HTTPStatus, response.Body)
	}

	// --- MID 231 claims reward row 1 and repaints is_awards -----------------
	claimed, _ := waveE10BClaimReplay(t, reward, a, op(), map[string]any{"activity_id": int64(1064), "award_id": int64(1)}, "1064 row 1")
	waveE10GWantAwards(t, claimed, map[int64]int64{60001512: 10, 50001015: 2, 60001449: 10}, "1064 row 1")
	details = waveE10GDetails(t, load1064, a, stockruntime.LoadJigsawInfoMID)
	waveE10GWantVector(t, details["can_award"], []int64{1, 0, 0, 0, 0, 0}, "1064 claimed can_award")
	waveE10GWantVector(t, details["is_awards"], []int64{1, 0, 0, 0, 0, 0}, "1064 claimed is_awards")

	// --- full unlock: the rest of the twenty pieces, then row 5 -------------
	for jigsawID := int64(1); jigsawID <= wavee10g.PieceCount; jigsawID++ {
		if placed[jigsawID] {
			continue
		}
		waveE10GPut(t, put1064, a, stockruntime.PutJigsawMID, jigsawID, op())
	}
	details = waveE10GDetails(t, load1064, a, stockruntime.LoadJigsawInfoMID)
	waveE10GWantVector(t, details["can_award"], []int64{1, 1, 1, 1, 1, 1}, "1064 full can_award")
	full, _ := requireWaveE8D1ClaimOK(t, reward, a, map[string]any{"activity_id": int64(1064), "award_id": int64(5)}, "1064 row 5")
	if waveE10GListLength(full["awards"]) == 0 {
		t.Fatalf("1064 row 5 awards = %#v", full["awards"])
	}
	details = waveE10GDetails(t, load1064, a, stockruntime.LoadJigsawInfoMID)
	waveE10GWantVector(t, details["is_awards"], []int64{1, 0, 0, 0, 1, 0}, "1064 full is_awards")

	// --- 1186 keeps its own placements and rows ----------------------------
	details = waveE10GDetails(t, load1186, a, stockruntime.LoadJigsaw2InfoMID)
	for index, cell := range waveE10GCells(t, details["jig_infos"]) {
		if waveE10BNumber(t, cell["is_put"]) != 0 {
			t.Fatalf("1186 piece %d is_put = %#v", index+1, cell["is_put"])
		}
	}
	if got := waveE10BNumber(t, waveE10GCells(t, details["jig_infos"])[15]["count"]); got != 5 {
		t.Fatalf("1186 medal day count = %d, want 5 across the permanent window", got)
	}
	waveE10GWantVector(t, details["can_award"], []int64{0, 0, 0, 0, 0, 0}, "1186 fresh can_award")
	waveE10GPut(t, put1186, a, stockruntime.PutJigsaw2MID, 1, op())
	details = waveE10GDetails(t, load1186, a, stockruntime.LoadJigsaw2InfoMID)
	waveE10GWantVector(t, details["can_award"], []int64{0, 0, 0, 0, 0, 0}, "1186 one piece can_award")
	requireWaveE8D1Conflict(t, reward, a, map[string]any{"activity_id": int64(1186), "award_id": int64(1)}, "1186 unlocked early")

	// --- 1186 row 1 unlocks and grants its own gift ------------------------
	for _, jigsawID := range []int64{5, 9, 13, 17} {
		waveE10GPut(t, put1186, a, stockruntime.PutJigsaw2MID, jigsawID, op())
	}
	details = waveE10GDetails(t, load1186, a, stockruntime.LoadJigsaw2InfoMID)
	waveE10GWantVector(t, details["can_award"], []int64{1, 0, 0, 0, 0, 0}, "1186 column can_award")
	claimed, _ = waveE10BClaimReplay(t, reward, a, op(), map[string]any{"activity_id": int64(1186), "award_id": int64(1)}, "1186 row 1")
	waveE10GWantAwards(t, claimed, map[int64]int64{60001352: 20, 50001002: 5}, "1186 row 1")
	details = waveE10GDetails(t, load1186, a, stockruntime.LoadJigsaw2InfoMID)
	waveE10GWantVector(t, details["is_awards"], []int64{1, 0, 0, 0, 0, 0}, "1186 claimed is_awards")
}
