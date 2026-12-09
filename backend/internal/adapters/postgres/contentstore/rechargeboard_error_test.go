package contentstore

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"gxb.local/backend/v2/internal/content/registry"
	"gxb.local/backend/v2/internal/domain/privilege"
	"gxb.local/backend/v2/internal/foundation/eventrechargeboard"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type fakeCatalogQueryer struct {
	manifest   string
	payload    string
	queryErr   error
	payloadErr error
}

func (f fakeCatalogQueryer) QueryRow(_ context.Context, statement string, _ ...any) tx.Row {
	if f.queryErr != nil {
		return fakeCatalogRow{err: f.queryErr}
	}
	if strings.Contains(statement, "gxb_content_revisions") {
		return fakeCatalogRow{value: f.manifest}
	}
	return fakeCatalogRow{value: f.payload, err: f.payloadErr}
}

type fakeCatalogRow struct {
	value string
	err   error
}

func (r fakeCatalogRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	value, ok := dest[0].(*string)
	if !ok {
		return errors.New("fake catalogue row: unsupported scan destination")
	}
	*value = r.value
	return nil
}

func catalogPayloadHash(t *testing.T, payload string) string {
	t.Helper()
	var generic any
	if err := json.Unmarshal([]byte(payload), &generic); err != nil {
		t.Fatal(err)
	}
	canonical, err := json.Marshal(generic)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(append(canonical, 10))
	return hex.EncodeToString(sum[:])
}

// TestSiblingCatalogueCorruptionClassificationUnchanged proves the shared
// helper's new corruption tag stays invisible to readers that only classify
// errModeCatalog: a corrupt sibling payload still returns the raw decode error,
// not that sibling's typed unavailable.
func TestSiblingCatalogueCorruptionClassificationUnchanged(t *testing.T) {
	revision := strings.Repeat("c", 64)
	payload := `{"policy":123}`
	manifest, err := json.Marshal(map[string]any{
		"revision_id":          revision,
		"schema_version":       1,
		"compiler_version":     "test",
		"parser_version":       "test",
		"enabled_capabilities": []string{"COMMERCE_CHARGE_I9_10G"},
		"artifact_sha256s":     map[string]string{"charge_catalog.json": catalogPayloadHash(t, payload)},
	})
	if err != nil {
		t.Fatal(err)
	}
	_, err = (Store{}).ChargeCatalogTx(context.Background(), fakeCatalogQueryer{manifest: string(manifest), payload: payload}, revision)
	var typeError *json.UnmarshalTypeError
	if !errors.As(err, &typeError) {
		t.Fatalf("sibling decode err=%v want raw JSON type error", err)
	}
	if errors.Is(err, errModeCatalog) {
		t.Fatal("sibling corruption was reclassified as errModeCatalog")
	}
	if errors.Is(err, privilege.ErrUnavailable) {
		t.Fatal("sibling corruption was reclassified as unavailable")
	}
}

func TestRechargeboardDatabaseAndCancellationErrorsPropagate(t *testing.T) {
	revision := strings.Repeat("a", 64)
	cases := []struct {
		name string
		err  error
	}{
		{"query", errors.New("database unavailable")},
		{"canceled", context.Canceled},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := (Store{}).EventRechargeboardCatalogTx(context.Background(), fakeCatalogQueryer{queryErr: tc.err}, revision)
			if !errors.Is(err, tc.err) {
				t.Fatalf("error=%v want %v", err, tc.err)
			}
			if errors.Is(err, eventrechargeboard.ErrUnavailable) {
				t.Fatalf("database/cancellation error classified as catalogue unavailable: %v", err)
			}
		})
	}
}

func TestRechargeboardPayloadDatabaseAndCancellationErrorsPropagate(t *testing.T) {
	bundle, err := registry.LoadBuiltinBundle()
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		err  error
	}{
		{"query", errors.New("payload database unavailable")},
		{"canceled", context.Canceled},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			query := fakeCatalogQueryer{manifest: string(bundle.ManifestJSON()), payloadErr: testCase.err}
			_, err := (Store{}).EventRechargeboardCatalogTx(context.Background(), query, bundle.RevisionID())
			if err != testCase.err {
				t.Fatalf("payload query error=%v want original %v", err, testCase.err)
			}
			if errors.Is(err, eventrechargeboard.ErrUnavailable) {
				t.Fatalf("payload database/cancellation error classified as catalogue unavailable: %v", err)
			}
		})
	}
}

func TestRechargeboardManifestDecodeCorruptionIsUnavailable(t *testing.T) {
	_, err := (Store{}).EventRechargeboardCatalogTx(context.Background(), fakeCatalogQueryer{manifest: "{}", payload: "{}"}, strings.Repeat("a", 64))
	if !errors.Is(err, eventrechargeboard.ErrUnavailable) {
		t.Fatalf("manifest decode err=%v", err)
	}
}

func TestRechargeboardManifestRevisionMismatchNotHiddenByCapabilityCache(t *testing.T) {
	bundle, err := registry.LoadBuiltinBundle()
	if err != nil {
		t.Fatal(err)
	}
	revision := bundle.RevisionID()
	valid := fakeCatalogQueryer{manifest: string(bundle.ManifestJSON()), payload: string(bundle.EventRechargeboardJSON())}
	if _, err = (Store{}).EventRechargeboardCatalogTx(context.Background(), valid, revision); err != nil {
		t.Fatalf("warm read: %v", err)
	}
	var manifest map[string]any
	if err = json.Unmarshal(bundle.ManifestJSON(), &manifest); err != nil {
		t.Fatal(err)
	}
	manifest["revision_id"] = strings.Repeat("b", 64)
	mismatched, err := json.Marshal(manifest)
	if err != nil {
		t.Fatal(err)
	}
	_, err = (Store{}).EventRechargeboardCatalogTx(context.Background(), fakeCatalogQueryer{manifest: string(mismatched), payload: string(bundle.EventRechargeboardJSON())}, revision)
	if !errors.Is(err, eventrechargeboard.ErrUnavailable) {
		t.Fatalf("cached capability hid manifest revision mismatch: %v", err)
	}
}
