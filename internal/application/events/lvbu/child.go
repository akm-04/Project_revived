package lvbu

import (
	"context"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/lvbu"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Child is the EA-16 MINIGAME child the events settlement job calls for 1083.
type Child struct {
	Store Store
}

// SettleMinigameTx settles nothing before L3: the tournament rank mail lands in
// the tournament leaf. The events job still marks the occurrence settled.
func (Child) SettleMinigameTx(context.Context, tx.Tx, events.Occurrence, time.Time) error {
	return nil
}

// PurgeMinigameTx deletes one bounded batch of 1083 progress rows whose
// occurrence settled before the CLEAR cutoff.
func (c Child) PurgeMinigameTx(ctx context.Context, t tx.Tx, settledBefore time.Time, limit int) (int64, error) {
	if c.Store == nil {
		return 0, d.ErrUnavailable
	}
	return c.Store.PurgeLvbuSettledTx(ctx, t, settledBefore, limit)
}

var _ appevents.MinigameChild = Child{}
