package events

import (
	"context"
	"strconv"
	"time"

	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// GainReads is typed-economy's typed read-only gain ledger port
// (I11A_EVENTS_GAIN_LEDGER_V1 GL1). Every method is one statement on the
// caller's snapshot over an indexed half-open range: it takes no lock, writes
// nothing and never opens its own transaction.
type GainReads interface {
	GainWindowTx(context.Context, tx.Queryer, identity.PlayerID, string, time.Time, time.Time) (int64, error)
	GainResourcesWindowTx(context.Context, tx.Queryer, identity.PlayerID, []string, time.Time, time.Time) (int64, error)
}

func ScalarGainResource(key string) string { return "scalar:" + key }

func ItemGainResource(itemID int64) string { return "item:" + strconv.FormatInt(itemID, 10) }

func TemporalGainResource(key string) string { return "temporal:" + key }
