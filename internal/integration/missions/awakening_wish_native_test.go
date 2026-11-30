//go:build postgres

package missions_test

import (
	"context"
	"errors"
	"reflect"
	"strconv"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	awakeningWishBottle   = 50005037
	awakeningWishMaterial = 50001019
	awakeningWishMission  = 1001001
)

func awakeningWishReceipts(t *testing.T, p *pg.Pool, pid identity.PlayerID) int64 {
	t.Helper()
	var count int64
	if err := p.QueryRow(context.Background(), `SELECT count(*) FROM gxb_operation_receipts WHERE owner_kind='player' AND owner_key=$1 AND domain='objective' AND operation='awakening-wish'`, strconv.FormatInt(int64(pid), 10)).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

func assertAwakeningWishRefused(t *testing.T, p *pg.Pool, s i5.Service, a identity.ActorContext, at time.Time, before objective.AwakeRoot, bottleWant, material, materialWant int64) {
	t.Helper()
	ctx := context.Background()
	if _, err := s.ChangeAwakening(ctx, a, "wish", 0, 0, runtimeOperation(t, at)); !errors.Is(err, objective.ErrAwakeningRefused) {
		t.Fatalf("wish refusal = %v, want %v", err, objective.ErrAwakeningRefused)
	}
	if got := awakeQuantity(t, p, a.PlayerID, awakeningWishBottle); got != bottleWant {
		t.Fatalf("wish bottle quantity = %d, want %d", got, bottleWant)
	}
	if got := awakeQuantity(t, p, a.PlayerID, material); got != materialWant {
		t.Fatalf("material %d quantity = %d, want %d", material, got, materialWant)
	}
	after, err := (i5store.Store{Queryer: p}).ReadAwakeningTx(ctx, p, a.PlayerID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, after) {
		t.Fatalf("refused wish changed occurrence:\nbefore %+v\nafter  %+v", before, after)
	}
	if count := awakeningWishReceipts(t, p, a.PlayerID); count != 0 {
		t.Fatalf("refused wish left %d receipts", count)
	}
}

func TestAwakeningNativeWishRefusesSourceExcludedMissions(t *testing.T) {
	cases := []struct {
		name           string
		mission        int64
		partnerTableID int64
		material       int64
		materialBefore int64
	}{
		{name: "Kratos", mission: 1041001, partnerTableID: 10001041, material: 50001321},
		{name: "The K.", mission: 1242001, partnerTableID: 10001242, material: 50002008},
		{name: "Odin", mission: 1258001, partnerTableID: 10001258, material: 50002082, materialBefore: 1},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			p, s, a, h, at := awakeningNative(t)
			ctx := context.Background()
			if h.TableID != testCase.partnerTableID {
				wakeEventHero(t, p, a.PlayerID, h.PartnerID, testCase.partnerTableID)
			}
			if _, err := s.ChangeAwakening(ctx, a, "open", testCase.mission, 1, runtimeOperation(t, at)); err != nil {
				t.Fatal(err)
			}
			if got := awakeQuantity(t, p, a.PlayerID, testCase.material); got != testCase.materialBefore {
				t.Fatalf("material after open = %d, want %d", got, testCase.materialBefore)
			}
			awakeStack(t, p, a.PlayerID, awakeningWishBottle, 1, at)
			before, err := (i5store.Store{Queryer: p}).ReadAwakeningTx(ctx, p, a.PlayerID)
			if err != nil {
				t.Fatal(err)
			}
			if before.Active[0].Mission != testCase.mission {
				t.Fatalf("active mission = %d, want %d", before.Active[0].Mission, testCase.mission)
			}
			assertAwakeningWishRefused(t, p, s, a, at, before, 1, testCase.material, testCase.materialBefore)
		})
	}
}

func TestAwakeningNativeWishRefusesStageTwoOccurrence(t *testing.T) {
	p, s, a, h, at := awakeningNative(t)
	ctx := context.Background()
	values := i5store.Store{Queryer: p}
	wakeEventHero(t, p, a.PlayerID, h.PartnerID, 10001041)
	if _, err := s.ChangeAwakening(ctx, a, "open", 1041001, 1, runtimeOperation(t, at)); err != nil {
		t.Fatal(err)
	}
	tr, err := p.Begin(ctx, tx.Options{})
	if err != nil {
		t.Fatal(err)
	}
	root, err := values.LockAwakeningTx(ctx, tr, a.PlayerID)
	if err != nil {
		tr.Rollback(ctx)
		t.Fatal(err)
	}
	old := root.Version
	stageOne := root.Active[0]
	if err = root.Complete(1, stageOne.Mission, stageOne.Generation, 1); err != nil {
		tr.Rollback(ctx)
		t.Fatal(err)
	}
	root.Version++
	if err = values.SaveAwakeningTx(ctx, tr, a.PlayerID, root, old); err != nil {
		tr.Rollback(ctx)
		t.Fatal(err)
	}
	if err = tr.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ChangeAwakening(ctx, a, "claim", 1041001, 1, runtimeOperation(t, at)); err != nil {
		t.Fatal(err)
	}
	before, err := values.ReadAwakeningTx(ctx, p, a.PlayerID)
	if err != nil {
		t.Fatal(err)
	}
	if before.Active[0].Mission != 1041003 {
		t.Fatalf("active occurrence = %+v, want stage-2 mission 1041003", before.Active[0])
	}
	awakeStack(t, p, a.PlayerID, awakeningWishBottle, 1, at)
	assertAwakeningWishRefused(t, p, s, a, at, before, 1, 50001321, 0)
}

func TestAwakeningNativeWishRefusesWithoutActiveMission(t *testing.T) {
	p, s, a, _, at := awakeningNative(t)
	awakeStack(t, p, a.PlayerID, awakeningWishBottle, 1, at)
	before, err := (i5store.Store{Queryer: p}).ReadAwakeningTx(context.Background(), p, a.PlayerID)
	if err != nil {
		t.Fatal(err)
	}
	assertAwakeningWishRefused(t, p, s, a, at, before, 1, 50001321, 0)
}

func TestAwakeningNativeWishRefusesCompleteOccurrence(t *testing.T) {
	p, s, a, _, at := awakeningNative(t)
	ctx := context.Background()
	values := i5store.Store{Queryer: p}
	if _, err := s.ChangeAwakening(ctx, a, "open", awakeningWishMission, 1, runtimeOperation(t, at)); err != nil {
		t.Fatal(err)
	}
	tr, err := p.Begin(ctx, tx.Options{})
	if err != nil {
		t.Fatal(err)
	}
	root, err := values.LockAwakeningTx(ctx, tr, a.PlayerID)
	if err != nil {
		tr.Rollback(ctx)
		t.Fatal(err)
	}
	old := root.Version
	active := root.Active[0]
	if err = root.Complete(1, active.Mission, active.Generation, 1); err != nil {
		tr.Rollback(ctx)
		t.Fatal(err)
	}
	root.Version++
	if err = values.SaveAwakeningTx(ctx, tr, a.PlayerID, root, old); err != nil {
		tr.Rollback(ctx)
		t.Fatal(err)
	}
	if err = tr.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	awakeStack(t, p, a.PlayerID, awakeningWishBottle, 1, at)
	before, err := values.ReadAwakeningTx(ctx, p, a.PlayerID)
	if err != nil {
		t.Fatal(err)
	}
	if !before.Active[0].Complete {
		t.Fatal("fixture occurrence is not complete")
	}
	assertAwakeningWishRefused(t, p, s, a, at, before, 1, awakeningWishMaterial, 0)
}

func TestAwakeningNativeWishRefusesWithoutBottle(t *testing.T) {
	p, s, a, _, at := awakeningNative(t)
	ctx := context.Background()
	if _, err := s.ChangeAwakening(ctx, a, "open", awakeningWishMission, 1, runtimeOperation(t, at)); err != nil {
		t.Fatal(err)
	}
	before, err := (i5store.Store{Queryer: p}).ReadAwakeningTx(ctx, p, a.PlayerID)
	if err != nil {
		t.Fatal(err)
	}
	assertAwakeningWishRefused(t, p, s, a, at, before, 0, awakeningWishMaterial, 0)
}
