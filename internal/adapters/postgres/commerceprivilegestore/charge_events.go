package commerceprivilegestore

import (
	"context"
	"time"

	"gxb.local/backend/v2/internal/domain/identity"
	d "gxb.local/backend/v2/internal/domain/privilege"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// InsertChargeEventTx appends one paid-recharge ledger row inside the tap's
// settle transaction (I11A_EVENT_RECHARGE_V1 section 1). The operation id is
// unique, so a second write for one operation fails instead of doubling.
func (Store) InsertChargeEventTx(c context.Context, t tx.Tx, event d.ChargeEvent) error {
	if t == nil || event.Validate() != nil {
		return d.ErrUnavailable
	}
	tag, e := t.Exec(c, `INSERT INTO commerce_charge_events(event_id,player_id,logical_server_id,charge_id,qualifying_diamonds,at,operation_id)VALUES($1,$2,$3,$4,$5,$6,$7)`,
		event.EventID.String(), int64(event.PlayerID), int64(event.LogicalServerID), event.ChargeID, event.QualifyingDiamonds, event.At.UTC(), event.OperationID.String())
	if e != nil {
		return e
	}
	if tag.RowsAffected() != 1 {
		return d.ErrConflict
	}
	return nil
}

// PlayerChargeTx sums one player's qualifying diamonds in [from, to); the
// (player_id, at) index bounds the range, so no row list is ever built.
func (Store) PlayerChargeTx(c context.Context, q tx.Queryer, player identity.PlayerID, from, to time.Time) (int64, error) {
	if q == nil || !player.Valid() || !validChargeWindow(from, to) {
		return 0, d.ErrUnavailable
	}
	var total int64
	if e := q.QueryRow(c, `SELECT COALESCE(SUM(qualifying_diamonds),0) FROM commerce_charge_events WHERE player_id=$1 AND at>=$2 AND at<$3`, int64(player), from.UTC(), to.UTC()).Scan(&total); e != nil {
		return 0, e
	}
	return total, nil
}

// ServerChargeTx sums every player's qualifying diamonds on one logical server
// in [from, to), the event 1102 "whole" counter (I11A_EVENT_RECHARGE_V1 2.2).
func (Store) ServerChargeTx(c context.Context, q tx.Queryer, server identity.LogicalServerID, from, to time.Time) (int64, error) {
	if q == nil || !server.Valid() || !validChargeWindow(from, to) {
		return 0, d.ErrUnavailable
	}
	var total int64
	if e := q.QueryRow(c, `SELECT COALESCE(SUM(qualifying_diamonds),0) FROM commerce_charge_events WHERE logical_server_id=$1 AND at>=$2 AND at<$3`, int64(server), from.UTC(), to.UTC()).Scan(&total); e != nil {
		return 0, e
	}
	return total, nil
}

func validChargeWindow(from, to time.Time) bool {
	return !from.IsZero() && !to.IsZero() && to.After(from)
}
