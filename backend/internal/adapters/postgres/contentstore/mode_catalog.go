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

	"gxb.local/backend/v2/internal/content/registry"
	"gxb.local/backend/v2/internal/foundation/tx"
)

var (
	errModeCatalog              = errors.New("contentstore: mode catalog unavailable")
	errModeCatalogCorrupt       = errors.New("contentstore: mode catalog corrupt")
	errManifestRevisionMismatch = errors.New("content store: Hero progression manifest revision mismatch")
)

// corruptCatalogError marks a stored manifest or payload that is itself corrupt,
// as distinct from unavailable or a database failure. It keeps the original
// message and unwrap chain, so readers that only classify errModeCatalog see no
// change. rechargeboard classifies it as its own typed ErrUnavailable.
type corruptCatalogError struct{ err error }

func (e corruptCatalogError) Error() string { return e.err.Error() }
func (e corruptCatalogError) Unwrap() error { return e.err }
func (e corruptCatalogError) Is(target error) bool {
	return target == errModeCatalogCorrupt
}

func catalogCorruption(err error) error {
	if err == nil {
		return nil
	}
	return corruptCatalogError{err}
}

// readModeCatalog strictly decodes a game-mode catalog of the caller-pinned
// immutable revision after checking its capability and manifest artifact hash.
func readModeCatalog(ctx context.Context, q tx.Queryer, revision, capability, table, artifact string, out any) error {
	var manifest, raw string
	if e := q.QueryRow(ctx, `SELECT manifest::text FROM gxb_content_revisions WHERE revision_id=$1`, revision).Scan(&manifest); e != nil {
		return e
	}
	m, e := registry.DecodeManifestStrict([]byte(manifest))
	if e != nil {
		return catalogCorruption(e)
	}
	// Check the exact decoded manifest before the capability cache: a cached
	// true must never hide a manifest whose revision differs from the pin.
	if m.RevisionID != revision {
		return catalogCorruption(errManifestRevisionMismatch)
	}
	good, e := manifestHasCapability([]byte(manifest), revision, capability)
	if e != nil {
		return catalogCorruption(e)
	}
	if !good {
		return errModeCatalog
	}
	if e = q.QueryRow(ctx, `SELECT payload::text FROM `+table+` WHERE revision_id=$1`, revision).Scan(&raw); e != nil {
		return e
	}
	var generic any
	if e = json.Unmarshal([]byte(raw), &generic); e != nil {
		return catalogCorruption(e)
	}
	canonical, e := json.Marshal(generic)
	if e != nil {
		return catalogCorruption(e)
	}
	hash := sha256.Sum256(append(canonical, 10))
	if hex.EncodeToString(hash[:]) != m.ArtifactSHA256s[artifact] {
		return errModeCatalog
	}
	dec := json.NewDecoder(bytes.NewBufferString(raw))
	dec.DisallowUnknownFields()
	if e = dec.Decode(out); e != nil {
		return catalogCorruption(e)
	}
	var extra any
	if dec.Decode(&extra) != io.EOF {
		return errModeCatalog
	}
	return nil
}

// memoCatalog keeps a catalog verified once per installed revision; revisions
// are immutable, so the verified value stays valid for that revision.
func memoCatalog[T any](cache *sync.Map, revision string, load func() (T, error)) (T, error) {
	if cached, ok := cache.Load(revision); ok {
		return cached.(T), nil
	}
	out, err := load()
	if err == nil {
		cache.Store(revision, out)
	}
	return out, err
}
