package eventscontent

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"sync"
)

// activity_presentations.json is the build-time client presentation catalogue
// (tools/generate_event_activity_presentations.py): the activity name and
// banner path each row of data/tables/activity.lua carries. Runtime code never
// parses the Lua table.
//
//go:embed activity_presentations.json
var activityPresentationsJSON []byte

type activityPresentation struct {
	ActivityID int64  `json:"activity_id"`
	Name       string `json:"name"`
	Icon       string `json:"icon,omitempty"`
}

type activityPresentationCatalog struct {
	SchemaVersion int                    `json:"schema_version"`
	Source        string                 `json:"source"`
	SourceSHA256  string                 `json:"source_sha256"`
	Activities    []activityPresentation `json:"activities"`
}

var (
	activityNamesOnce sync.Once
	activityNames     map[int64]string
	activityNamesErr  error
)

func loadActivityNames() (map[int64]string, error) {
	activityNamesOnce.Do(func() {
		activityNames, activityNamesErr = decodeActivityNames()
	})
	if activityNamesErr != nil {
		return nil, activityNamesErr
	}
	return activityNames, nil
}

func decodeActivityNames() (map[int64]string, error) {
	decoder := json.NewDecoder(bytes.NewReader(activityPresentationsJSON))
	decoder.DisallowUnknownFields()
	var catalog activityPresentationCatalog
	if err := decoder.Decode(&catalog); err != nil {
		return nil, fmt.Errorf("events content: activity presentations: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); err == nil {
		return nil, errors.New("events content: trailing data after activity presentations")
	}
	if catalog.SchemaVersion != 1 || catalog.Source != "data/tables/activity.lua" || len(catalog.SourceSHA256) != 64 {
		return nil, errors.New("events content: unknown activity presentation catalogue")
	}
	if len(catalog.Activities) == 0 {
		return nil, errors.New("events content: the activity presentation catalogue is empty")
	}
	names := make(map[int64]string, len(catalog.Activities))
	for index, entry := range catalog.Activities {
		if entry.ActivityID <= 0 || entry.Name == "" {
			return nil, fmt.Errorf("events content: activity presentation entry %d is incomplete", index)
		}
		if index > 0 && entry.ActivityID <= catalog.Activities[index-1].ActivityID {
			return nil, fmt.Errorf("events content: activity presentations are not sorted and unique at %d", entry.ActivityID)
		}
		names[entry.ActivityID] = entry.Name
	}
	return names, nil
}

// ActivityName returns the client activity name from the presentation
// catalogue. A name absent from the catalogue is not invented.
func ActivityName(activityID int64) (string, bool) {
	names, err := loadActivityNames()
	if err != nil {
		return "", false
	}
	name, found := names[activityID]
	return name, found
}
