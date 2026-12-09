package events

import (
	"context"
	"time"

	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// ChargeReads is commerceprivilege's typed read-only charge port (D02, D14).
// Every method is one statement on the caller's snapshot over an indexed
// range: it takes no lock, writes nothing and never opens its own transaction.
type ChargeReads interface {
	// PlayerChargeTx is the player's paid qualifying diamonds in [from, to).
	PlayerChargeTx(context.Context, tx.Queryer, identity.PlayerID, time.Time, time.Time) (int64, error)
	// ServerChargeTx is the logical server's paid qualifying diamonds in [from, to).
	ServerChargeTx(context.Context, tx.Queryer, identity.LogicalServerID, time.Time, time.Time) (int64, error)
	// PlayerChargedTx reports any paid row in [from, to), the boolean form of
	// the same range (event 1024 is_charged).
	PlayerChargedTx(context.Context, tx.Queryer, identity.PlayerID, time.Time, time.Time) (bool, error)
	// LifetimeChargeTx returns the canonical lifetime qualifying charge and
	// whether a privilege root exists. An absent root is (0, false): the read
	// neither creates nor qualifies it (I9_COMMERCE_CHARGE_V1 D502), and a
	// card-only root is the durable "has ever settled a tap" fact (0, true).
	LifetimeChargeTx(context.Context, tx.Queryer, identity.PlayerID) (int64, bool, error)
}

// ProductChargeReads is the per-product read of paid rows (I11A_EVENTS_WAVE_E4_V1
// section 1.2 shared IAP seam). Both methods are lock-free single statements
// over one player's indexed range; neither opens a transaction.
type ProductChargeReads interface {
	// PlayerProductCountsTx counts the player's paid rows per charge id in
	// [from, to).
	PlayerProductCountsTx(context.Context, tx.Queryer, identity.PlayerID, time.Time, time.Time, []int64) (map[int64]int64, error)
	// PlayerProductLastBuysTx returns the last purchase time in epoch seconds
	// per charge id. A zero-diamond pack writes no charge-ledger row, so its
	// occurrence limit reads this row instead.
	PlayerProductLastBuysTx(context.Context, tx.Queryer, identity.PlayerID, []int64) (map[int64]int64, error)
}
