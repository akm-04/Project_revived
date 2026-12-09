package secretshop

import (
	"context"
	"errors"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/secretshop"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type secretShopStoreFake struct {
	state d.State
	found bool
}

func (f *secretShopStoreFake) ReadSecretShopStateTx(context.Context, tx.Queryer, int64, identity.PlayerID) (d.State, bool, error) {
	return f.state, f.found, nil
}
func (f *secretShopStoreFake) LockSecretShopStateTx(context.Context, tx.Tx, int64, identity.PlayerID, d.State, time.Time) (d.State, error) {
	return d.State{}, nil
}
func (f *secretShopStoreFake) SaveSecretShopStateTx(context.Context, tx.Tx, int64, identity.PlayerID, d.State, time.Time) error {
	return nil
}
func (f *secretShopStoreFake) PurgeSecretShopSettledTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

type secretShopClaimsFake struct{ claims []appevents.Claim }

func (f *secretShopClaimsFake) ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error) {
	return f.claims, nil
}

type detailsQuery struct{}

func (detailsQuery) QueryRow(context.Context, string, ...any) tx.Row { return nil }

func TestSecretShopDetailsProjectsInitialShop(t *testing.T) {
	store := &secretShopStoreFake{}
	child := &Child{Store: store, Claims: &secretShopClaimsFake{}}
	occurrence := events.Occurrence{ID: 21, ActivityID: d.ActivityID}
	body, err := child.DetailsTx(context.Background(), detailsQuery{}, 100001, occurrence, time.Unix(1_700_000_000, 0))
	if err != nil {
		t.Fatal(err)
	}
	items, ok := body["item_info"].([]d.ItemInfo)
	if !ok || len(items) != d.Slots {
		t.Fatalf("item_info = %#v", body["item_info"])
	}
	missions, ok := body["mission_infos"].([]map[string]any)
	if !ok || len(missions) != 6 || missions[0]["is_award"] != int64(0) {
		t.Fatalf("mission_infos = %#v", body["mission_infos"])
	}
	if body["buy_count"] != int64(0) || body["refresh_times"] != int64(0) {
		t.Fatalf("counters = %#v", body)
	}
}

func TestSecretShopDetailsMarksClaimedMission(t *testing.T) {
	store := &secretShopStoreFake{}
	claims := &secretShopClaimsFake{claims: []appevents.Claim{{Tier: 10002, Period: MissionPeriod}}}
	child := &Child{Store: store, Claims: claims}
	occurrence := events.Occurrence{ID: 21, ActivityID: d.ActivityID}
	body, err := child.DetailsTx(context.Background(), detailsQuery{}, 100001, occurrence, time.Unix(1_700_000_000, 0))
	if err != nil {
		t.Fatal(err)
	}
	missions := body["mission_infos"].([]map[string]any)
	if missions[1]["id"] != int64(10002) || missions[1]["is_award"] != int64(1) {
		t.Fatalf("mission 2 = %#v", missions[1])
	}
	if missions[0]["is_award"] != int64(0) {
		t.Fatalf("mission 1 = %#v", missions[0])
	}
}

type secretShopGiftsFake struct{ missing int64 }

func (f secretShopGiftsFake) GiftTxAtRevision(_ context.Context, _ tx.Queryer, _ string, giftID int64) ([]events.RewardLine, bool, error) {
	if giftID == f.missing {
		return nil, false, nil
	}
	return []events.RewardLine{{Kind: events.RewardKindItem, ItemID: 50005021, Amount: 1}}, true, nil
}

func TestSecretShopCatalogueGateRequiresMissionGifts(t *testing.T) {
	child := &Child{Gifts: secretShopGiftsFake{}}
	if err := child.CheckCatalogueTx(context.Background(), detailsQuery{}, d.ActivityID, "rev"); err != nil {
		t.Fatalf("gate = %v", err)
	}
	missing := &Child{Gifts: secretShopGiftsFake{missing: 90002110}}
	if err := missing.CheckCatalogueTx(context.Background(), detailsQuery{}, d.ActivityID, "rev"); !errors.Is(err, appevents.ErrCatalogueMissing) {
		t.Fatalf("missing gift = %v", err)
	}
	if err := (&Child{}).CheckCatalogueTx(context.Background(), detailsQuery{}, d.ActivityID, "rev"); !errors.Is(err, appevents.ErrCatalogueMissing) {
		t.Fatalf("nil gifts = %v", err)
	}
	if err := child.CheckCatalogueTx(context.Background(), detailsQuery{}, d.ActivityID, ""); !errors.Is(err, appevents.ErrCatalogueMissing) {
		t.Fatalf("empty revision = %v", err)
	}
}

func TestSecretShopDetailsProjectsDailyRestock(t *testing.T) {
	at := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	stored, err := d.InitialState(21, 100001, at.AddDate(0, 0, -1))
	if err != nil {
		t.Fatal(err)
	}
	stored.BuyCount = 9
	stored.RefreshTimes = 2
	stored.ItemInfo[0].IsBuy = 1
	store := &secretShopStoreFake{state: stored, found: true}
	child := &Child{Store: store, Claims: &secretShopClaimsFake{}}
	occurrence := events.Occurrence{ID: 21, ActivityID: d.ActivityID}

	body, err := child.DetailsTx(context.Background(), detailsQuery{}, 100001, occurrence, at)
	if err != nil {
		t.Fatal(err)
	}
	items, ok := body["item_info"].([]d.ItemInfo)
	if !ok || len(items) != d.Slots {
		t.Fatalf("item_info = %#v", body["item_info"])
	}
	want, err := d.DailyStock(21, 100001, modes.Day(at))
	if err != nil {
		t.Fatal(err)
	}
	for index := range want {
		if items[index] != want[index] {
			t.Fatalf("slot %d = %+v, want the current day's stock %+v", index+1, items[index], want[index])
		}
	}
	if body["buy_count"] != int64(9) || body["refresh_times"] != int64(2) {
		t.Fatalf("counters = %#v, want cumulative 9/2", body)
	}

	sameDayState, err := d.InitialState(21, 100001, at)
	if err != nil {
		t.Fatal(err)
	}
	sameDayState.ItemInfo[0].IsBuy = 1
	store.state = sameDayState
	sameDay, err := child.DetailsTx(context.Background(), detailsQuery{}, 100001, occurrence, at)
	if err != nil {
		t.Fatal(err)
	}
	sameItems := sameDay["item_info"].([]d.ItemInfo)
	if sameItems[0].IsBuy != 1 {
		t.Fatalf("a same-day read cleared the purchase flag: %+v", sameItems[0])
	}
}
