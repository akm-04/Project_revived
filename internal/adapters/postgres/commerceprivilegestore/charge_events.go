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

// PlayerChargedTx reports whether the player has any paid row in [from, to).
// EXISTS stops at the first index tuple instead of aggregating the range.
func (Store) PlayerChargedTx(c context.Context, q tx.Queryer, player identity.PlayerID, from, to time.Time) (bool, error) {
	if q == nil || !player.Valid() || !validChargeWindow(from, to) {
		return false, d.ErrUnavailable
	}
	var charged bool
	if e := q.QueryRow(c, `SELECT EXISTS(SELECT 1 FROM commerce_charge_events WHERE player_id=$1 AND at>=$2 AND at<$3)`, int64(player), from.UTC(), to.UTC()).Scan(&charged); e != nil {
		return false, e
	}
	return charged, nil
}

// LifetimeChargeTx reads the canonical privilege root without creating it: an
// absent root stays unknown as (0, false) (I9_COMMERCE_CHARGE_V1 D502).
func (Store) LifetimeChargeTx(c context.Context, q tx.Queryer, player identity.PlayerID) (int64, bool, error) {
	if q == nil || !player.Valid() {
		return 0, false, d.ErrUnavailable
	}
	var charge int64
	var rooted bool
	if e := q.QueryRow(c, `SELECT COALESCE((SELECT qualifying_charge FROM commerce_privilege_roots WHERE player_id=$1),0),EXISTS(SELECT 1 FROM commerce_privilege_roots WHERE player_id=$1)`, int64(player)).Scan(&charge, &rooted); e != nil {
		return 0, false, e
	}
	return charge, rooted, nil
}

func validChargeWindow(from, to time.Time) bool {
	return !from.IsZero() && !to.IsZero() && to.After(from)
}
