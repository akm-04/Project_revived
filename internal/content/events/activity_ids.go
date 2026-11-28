package eventscontent

import (
	"bytes"
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
)

//go:embed activity_ids.json
var activityIDsJSON []byte

// activityIDCatalog is the build-time list of client activity ids emitted from
// data/tables/activity.lua (LQ-20); runtime code never parses the Lua table.
type activityIDCatalog struct {
	SchemaVersion int     `json:"schema_version"`
	Source        string  `json:"source"`
	SourceSHA256  string  `json:"source_sha256"`
	ActivityIDs   []int64 `json:"activity_ids"`
}

// ActivityIDs returns the sorted, unique client activity ids. The caller
// registers one activity directory provider per id it owns.
func ActivityIDs() ([]int64, error) {
	decoder := json.NewDecoder(bytes.NewReader(activityIDsJSON))
	decoder.DisallowUnknownFields()
	var catalog activityIDCatalog
	if err := decoder.Decode(&catalog); err != nil {
		return nil, fmt.Errorf("events content: activity ids: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); err == nil {
		return nil, errors.New("events content: trailing data after activity ids")
	}
	if catalog.SchemaVersion != 1 || catalog.Source != "data/tables/activity.lua" {
		return nil, errors.New("events content: unknown activity id catalogue")
	}
	digest, err := hex.DecodeString(catalog.SourceSHA256)
	if err != nil || len(digest) != sha256.Size || len(catalog.ActivityIDs) == 0 {
		return nil, errors.New("events content: invalid activity id catalogue")
	}
	for index, activityID := range catalog.ActivityIDs {
		if activityID <= 0 || activityID > math.MaxInt32 {
			return nil, fmt.Errorf("events content: activity id %d is outside the directory range", activityID)
		}
		if index > 0 && activityID <= catalog.ActivityIDs[index-1] {
			return nil, fmt.Errorf("events content: activity ids are not sorted and unique at %d", activityID)
		}
	}
	return append([]int64(nil), catalog.ActivityIDs...), nil
}
