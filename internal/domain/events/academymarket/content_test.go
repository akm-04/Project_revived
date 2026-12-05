package academymarket

import (
	"encoding/json"
	"os"
	"reflect"
	"testing"

	"gxb.local/backend/v2/internal/foundation/eventwavee5"
)

func TestTablesMatchCompiledCatalog(t *testing.T) {
	raw, err := os.ReadFile("../../../content/builtin/generated/event_wave_e5_catalog.json")
	if err != nil {
		t.Fatal(err)
	}
	var catalog eventwavee5.Catalog
	if err := json.Unmarshal(raw, &catalog); err != nil {
		t.Fatal(err)
	}
	if err := catalog.Validate(); err != nil {
		t.Fatal(err)
	}
	compiled, found := catalog.Activity(ActivityID)
	if !found {
		t.Fatalf("activity %d not compiled", ActivityID)
	}
	if !reflect.DeepEqual(compiled, Catalog()) {
		t.Fatalf("compiled tables differ from the checked-in Go copy")
	}
}
