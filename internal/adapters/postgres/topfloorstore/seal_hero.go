package topfloorstore

import (
	"context"

	"gxb.local/backend/v2/internal/foundation/tx"
)

// SealHeroOpenTx reads the global D515 switch from the Top Floor tuning revision in force.
func (Store) SealHeroOpenTx(c context.Context, q tx.Queryer) (bool, error) {
	current, found, err := Store{}.TuningRevisionCurrentTx(c, q, false)
	if err != nil || !found {
		return false, err
	}
	return current.Document.SealHeroOpen, nil
}
