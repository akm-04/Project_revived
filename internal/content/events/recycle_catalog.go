package eventscontent

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
)

//go:embed recycle_catalog.json
var recycleCatalogJSON []byte

const (
	sourceActivityTable = "data/tables/activity.lua"
	sourceRecycleTable  = "data/tables/activity_eco_recycle.lua"
)

type recycleSource struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

type recycleItem struct {
	ItemID   int64  `json:"item_id"`
	Currency string `json:"currency"`
	Price    int64  `json:"price"`
}

type recycleActivity struct {
	ActivityID int64         `json:"activity_id"`
	Name       string        `json:"name"`
	Items      []recycleItem `json:"items"`
}

type recycleCatalog struct {
	SchemaVersion       int               `json:"schema_version"`
	Sources             []recycleSource   `json:"sources"`
	ExcludedActivityIDs []int64           `json:"excluded_activity_ids"`
	Activities          []recycleActivity `json:"activities"`
}

// RecycleCatalog returns a defensive copy of the generated post-end recycling
// catalogue. Runtime code never parses the client Lua tables (T0058).
func RecycleCatalog() ([]byte, error) {
	decoder := json.NewDecoder(bytes.NewReader(recycleCatalogJSON))
	decoder.DisallowUnknownFields()
	var catalog recycleCatalog
	if err := decoder.Decode(&catalog); err != nil {
		return nil, fmt.Errorf("events content: recycle catalogue: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); err == nil {
		return nil, errors.New("events content: trailing data after recycle catalogue")
	}
	if err := validateRecycleCatalog(catalog); err != nil {
		return nil, err
	}
	return append([]byte(nil), recycleCatalogJSON...), nil
}

func validateRecycleCatalog(catalog recycleCatalog) error {
	if catalog.SchemaVersion != 1 {
		return errors.New("events content: unknown recycle catalogue schema")
	}
	if len(catalog.Sources) != 2 || catalog.Sources[0].Path != sourceActivityTable || catalog.Sources[1].Path != sourceRecycleTable {
		return errors.New("events content: recycle catalogue source pins are incomplete")
	}
	for _, source := range catalog.Sources {
		digest, err := hex.DecodeString(source.SHA256)
		if err != nil || len(digest) != sha256.Size {
			return fmt.Errorf("events content: recycle source %s has an invalid sha256", source.Path)
		}
	}
	if len(catalog.Activities) == 0 {
		return errors.New("events content: recycle catalogue has no activities")
	}
	excluded := make(map[int64]struct{}, len(catalog.ExcludedActivityIDs))
	for index, activityID := range catalog.ExcludedActivityIDs {
		if activityID <= 0 || index > 0 && activityID <= catalog.ExcludedActivityIDs[index-1] {
			return errors.New("events content: excluded recycle activities are not sorted and unique")
		}
		excluded[activityID] = struct{}{}
	}
	for index, activity := range catalog.Activities {
		if activity.ActivityID <= 0 || index > 0 && activity.ActivityID <= catalog.Activities[index-1].ActivityID {
			return errors.New("events content: recycle activities are not sorted and unique")
		}
		if activity.Name == "" {
			return fmt.Errorf("events content: recycle activity %d has no name", activity.ActivityID)
		}
		if _, found := excluded[activity.ActivityID]; found {
			return fmt.Errorf("events content: recycle activity %d is both excluded and active", activity.ActivityID)
		}
		if len(activity.Items) == 0 {
			return fmt.Errorf("events content: recycle activity %d has no items", activity.ActivityID)
		}
		for itemIndex, item := range activity.Items {
			if item.ItemID <= 0 || itemIndex > 0 && item.ItemID <= activity.Items[itemIndex-1].ItemID {
				return fmt.Errorf("events content: recycle activity %d items are not sorted and unique", activity.ActivityID)
			}
			if item.Currency != "mana" && item.Currency != "crystal" {
				return fmt.Errorf("events content: recycle activity %d item %d has unknown currency %q", activity.ActivityID, item.ItemID, item.Currency)
			}
			if item.Price <= 0 {
				return fmt.Errorf("events content: recycle activity %d item %d has a non-positive price", activity.ActivityID, item.ItemID)
			}
		}
	}
	return nil
}
