package builtin

import (
	"errors"
	"fmt"
)

// EventWaveE4Pack is one IAP pack row of a Wave E4 activity: the charge id the
// client buys, its gift, the diamonds the charge ledger records (the gift's
// crystal, so a diamond is never granted twice) and the per-occurrence limit.
type EventWaveE4Pack struct {
	ChargeID int64 `json:"charge_id"`
	GiftID   int64 `json:"gift_id"`
	Diamond  int64 `json:"diamond"`
	// VIPExp is the charge row's vip_exp when it differs from the diamonds
	// (1163's 120/300 gift bags over zero diamonds).
	VIPExp        int64  `json:"vip_exp,omitempty"`
	BuyLimit      int64  `json:"buy_limit"`
	VIPLimit      int64  `json:"vip_limit"`
	Price         string `json:"price"`
	OriginalPrice string `json:"original_price"`
	IOSProductID  string `json:"ios_product_id"`
}

// EventWaveE4Row is one crystal row of 1044's weekly VIP table.
type EventWaveE4Row struct {
	ID            int64 `json:"id"`
	GiftID        int64 `json:"gift_id"`
	Price         int64 `json:"price"`
	DiscountPrice int64 `json:"discount_price"`
	BuyLimit      int64 `json:"buy_limit"`
	Week          int64 `json:"week"`
	VIPLimit      int64 `json:"vip_limit"`
}

// EventWaveE4Activity is one Wave E4 activity's compiled table.
type EventWaveE4Activity struct {
	ActivityID  int64             `json:"activity_id"`
	SourceTable string            `json:"source_table"`
	Kind        string            `json:"kind"`
	DefaultDays int64             `json:"default_days"`
	Packs       []EventWaveE4Pack `json:"packs,omitempty"`
	Rows        []EventWaveE4Row  `json:"rows,omitempty"`
}

// EventWaveE4Catalog is the generated Wave E4 purchase-pack catalogue
// (I11A_EVENTS_WAVE_E4_V1 section 1).
type EventWaveE4Catalog struct {
	SchemaVersion int                   `json:"schema_version"`
	ContractID    string                `json:"contract_id"`
	Activities    []EventWaveE4Activity `json:"activities"`
}

type waveE4Spec struct {
	id        int64
	table     string
	kind      string
	days      int64
	packs     int
	firstID   int64
	firstGift int64
	firstDiam int64
}

var waveE4Expected = []waveE4Spec{
	{1044, "activity_vipoff", "vip_weekly", -1, 0, 1, 91990170, 0},
	{1115, "activity_time_limit", "iap_single", 7, 1, 80003001, 90001676, 500},
	{1176, "activity_time_limit", "iap_single", 7, 1, 80003002, 99001008, 400},
	{1191, "activity_time_limit", "iap_single", 7, 1, 80003003, 99991038, 500},
	{1150, "activity_month_limit", "iap_rows", 3, 4, 80005001, 90009601, 50},
	{1172, "activity_month_limit2", "iap_rows", 14, 2, 80007032, 90003022, 800},
	{1204, "activity_month_limit3", "iap_rows", 14, 3, 80007041, 90095001, 200},
	{1233, "activity_select_gift", "iap_select", 3, 2, 81006001, 91199400, 0},
	{1163, "charge_list", "iap_count", 7, 2, 80007016, 90009801, 0},
}

// waveE4VIPExp pins the two 1163 charge rows whose vip_exp is not their zero
// diamonds (charge_list.lua vip_exp).
var waveE4VIPExp = map[int64]int64{80007016: 120, 80007017: 300}

// Validate pins the Wave E4 catalogue census.
func (c EventWaveE4Catalog) Validate() error {
	if c.SchemaVersion != 1 || c.ContractID != "I11A_EVENTS_WAVE_E4_V1" || len(c.Activities) != len(waveE4Expected) {
		return errors.New("builtin content: invalid wave e4 catalogue")
	}
	for index, spec := range waveE4Expected {
		activity := c.Activities[index]
		if activity.ActivityID != spec.id || activity.SourceTable != spec.table || activity.Kind != spec.kind || activity.DefaultDays != spec.days {
			return fmt.Errorf("builtin content: wave e4 activity %d census", spec.id)
		}
		if spec.kind == "vip_weekly" {
			if err := validateWaveE4Rows(activity.Rows); err != nil {
				return err
			}
			continue
		}
		if len(activity.Packs) != spec.packs {
			return fmt.Errorf("builtin content: wave e4 activity %d pack count", spec.id)
		}
		if activity.Packs[0].ChargeID != spec.firstID || activity.Packs[0].GiftID != spec.firstGift || activity.Packs[0].Diamond != spec.firstDiam {
			return fmt.Errorf("builtin content: wave e4 activity %d first pack", spec.id)
		}
		for _, pack := range activity.Packs {
			if pack.ChargeID <= 0 || pack.GiftID <= 0 || pack.Diamond < 0 || pack.VIPExp < 0 || pack.BuyLimit <= 0 {
				return fmt.Errorf("builtin content: wave e4 activity %d pack values", spec.id)
			}
			if want, pinned := waveE4VIPExp[pack.ChargeID]; pinned && pack.VIPExp != want {
				return fmt.Errorf("builtin content: wave e4 activity %d pack %d vip exp", spec.id, pack.ChargeID)
			}
		}
	}
	return nil
}

func validateWaveE4Rows(rows []EventWaveE4Row) error {
	if len(rows) != 13 {
		return errors.New("builtin content: wave e4 activity 1044 row count")
	}
	for index, row := range rows {
		wantWeek := int64(1)
		if index >= 7 {
			wantWeek = 2
		}
		if row.ID != int64(index+1) || row.Week != wantWeek || row.GiftID <= 0 ||
			row.Price <= 0 || row.DiscountPrice <= 0 || row.DiscountPrice > row.Price || row.BuyLimit <= 0 {
			return fmt.Errorf("builtin content: wave e4 activity 1044 row %d", index+1)
		}
	}
	return nil
}

// Activity returns one compiled activity.
func (c EventWaveE4Catalog) Activity(activityID int64) (EventWaveE4Activity, bool) {
	for _, activity := range c.Activities {
		if activity.ActivityID == activityID {
			return activity, true
		}
	}
	return EventWaveE4Activity{}, false
}

// Pack returns one activity's pack by charge id.
func (a EventWaveE4Activity) Pack(chargeID int64) (EventWaveE4Pack, bool) {
	for _, pack := range a.Packs {
		if pack.ChargeID == chargeID {
			return pack, true
		}
	}
	return EventWaveE4Pack{}, false
}
