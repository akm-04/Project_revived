package lvbu

import (
	"reflect"
	"testing"

	"gxb.local/backend/v2/internal/content/builtin"
	d "gxb.local/backend/v2/internal/domain/events/lvbu"
)

func TestProjectDetailsFreshPlayerMatchesT0016(t *testing.T) {
	catalog, err := builtin.Load()
	if err != nil {
		t.Fatal(err)
	}
	state, err := d.Initial(catalog.EventLvbu.Catalog, 100)
	if err != nil {
		t.Fatal(err)
	}
	details := ProjectDetails(state)
	want := map[string]any{
		"free_summon_times": int64(1),
		"lucky_star":        int64(0),
		"is_awards":         "0|0|0|0|0",
		"daily_enter":       int64(0),
		"exchange_times":    []any{int64(0), int64(0), int64(0), int64(0), int64(0), int64(0), int64(0), int64(0), int64(0), int64(0), int64(0), int64(0), int64(0), int64(0)},
		"partner_ids":       "10001001|10001002|10001003|10001004|10001005",
		"random_ids":        "",
		"cur_select":        "",
		"campaign_id":       int64(0),
		"event_id":          int64(0),
		"status":            int64(0),
		"walk":              int64(10),
		"fengxian_times":    int64(0),
		"lvbusp_times":      int64(0),
		"normal":            int64(0),
		"super":             int64(0),
		"summon_times":      int64(0),
		"free_change_times": int64(1),
	}
	if len(details) != len(want) {
		t.Fatalf("details keys = %d, want the T0016 list of %d: %#v", len(details), len(want), details)
	}
	if !reflect.DeepEqual(details, want) {
		t.Fatalf("details = %#v, want %#v", details, want)
	}
}

func TestProjectDetailsAppliesDailyReset(t *testing.T) {
	catalog, err := builtin.Load()
	if err != nil {
		t.Fatal(err)
	}
	state, err := d.Initial(catalog.EventLvbu.Catalog, 100)
	if err != nil {
		t.Fatal(err)
	}
	state.Walk = 0
	state.DailyEnter = 1
	state.FreeChangeTimes = 0
	state.CampaignID = 7
	details := ProjectDetails(d.ResetDaily(state, 101))
	if details["walk"] != int64(10) || details["daily_enter"] != int64(0) || details["free_change_times"] != int64(1) || details["campaign_id"] != int64(7) {
		t.Fatalf("reset details %#v", details)
	}
}
