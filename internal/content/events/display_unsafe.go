package eventscontent

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
)

// DisplayUnsafeActivityIDsFile is the shipped catalogue named in a deploy
// refusal so the operator can read why the activity id is refused.
const DisplayUnsafeActivityIDsFile = "internal/content/events/display_unsafe_activity_ids.json"

//go:embed display_unsafe_activity_ids.json
var displayUnsafeActivityIDsJSON []byte

// DisplayUnsafeActivity is one client activity id whose details the stock lobby
// reads before the player opens the activity. A DISPLAY definition projects
// empty details (application/events/activity.go), so deploying one for this id
// crashes the lobby; Lua and Via cite the read and the lobby path that reaches
// it.
type DisplayUnsafeActivity struct {
	ActivityID int64  `json:"activity_id"`
	Reads      string `json:"reads"`
	Lua        string `json:"lua"`
	Via        string `json:"via"`
}

func loadDisplayUnsafeActivities() ([]DisplayUnsafeActivity, error) {
	decoder := json.NewDecoder(bytes.NewReader(displayUnsafeActivityIDsJSON))
	decoder.DisallowUnknownFields()
	var entries []DisplayUnsafeActivity
	if err := decoder.Decode(&entries); err != nil {
		return nil, fmt.Errorf("events content: display unsafe activity ids: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); err == nil {
		return nil, errors.New("events content: trailing data after display unsafe activity ids")
	}
	if len(entries) == 0 {
		return nil, errors.New("events content: the display unsafe activity id catalogue is empty")
	}
	for index, entry := range entries {
		if entry.ActivityID <= 0 || entry.Reads == "" || entry.Lua == "" || entry.Via == "" {
			return nil, fmt.Errorf("events content: display unsafe activity id entry %d is incomplete", index)
		}
		if index > 0 && entry.ActivityID <= entries[index-1].ActivityID {
			return nil, fmt.Errorf("events content: display unsafe activity ids are not sorted and unique at %d", entry.ActivityID)
		}
	}
	return entries, nil
}

// DisplayUnsafeActivityMap returns the catalogue keyed by activity id with the
// refusal explanation an application owner prints without importing content.
func DisplayUnsafeActivityMap() (map[int64]string, error) {
	entries, err := loadDisplayUnsafeActivities()
	if err != nil {
		return nil, err
	}
	out := make(map[int64]string, len(entries))
	for _, entry := range entries {
		out[entry.ActivityID] = entry.explanation()
	}
	return out, nil
}

// explanation is the reason a DISPLAY definition is refused for this id.
func (entry DisplayUnsafeActivity) explanation() string {
	return fmt.Sprintf("the stock lobby reads %s at %s (%s); see %s", entry.Reads, entry.Lua, entry.Via, DisplayUnsafeActivityIDsFile)
}

// DisplayUnsafeActivityFor reports the catalogue entry of an activity id a
// DISPLAY definition may not use. A missing id returns nil.
func DisplayUnsafeActivityFor(activityID int64) (*DisplayUnsafeActivity, error) {
	entries, err := loadDisplayUnsafeActivities()
	if err != nil {
		return nil, err
	}
	for index := range entries {
		if entries[index].ActivityID == activityID {
			return &entries[index], nil
		}
	}
	return nil, nil
}
