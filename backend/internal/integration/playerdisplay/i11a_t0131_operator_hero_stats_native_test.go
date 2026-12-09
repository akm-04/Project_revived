//go:build postgres

package playerdisplay_test

import (
	"errors"
	"testing"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/characterstore"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/adapters/postgres/librarystore"
	hero "gxb.local/backend/v2/internal/application/characterhero"
	gen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/receipt"
	"gxb.local/backend/v2/internal/foundation/tx"
)

func t0131HeroService(p *pg.Pool) hero.Service {
	runner := tx.Runner{DB: p}
	content := contentstore.Store{Queryer: p}
	values := i5store.Store{Queryer: p}
	return hero.Service{
		Runner:             runner,
		Timed:              gen.TimedRunner{Binder: gen.Binder{Time: pg.AuthoritativeTime{Queryer: p}}, Runner: runner},
		ProgressionStore:   characterstore.Store{Queryer: p},
		Progression:        content,
		PlayerLevel:        appi5.CrossOwner{Store: values},
		MaxHeroColorPolicy: appi5.CurrentMaxHeroColorProvider{},
		Journals:           librarystore.Store{},
		Facts:              appi5.ObjectiveFacts{Owner: compositeI5(p), Open: values},
		Receipts:           kernelstore.Store{},
		ReceiptRead:        kernelstore.Reader{Queryer: p},
	}
}

func t0131Int64(value int64) *int64 { return &value }

func t0131Apply(t *testing.T, p *pg.Pool, service hero.Service, player identity.PlayerID, partner int64, edit hero.OperatorHeroStats, key string) (hero.OperatorHeroStatsResult, error) {
	t.Helper()
	transaction, err := p.Begin(ctx, tx.Options{Isolation: tx.Serializable})
	if err != nil {
		t.Fatal(err)
	}
	defer transaction.Rollback(ctx)
	result, err := service.SetOperatorHeroStatsTx(ctx, transaction, appi5.AdminOperator{ID: "t0131-native", ReasonCode: "T0131 native hero edit"}, player, partner, edit, key, op())
	if err != nil {
		return result, err
	}
	if err = transaction.Commit(ctx); err != nil {
		return result, err
	}
	return result, nil
}

func t0131Row(t *testing.T, p *pg.Pool, player identity.PlayerID, partner int64) (level, star, color, exp, version int64) {
	t.Helper()
	if err := p.Raw().QueryRow(ctx, `SELECT level,star,color,exp,state_version FROM player_heroes WHERE player_id=$1 AND partner_id=$2`, int64(player), partner).Scan(&level, &star, &color, &exp, &version); err != nil {
		t.Fatal(err)
	}
	return
}

func TestI11A_T0131OperatorHeroStatsNative(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	a := bornActor(t, p)
	created := bornHero(t, p, a, revision, 10001001, 1)
	service := t0131HeroService(p)
	// The stock hero_lev cap is player-level-qualified; level 100 unlocks 100.
	exec(t, p, `UPDATE player_progression SET level=100 WHERE player_id=$1`, int64(a.PlayerID))
	thresholds, err := (contentstore.Store{Queryer: p}).HeroExpPolicyTx(ctx, p, revision, 100)
	if err != nil {
		t.Fatal(err)
	}

	result, err := t0131Apply(t, p, service, a.PlayerID, created.PartnerID, hero.OperatorHeroStats{Level: t0131Int64(60), Star: t0131Int64(6), Color: t0131Int64(2)}, "hero-set-1")
	if err != nil {
		t.Fatal(err)
	}
	if result.OldLevel != 1 || result.OldStar != 5 || result.OldColor != 1 || result.Level != 60 || result.Star != 6 || result.Color != 2 {
		t.Fatalf("result = %+v", result)
	}
	level, star, color, exp, version := t0131Row(t, p, a.PlayerID, created.PartnerID)
	if level != 60 || star != 6 || color != 2 || exp != thresholds[58].TotalExp || version != created.StateVersion+1 {
		t.Fatalf("row = level %d star %d color %d exp %d version %d", level, star, color, exp, version)
	}
	logs := []int64{}
	rows, err := p.Raw().Query(ctx, `SELECT log_id FROM player_library_hero_logs WHERE player_id=$1 AND partner_id=$2 ORDER BY log_id`, int64(a.PlayerID), created.PartnerID)
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var logID int64
		if err := rows.Scan(&logID); err != nil {
			t.Fatal(err)
		}
		logs = append(logs, logID)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	// 10001 is the acquisition row bornHero writes; the edit adds color 1->2 and star 5->6.
	if len(logs) != 3 || logs[0] != 10001 || logs[1] != 20001 || logs[2] != 40005 {
		t.Fatalf("Girls Log rows = %v", logs)
	}

	// A replayed key answers the stored result and applies nothing.
	exec(t, p, `UPDATE player_heroes SET star=1,color=1,state_version=state_version+1 WHERE player_id=$1 AND partner_id=$2`, int64(a.PlayerID), created.PartnerID)
	replayed, err := t0131Apply(t, p, service, a.PlayerID, created.PartnerID, hero.OperatorHeroStats{Level: t0131Int64(60), Star: t0131Int64(6), Color: t0131Int64(2)}, "hero-set-1")
	if err != nil {
		t.Fatal(err)
	}
	if replayed.Star != 6 {
		t.Fatalf("replayed result = %+v", replayed)
	}
	if _, afterStar, afterColor, _, _ := t0131Row(t, p, a.PlayerID, created.PartnerID); afterStar != 1 || afterColor != 1 {
		t.Fatalf("a replayed key applied again: star %d color %d", afterStar, afterColor)
	}
	if _, err := t0131Apply(t, p, service, a.PlayerID, created.PartnerID, hero.OperatorHeroStats{Star: t0131Int64(3)}, "hero-set-1"); err == nil {
		t.Fatal("a reused key with another edit was accepted")
	} else {
		var conflict *receipt.ConflictError
		if !errors.As(err, &conflict) {
			t.Fatalf("reused key error = %v", err)
		}
	}

	// The picker read answers the player's heroes.
	heroes, err := service.OperatorHeroesTx(ctx, p, a.PlayerID)
	if err != nil {
		t.Fatal(err)
	}
	if len(heroes) != 1 || heroes[0].PartnerID != created.PartnerID || heroes[0].Level != 60 {
		t.Fatalf("heroes = %+v", heroes)
	}
}

func TestI11A_T0131OperatorHeroStatsRefusalsNative(t *testing.T) {
	p := pool(t)
	revision := installed(t, p)
	a := bornActor(t, p)
	created := bornHero(t, p, a, revision, 10001001, 1)
	service := t0131HeroService(p)
	maxLevel, err := (contentstore.Store{Queryer: p}).HeroMaxLevelTx(ctx, p, revision, 1)
	if err != nil {
		t.Fatal(err)
	}

	cases := []struct {
		name    string
		partner int64
		edit    hero.OperatorHeroStats
		field   string
		max     int64
		missing bool
	}{
		{"level above the player-qualified cap", created.PartnerID, hero.OperatorHeroStats{Level: t0131Int64(maxLevel + 1)}, "level", maxLevel, false},
		{"star above the stored cap", created.PartnerID, hero.OperatorHeroStats{Star: t0131Int64(9)}, "star", 8, false},
		{"color above the current policy", created.PartnerID, hero.OperatorHeroStats{Color: t0131Int64(8)}, "color", 7, false},
		{"hero not owned", 999, hero.OperatorHeroStats{Level: t0131Int64(2)}, "", 0, true},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			_, err := t0131Apply(t, p, service, a.PlayerID, testCase.partner, testCase.edit, "hero-refuse-"+testCase.name)
			if testCase.missing {
				if !errors.Is(err, hero.ErrHeroNotFound) {
					t.Fatalf("error = %v", err)
				}
				return
			}
			var refusal *hero.OperatorHeroRangeError
			if !errors.As(err, &refusal) || refusal.Field != testCase.field || refusal.Max != testCase.max {
				t.Fatalf("error = %v", err)
			}
		})
	}
	if level, _, _, _, version := t0131Row(t, p, a.PlayerID, created.PartnerID); level != 1 || version != created.StateVersion {
		t.Fatalf("a refused edit wrote the row: level %d version %d", level, version)
	}
}
