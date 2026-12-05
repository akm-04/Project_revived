// Package eventnewdate holds the generated partner-dating seven-day login
// catalogues of events 1107 and 1126 (I11A_EVENTS_WAVE_E1_V1 section 2.3). It
// depends on the standard library only, so the content compiler, the content
// store and the application module share one typed row shape. Partner lists,
// rechoose price and reward rows are content of the pinned revision, never
// server constants.
package eventnewdate

import (
	"errors"
	"fmt"
)

const (
	ContractID    = "I11A_EVENTS_WAVE_E1_V1"
	SchemaVersion = 1

	// FirstActivityID is event 1107 (開服七日登錄活動).
	FirstActivityID int64 = 1107
	// SecondActivityID is event 1126 (開服七日登錄活動2).
	SecondActivityID int64 = 1126

	// DayCount is the activity_week_new / activity_week_new2 row count.
	DayCount = 7

	KindItem     = "item"
	KindHero     = "hero"
	KindCurrency = "currency"

	ResourceCrystal = "crystal"
	ResourceMana    = "mana"
)

var ErrUnavailable = errors.New("event newdate catalogue unavailable")

// RewardLine is one expanded reward of a dating day.
type RewardLine struct {
	Kind        string `json:"kind"`
	ItemID      int64  `json:"item_id"`
	ResourceKey string `json:"resource_key"`
	Amount      int64  `json:"amount"`
}

// Row is one dating day: the source row id, its gift id, the client's
// scroll_num bonus selector and the expanded gift lines.
type Row struct {
	Day       int64        `json:"day"`
	GiftID    int64        `json:"gift_id"`
	ScrollNum int64        `json:"scroll_num"`
	Lines     []RewardLine `json:"lines"`
}

// Activity is one dated-login activity of the catalogue.
type Activity struct {
	ActivityID      int64   `json:"activity_id"`
	DefaultDays     int64   `json:"default_days"`
	RechooseCost    int64   `json:"rechoose_cost"`
	PresentPartners []int64 `json:"present_partners"`
	Rows            []Row   `json:"rows"`
}

// Catalog is the generated catalogue of both dating activities.
type Catalog struct {
	SchemaVersion int        `json:"schema_version"`
	ContractID    string     `json:"contract_id"`
	Activities    []Activity `json:"activities"`
}

var expectedGiftIDs = map[int64][DayCount]int64{
	FirstActivityID:  {90001650, 90001651, 90001652, 90001653, 90001654, 90001655, 90001656},
	SecondActivityID: {90001723, 90001724, 90001725, 90001726, 90001727, 90001728, 90001729},
}

var expectedScrollNums = map[int64][DayCount]int64{
	FirstActivityID:  {0, 0, 0, 0, 0, 0, 0},
	SecondActivityID: {0, 0, -1, 10, 20, 20, 50},
}

var expectedPartners = map[int64][]int64{
	FirstActivityID:  {10001018, 10001015, 10001017, 10001014, 10001009, 10001038},
	SecondActivityID: {10001012, 10001027, 10001017, 10001014, 10001025, 10001066},
}

// Validate pins both dating activity catalogues.
func (c Catalog) Validate() error {
	if c.SchemaVersion != SchemaVersion || c.ContractID != ContractID || len(c.Activities) != 2 {
		return fmt.Errorf("%w: catalogue census", ErrUnavailable)
	}
	for index, expectedID := range []int64{FirstActivityID, SecondActivityID} {
		activity := c.Activities[index]
		if activity.ActivityID != expectedID {
			return fmt.Errorf("%w: activity order at %d", ErrUnavailable, activity.ActivityID)
		}
		if err := activity.Validate(); err != nil {
			return err
		}
	}
	return nil
}

// Validate pins one activity's partner list, price and reward rows.
func (a Activity) Validate() error {
	expectedID, known := expectedGiftIDs[a.ActivityID]
	if !known {
		return fmt.Errorf("%w: activity %d", ErrUnavailable, a.ActivityID)
	}
	if a.DefaultDays != -1 || a.RechooseCost < 0 || len(a.PresentPartners) != len(expectedPartners[a.ActivityID]) || len(a.Rows) != DayCount {
		return fmt.Errorf("%w: activity %d fields", ErrUnavailable, a.ActivityID)
	}
	if a.ActivityID == FirstActivityID && a.RechooseCost != 100 {
		return fmt.Errorf("%w: activity %d rechoose cost", ErrUnavailable, a.ActivityID)
	}
	if a.ActivityID == SecondActivityID && a.RechooseCost != 0 {
		return fmt.Errorf("%w: activity %d rechoose cost", ErrUnavailable, a.ActivityID)
	}
	for index, partner := range expectedPartners[a.ActivityID] {
		if a.PresentPartners[index] != partner {
			return fmt.Errorf("%w: activity %d partner census", ErrUnavailable, a.ActivityID)
		}
	}
	for index, row := range a.Rows {
		day := int64(index + 1)
		if row.Day != day || row.GiftID != expectedID[index] || row.ScrollNum != expectedScrollNums[a.ActivityID][index] {
			return fmt.Errorf("%w: activity %d day %d census", ErrUnavailable, a.ActivityID, day)
		}
		if err := row.validate(a.ActivityID); err != nil {
			return err
		}
	}
	return nil
}

func (r Row) validate(activityID int64) error {
	// 1107 day 7 carries an empty table gift: the selected hero is its reward.
	if len(r.Lines) == 0 && !(activityID == FirstActivityID && r.Day == DayCount) {
		return fmt.Errorf("%w: activity %d day %d has no reward line", ErrUnavailable, activityID, r.Day)
	}
	var heroes int
	for _, line := range r.Lines {
		if err := line.validate(); err != nil {
			return fmt.Errorf("%w: activity %d day %d", err, activityID, r.Day)
		}
		if line.Kind == KindHero {
			heroes++
		}
	}
	if heroes != 0 {
		return fmt.Errorf("%w: activity %d day %d hero line", ErrUnavailable, activityID, r.Day)
	}
	return nil
}

func (l RewardLine) validate() error {
	if l.Amount <= 0 {
		return fmt.Errorf("%w: reward amount", ErrUnavailable)
	}
	switch l.Kind {
	case KindItem:
		if l.ItemID <= 0 || l.ResourceKey != "" {
			return fmt.Errorf("%w: item line", ErrUnavailable)
		}
	case KindHero:
		if l.ItemID <= 0 || l.ResourceKey != "" || l.Amount != 1 {
			return fmt.Errorf("%w: hero line", ErrUnavailable)
		}
	case KindCurrency:
		if l.ItemID != 0 || (l.ResourceKey != ResourceCrystal && l.ResourceKey != ResourceMana) {
			return fmt.Errorf("%w: currency line", ErrUnavailable)
		}
	default:
		return fmt.Errorf("%w: reward kind", ErrUnavailable)
	}
	return nil
}

// ActivityOf returns one dating activity catalogue.
func (c Catalog) ActivityOf(activityID int64) (Activity, bool) {
	for _, activity := range c.Activities {
		if activity.ActivityID == activityID {
			return activity, true
		}
	}
	return Activity{}, false
}

// RowOf returns one dating day row.
func (a Activity) RowOf(day int64) (Row, bool) {
	for _, row := range a.Rows {
		if row.Day == day {
			return row, true
		}
	}
	return Row{}, false
}

// HasPartner reports whether one hero item belongs to the activity's picked
// presenting partners.
func (a Activity) HasPartner(heroID int64) bool {
	for _, partner := range a.PresentPartners {
		if partner == heroID {
			return true
		}
	}
	return false
}
