//go:build postgres

package playerdisplay_test

import (
	"context"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/topfloorstore"
	"gxb.local/backend/v2/internal/domain/identity"
	d "gxb.local/backend/v2/internal/domain/topfloor"
)

// statementTracer counts what one connection sends, so a native can bound the
// SQL a hot route issues instead of only its wall time.
type statementTracer struct {
	mu    sync.Mutex
	total int
	bySQL map[string]int
}

func (t *statementTracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, data pgx.TraceQueryStartData) context.Context {
	t.mu.Lock()
	t.total++
	if t.bySQL == nil {
		t.bySQL = map[string]int{}
	}
	t.bySQL[data.SQL]++
	t.mu.Unlock()
	return ctx
}

func (t *statementTracer) TraceQueryEnd(context.Context, *pgx.Conn, pgx.TraceQueryEndData) {}

func (t *statementTracer) reset() {
	t.mu.Lock()
	t.total, t.bySQL = 0, map[string]int{}
	t.mu.Unlock()
}

func (t *statementTracer) count() int {
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.total
}

func tracedPool(t *testing.T, tracer *statementTracer) *pg.Pool {
	t.Helper()
	dsn := os.Getenv("GXB_I7B6A_DSN")
	if dsn == "" {
		t.Fatal("exact nativeDSN required")
	}
	p, e := pg.Open(ctx, dsn, pg.PoolSettings{MaxConns: 16, MaxConnLifetime: time.Hour, MaxConnIdleTime: time.Minute, HealthCheckPeriod: time.Minute, Tracer: tracer})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(p.Close)
	return p
}

// seedCollectedHeroes copies the source hero and its per-hero facets into count
// further roster members, so the fixture owns a realistic collection whose
// saved defense is still one team.
func seedCollectedHeroes(t *testing.T, p *pg.Pool, pid identity.PlayerID, from int64, count int) {
	t.Helper()
	var partner, own int64
	if e := p.Raw().QueryRow(ctx, "SELECT MAX(partner_id),MAX(table_id) FROM player_heroes WHERE player_id=$1", int64(pid)).Scan(&partner, &own); e != nil {
		t.Fatal(e)
	}
	revision, e := (contentstore.Store{Queryer: p}).ActiveRevision(ctx, p)
	if e != nil {
		t.Fatal(e)
	}
	templates := []int64{}
	rows, e := p.Raw().Query(ctx, `SELECT table_id FROM gxb_content_hero_templates WHERE revision_id=$1 AND table_id=origin_table_id AND kind='NORMAL' AND table_id<>$2 ORDER BY table_id LIMIT $3`, revision, own, count)
	if e != nil {
		t.Fatal(e)
	}
	for rows.Next() {
		var id int64
		if e = rows.Scan(&id); e != nil {
			t.Fatal(e)
		}
		templates = append(templates, id)
	}
	rows.Close()
	if len(templates) < count {
		t.Fatalf("content has %d collectable templates, want %d", len(templates), count)
	}
	next := partner + 1
	if e = p.Raw().QueryRow(ctx, "UPDATE player_hero_roots SET next_partner_id=$2 WHERE player_id=$1 RETURNING next_partner_id", int64(pid), next+int64(count)).Scan(&partner); e != nil {
		t.Fatal(e)
	}
	facets := []string{"player_library_heroes", "player_dorm_heroes", "player_course_heroes", "player_element_heroes", "player_inscription_heroes", "player_spirit_heroes", "player_hero_evolution", "player_hero_raw_awakening"}
	for i := 0; i < count; i++ {
		table := templates[i]
		exec(t, p, `INSERT INTO player_heroes SELECT (jsonb_populate_record(NULL::player_heroes, to_jsonb(x) || jsonb_build_object('partner_id',$3::bigint,'table_id',$4::bigint,'origin_table_id',$4::bigint,'state_version',1))).* FROM player_heroes x WHERE player_id=$1 AND partner_id=$2`, int64(pid), from, next, table)
		for _, facet := range facets {
			exec(t, p, "INSERT INTO "+facet+" SELECT (jsonb_populate_record(NULL::"+facet+", to_jsonb(x) || jsonb_build_object('partner_id',$3::bigint,'state_version',1))).* FROM "+facet+" x WHERE player_id=$1 AND partner_id=$2", int64(pid), from, next)
		}
		next++
	}
}

// bandOpponents puts one defended player opponent at the first rank of the
// first three offer bands, so LOAD offers three players.
func bandOpponents(t *testing.T, p *pg.Pool, server identity.LogicalServerID, challenger identity.ActorContext, collection int) {
	t.Helper()
	s := topFloorService(t, p)
	store := topfloorstore.Store{}
	content := contentstore.Store{Queryer: p}
	revision, err := content.ActiveRevision(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := content.TopFloorCatalogTx(ctx, p, revision)
	if err != nil {
		t.Fatal(err)
	}
	player, found, err := store.ReadPlayerTx(ctx, p, challenger.PlayerID, false)
	if err != nil || !found {
		t.Fatal("challenger", err)
	}
	rank, ok, err := store.RankOfTx(ctx, p, server, d.Occupant{Player: challenger.PlayerID})
	if err != nil || !ok {
		t.Fatal("challenger rank", err)
	}
	probes := catalog.OfferRanks(server, challenger.PlayerID, rank, player.TicketDay, player.RefreshCount)
	if len(probes) < 3 {
		t.Fatalf("offer bands %d", len(probes))
	}
	for i := 0; i < 3; i++ {
		opponent, _, ref := topFloorPlayer(t, p, server)
		if _, err = s.Load(ctx, opponent, op()); err != nil {
			t.Fatal(err)
		}
		seedCollectedHeroes(t, p, opponent.PlayerID, ref.PartnerID, max(collection, d.DefenseSlots-1))
		defense := []int64{ref.PartnerID}
		for slot := int64(1); slot < d.DefenseSlots; slot++ {
			defense = append(defense, ref.PartnerID+slot)
		}
		if err = s.SaveDefense(ctx, opponent, defense, 0, op()); err != nil {
			t.Fatal(err)
		}
		swapLadderRank(t, p, server, opponent.PlayerID, probes[i][0])
	}
}

// oneLoad measures a single LOAD against three player opponents.
func oneLoad(t *testing.T, p *pg.Pool, tracer *statementTracer, challenger identity.ActorContext) (int, time.Duration) {
	t.Helper()
	s := topFloorService(t, p)
	tracer.reset()
	began := time.Now()
	view, err := s.Load(ctx, challenger, op())
	elapsed := time.Since(began)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Enemies) != 3 {
		t.Fatalf("enemies %d", len(view.Enemies))
	}
	for _, enemy := range view.Enemies {
		if enemy.Occupant.IsRobot() {
			t.Fatalf("offered robot %+v", enemy.Occupant)
		}
	}
	return tracer.count(), elapsed
}

// enterTopFloor creates a challenger that already holds the ladder.
func enterTopFloor(t *testing.T, p *pg.Pool, server identity.LogicalServerID) identity.ActorContext {
	t.Helper()
	actor, _, ref := topFloorPlayer(t, p, server)
	if _, err := topFloorService(t, p).Load(ctx, actor, op()); err != nil {
		t.Fatal(err)
	}
	if err := topFloorService(t, p).SaveDefense(ctx, actor, []int64{ref.PartnerID}, 0, op()); err != nil {
		t.Fatal(err)
	}
	return actor
}

// loadStatementBound is one LOAD_ARENA with three player opponents. The saving
// under test is the roster projection: a LOAD of three saved teams, not three
// collections. The remaining statements are the canonical CA8 force read per
// defended hero (owner-witnessed facet reads, one family per owner).
const loadStatementBound = 1500

// loadStatementSlack is what a 54-hero larger collection may add: the ladder
// candidate rows and the offer page, never the projection.
const loadStatementSlack = 50

// TestT0093TopFloorLoadStatementBoundNative bounds one LOAD_ARENA: the display
// reads the offered teams, never the opponents' whole collections.
func TestT0093TopFloorLoadStatementBoundNative(t *testing.T) {
	tracer := &statementTracer{}
	p := tracedPool(t, tracer)

	smallServer := rankingServer(t, p)
	small := enterTopFloor(t, p, smallServer)
	bandOpponents(t, p, smallServer, small, 4)
	smallStatements, smallTime := oneLoad(t, p, tracer, small)

	wideServer := rankingServer(t, p)
	wide := enterTopFloor(t, p, wideServer)
	bandOpponents(t, p, wideServer, wide, 54)
	wideStatements, wideTime := oneLoad(t, p, tracer, wide)

	t.Logf("LOAD statements: collection of 1 hero %d (%s); collection of 55 heroes %d (%s)", smallStatements, smallTime, wideStatements, wideTime)
	if wideStatements > loadStatementBound {
		t.Fatalf("LOAD issued %d statements, bound %d", wideStatements, loadStatementBound)
	}
	if wideStatements > smallStatements+loadStatementSlack {
		t.Fatalf("LOAD cost follows the collection: %d statements for 55 heroes, %d for one", wideStatements, smallStatements)
	}
}
