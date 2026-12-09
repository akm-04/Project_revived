package contentstore

import (
	"context"
	"encoding/json"
	"errors"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/tx"
	"sync"
)

// An installed revision is immutable, so one decoded catalog is shared by
// every read of that revision; the resolver asks once per equipped item.
var awakeningCatalogs sync.Map

func (s Store) AwakeningCatalogTx(c context.Context, q tx.Queryer, revision string) (objective.AwakeCatalog, error) {
	if q == nil || len(revision) != 64 {
		return objective.AwakeCatalog{}, errors.New("awakening content revision required")
	}
	return memoCatalog(&awakeningCatalogs, revision, func() (objective.AwakeCatalog, error) {
		return readAwakeningCatalog(c, q, revision)
	})
}

func readAwakeningCatalog(c context.Context, q tx.Queryer, revision string) (objective.AwakeCatalog, error) {
	var out objective.AwakeCatalog
	var raw string
	if e := q.QueryRow(c, `SELECT payload::text FROM content_awakening_catalogs WHERE revision_id=$1`, revision).Scan(&raw); e != nil {
		return out, e
	}
	if e := json.Unmarshal([]byte(raw), &out); e != nil {
		return out, e
	}
	return out, out.Validate()
}
