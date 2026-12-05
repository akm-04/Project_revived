package contentstore

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"sync"

	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/content/builtin"
	"gxb.local/backend/v2/internal/content/registry"
	"gxb.local/backend/v2/internal/foundation/eventopenservice"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const eventOpenServiceCapability = "EVENT_OPENSERVICE_I11A"
const eventOpenServiceArtifact = "event_openservice_catalog.json"

var eventOpenServiceCatalogs sync.Map

// EventOpenServiceCatalogTx reads the event 1042 catalogue of the caller-pinned
// immutable revision. Zero migrations: the generated artifact ships in the
// binary, so the read proves the pinned revision's manifest names exactly the
// shipped artifact hash before decoding it.
func (s Store) EventOpenServiceCatalogTx(ctx context.Context, q tx.Queryer, revision string) (eventopenservice.Catalog, error) {
	return memoCatalog(&eventOpenServiceCatalogs, revision, func() (eventopenservice.Catalog, error) {
		return s.eventOpenServiceCatalogTx(ctx, q, revision)
	})
}

func (Store) eventOpenServiceCatalogTx(ctx context.Context, q tx.Queryer, revision string) (eventopenservice.Catalog, error) {
	if q == nil || len(revision) != 64 {
		return eventopenservice.Catalog{}, eventopenservice.ErrUnavailable
	}
	var manifest string
	if err := q.QueryRow(ctx, `SELECT manifest::text FROM gxb_content_revisions WHERE revision_id=$1`, revision).Scan(&manifest); err != nil {
		if errors.Is(err, kernelstore.ErrNoRows) {
			return eventopenservice.Catalog{}, eventopenservice.ErrUnavailable
		}
		return eventopenservice.Catalog{}, err
	}
	decoded, err := registry.DecodeManifestStrict([]byte(manifest))
	if err != nil {
		return eventopenservice.Catalog{}, err
	}
	if decoded.RevisionID != revision {
		return eventopenservice.Catalog{}, eventopenservice.ErrUnavailable
	}
	good, err := manifestHasCapability([]byte(manifest), revision, eventOpenServiceCapability)
	if err != nil {
		return eventopenservice.Catalog{}, err
	}
	if !good {
		return eventopenservice.Catalog{}, eventopenservice.ErrUnavailable
	}
	raw, err := builtin.GeneratedFile(eventOpenServiceArtifact)
	if err != nil {
		return eventopenservice.Catalog{}, eventopenservice.ErrUnavailable
	}
	digest := sha256.Sum256(raw)
	if hex.EncodeToString(digest[:]) != decoded.ArtifactSHA256s[eventOpenServiceArtifact] {
		return eventopenservice.Catalog{}, eventopenservice.ErrUnavailable
	}
	var out eventopenservice.Catalog
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&out); err != nil {
		return eventopenservice.Catalog{}, eventopenservice.ErrUnavailable
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		return eventopenservice.Catalog{}, eventopenservice.ErrUnavailable
	}
	if err := out.Validate(); err != nil {
		return eventopenservice.Catalog{}, err
	}
	return out, nil
}
