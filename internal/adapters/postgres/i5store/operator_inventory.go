package i5store

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// ListOperatorStacksTx reads one player's stacks in item-id order, capped at
// limit by the query so the operator inventory read is bounded.
func (Store) ListOperatorStacksTx(ctx context.Context, q tx.Queryer, pid identity.PlayerID, limit int) ([]economy.StackState, error) {
	if q == nil || !pid.Valid() || limit <= 0 {
		return nil, errors.New("invalid operator stack list query")
	}
	var raw string
	if err := q.QueryRow(ctx, `SELECT COALESCE(jsonb_agg(jsonb_build_object('player_id',player_id,'item_id',item_id,'quantity',quantity,'state_version',state_version,'acquired_at',acquired_at,'updated_at',updated_at) ORDER BY item_id),'[]'::jsonb)::text FROM (SELECT player_id,item_id,quantity,state_version,acquired_at,updated_at FROM player_item_stacks WHERE player_id=$1 ORDER BY item_id LIMIT $2) s`, int64(pid), limit).Scan(&raw); err != nil {
		return nil, err
	}
	var rows []struct {
		PlayerID     int64     `json:"player_id"`
		ItemID       int64     `json:"item_id"`
		Quantity     int64     `json:"quantity"`
		StateVersion int64     `json:"state_version"`
		AcquiredAt   time.Time `json:"acquired_at"`
		UpdatedAt    time.Time `json:"updated_at"`
	}
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	out := make([]economy.StackState, 0, len(rows))
	for _, row := range rows {
		state := economy.StackState{PlayerID: identity.PlayerID(row.PlayerID), ItemID: row.ItemID, Quantity: row.Quantity, StateVersion: row.StateVersion, AcquiredAt: row.AcquiredAt.UTC(), UpdatedAt: row.UpdatedAt.UTC()}
		if err := state.Validate(); err != nil {
			return nil, err
		}
		out = append(out, state)
	}
	return out, nil
}

// ListOperatorScalarsTx reads one player's scalar balances in key order.
func (Store) ListOperatorScalarsTx(ctx context.Context, q tx.Queryer, pid identity.PlayerID, limit int) ([]economy.ScalarBalance, error) {
	if q == nil || !pid.Valid() || limit <= 0 {
		return nil, errors.New("invalid operator scalar list query")
	}
	var raw string
	if err := q.QueryRow(ctx, `SELECT COALESCE(jsonb_agg(jsonb_build_object('player_id',player_id,'resource_key',resource_key,'amount',amount,'state_version',state_version,'updated_at',updated_at) ORDER BY resource_key),'[]'::jsonb)::text FROM (SELECT player_id,resource_key,amount,state_version,updated_at FROM player_currency_balances WHERE player_id=$1 ORDER BY resource_key LIMIT $2) s`, int64(pid), limit).Scan(&raw); err != nil {
		return nil, err
	}
	var rows []struct {
		PlayerID     int64     `json:"player_id"`
		ResourceKey  string    `json:"resource_key"`
		Amount       int64     `json:"amount"`
		StateVersion int64     `json:"state_version"`
		UpdatedAt    time.Time `json:"updated_at"`
	}
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	out := make([]economy.ScalarBalance, 0, len(rows))
	for _, row := range rows {
		balance := economy.ScalarBalance{PlayerID: identity.PlayerID(row.PlayerID), ResourceKey: row.ResourceKey, Amount: row.Amount, StateVersion: row.StateVersion, UpdatedAt: row.UpdatedAt.UTC()}
		if err := balance.Validate(); err != nil {
			return nil, err
		}
		out = append(out, balance)
	}
	return out, nil
}

// ListOperatorTemporalsTx reads one player's temporal rows in key order.
func (Store) ListOperatorTemporalsTx(ctx context.Context, q tx.Queryer, pid identity.PlayerID, limit int) ([]economy.TemporalState, error) {
	if q == nil || !pid.Valid() || limit <= 0 {
		return nil, errors.New("invalid operator temporal list query")
	}
	var raw string
	if err := q.QueryRow(ctx, `SELECT COALESCE(jsonb_agg(jsonb_build_object('player_id',player_id,'resource_key',resource_key,'stored_amount',stored_amount,'regen_anchor_at',regen_anchor_at,'policy_version',policy_version,'content_revision',COALESCE(content_revision,''),'state_version',state_version,'updated_at',updated_at) ORDER BY resource_key),'[]'::jsonb)::text FROM (SELECT player_id,resource_key,stored_amount,regen_anchor_at,policy_version,COALESCE(content_revision,'') AS content_revision,state_version,updated_at FROM player_temporal_resources WHERE player_id=$1 ORDER BY resource_key LIMIT $2) s`, int64(pid), limit).Scan(&raw); err != nil {
		return nil, err
	}
	var rows []struct {
		PlayerID        int64      `json:"player_id"`
		ResourceKey     string     `json:"resource_key"`
		StoredAmount    int64      `json:"stored_amount"`
		RegenAnchorAt   *time.Time `json:"regen_anchor_at"`
		PolicyVersion   string     `json:"policy_version"`
		ContentRevision string     `json:"content_revision"`
		StateVersion    int64      `json:"state_version"`
		UpdatedAt       time.Time  `json:"updated_at"`
	}
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	out := make([]economy.TemporalState, 0, len(rows))
	for _, row := range rows {
		state := economy.TemporalState{PlayerID: identity.PlayerID(row.PlayerID), ResourceKey: row.ResourceKey, StoredAmount: row.StoredAmount, RegenAnchorAt: row.RegenAnchorAt, PolicyVersion: row.PolicyVersion, ContentRevision: row.ContentRevision, StateVersion: row.StateVersion, UpdatedAt: row.UpdatedAt.UTC()}
		if state.RegenAnchorAt != nil {
			anchor := state.RegenAnchorAt.UTC()
			state.RegenAnchorAt = &anchor
		}
		if err := state.Validate(); err != nil {
			return nil, err
		}
		out = append(out, state)
	}
	return out, nil
}
