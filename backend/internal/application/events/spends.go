package events

import (
	"context"
	"strconv"
	"time"

	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// SpendReads is typed-economy's typed read-only spend ledger port
// (I11A_EVENTS_SHARED_SEAMS_V1 S2, I11A_EVENTS_FACT_BRIDGE_V1 FB1).
// Every method is one statement on the caller's snapshot over an indexed
// range: it takes no lock, writes nothing and never opens its own transaction.
type SpendReads interface {
	SpendWindowTx(context.Context, tx.Queryer, identity.PlayerID, string, time.Time, time.Time) (int64, error)
}

func ScalarSpendResource(key string) string { return "scalar:" + key }

func ItemSpendResource(itemID int64) string { return "item:" + strconv.FormatInt(itemID, 10) }

func TemporalSpendResource(key string) string { return "temporal:" + key }
