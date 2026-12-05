package builtin

import (
	"errors"
	"fmt"
)

// EventWaveE2Tier is one stock tier row: its 1-based client row id, the charge
// or spend threshold the window compares, and the gift it grants on claim.
type EventWaveE2Tier struct {
	ID        int64 `json:"id"`
	Threshold int64 `json:"threshold"`
	GiftID    int64 `json:"gift_id"`
}

// EventWaveE2Activity is one Wave E2 activity's compiled tier table.
type EventWaveE2Activity struct {
	ActivityID  int64             `json:"activity_id"`
	SourceTable string            `json:"source_table"`
	Kind        string            `json:"kind"`
	Resource    string            `json:"resource"`
	DefaultDays int64             `json:"default_days"`
	Tiers       []EventWaveE2Tier `json:"tiers"`
}

// EventWaveE2Catalog is the generated Wave E2 tier catalogue
// (I11A_EVENTS_WAVE_E2_V1 section 1).
type EventWaveE2Catalog struct {
	SchemaVersion int                   `json:"schema_version"`
	ContractID    string                `json:"contract_id"`
	Activities    []EventWaveE2Activity `json:"activities"`
}

type waveE2Spec struct {
	id    int64
	table string
	kind  string
	days  int64
	tiers int
}

var waveE2Expected = []waveE2Spec{
	{1022, "activity_charge", "charge", 3, 5},
	{1208, "activity_charge2", "charge", 7, 10},
	{1023, "activity_consume", "spend", 3, 5},
	{1131, "activity_consume2", "spend", 3, 10},
	{1209, "activity_consume2", "spend", 7, 10},
	{1224, "activity_consume_item", "spend", 3, 7},
	{1074, "activity_new_consume", "spend", 7, 7},
	{1035, "activity", "lifetime_charge", -1, 1},
}

// Validate pins the Wave E2 catalogue census.
func (c EventWaveE2Catalog) Validate() error {
	if c.SchemaVersion != 1 || c.ContractID != "I11A_EVENTS_WAVE_E2_V1" || len(c.Activities) != len(waveE2Expected) {
		return errors.New("builtin content: invalid wave e2 catalogue")
	}
	for index, spec := range waveE2Expected {
		activity := c.Activities[index]
		if activity.ActivityID != spec.id || activity.SourceTable != spec.table || activity.Kind != spec.kind ||
			activity.DefaultDays != spec.days || len(activity.Tiers) != spec.tiers {
			return fmt.Errorf("builtin content: wave e2 activity %d census", spec.id)
		}
		for position, tier := range activity.Tiers {
			if tier.ID != int64(position+1) || tier.Threshold <= 0 || tier.GiftID <= 0 {
				return fmt.Errorf("builtin content: wave e2 activity %d tier %d", spec.id, position+1)
			}
		}
	}
	return nil
}

// Activity returns one compiled activity.
func (c EventWaveE2Catalog) Activity(activityID int64) (EventWaveE2Activity, bool) {
	for _, activity := range c.Activities {
		if activity.ActivityID == activityID {
			return activity, true
		}
	}
	return EventWaveE2Activity{}, false
}
