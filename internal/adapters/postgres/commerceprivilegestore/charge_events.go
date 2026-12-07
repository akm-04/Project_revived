package commerceprivilegestore

import (
	"context"
	"encoding/json"
	"strconv"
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

// PlayerChargeTiersTx reads one player's qualifying diamonds per distinct
// charge row value in [from, to), with one count per value. A caller that must
// decompose every separate recharge reads this instead of the summed total; the
// GROUP BY keeps the result bounded by the distinct charge amounts.
func (Store) PlayerChargeTiersTx(c context.Context, q tx.Queryer, player identity.PlayerID, from, to time.Time) (map[int64]int64, error) {
	out := map[int64]int64{}
	if q == nil || !player.Valid() || !validChargeWindow(from, to) {
		return out, d.ErrUnavailable
	}
	var raw string
	if e := q.QueryRow(c, `SELECT COALESCE(jsonb_object_agg(qualifying_diamonds, n),'{}'::jsonb)::text FROM (SELECT qualifying_diamonds,COUNT(*) AS n FROM commerce_charge_events WHERE player_id=$1 AND at>=$2 AND at<$3 GROUP BY qualifying_diamonds) t`, int64(player), from.UTC(), to.UTC()).Scan(&raw); e != nil {
		return map[int64]int64{}, e
	}
	var grouped map[string]int64
	if e := json.Unmarshal([]byte(raw), &grouped); e != nil {
		return map[int64]int64{}, e
	}
	for key, rows := range grouped {
		amount, e := strconv.ParseInt(key, 10, 64)
		if e != nil {
			return map[int64]int64{}, e
		}
		out[amount] = rows
	}
	return out, nil
}

// PlayerChargeCoinCountTx counts one event coin per full diamondsPerCoin block
// of each separate paid row: event 1187 rule 4 says 400 and 200 diamonds
// charged separately earn one coin, not two, so the division is per row and
// never over the window total.
func (Store) PlayerChargeCoinCountTx(c context.Context, q tx.Queryer, player identity.PlayerID, from, to time.Time, diamondsPerCoin int64) (int64, error) {
	if q == nil || !player.Valid() || !validChargeWindow(from, to) || diamondsPerCoin <= 0 {
		return 0, d.ErrUnavailable
	}
	var total int64
	if e := q.QueryRow(c, `SELECT COALESCE(SUM(qualifying_diamonds / $4),0) FROM commerce_charge_events WHERE player_id=$1 AND at>=$2 AND at<$3`, int64(player), from.UTC(), to.UTC(), diamondsPerCoin).Scan(&total); e != nil {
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

// ServerChargedPlayerCountTx counts the distinct players with a paid row on
// one logical server in [from, to), the event 1024 player_num. The
// (logical_server_id, at) index bounds the range, so the count is one
// aggregate over that window and never a row list.
func (Store) ServerChargedPlayerCountTx(c context.Context, q tx.Queryer, server identity.LogicalServerID, from, to time.Time) (int64, error) {
	if q == nil || !server.Valid() || !validChargeWindow(from, to) {
		return 0, d.ErrUnavailable
	}
	var players int64
	if e := q.QueryRow(c, `SELECT COUNT(DISTINCT player_id) FROM commerce_charge_events WHERE logical_server_id=$1 AND at>=$2 AND at<$3`, int64(server), from.UTC(), to.UTC()).Scan(&players); e != nil {
		return 0, e
	}
	return players, nil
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

// maxProductChargeIDs bounds one product-count read. The Wave E4 family asks
// for at most four charge ids; a wider request is refused rather than scanned.
const maxProductChargeIDs = 64

type productChargeCount struct {
	ChargeID int64 `json:"charge_id"`
	Count    int64 `json:"count"`
}

type productLastBuy struct {
	ChargeID    int64 `json:"charge_id"`
	LastBuyTime int64 `json:"last_buy_time"`
}

// PlayerProductCountsTx counts one player's paid rows per charge id in
// [from, to). It is the Wave E4 IAP seam: one indexed statement, no lock, no
// transaction (I11A_EVENTS_WAVE_E4_V1 section 1.2).
func (Store) PlayerProductCountsTx(c context.Context, q tx.Queryer, player identity.PlayerID, from, to time.Time, chargeIDs []int64) (map[int64]int64, error) {
	out := map[int64]int64{}
	if q == nil || !player.Valid() || !validChargeWindow(from, to) || len(chargeIDs) == 0 || len(chargeIDs) > maxProductChargeIDs {
		return out, d.ErrUnavailable
	}
	for _, chargeID := range chargeIDs {
		if chargeID <= 0 {
			return out, d.ErrUnavailable
		}
	}
	var raw string
	e := q.QueryRow(c, `SELECT COALESCE(jsonb_agg(jsonb_build_object('charge_id',charge_id,'count',n)),'[]'::jsonb)::text FROM (SELECT charge_id,COUNT(*) AS n FROM commerce_charge_events WHERE player_id=$1 AND at>=$2 AND at<$3 AND charge_id=ANY($4) GROUP BY charge_id) t`, int64(player), from.UTC(), to.UTC(), chargeIDs).Scan(&raw)
	if e != nil {
		return map[int64]int64{}, e
	}
	var rows []productChargeCount
	if e = json.Unmarshal([]byte(raw), &rows); e != nil {
		return map[int64]int64{}, e
	}
	for _, row := range rows {
		out[row.ChargeID] = row.Count
	}
	return out, nil
}

// PlayerProductLastBuysTx returns the last purchase time in epoch seconds per
// charge id from the per-product counter the tap already writes. A pack whose
// gift carries no crystal leaves no charge-ledger row, so its occurrence limit
// reads this row. One indexed statement, no lock.
func (Store) PlayerProductLastBuysTx(c context.Context, q tx.Queryer, player identity.PlayerID, chargeIDs []int64) (map[int64]int64, error) {
	out := map[int64]int64{}
	if q == nil || !player.Valid() || len(chargeIDs) == 0 || len(chargeIDs) > maxProductChargeIDs {
		return out, d.ErrUnavailable
	}
	for _, chargeID := range chargeIDs {
		if chargeID <= 0 {
			return out, d.ErrUnavailable
		}
	}
	var raw string
	e := q.QueryRow(c, `SELECT COALESCE(jsonb_agg(jsonb_build_object('charge_id',charge_id,'last_buy_time',last_buy_time)),'[]'::jsonb)::text FROM commerce_charge_purchases WHERE player_id=$1 AND charge_id=ANY($2)`, int64(player), chargeIDs).Scan(&raw)
	if e != nil {
		return map[int64]int64{}, e
	}
	var rows []productLastBuy
	if e = json.Unmarshal([]byte(raw), &rows); e != nil {
		return map[int64]int64{}, e
	}
	for _, row := range rows {
		out[row.ChargeID] = row.LastBuyTime
	}
	return out, nil
}

func validChargeWindow(from, to time.Time) bool {
	return !from.IsZero() && !to.IsZero() && to.After(from)
}
