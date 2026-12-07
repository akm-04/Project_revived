//go:build postgres

package playerdisplay_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/operatorapi"
	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/characterstore"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/operatorstore"
	"gxb.local/backend/v2/internal/adapters/postgres/topfloorstore"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	"gxb.local/backend/v2/internal/application/operator"
	app "gxb.local/backend/v2/internal/application/topfloor"
	"gxb.local/backend/v2/internal/application/topfloortuning"
	"gxb.local/backend/v2/internal/domain/character"
	"gxb.local/backend/v2/internal/domain/identity"
	d "gxb.local/backend/v2/internal/domain/topfloor"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type t0124Envelope struct {
	Principal        string `json:"principal"`
	Role             string `json:"role"`
	Scope            string `json:"scope"`
	Reason           string `json:"reason"`
	SemanticKey      string `json:"semantic_key"`
	ExpectedRevision int64  `json:"expected_revision"`
}

func t0124Handler(t *testing.T, p *pg.Pool) operatorapi.Handler {
	t.Helper()
	commands := topfloortuning.TuningCommands{Store: topfloorstore.Store{}}
	reads := topfloortuning.TuningReadService{Runner: tx.Runner{DB: p}, Operations: operationFactory(), Store: topfloorstore.Store{}}
	module, err := commands.Module().BindCommands(commands.Handlers())
	if err != nil {
		t.Fatal(err)
	}
	module, err = module.BindReads(map[string]operator.ReadHandler{
		topfloortuning.ReadTuningGet:       operatorapi.TopFloorTuningCurrent(reads),
		topfloortuning.ReadTuningStatus:    operatorapi.TopFloorTuningCurrent(reads),
		topfloortuning.ReadTuningRevisions: operatorapi.TopFloorTuningRevisions(reads),
	})
	if err != nil {
		t.Fatal(err)
	}
	registry, err := operator.NewRegistry(module)
	if err != nil {
		t.Fatal(err)
	}
	return operatorapi.Handler{Bus: operator.Bus{Runner: tx.Runner{DB: p}, Clock: clock.System{}, Store: operatorstore.Store{}, Handlers: registry.Handlers()}, Token: "secret", Reads: registry.Reads(), Modules: registry.Modules()}
}

func operationFactory() operation.Factory {
	return operation.Factory{Clock: clock.System{}}
}

func t0124Revision(t *testing.T, p *pg.Pool) int64 {
	t.Helper()
	var revision int64
	if err := p.Raw().QueryRow(context.Background(), `SELECT COALESCE(MAX(revision),1) FROM operator_tuning_history WHERE overlay='topfloor'`).Scan(&revision); err != nil {
		t.Fatal(err)
	}
	return revision
}

func t0124SetSeal(t *testing.T, p *pg.Pool, handler operatorapi.Handler, open bool) {
	t.Helper()
	key, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	envelope := t0124Envelope{Principal: "root", Role: "root", Scope: "global", Reason: "seal hero native", SemanticKey: key.String(), ExpectedRevision: t0124Revision(t, p)}
	body, err := json.Marshal(map[string]any{"envelope": envelope, "payload": map[string]any{"version": 1, "bans": []any{}, "seal_hero_open": open}})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/operator/v1/commands/"+topfloortuning.CommandTuningSet, bytes.NewReader(body))
	request.RemoteAddr = "127.0.0.1:5000"
	request.Header.Set("Authorization", "Bearer secret")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("tuning.topfloor.set open=%v: %d %s", open, recorder.Code, recorder.Body)
	}
}

func t0124Reset(t *testing.T, p *pg.Pool, handler operatorapi.Handler) {
	t.Helper()
	key, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	envelope := t0124Envelope{Principal: "root", Role: "root", Scope: "global", Reason: "seal hero native reset", SemanticKey: key.String(), ExpectedRevision: t0124Revision(t, p)}
	body, err := json.Marshal(map[string]any{"envelope": envelope, "payload": map[string]any{}})
	if err != nil {
		t.Fatal(err)
	}
	request := httptest.NewRequest(http.MethodPost, "/operator/v1/commands/"+topfloortuning.CommandTuningReset, bytes.NewReader(body))
	request.RemoteAddr = "127.0.0.1:5000"
	request.Header.Set("Authorization", "Bearer secret")
	recorder := httptest.NewRecorder()
	handler.ServeHTTP(recorder, request)
	if recorder.Code != http.StatusOK {
		t.Fatalf("tuning.topfloor.reset: %d %s", recorder.Code, recorder.Body)
	}
}

// t0124Offer moves the defender into the challenger's next refreshed band and
// returns the refreshed arena view that offers it.
func t0124Offer(t *testing.T, p *pg.Pool, s app.Service, catalog d.Catalog, server identity.LogicalServerID, challenger identity.ActorContext, defender identity.PlayerID) app.ArenaView {
	t.Helper()
	store := topfloorstore.Store{}
	player, found, err := store.ReadPlayerTx(ctx, p, challenger.PlayerID, false)
	if err != nil || !found {
		t.Fatal("challenger state", err)
	}
	rank, ok, err := store.RankOfTx(ctx, p, server, d.Occupant{Player: challenger.PlayerID})
	if err != nil || !ok {
		t.Fatal("challenger rank", err)
	}
	probes := catalog.OfferRanks(server, challenger.PlayerID, rank, player.TicketDay, player.RefreshCount+1)
	if len(probes) == 0 || len(probes[0]) == 0 {
		t.Fatal("no offer probe")
	}
	swapLadderRank(t, p, server, defender, probes[0][0])
	view, err := s.Refresh(ctx, challenger, op())
	if err != nil {
		t.Fatal("refresh offers", err)
	}
	for _, enemy := range view.Enemies {
		if enemy.Occupant.Player == defender {
			return view
		}
	}
	t.Fatalf("defender %d not offered at probe %d", defender, probes[0][0])
	return app.ArenaView{}
}

func TestT0124TopFloorSealHeroNative(t *testing.T) {
	p := pool(t)
	defer p.Close()
	s := topFloorService(t, p)
	store := topfloorstore.Store{}
	content := contentstore.Store{Queryer: p}
	server := rankingServer(t, p)
	revision, err := content.ActiveRevision(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := content.TopFloorCatalogTx(ctx, p, revision)
	if err != nil {
		t.Fatal(err)
	}
	if catalog.Frozen(time.Now()) {
		t.Skip("21:00-21:30 GMT+8 settlement freeze admits no START")
	}
	attacker, _, attackerHero := topFloorPlayer(t, p, server)
	defender, _, defenderHero := topFloorPlayer(t, p, server)
	summon := func(a identity.ActorContext, tableID int64) character.Hero {
		definition := collectionResources(t, p, a, revision, tableID)
		summoned, summonErr := ownerSummoner(p).SummonNormal(ctx, a, definition.Template.TableID, definition.Template.FragmentItemID, definition.FragmentCount, op())
		if summonErr != nil {
			t.Fatal("seal hero", summonErr)
		}
		return summoned
	}
	attackerSealHero := summon(attacker, 10001002)
	attackerReplacementHero := summon(attacker, 10001003)
	defenderSealHero := summon(defender, 10001002)
	if _, err = s.Load(ctx, attacker, op()); err != nil {
		t.Fatal("attacker enter", err)
	}
	if _, err = s.Load(ctx, defender, op()); err != nil {
		t.Fatal("defender enter", err)
	}
	if err = s.SaveDefense(ctx, attacker, []int64{attackerHero.PartnerID}, 0, op()); err != nil {
		t.Fatal("attacker defense", err)
	}
	if err = s.SaveDefense(ctx, defender, []int64{defenderHero.PartnerID}, 0, op()); err != nil {
		t.Fatal("defender defense", err)
	}
	t0124Offer(t, p, s, catalog, server, defender, attacker.PlayerID)
	attackerTable := int64(attacker.PlayerID) % d.RegionStride

	sealedHero, err := (characterstore.Store{}).ReadHeroByPartnerIDTx(ctx, p, attacker.PlayerID, attackerSealHero.PartnerID)
	if err != nil {
		t.Fatal("attacker seal hero", err)
	}
	seal := sealedHero.OriginTableID
	handler := t0124Handler(t, p)
	t0124SetSeal(t, p, handler, true)

	attackerDispatcher := stockruntime.TopFloorDispatcher{Authority: playtestAuthority{attacker}, Service: s}
	defenderDispatcher := stockruntime.TopFloorDispatcher{Authority: playtestAuthority{defender}, Service: s}
	response := attackerDispatcher.Dispatch(ctx, playtestRequest(attacker, 292, map[string]any{"table_id": seal}))
	if response.HTTPStatus != http.StatusOK || len(response.Body) != 0 {
		t.Fatalf("SEAL_HERO on: %d %+v", response.HTTPStatus, response.Body)
	}
	if sealed := scalar(t, p, `SELECT seal_table_id FROM top_floor_players WHERE player_id=$1`, int64(attacker.PlayerID)); sealed != seal {
		t.Fatalf("stored seal = %d, want %d", sealed, seal)
	}
	sealVersion := scalar(t, p, `SELECT state_version FROM top_floor_players WHERE player_id=$1`, int64(attacker.PlayerID))
	if repeated := attackerDispatcher.Dispatch(ctx, playtestRequest(attacker, 292, map[string]any{"table_id": seal})); repeated.HTTPStatus != http.StatusOK {
		t.Fatalf("repeated seal: %d %+v", repeated.HTTPStatus, repeated.Body)
	}
	if version := scalar(t, p, `SELECT state_version FROM top_floor_players WHERE player_id=$1`, int64(attacker.PlayerID)); version != sealVersion {
		t.Fatalf("repeated seal bumped the state version %d -> %d", sealVersion, version)
	}
	defenseHero, err := (characterstore.Store{}).ReadHeroByPartnerIDTx(ctx, p, attacker.PlayerID, attackerHero.PartnerID)
	if err != nil {
		t.Fatal("attacker defense hero", err)
	}
	if defended := attackerDispatcher.Dispatch(ctx, playtestRequest(attacker, 292, map[string]any{"table_id": defenseHero.OriginTableID})); defended.HTTPStatus != http.StatusBadRequest {
		t.Fatalf("seal of a defense hero: %d %+v", defended.HTTPStatus, defended.Body)
	}
	if replaced := attackerDispatcher.Dispatch(ctx, playtestRequest(attacker, 292, map[string]any{"table_id": attackerReplacementHero.OriginTableID})); replaced.HTTPStatus != http.StatusOK {
		t.Fatalf("replace seal: %d %+v", replaced.HTTPStatus, replaced.Body)
	}
	if sealed := scalar(t, p, `SELECT seal_table_id FROM top_floor_players WHERE player_id=$1`, int64(attacker.PlayerID)); sealed != attackerReplacementHero.OriginTableID {
		t.Fatalf("replaced seal = %d, want %d", sealed, attackerReplacementHero.OriginTableID)
	}
	if restored := attackerDispatcher.Dispatch(ctx, playtestRequest(attacker, 292, map[string]any{"table_id": seal})); restored.HTTPStatus != http.StatusOK {
		t.Fatalf("restore seal: %d %+v", restored.HTTPStatus, restored.Body)
	}

	arena := defenderDispatcher.Dispatch(ctx, playtestRequest(defender, 272, map[string]any{}))
	if arena.HTTPStatus != http.StatusOK || arena.Body["is_ban_open"] != int64(1) || arena.Body["ban_hero_id"] != int64(0) {
		t.Fatalf("LOAD_ARENA on: %d %+v", arena.HTTPStatus, arena.Body)
	}
	foundRow := false
	for _, raw := range arena.Body["enemies"].([]map[string]any) {
		if raw["table_id"] == attackerTable {
			foundRow = raw["ban_hero_id"] == seal
		}
	}
	if !foundRow {
		t.Fatalf("enemy row does not carry its own seal: %+v", arena.Body["enemies"])
	}

	tickets := scalar(t, p, `SELECT tickets_left FROM top_floor_players WHERE player_id=$1`, int64(defender.PlayerID))
	refused := defenderDispatcher.Dispatch(ctx, playtestRequest(defender, 280, map[string]any{
		"formation": defenderSealHero.PartnerID, "enemy_id": attackerTable, "campaign_type": d.CampaignType,
	}))
	if refused.HTTPStatus != http.StatusConflict || refused.Body["error_code"] != int64(31005) {
		t.Fatalf("START 31005: %d %+v", refused.HTTPStatus, refused.Body)
	}
	if spent := scalar(t, p, `SELECT tickets_left FROM top_floor_players WHERE player_id=$1`, int64(defender.PlayerID)); spent != tickets {
		t.Fatalf("31005 spent a ticket: %d -> %d", tickets, spent)
	}

	t0124SetSeal(t, p, handler, false)
	if open, err := store.SealHeroOpenTx(ctx, p); err != nil || open {
		t.Fatalf("switch off read = %v %v", open, err)
	}
	closed := defenderDispatcher.Dispatch(ctx, playtestRequest(defender, 272, map[string]any{}))
	if closed.HTTPStatus != http.StatusOK || closed.Body["is_ban_open"] != int64(0) || closed.Body["ban_hero_id"] != int64(0) {
		t.Fatalf("LOAD_ARENA off: %d %+v", closed.HTTPStatus, closed.Body)
	}
	for _, raw := range closed.Body["enemies"].([]map[string]any) {
		if raw["ban_hero_id"] != int64(0) {
			t.Fatalf("enemy seal leaked while off: %+v", raw)
		}
	}
	started := defenderDispatcher.Dispatch(ctx, playtestRequest(defender, 280, map[string]any{
		"formation": defenderSealHero.PartnerID, "enemy_id": attackerTable, "campaign_type": d.CampaignType,
	}))
	if started.HTTPStatus != http.StatusOK {
		t.Fatalf("START off: %d %+v", started.HTTPStatus, started.Body)
	}
	if spent := scalar(t, p, `SELECT tickets_left FROM top_floor_players WHERE player_id=$1`, int64(defender.PlayerID)); spent != tickets-1 {
		t.Fatalf("allowed START tickets = %d, want %d", spent, tickets-1)
	}

	t0124Reset(t, p, handler)
	if open, err := store.SealHeroOpenTx(ctx, p); err != nil || open {
		t.Fatalf("reset switch = %v %v", open, err)
	}
	if sealed := scalar(t, p, `SELECT seal_table_id FROM top_floor_players WHERE player_id=$1`, int64(attacker.PlayerID)); sealed != seal {
		t.Fatalf("reset cleared the stored seal: %d", sealed)
	}
}
