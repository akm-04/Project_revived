package eventscontent

import (
	"bytes"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
)

// AssetStatusFile is the generated x43 event asset summary the operator Events
// page shows as "assets x of y" (OPERATOR_GUI_REDESIGN_G39_G46.md, G40).
const AssetStatusFile = "internal/content/events/asset_status.json"

//go:embed asset_status.json
var assetStatusJSON []byte

// AssetStatusEntry is one activity's asset completeness. ActivityID and Name
// are not in the generated file: they key the row and come from the client
// presentation catalogue.
type AssetStatusEntry struct {
	ActivityID   int64  `json:"activity_id"`
	Name         string `json:"name,omitempty"`
	Referenced   int    `json:"referenced"`
	Available    int    `json:"available"`
	NeedsPublish int    `json:"needs_publish"`
	Missing      int    `json:"missing"`
	Dynamic      int    `json:"dynamic"`
	Verdict      string `json:"verdict"`
}

// AssetStatusPage is the whole catalogue, sorted by activity id.
type AssetStatusPage struct {
	Source     string             `json:"source"`
	Activities []AssetStatusEntry `json:"activities"`
}

type assetStatusDocument struct {
	Source     string                       `json:"source"`
	Activities map[string]assetStatusCounts `json:"activities"`
}

type assetStatusCounts struct {
	Referenced   int    `json:"referenced"`
	Available    int    `json:"available"`
	NeedsPublish int    `json:"needs_publish"`
	Missing      int    `json:"missing"`
	Dynamic      int    `json:"dynamic"`
	Verdict      string `json:"verdict"`
}

// assetStatusVerdicts are the only verdicts the generator emits; an unknown
// activity is reported as UNKNOWN and never guessed.
var assetStatusVerdicts = map[string]bool{"COMPLETE": true, "GAPS": true, "NO_LUA": true, "UNKNOWN": true}

func loadAssetStatus() (AssetStatusPage, error) {
	decoder := json.NewDecoder(bytes.NewReader(assetStatusJSON))
	decoder.DisallowUnknownFields()
	var document assetStatusDocument
	if err := decoder.Decode(&document); err != nil {
		return AssetStatusPage{}, fmt.Errorf("events content: asset status: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); err == nil {
		return AssetStatusPage{}, errors.New("events content: trailing data after asset status")
	}
	if document.Source == "" || len(document.Activities) == 0 {
		return AssetStatusPage{}, errors.New("events content: the asset status catalogue is empty")
	}
	page := AssetStatusPage{Source: document.Source, Activities: make([]AssetStatusEntry, 0, len(document.Activities))}
	for rawID, counts := range document.Activities {
		activityID, err := strconv.ParseInt(rawID, 10, 64)
		if err != nil || activityID <= 0 {
			return AssetStatusPage{}, fmt.Errorf("events content: asset status activity id %q is not a positive id", rawID)
		}
		if !assetStatusVerdicts[counts.Verdict] || counts.Verdict == "UNKNOWN" {
			return AssetStatusPage{}, fmt.Errorf("events content: asset status activity %d has an unknown verdict %q", activityID, counts.Verdict)
		}
		if counts.Referenced < 0 || counts.Available < 0 || counts.NeedsPublish < 0 || counts.Missing < 0 || counts.Dynamic < 0 {
			return AssetStatusPage{}, fmt.Errorf("events content: asset status activity %d has a negative count", activityID)
		}
		entry := AssetStatusEntry{ActivityID: activityID, Referenced: counts.Referenced, Available: counts.Available, NeedsPublish: counts.NeedsPublish, Missing: counts.Missing, Dynamic: counts.Dynamic, Verdict: counts.Verdict}
		entry.Name, _ = ActivityName(activityID)
		page.Activities = append(page.Activities, entry)
	}
	sort.Slice(page.Activities, func(left, right int) bool {
		return page.Activities[left].ActivityID < page.Activities[right].ActivityID
	})
	return page, nil
}

// AssetStatusAll returns the whole generated catalogue with each activity's
// client name filled in.
func AssetStatusAll() (AssetStatusPage, error) {
	return loadAssetStatus()
}

// AssetStatus returns one activity's row. An activity absent from the
// generated file answers UNKNOWN with zero counts, never a guessed verdict.
func AssetStatus(activityID int64) (AssetStatusEntry, error) {
	if activityID <= 0 {
		return AssetStatusEntry{}, errors.New("events content: asset status activity id must be positive")
	}
	page, err := loadAssetStatus()
	if err != nil {
		return AssetStatusEntry{}, err
	}
	for _, entry := range page.Activities {
		if entry.ActivityID == activityID {
			return entry, nil
		}
	}
	name, _ := ActivityName(activityID)
	return AssetStatusEntry{ActivityID: activityID, Name: name, Verdict: "UNKNOWN"}, nil
}
