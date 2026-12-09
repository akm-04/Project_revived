package eventstore

import (
	"context"
	"encoding/json"
	"errors"
	"sort"
	"strconv"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	d "gxb.local/backend/v2/internal/domain/events/academymarket"
	s "gxb.local/backend/v2/internal/domain/events/secretshop"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/tx"

	"github.com/jackc/pgx/v5"
)

// --- event 1180 Secret Shop -------------------------------------------------

// ReadSecretShopStateTx reads one player's event 1180 row; absent is
// (empty, false) and writes no row.
func (Store) ReadSecretShopStateTx(ctx context.Context, q tx.Queryer, occurrenceID int64, playerID identity.PlayerID) (s.State, bool, error) {
	if q == nil || occurrenceID <= 0 || !playerID.Valid() {
		return s.State{}, false, errInvalid
	}
	return readSecretShopState(q.QueryRow(ctx,
		"SELECT refresh_times,buy_count,item_info,updated_at FROM event_secret_shop_state WHERE occurrence_id=$1 AND player_id=$2",
		occurrenceID, int64(playerID)))
}

// LockSecretShopStateTx inserts the deterministic initial shop on first touch
// and locks the row FOR UPDATE at SecretShopStateLockRank (370), after the
// occurrence root 355 and before Character 400 and i5 610+.
func (Store) LockSecretShopStateTx(ctx context.Context, t tx.Tx, occurrenceID int64, playerID identity.PlayerID, initial s.State, at time.Time) (s.State, error) {
	if t == nil || occurrenceID <= 0 || !playerID.Valid() || at.IsZero() {
		return s.State{}, errInvalid
	}
	items, err := itemInfoJSON(initial.ItemInfo)
	if err != nil {
		return s.State{}, err
	}
	if _, err = t.Exec(ctx, "INSERT INTO event_secret_shop_state(occurrence_id,player_id,refresh_times,buy_count,item_info,updated_at) VALUES($1,$2,$3,$4,$5::jsonb,$6) ON CONFLICT(occurrence_id,player_id) DO NOTHING",
		occurrenceID, int64(playerID), initial.RefreshTimes, initial.BuyCount, string(items), at.UTC()); err != nil {
		return s.State{}, err
	}
	state, found, err := readSecretShopState(t.QueryRow(ctx,
		"SELECT refresh_times,buy_count,item_info,updated_at FROM event_secret_shop_state WHERE occurrence_id=$1 AND player_id=$2 FOR UPDATE",
		occurrenceID, int64(playerID)))
	if err != nil {
		return s.State{}, err
	}
	if !found {
		return s.State{}, errInvalid
	}
	return state, nil
}

// SaveSecretShopStateTx upserts one player's progress.
func (Store) SaveSecretShopStateTx(ctx context.Context, t tx.Tx, occurrenceID int64, playerID identity.PlayerID, state s.State, at time.Time) error {
	if t == nil || occurrenceID <= 0 || !playerID.Valid() || at.IsZero() {
		return errInvalid
	}
	items, err := itemInfoJSON(state.ItemInfo)
	if err != nil {
		return err
	}
	tag, err := t.Exec(ctx, "INSERT INTO event_secret_shop_state(occurrence_id,player_id,refresh_times,buy_count,item_info,updated_at) VALUES($1,$2,$3,$4,$5::jsonb,$6) ON CONFLICT(occurrence_id,player_id) DO UPDATE SET refresh_times=EXCLUDED.refresh_times,buy_count=EXCLUDED.buy_count,item_info=EXCLUDED.item_info,updated_at=EXCLUDED.updated_at",
		occurrenceID, int64(playerID), state.RefreshTimes, state.BuyCount, string(items), at.UTC())
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return errInvalid
	}
	return nil
}

// PurgeSecretShopSettledTx deletes one bounded batch of rows whose occurrence
// settled before the cutoff.
func (Store) PurgeSecretShopSettledTx(ctx context.Context, t tx.Tx, settledBefore time.Time, limit int) (int64, error) {
	if t == nil || settledBefore.IsZero() || limit < 1 || limit > 1000 {
		return 0, errInvalid
	}
	tag, err := t.Exec(ctx, "DELETE FROM event_secret_shop_state WHERE ctid IN (SELECT state.ctid FROM event_secret_shop_state state JOIN event_occurrences occurrence ON occurrence.id = state.occurrence_id WHERE occurrence.settled_at IS NOT NULL AND occurrence.settled_at < $1 ORDER BY occurrence.settled_at, state.occurrence_id LIMIT $2)", settledBefore.UTC(), limit)
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

// readSecretShopState derives the stock's game day from updated_at: every
// write applies the daily rollover before it saves, so the last write's day is
// the day the stored slots belong to.
func readSecretShopState(row pgx.Row) (s.State, bool, error) {
	var state s.State
	var items []byte
	var updatedAt time.Time
	err := row.Scan(&state.RefreshTimes, &state.BuyCount, &items, &updatedAt)
	if errors.Is(err, kernelstore.ErrNoRows) {
		return s.State{}, false, nil
	}
	if err != nil {
		return s.State{}, false, err
	}
	if err := json.Unmarshal(items, &state.ItemInfo); err != nil {
		return s.State{}, false, err
	}
	state.Bucket = modes.Day(updatedAt.UTC())
	return state, true, nil
}

func itemInfoJSON(items []s.ItemInfo) ([]byte, error) {
	if items == nil {
		items = []s.ItemInfo{}
	}
	return json.Marshal(items)
}

// --- event 1185 Academy Supermarket ----------------------------------------

// ReadMarketCartTx reads one player's cart; absent is (empty, false).
func (Store) ReadMarketCartTx(ctx context.Context, q tx.Queryer, occurrenceID int64, playerID identity.PlayerID) (d.Cart, bool, error) {
	if q == nil || occurrenceID <= 0 || !playerID.Valid() {
		return d.Cart{}, false, errInvalid
	}
	var body []byte
	err := q.QueryRow(ctx, "SELECT items FROM event_market_carts WHERE occurrence_id=$1 AND player_id=$2", occurrenceID, int64(playerID)).Scan(&body)
	if errors.Is(err, kernelstore.ErrNoRows) {
		return d.Cart{}, false, nil
	}
	if err != nil {
		return d.Cart{}, false, err
	}
	cart, err := decodeCart(body)
	if err != nil {
		return d.Cart{}, false, err
	}
	return cart, true, nil
}

// LockMarketCartTx inserts the empty cart on first touch and locks it FOR
// UPDATE at MarketCartLockRank (371), before the personal (372) and server
// (373) buy rows.
func (Store) LockMarketCartTx(ctx context.Context, t tx.Tx, occurrenceID int64, playerID identity.PlayerID, initial d.Cart, at time.Time) (d.Cart, error) {
	if t == nil || occurrenceID <= 0 || !playerID.Valid() || at.IsZero() {
		return d.Cart{}, errInvalid
	}
	body, err := encodeCart(initial)
	if err != nil {
		return d.Cart{}, err
	}
	if _, err = t.Exec(ctx, "INSERT INTO event_market_carts(occurrence_id,player_id,items,updated_at) VALUES($1,$2,$3::jsonb,$4) ON CONFLICT(occurrence_id,player_id) DO NOTHING",
		occurrenceID, int64(playerID), string(body), at.UTC()); err != nil {
		return d.Cart{}, err
	}
	var selected []byte
	if err = t.QueryRow(ctx, "SELECT items FROM event_market_carts WHERE occurrence_id=$1 AND player_id=$2 FOR UPDATE",
		occurrenceID, int64(playerID)).Scan(&selected); err != nil {
		return d.Cart{}, err
	}
	return decodeCart(selected)
}

// SaveMarketCartTx upserts one player's cart.
func (Store) SaveMarketCartTx(ctx context.Context, t tx.Tx, occurrenceID int64, playerID identity.PlayerID, cart d.Cart, at time.Time) error {
	if t == nil || occurrenceID <= 0 || !playerID.Valid() || at.IsZero() {
		return errInvalid
	}
	body, err := encodeCart(cart)
	if err != nil {
		return err
	}
	tag, err := t.Exec(ctx, "INSERT INTO event_market_carts(occurrence_id,player_id,items,updated_at) VALUES($1,$2,$3::jsonb,$4) ON CONFLICT(occurrence_id,player_id) DO UPDATE SET items=EXCLUDED.items,updated_at=EXCLUDED.updated_at",
		occurrenceID, int64(playerID), string(body), at.UTC())
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return errInvalid
	}
	return nil
}

// ReadMarketPlayerBuysTx reads one player's per-slot counters.
func (Store) ReadMarketPlayerBuysTx(ctx context.Context, q tx.Queryer, occurrenceID int64, playerID identity.PlayerID) (map[int64]int64, error) {
	if q == nil || occurrenceID <= 0 || !playerID.Valid() {
		return nil, errInvalid
	}
	return readSlotCounts(q.QueryRow(ctx, "SELECT COALESCE(jsonb_agg(jsonb_build_object('slot_id',slot_id,'buy_count',buy_count)),'[]'::jsonb) FROM event_market_player_buys WHERE occurrence_id=$1 AND player_id=$2", occurrenceID, int64(playerID)))
}

// LockMarketPlayerBuysTx inserts zero rows for the requested slots and locks
// them in ascending slot order at MarketPlayerBuyLockRank (372).
func (Store) LockMarketPlayerBuysTx(ctx context.Context, t tx.Tx, occurrenceID int64, playerID identity.PlayerID, slots []int64, at time.Time) (map[int64]int64, error) {
	if t == nil || occurrenceID <= 0 || !playerID.Valid() || at.IsZero() {
		return nil, errInvalid
	}
	slots = normalizedSlots(slots)
	if len(slots) == 0 {
		return map[int64]int64{}, nil
	}
	for _, slotID := range slots {
		if _, err := t.Exec(ctx, "INSERT INTO event_market_player_buys(occurrence_id,player_id,slot_id,buy_count,updated_at) VALUES($1,$2,$3,0,$4) ON CONFLICT(occurrence_id,player_id,slot_id) DO NOTHING",
			occurrenceID, int64(playerID), slotID, at.UTC()); err != nil {
			return nil, err
		}
	}
	return readSlotCounts(t.QueryRow(ctx, "WITH locked AS (SELECT slot_id,buy_count FROM event_market_player_buys WHERE occurrence_id=$1 AND player_id=$2 AND slot_id = ANY($3) ORDER BY slot_id FOR UPDATE) SELECT COALESCE(jsonb_agg(jsonb_build_object('slot_id',slot_id,'buy_count',buy_count) ORDER BY slot_id),'[]'::jsonb) FROM locked",
		occurrenceID, int64(playerID), slots))
}

// SaveMarketPlayerBuysTx upserts the given slot counters.
func (Store) SaveMarketPlayerBuysTx(ctx context.Context, t tx.Tx, occurrenceID int64, playerID identity.PlayerID, counts map[int64]int64, at time.Time) error {
	if t == nil || occurrenceID <= 0 || !playerID.Valid() || at.IsZero() {
		return errInvalid
	}
	for _, slotID := range sortedKeys(counts) {
		if _, err := t.Exec(ctx, "INSERT INTO event_market_player_buys(occurrence_id,player_id,slot_id,buy_count,updated_at) VALUES($1,$2,$3,$4,$5) ON CONFLICT(occurrence_id,player_id,slot_id) DO UPDATE SET buy_count=EXCLUDED.buy_count,updated_at=EXCLUDED.updated_at",
			occurrenceID, int64(playerID), slotID, counts[slotID], at.UTC()); err != nil {
			return err
		}
	}
	return nil
}

// ReadMarketServerBuysTx reads the occurrence's per-slot all-server counters.
func (Store) ReadMarketServerBuysTx(ctx context.Context, q tx.Queryer, occurrenceID int64) (map[int64]int64, error) {
	if q == nil || occurrenceID <= 0 {
		return nil, errInvalid
	}
	return readSlotCounts(q.QueryRow(ctx, "SELECT COALESCE(jsonb_agg(jsonb_build_object('slot_id',slot_id,'buy_count',buy_count)),'[]'::jsonb) FROM event_market_server_buys WHERE occurrence_id=$1", occurrenceID))
}

// LockMarketServerBuysTx inserts zero rows for the requested slots and locks
// them in ascending slot order at MarketServerBuyLockRank (373).
func (Store) LockMarketServerBuysTx(ctx context.Context, t tx.Tx, occurrenceID int64, slots []int64, at time.Time) (map[int64]int64, error) {
	if t == nil || occurrenceID <= 0 || at.IsZero() {
		return nil, errInvalid
	}
	slots = normalizedSlots(slots)
	if len(slots) == 0 {
		return map[int64]int64{}, nil
	}
	for _, slotID := range slots {
		if _, err := t.Exec(ctx, "INSERT INTO event_market_server_buys(occurrence_id,slot_id,buy_count,updated_at) VALUES($1,$2,0,$3) ON CONFLICT(occurrence_id,slot_id) DO NOTHING",
			occurrenceID, slotID, at.UTC()); err != nil {
			return nil, err
		}
	}
	return readSlotCounts(t.QueryRow(ctx, "WITH locked AS (SELECT slot_id,buy_count FROM event_market_server_buys WHERE occurrence_id=$1 AND slot_id = ANY($2) ORDER BY slot_id FOR UPDATE) SELECT COALESCE(jsonb_agg(jsonb_build_object('slot_id',slot_id,'buy_count',buy_count) ORDER BY slot_id),'[]'::jsonb) FROM locked", occurrenceID, slots))
}

// SaveMarketServerBuysTx upserts the given slot counters.
func (Store) SaveMarketServerBuysTx(ctx context.Context, t tx.Tx, occurrenceID int64, counts map[int64]int64, at time.Time) error {
	if t == nil || occurrenceID <= 0 || at.IsZero() {
		return errInvalid
	}
	for _, slotID := range sortedKeys(counts) {
		if _, err := t.Exec(ctx, "INSERT INTO event_market_server_buys(occurrence_id,slot_id,buy_count,updated_at) VALUES($1,$2,$3,$4) ON CONFLICT(occurrence_id,slot_id) DO UPDATE SET buy_count=EXCLUDED.buy_count,updated_at=EXCLUDED.updated_at",
			occurrenceID, slotID, counts[slotID], at.UTC()); err != nil {
			return err
		}
	}
	return nil
}

// PurgeMarketSettledTx deletes one bounded batch from each 1185 table whose
// occurrence settled before the cutoff.
func (Store) PurgeMarketSettledTx(ctx context.Context, t tx.Tx, settledBefore time.Time, limit int) (int64, error) {
	if t == nil || settledBefore.IsZero() || limit < 1 || limit > 1000 {
		return 0, errInvalid
	}
	total := int64(0)
	for _, statement := range []string{
		"DELETE FROM event_market_carts WHERE ctid IN (SELECT row.ctid FROM event_market_carts row JOIN event_occurrences occurrence ON occurrence.id = row.occurrence_id WHERE occurrence.settled_at IS NOT NULL AND occurrence.settled_at < $1 ORDER BY occurrence.settled_at, row.occurrence_id LIMIT $2)",
		"DELETE FROM event_market_player_buys WHERE ctid IN (SELECT row.ctid FROM event_market_player_buys row JOIN event_occurrences occurrence ON occurrence.id = row.occurrence_id WHERE occurrence.settled_at IS NOT NULL AND occurrence.settled_at < $1 ORDER BY occurrence.settled_at, row.occurrence_id LIMIT $2)",
		"DELETE FROM event_market_server_buys WHERE ctid IN (SELECT row.ctid FROM event_market_server_buys row JOIN event_occurrences occurrence ON occurrence.id = row.occurrence_id WHERE occurrence.settled_at IS NOT NULL AND occurrence.settled_at < $1 ORDER BY occurrence.settled_at, row.occurrence_id LIMIT $2)",
	} {
		tag, err := t.Exec(ctx, statement, settledBefore.UTC(), limit)
		if err != nil {
			return total, err
		}
		total += tag.RowsAffected()
	}
	return total, nil
}

func encodeCart(cart d.Cart) ([]byte, error) {
	body := make(map[string]int64, len(cart))
	for slotID, quantity := range cart {
		if slotID <= 0 || quantity < 0 {
			return nil, errInvalid
		}
		body[strconv.FormatInt(slotID, 10)] = quantity
	}
	return json.Marshal(body)
}

func decodeCart(raw []byte) (d.Cart, error) {
	var body map[string]int64
	if err := json.Unmarshal(raw, &body); err != nil {
		return nil, err
	}
	cart := make(d.Cart, len(body))
	for key, quantity := range body {
		slotID, err := strconv.ParseInt(key, 10, 64)
		if err != nil || slotID <= 0 || quantity < 0 {
			return nil, errInvalid
		}
		cart[slotID] = quantity
	}
	return cart, nil
}

func readSlotCounts(row pgx.Row) (map[int64]int64, error) {
	var raw []byte
	if err := row.Scan(&raw); err != nil {
		return nil, err
	}
	var rows []struct {
		SlotID   int64 `json:"slot_id"`
		BuyCount int64 `json:"buy_count"`
	}
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, err
	}
	counts := make(map[int64]int64, len(rows))
	for _, row := range rows {
		counts[row.SlotID] = row.BuyCount
	}
	return counts, nil
}

func normalizedSlots(slots []int64) []int64 {
	seen := make(map[int64]struct{}, len(slots))
	out := make([]int64, 0, len(slots))
	for _, slotID := range slots {
		if slotID <= 0 {
			continue
		}
		if _, duplicate := seen[slotID]; duplicate {
			continue
		}
		seen[slotID] = struct{}{}
		out = append(out, slotID)
	}
	sort.Slice(out, func(left, right int) bool { return out[left] < out[right] })
	return out
}

func sortedKeys(values map[int64]int64) []int64 {
	out := make([]int64, 0, len(values))
	for key := range values {
		out = append(out, key)
	}
	sort.Slice(out, func(left, right int) bool { return out[left] < out[right] })
	return out
}
