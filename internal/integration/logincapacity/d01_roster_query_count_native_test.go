//go:build postgres

package logincapacity_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/bookstore"
	"gxb.local/backend/v2/internal/adapters/postgres/characterbirth"
	"gxb.local/backend/v2/internal/adapters/postgres/characterstore"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/coursestore"
	"gxb.local/backend/v2/internal/adapters/postgres/dormstore"
	"gxb.local/backend/v2/internal/adapters/postgres/elementstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/inscriptionstore"
	"gxb.local/backend/v2/internal/adapters/postgres/librarystore"
	"gxb.local/backend/v2/internal/adapters/postgres/spiritstore"
	"gxb.local/backend/v2/internal/adapters/postgres/testsupport"
	appbook "gxb.local/backend/v2/internal/application/bookskill"
	apphero "gxb.local/backend/v2/internal/application/characterhero"
	appcourse "gxb.local/backend/v2/internal/application/course"
	appdorm "gxb.local/backend/v2/internal/application/dormhouse"
	appelement "gxb.local/backend/v2/internal/application/elementequipment"
	appevolution "gxb.local/backend/v2/internal/application/heroevolution"
	appinscription "gxb.local/backend/v2/internal/application/inscription"
	applibrary "gxb.local/backend/v2/internal/application/librarylocal"
	appspirit "gxb.local/backend/v2/internal/application/spirit"
	"gxb.local/backend/v2/internal/content/builtin"
	"gxb.local/backend/v2/internal/domain/character"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func d01TracedPool(t *testing.T, counter *testsupport.StatementCounter) *postgres.Pool {
	t.Helper()
	dsn := os.Getenv("GXB_MID1_TWO_STEP_DSN")
	if dsn == "" {
		t.Fatal("GXB_MID1_TWO_STEP_DSN is required")
	}
	p, err := postgres.Open(context.Background(), dsn, postgres.PoolSettings{MaxConns: 8, MaxConnLifetime: time.Hour, MaxConnIdleTime: time.Minute, HealthCheckPeriod: time.Minute, Tracer: counter})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(p.Close)
	return p
}

// d01RosterProjection mirrors the production MID1 detail contributor: every
// owner overlay runs on the same caller-owned snapshot as the Hero body.
func d01RosterProjection(p *postgres.Pool) (*characterstore.HeroBootstrapProjection, *applibrary.Service) {
	content := contentstore.Store{Queryer: p}
	heroes := characterstore.Store{Queryer: p}
	awakening := struct {
		characterstore.Store
		characterstore.RawAwakeningStore
	}{Store: heroes}
	heroSvc := apphero.Service{AcquisitionStore: heroes, Acquisition: content, Awakening: awakening}
	librarySvc := &applibrary.Service{Content: content, Heroes: characterstore.LibraryHeroPort{Store: heroes}, Library: librarystore.Store{}}
	projection := &characterstore.HeroBootstrapProjection{
		AwakeningPositions: &apphero.AwakeningPositionResolver{Raw: characterstore.RawAwakeningStore{}, Content: content, Queryer: p},
		Awakening:          heroSvc,
		Course:             appcourse.Service{Heroes: characterstore.CourseHeroPort{Store: heroes}, Owner: coursestore.Store{}, Content: content},
		Element:            appelement.Service{Heroes: characterstore.ElementHeroPort{Store: heroes}, Owner: elementstore.Store{}, Content: content, Values: i5store.Store{Queryer: p}},
		Spirit:             appspirit.Service{Heroes: characterstore.SpiritHeroPort{Store: heroes}, Owner: spiritstore.Store{}, Content: content},
		Inscription:        appinscription.Service{Heroes: characterstore.InscriptionHeroPort{Store: heroes, Content: content}, Owner: inscriptionstore.Store{}, Content: content},
		Book:               appbook.Service{Heroes: characterstore.LibraryHeroPort{Store: heroes}, Owner: bookstore.Store{}, Content: content},
		Dorm:               appdorm.Service{Heroes: characterstore.LibraryHeroPort{Store: heroes}, Owner: dormstore.Store{}, Content: content},
		Library:            librarySvc,
		Evolution:          appevolution.Service{Heroes: characterstore.EvolutionHeroPort{Store: heroes}, Owner: characterstore.EvolutionStore{}, Content: content},
		Content:            content,
	}
	librarySvc.Roster = projection
	return projection, librarySvc
}

func d01SeedHeroes(t *testing.T, p *postgres.Pool, playerID identity.PlayerID, revision string, count int) {
	t.Helper()
	bundle, err := builtin.Load()
	if err != nil {
		t.Fatal(err)
	}
	templates := make([]builtin.HeroTemplate, 0, count)
	seen := map[int64]bool{}
	for _, template := range bundle.HeroCore.Templates {
		if template.TableID != template.OriginTableID || seen[template.TableID] {
			continue
		}
		if template.HeroKind != string(character.NormalHero) {
			continue
		}
		seen[template.TableID] = true
		templates = append(templates, template)
		if len(templates) == count {
			break
		}
	}
	if len(templates) != count {
		t.Fatalf("content has %d varied templates, %d required", len(templates), count)
	}
	twoStepExec(t, p, "INSERT INTO player_hero_roots(player_id,next_partner_id,sort_type,state_version,created_at,updated_at)VALUES($1,$2,0,1,$3,$3)", int64(playerID), count+1, twoStepAt.Add(-time.Hour))
	transaction, err := p.Begin(context.Background(), tx.Options{Isolation: tx.Serializable})
	if err != nil {
		t.Fatal(err)
	}
	defer transaction.Rollback(context.Background())
	for index, template := range templates {
		hero := character.Hero{PlayerID: playerID, PartnerID: int64(index + 1), TableID: template.TableID, OriginTableID: template.TableID, Star: template.InitialStar, Level: 1, Color: 1, CreationContentRevision: revision, RawSkills: character.NewHeroRawSkillSeed(), IllusionSkinID: character.DefaultIllusionSkinID, StateVersion: 1, CreatedAt: twoStepAt.Add(-time.Hour), UpdatedAt: twoStepAt.Add(-time.Hour)}
		if err := (characterstore.Store{}).InsertHeroTx(context.Background(), transaction, hero); err != nil {
			t.Fatal(err)
		}
		if err := characterbirth.FreshHeroFacets().InitFreshHeroTx(context.Background(), transaction, hero.Ref(), twoStepAt.Add(-time.Hour)); err != nil {
			t.Fatal(err)
		}
	}
	if err := transaction.Commit(context.Background()); err != nil {
		t.Fatal(err)
	}
}

func d01UUID(t *testing.T, seed int64) string {
	t.Helper()
	raw := fmt.Sprintf("%08x-0000-4000-8000-%012x", seed, seed)
	return raw
}

func d01Player(t *testing.T, p *postgres.Pool, revision string, seed int64, heroCount int) identity.PlayerID {
	t.Helper()
	playerID := twoStepAllocatePlayerID(t, p, 1)
	base := int64(playerID)*10 + seed
	seedTwoStepPlayer(t, p, playerID,
		twoStepUUID(t, d01UUID(t, base)),
		twoStepUUID(t, d01UUID(t, base+1)),
		d01UUID(t, base+2))
	seedTwoStepOwnerRoots(t, p, playerID, revision)
	transaction, err := p.Begin(context.Background(), tx.Options{Isolation: tx.Serializable})
	if err != nil {
		t.Fatal(err)
	}
	defer transaction.Rollback(context.Background())
	if err := (bookstore.Store{}).EnsureRootTx(context.Background(), transaction, playerID, revision, twoStepAt.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := transaction.Commit(context.Background()); err != nil {
		t.Fatal(err)
	}
	d01SeedHeroes(t, p, playerID, revision, heroCount)
	return playerID
}

// TestD01RosterHydrationStatementCountIgnoresRosterSize proves one login-length
// roster body costs the same statements for one Hero and for twenty varied
// Heroes, on both the MID1 contributor and the standalone MID49 body read.
func TestD01RosterHydrationStatementCountIgnoresRosterSize(t *testing.T) {
	counter := &testsupport.StatementCounter{}
	p := d01TracedPool(t, counter)
	revision := twoStepContentRevision(t, p)
	small := d01Player(t, p, revision, 100, 1)
	large := d01Player(t, p, revision, 200, 20)
	projection, librarySvc := d01RosterProjection(p)
	ctx := context.Background()
	measure := func(playerID identity.PlayerID) (int, int) {
		var mid1, mid49 int
		// Content-kind memoization is process-wide; warm it before measuring.
		for pass := 0; pass < 2; pass++ {
			detail := map[string]any{}
			counter.Reset()
			if err := projection.OverlayMID1(ctx, p, identity.ActorContext{PlayerID: playerID}, false, twoStepAt, detail); err != nil {
				t.Fatal(err)
			}
			mid1 = counter.Count()
			body := map[string]any{}
			counter.Reset()
			if err := librarySvc.ReadBodyTx(ctx, p, identity.ActorContext{PlayerID: playerID}, revision, twoStepAt, 49, 0, &body); err != nil {
				t.Fatal(err)
			}
			mid49 = counter.Count()
		}
		return mid1, mid49
	}
	smallMID1, smallMID49 := measure(small)
	largeMID1, largeMID49 := measure(large)
	t.Logf("rosters: 1 Hero MID1=%d MID49=%d; 20 Heroes MID1=%d MID49=%d", smallMID1, smallMID49, largeMID1, largeMID49)
	if smallMID1 != largeMID1 {
		t.Fatalf("MID1 roster hydration is roster-size dependent: 1 Hero %d statements, 20 Heroes %d", smallMID1, largeMID1)
	}
	if smallMID49 != largeMID49 {
		t.Fatalf("MID49 body is roster-size dependent: 1 Hero %d statements, 20 Heroes %d", smallMID49, largeMID49)
	}
	if smallMID1 != smallMID49 || largeMID1 != largeMID49 {
		t.Fatalf("MID1 key49 and MID49 body diverged: MID1 %d/%d, MID49 %d/%d", smallMID1, largeMID1, smallMID49, largeMID49)
	}
}

// TestD01MID1Key49EqualsMID49Body checks the repair keeps one canonical body for
// both routes as deep values and as exact JSON bytes.
func TestD01MID1Key49EqualsMID49Body(t *testing.T) {
	counter := &testsupport.StatementCounter{}
	p := d01TracedPool(t, counter)
	revision := twoStepContentRevision(t, p)
	playerID := d01Player(t, p, revision, 300, 20)
	projection, librarySvc := d01RosterProjection(p)
	actor := identity.ActorContext{PlayerID: playerID}
	ctx := context.Background()
	detail := map[string]any{}
	if err := projection.OverlayMID1(ctx, p, actor, false, twoStepAt, detail); err != nil {
		t.Fatal(err)
	}
	body := map[string]any{}
	if err := librarySvc.ReadBodyTx(ctx, p, actor, revision, twoStepAt, 49, 0, &body); err != nil {
		t.Fatal(err)
	}
	mid1, ok := detail["49"].(map[string]any)
	if !ok {
		t.Fatalf("MID1 detail 49 = %#v", detail["49"])
	}
	if !reflect.DeepEqual(mid1, body) {
		t.Fatalf("MID1 key49 differs from MID49 body")
	}
	mid1JSON, err := json.Marshal(mid1)
	if err != nil {
		t.Fatal(err)
	}
	bodyJSON, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(mid1JSON, bodyJSON) {
		t.Fatalf("MID1 key49 JSON differs from MID49 body JSON")
	}
}
