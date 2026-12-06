package i5store

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	appdir "gxb.local/backend/v2/internal/application/directorysync"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/mail"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/domain/player"
	"gxb.local/backend/v2/internal/domain/redeem"
	"gxb.local/backend/v2/internal/foundation/changes"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/payload"
	"gxb.local/backend/v2/internal/foundation/tx"

	"github.com/jackc/pgx/v5/pgconn"
)

type Store struct {
	Queryer    tx.Queryer
	StackUsage appi5.StackUsageQuery
}

func noRows(err error) bool { return errors.Is(err, kernelstore.ErrNoRows) }
func rowsOne(tag tx.CommandTag, what string) error {
	if tag == nil || tag.RowsAffected() != 1 {
		return fmt.Errorf("%s optimistic write affected %d rows", what, rowsAffected(tag))
	}
	return nil
}
func rowsAffected(tag tx.CommandTag) int64 {
	if tag == nil {
		return 0
	}
	return tag.RowsAffected()
}

const fenceActorSQL = `
SELECT 1
FROM gameplay_contexts gc
JOIN account_sessions s ON s.session_id=gc.session_id AND s.account_id=gc.account_id
JOIN accounts a ON a.account_id=gc.account_id
WHERE gc.context_id=$1::uuid AND gc.session_id=$2::uuid AND gc.account_id=$3::uuid
  AND gc.logical_server_id=$4 AND gc.player_id=$5 AND gc.context_generation=$6
  AND gc.liveness_version=$7 AND s.liveness_version=$8
  AND gc.ended_at IS NULL AND s.revoked_at IS NULL AND a.status='ACTIVE' AND a.disabled_at IS NULL
  AND (s.absolute_expires_at IS NULL OR $9::timestamptz < s.absolute_expires_at)
  AND (s.idle_timeout_seconds IS NULL OR $9::timestamptz < s.last_activity_at + make_interval(secs => s.idle_timeout_seconds))`

// The write fence pins the session against revocation until commit. A read-only
// transaction cannot take FOR SHARE (PostgreSQL rejects row locks in READ ONLY),
// and its fixed snapshot needs no lock.
const fenceActorWriteLock = ` FOR SHARE OF gc,s,a`

func (Store) FenceActorTx(ctx context.Context, t tx.Tx, a identity.ActorContext, now time.Time) error {
	if t == nil || a.ContextID.UUID().IsZero() || now.IsZero() {
		return errors.New("invalid actor fence")
	}
	statement := fenceActorSQL
	if !readOnlyTransaction(t) {
		statement += fenceActorWriteLock
	}
	var one int
	err := t.QueryRow(ctx, statement, a.ContextID.UUID().String(), a.SessionID.UUID().String(), a.AccountID.UUID().String(), int32(a.LogicalServerID), int64(a.PlayerID), a.ContextGeneration, a.ContextLivenessVersion, a.SessionLivenessVersion, now.UTC()).Scan(&one)
	if err != nil {
		if noRows(err) {
			return errors.New("actor liveness fence rejected")
		}
		return err
	}
	return nil
}

func readOnlyTransaction(t tx.Tx) bool {
	probe, ok := t.(interface{ ReadOnly() bool })
	return ok && probe.ReadOnly()
}

func (Store) LockStoryTx(ctx context.Context, t tx.Tx, pid identity.PlayerID) (player.StoryCursor, error) {
	var out player.StoryCursor
	err := t.QueryRow(ctx, `SELECT player_id,story_id,story_state,guide_id,state_version,updated_at FROM player_story_cursors WHERE player_id=$1 FOR UPDATE`, int64(pid)).Scan((*int64)(&out.PlayerID), &out.StoryID, &out.StoryState, &out.GuideID, &out.StateVersion, &out.UpdatedAt)
	return out, err
}
func (Store) SaveStoryTx(ctx context.Context, t tx.Tx, s player.StoryCursor, old int64) error {
	tag, err := t.Exec(ctx, `UPDATE player_story_cursors SET story_id=$2,story_state=$3,guide_id=$4,state_version=$5,updated_at=$6 WHERE player_id=$1 AND state_version=$7`, int64(s.PlayerID), s.StoryID, s.StoryState, s.GuideID, s.StateVersion, s.UpdatedAt.UTC(), old)
	if err != nil {
		return err
	}
	return rowsOne(tag, "story")
}
func (Store) LockGuideReturnTx(ctx context.Context, t tx.Tx, pid identity.PlayerID) (player.GuideReturnState, error) {
	var out player.GuideReturnState
	err := t.QueryRow(ctx, `SELECT player_id,guide_return_id,guide_function_ids,state_version,updated_at FROM player_guide_return_state WHERE player_id=$1 FOR UPDATE`, int64(pid)).Scan((*int64)(&out.PlayerID), &out.GuideReturnID, &out.GuideFunctionIDs, &out.StateVersion, &out.UpdatedAt)
	return out, err
}
func (Store) SaveGuideReturnTx(ctx context.Context, t tx.Tx, g player.GuideReturnState, old int64) error {
	tag, err := t.Exec(ctx, `UPDATE player_guide_return_state SET guide_return_id=$2,guide_function_ids=$3,state_version=$4,updated_at=$5 WHERE player_id=$1 AND state_version=$6`, int64(g.PlayerID), g.GuideReturnID, g.GuideFunctionIDs, g.StateVersion, g.UpdatedAt.UTC(), old)
	if err != nil {
		return err
	}
	return rowsOne(tag, "guide return")
}
func (Store) ClearFirstEntryPendingTx(ctx context.Context, t tx.Tx, pid identity.PlayerID) error {
	_, err := t.Exec(ctx, `UPDATE players SET first_entry_pending=false,state_version=state_version+1 WHERE player_id=$1 AND first_entry_pending=true`, int64(pid))
	return err
}

func (s Store) ListStacks(ctx context.Context, pid identity.PlayerID) ([]economy.StackState, error) {
	if s.Queryer == nil {
		return nil, errors.New("nil stack queryer")
	}
	return s.ListStacksTx(ctx, s.Queryer, pid)
}

func (Store) ListStacksTx(ctx context.Context, q tx.Queryer, pid identity.PlayerID) ([]economy.StackState, error) {
	if q == nil || !pid.Valid() {
		return nil, errors.New("invalid stack list query")
	}
	var raw string
	if err := q.QueryRow(ctx, `SELECT COALESCE(jsonb_agg(jsonb_build_object('player_id',player_id,'item_id',item_id,'quantity',quantity,'state_version',state_version,'acquired_at',acquired_at,'updated_at',updated_at) ORDER BY item_id),'[]'::jsonb)::text FROM player_item_stacks WHERE player_id=$1`, int64(pid)).Scan(&raw); err != nil {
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
	for _, r := range rows {
		st := economy.StackState{PlayerID: identity.PlayerID(r.PlayerID), ItemID: r.ItemID, Quantity: r.Quantity, StateVersion: r.StateVersion, AcquiredAt: r.AcquiredAt.UTC(), UpdatedAt: r.UpdatedAt.UTC()}
		if err := st.Validate(); err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, nil
}

func (Store) ReadStackTx(ctx context.Context, q tx.Queryer, pid identity.PlayerID, itemID int64) (economy.StackState, bool, error) {
	if q == nil || !pid.Valid() || itemID <= 0 {
		return economy.StackState{}, false, errors.New("invalid stack read")
	}
	var s economy.StackState
	err := q.QueryRow(ctx, `SELECT player_id,item_id,quantity,state_version,acquired_at,updated_at FROM player_item_stacks WHERE player_id=$1 AND item_id=$2`, int64(pid), itemID).Scan((*int64)(&s.PlayerID), &s.ItemID, &s.Quantity, &s.StateVersion, &s.AcquiredAt, &s.UpdatedAt)
	if noRows(err) {
		return economy.StackState{}, false, nil
	}
	if err != nil {
		return economy.StackState{}, false, err
	}
	s.AcquiredAt, s.UpdatedAt = s.AcquiredAt.UTC(), s.UpdatedAt.UTC()
	return s, true, s.Validate()
}

func (Store) ReadScalarTx(ctx context.Context, q tx.Queryer, pid identity.PlayerID, key string) (economy.ScalarBalance, bool, error) {
	if q == nil {
		return economy.ScalarBalance{}, false, errors.New("nil scalar queryer")
	}
	var b economy.ScalarBalance
	err := q.QueryRow(ctx, `SELECT player_id,resource_key,amount,state_version,updated_at FROM player_currency_balances WHERE player_id=$1 AND resource_key=$2`, int64(pid), key).Scan((*int64)(&b.PlayerID), &b.ResourceKey, &b.Amount, &b.StateVersion, &b.UpdatedAt)
	if noRows(err) {
		return economy.ScalarBalance{}, false, nil
	}
	return b, err == nil, err
}

func (Store) ReadCanonicalDirectoryTx(ctx context.Context, q tx.Queryer, pid identity.PlayerID) (appdir.CanonicalSnapshot, error) {
	if q == nil || !pid.Valid() {
		return appdir.CanonicalSnapshot{}, errors.New("invalid canonical directory query")
	}
	var out appdir.CanonicalSnapshot
	var rawPID int64
	err := q.QueryRow(ctx, `SELECT p.player_id,p.display_name,pr.level,p.avatar_id,p.avatar_frame_id FROM player_profiles p JOIN player_progression pr USING(player_id) WHERE p.player_id=$1`, int64(pid)).Scan(&rawPID, &out.Name, &out.Level, &out.AvatarID, &out.AvatarFrameID)
	out.PlayerID = identity.PlayerID(rawPID)
	if err != nil {
		return appdir.CanonicalSnapshot{}, err
	}
	if err := out.Validate(); err != nil {
		return appdir.CanonicalSnapshot{}, err
	}
	return out, nil
}

func (Store) ReadProgressionTx(ctx context.Context, q tx.Queryer, pid identity.PlayerID) (player.Progression, error) {
	if q == nil {
		return player.Progression{}, errors.New("nil progression queryer")
	}
	var p player.Progression
	err := q.QueryRow(ctx, `SELECT player_id,level,exp,state_version,updated_at FROM player_progression WHERE player_id=$1`, int64(pid)).Scan((*int64)(&p.PlayerID), &p.Level, &p.Exp, &p.StateVersion, &p.UpdatedAt)
	return p, err
}

func (Store) ReadTemporalTx(ctx context.Context, q tx.Queryer, pid identity.PlayerID, key string) (economy.TemporalState, bool, error) {
	if q == nil {
		return economy.TemporalState{}, false, errors.New("nil temporal queryer")
	}
	var out economy.TemporalState
	err := q.QueryRow(ctx, `SELECT player_id,resource_key,stored_amount,regen_anchor_at,policy_version,COALESCE(content_revision,''),state_version,updated_at FROM player_temporal_resources WHERE player_id=$1 AND resource_key=$2`, int64(pid), key).Scan((*int64)(&out.PlayerID), &out.ResourceKey, &out.StoredAmount, &out.RegenAnchorAt, &out.PolicyVersion, &out.ContentRevision, &out.StateVersion, &out.UpdatedAt)
	if noRows(err) {
		return economy.TemporalState{}, false, nil
	}
	return out, err == nil, err
}

func (Store) ResolveLegacyTemporalPolicyTx(ctx context.Context, q tx.Queryer, key, policyVersion string) (appi5.ResourcePolicy, error) {
	if q == nil || key == "" || policyVersion == "" {
		return appi5.ResourcePolicy{}, economy.ErrUnknownResource
	}
	var regenSec, regenAmount, naturalCap int64
	var allowAbove bool
	err := q.QueryRow(ctx, `SELECT COALESCE(temporal_regen_seconds,0),COALESCE(temporal_regen_amount,0),COALESCE(temporal_natural_cap,0),temporal_allow_explicit_above_cap FROM i5_resource_registry WHERE class='TEMPORAL' AND resource_key=$1 AND policy_version=$2`, key, policyVersion).Scan(&regenSec, &regenAmount, &naturalCap, &allowAbove)
	if err != nil {
		if noRows(err) {
			return appi5.ResourcePolicy{}, economy.ErrUnknownResource
		}
		return appi5.ResourcePolicy{}, err
	}
	p := economy.TemporalPolicy{Version: policyVersion, RegenEvery: time.Duration(regenSec) * time.Second, RegenAmount: regenAmount, NaturalCap: naturalCap, AllowExplicitGrantAboveNaturalCap: allowAbove}
	if err := p.Validate(); err != nil {
		return appi5.ResourcePolicy{}, err
	}
	return appi5.ResourcePolicy{Kind: grant.Temporal, Temporal: &p, PolicyVersion: policyVersion}, nil
}

func (Store) LockEconomyOwnerTx(ctx context.Context, t tx.Tx, pid identity.PlayerID) error {
	var one int
	err := t.QueryRow(ctx, `SELECT 1 FROM player_economy_owners WHERE player_id=$1 FOR UPDATE`, int64(pid)).Scan(&one)
	if noRows(err) {
		return errors.New("typed-economy owner root missing")
	}
	return err
}

func (Store) LockMailNamespaceCounterTx(ctx context.Context, t tx.Tx, pid identity.PlayerID, ns mail.Namespace) error {
	// Prepare a stable allocator row before any Grant mutation. Creating the
	// row with next_wire_id=1 allocates no mail id; AllocateMailWireIDTx will
	// advance it and return 1 on the first actual mail creation. The unique
	// (recipient,namespace) key serializes concurrent first preparation.
	if _, err := t.Exec(ctx, `INSERT INTO mail_namespace_counters(recipient_player_id,namespace,next_wire_id,state_version) VALUES($1,$2,1,1) ON CONFLICT(recipient_player_id,namespace) DO NOTHING`, int64(pid), ns.String()); err != nil {
		return err
	}
	var next int64
	err := t.QueryRow(ctx, `SELECT next_wire_id FROM mail_namespace_counters WHERE recipient_player_id=$1 AND namespace=$2 FOR UPDATE`, int64(pid), ns.String()).Scan(&next)
	return err
}

func (Store) LockScalarTx(ctx context.Context, t tx.Tx, pid identity.PlayerID, key string, now time.Time) (economy.ScalarBalance, bool, error) {
	var b economy.ScalarBalance
	err := t.QueryRow(ctx, `SELECT player_id,resource_key,amount,state_version,updated_at FROM player_currency_balances WHERE player_id=$1 AND resource_key=$2 FOR UPDATE`, int64(pid), key).Scan((*int64)(&b.PlayerID), &b.ResourceKey, &b.Amount, &b.StateVersion, &b.UpdatedAt)
	if noRows(err) {
		return economy.ScalarBalance{}, false, nil
	}
	return b, err == nil, err
}
func (Store) SaveScalarTx(ctx context.Context, t tx.Tx, b economy.ScalarBalance, exists bool) error {
	return saveScalarTx(ctx, t, b, exists, true)
}

// SaveScalarNonQualifyingTx changes a scalar balance without a spend or gain
// ledger fact. An auction escrow reservation and its refund move crystal that
// is neither qualifying spend nor earned income (D08).
func (Store) SaveScalarNonQualifyingTx(ctx context.Context, t tx.Tx, b economy.ScalarBalance, exists bool) error {
	return saveScalarTx(ctx, t, b, exists, false)
}

func saveScalarTx(ctx context.Context, t tx.Tx, b economy.ScalarBalance, exists, recordLedger bool) error {
	if !exists {
		tag, err := t.Exec(ctx, `INSERT INTO player_currency_balances(player_id,resource_key,amount,state_version,updated_at) VALUES($1,$2,$3,$4,$5)`, int64(b.PlayerID), b.ResourceKey, b.Amount, b.StateVersion, b.UpdatedAt.UTC())
		if err != nil {
			return err
		}
		if err := rowsOne(tag, "scalar insert"); err != nil {
			return err
		}
		if recordLedger {
			if err := appendGainTx(ctx, t, b.PlayerID, scalarGainResource(b.ResourceKey), b.UpdatedAt, b.Amount, b.StateVersion); err != nil {
				return err
			}
		}
		changes.Balance(ctx, b.ResourceKey, b.Amount)
		return nil
	}
	var before int64
	err := t.QueryRow(ctx, `UPDATE player_currency_balances c SET amount=$3,state_version=$4,updated_at=$5
		FROM (SELECT amount FROM player_currency_balances WHERE player_id=$1 AND resource_key=$2) o
		WHERE c.player_id=$1 AND c.resource_key=$2 AND c.state_version=$6 RETURNING o.amount`, int64(b.PlayerID), b.ResourceKey, b.Amount, b.StateVersion, b.UpdatedAt.UTC(), b.StateVersion-1).Scan(&before)
	if noRows(err) {
		return fmt.Errorf("scalar update optimistic write affected 0 rows")
	}
	if err != nil {
		return err
	}
	if recordLedger && b.ResourceKey == crystalKey && before > b.Amount {
		if _, err := t.Exec(ctx, `INSERT INTO player_crystal_spend_days(player_id,game_day,spent) VALUES($1,$2,$3)
			ON CONFLICT(player_id,game_day) DO UPDATE SET spent=player_crystal_spend_days.spent+excluded.spent`, int64(b.PlayerID), modes.Day(b.UpdatedAt), before-b.Amount); err != nil {
			return err
		}
	}
	if recordLedger && before > b.Amount {
		if err := appendSpendTx(ctx, t, b.PlayerID, scalarSpendResource(b.ResourceKey), b.UpdatedAt, before-b.Amount, b.StateVersion); err != nil {
			return err
		}
	}
	if recordLedger && b.Amount > before {
		if err := appendGainTx(ctx, t, b.PlayerID, scalarGainResource(b.ResourceKey), b.UpdatedAt, b.Amount-before, b.StateVersion); err != nil {
			return err
		}
	}
	changes.Balance(ctx, b.ResourceKey, b.Amount)
	return nil
}

const crystalKey = "crystal"

func scalarSpendResource(key string) string { return "scalar:" + key }

func itemSpendResource(itemID int64) string { return "item:" + strconv.FormatInt(itemID, 10) }

func temporalSpendResource(key string) string { return "temporal:" + key }

// AppendTemporalSpendTx records one positive temporal debit in the spend ledger.
func (Store) AppendTemporalSpendTx(ctx context.Context, t tx.Tx, pid identity.PlayerID, key string, at time.Time, amount, stateVersion int64) error {
	return appendSpendTx(ctx, t, pid, temporalSpendResource(key), at, amount, stateVersion)
}

// appendSpendTx records one positive decrease in the spend ledger. The ledger
// version is monotonic per (player, resource), not the balance version: an item
// row restarts at version 1 after a full delete, so the balance version repeats.
func appendSpendTx(ctx context.Context, t tx.Tx, pid identity.PlayerID, resource string, at time.Time, amount, stateVersion int64) error {
	if amount <= 0 {
		return nil
	}
	_, err := t.Exec(ctx, `INSERT INTO player_spend_events(player_id,resource,at,amount,state_version)
		VALUES($1,$2,$3,$4,GREATEST($5,(SELECT COALESCE(MAX(state_version),0)+1 FROM player_spend_events WHERE player_id=$1 AND resource=$2)))`,
		int64(pid), resource, at.UTC(), amount, stateVersion)
	return err
}

func (Store) AppendGuildActivityDayTx(ctx context.Context, t tx.Tx, pid identity.PlayerID, at time.Time, amount int64) error {
	_, err := t.Exec(ctx, `INSERT INTO player_guild_activity_days(player_id,game_day,amount) VALUES($1,$2,$3)
		ON CONFLICT(player_id,game_day) DO UPDATE SET amount=player_guild_activity_days.amount+excluded.amount`, int64(pid), modes.Day(at), amount)
	return err
}

// CrystalSpentOnDayTx is the crystal total spent on a game day (I9_MODE_FOUNDATION_V1 MF4), read by daily missions 126/127.
func (Store) CrystalSpentOnDayTx(ctx context.Context, t tx.Queryer, pid identity.PlayerID, day int64) (int64, error) {
	var spent int64
	err := t.QueryRow(ctx, `SELECT spent FROM player_crystal_spend_days WHERE player_id=$1 AND game_day=$2`, int64(pid), day).Scan(&spent)
	if noRows(err) {
		return 0, nil
	}
	return spent, err
}

// SpendWindowTx sums one player's decreases of one resource in [from, to). It is
// a lock-free indexed read; an empty or inverted window is zero.
func (Store) SpendWindowTx(ctx context.Context, q tx.Queryer, pid identity.PlayerID, resource string, from, to time.Time) (int64, error) {
	if q == nil || !pid.Valid() || resource == "" {
		return 0, errors.New("invalid spend window query")
	}
	if !to.After(from) {
		return 0, nil
	}
	var spent int64
	err := q.QueryRow(ctx, `SELECT COALESCE(SUM(amount),0) FROM player_spend_events WHERE player_id=$1 AND resource=$2 AND at>=$3 AND at<$4`, int64(pid), resource, from.UTC(), to.UTC()).Scan(&spent)
	return spent, err
}

func scalarGainResource(key string) string { return "scalar:" + key }

func itemGainResource(itemID int64) string { return "item:" + strconv.FormatInt(itemID, 10) }

func temporalGainResource(key string) string { return "temporal:" + key }

// AppendTemporalGainTx records one explicit positive temporal grant in the gain
// ledger. Passive regeneration never comes through here.
func (Store) AppendTemporalGainTx(ctx context.Context, t tx.Tx, pid identity.PlayerID, key string, at time.Time, amount, stateVersion int64) error {
	return appendGainTx(ctx, t, pid, temporalGainResource(key), at, amount, stateVersion)
}

// appendGainTx records one positive economy increase in the gain ledger. The
// ledger version is monotonic per (player, resource) for the same reason as the
// spend ledger: an item row restarts at version 1 after a full delete.
func appendGainTx(ctx context.Context, t tx.Tx, pid identity.PlayerID, resource string, at time.Time, amount, stateVersion int64) error {
	if amount <= 0 {
		return nil
	}
	_, err := t.Exec(ctx, `INSERT INTO player_gain_events(player_id,resource,at,amount,state_version)
		VALUES($1,$2,$3,$4,GREATEST($5,(SELECT COALESCE(MAX(state_version),0)+1 FROM player_gain_events WHERE player_id=$1 AND resource=$2)))`,
		int64(pid), resource, at.UTC(), amount, stateVersion)
	return err
}

// GainWindowTx sums one player's increases of one resource in [from, to). It is
// a lock-free indexed read; an empty or inverted window is zero.
func (Store) GainWindowTx(ctx context.Context, q tx.Queryer, pid identity.PlayerID, resource string, from, to time.Time) (int64, error) {
	if q == nil || !pid.Valid() || resource == "" {
		return 0, errors.New("invalid gain window query")
	}
	if !to.After(from) {
		return 0, nil
	}
	var gained int64
	err := q.QueryRow(ctx, `SELECT COALESCE(SUM(amount),0) FROM player_gain_events WHERE player_id=$1 AND resource=$2 AND at>=$3 AND at<$4`, int64(pid), resource, from.UTC(), to.UTC()).Scan(&gained)
	return gained, err
}

// GainResourcesWindowTx sums one player's increases across a set of resources in
// [from, to). An empty set or an inverted window is zero.
func (Store) GainResourcesWindowTx(ctx context.Context, q tx.Queryer, pid identity.PlayerID, resources []string, from, to time.Time) (int64, error) {
	if q == nil || !pid.Valid() {
		return 0, errors.New("invalid gain window query")
	}
	if len(resources) == 0 || !to.After(from) {
		return 0, nil
	}
	var gained int64
	err := q.QueryRow(ctx, `SELECT COALESCE(SUM(amount),0) FROM player_gain_events WHERE player_id=$1 AND resource = ANY($2) AND at>=$3 AND at<$4`, int64(pid), resources, from.UTC(), to.UTC()).Scan(&gained)
	return gained, err
}

func (Store) LockTemporalTx(ctx context.Context, t tx.Tx, pid identity.PlayerID, key string) (economy.TemporalState, bool, error) {
	var s economy.TemporalState
	err := t.QueryRow(ctx, `SELECT player_id,resource_key,stored_amount,regen_anchor_at,policy_version,COALESCE(content_revision,''),state_version,updated_at FROM player_temporal_resources WHERE player_id=$1 AND resource_key=$2 FOR UPDATE`, int64(pid), key).Scan((*int64)(&s.PlayerID), &s.ResourceKey, &s.StoredAmount, &s.RegenAnchorAt, &s.PolicyVersion, &s.ContentRevision, &s.StateVersion, &s.UpdatedAt)
	if noRows(err) {
		return economy.TemporalState{}, false, nil
	}
	return s, err == nil, err
}
func (Store) SaveTemporalTx(ctx context.Context, t tx.Tx, s economy.TemporalState) error {
	var anchor any
	if s.RegenAnchorAt != nil {
		anchor = s.RegenAnchorAt.UTC()
	}
	tag, err := t.Exec(ctx, `UPDATE player_temporal_resources SET stored_amount=$3,regen_anchor_at=$4,policy_version=$5,state_version=$6,updated_at=$7,content_revision=NULLIF($9,'') WHERE player_id=$1 AND resource_key=$2 AND state_version=$8`, int64(s.PlayerID), s.ResourceKey, s.StoredAmount, anchor, s.PolicyVersion, s.StateVersion, s.UpdatedAt.UTC(), s.StateVersion-1, s.ContentRevision)
	if err != nil {
		return err
	}
	if err := rowsOne(tag, "temporal update"); err != nil {
		return err
	}
	// Work Place has its own sp_info/client model, not a global ECONOMY field.
	if s.ResourceKey != appi5.WorkplaceSPKey {
		changes.Balance(ctx, s.ResourceKey, s.StoredAmount)
	}
	return nil
}

// StaleTemporalPlayersPageTx returns one ascending player_id page above after, for players holding an immutable temporal
// row pinned to a revision other than target (D98).
func (Store) StaleTemporalPlayersPageTx(ctx context.Context, q tx.Queryer, target string, after identity.PlayerID, limit int) ([]identity.PlayerID, error) {
	if q == nil || limit <= 0 {
		return nil, errors.New("invalid stale temporal page")
	}
	var ids []int64
	if err := q.QueryRow(ctx, `SELECT COALESCE(array_agg(player_id ORDER BY player_id),'{}') FROM (
SELECT DISTINCT player_id FROM player_temporal_resources
WHERE content_revision IS NOT NULL AND content_revision<>$1 AND player_id>$2
ORDER BY player_id LIMIT $3) stale`, target, int64(after), limit).Scan(&ids); err != nil {
		return nil, err
	}
	out := make([]identity.PlayerID, 0, len(ids))
	for _, id := range ids {
		out = append(out, identity.PlayerID(id))
	}
	return out, nil
}
func (Store) RebindTemporalTx(ctx context.Context, t tx.Tx, s economy.TemporalState, expectedVersion int64) error {
	if s.ContentRevision == "" || s.PolicyVersion == "" || s.StateVersion != expectedVersion+1 {
		return errors.New("invalid temporal rebind state")
	}
	var anchor any
	if s.RegenAnchorAt != nil {
		anchor = s.RegenAnchorAt.UTC()
	}
	tag, err := t.Exec(ctx, `UPDATE player_temporal_resources
SET stored_amount=$3,regen_anchor_at=$4,policy_version=$5,content_revision=$6,state_version=$7,updated_at=$8
WHERE player_id=$1 AND resource_key=$2 AND state_version=$9 AND content_revision IS NULL`,
		int64(s.PlayerID), s.ResourceKey, s.StoredAmount, anchor, s.PolicyVersion, s.ContentRevision, s.StateVersion, s.UpdatedAt.UTC(), expectedVersion)
	if err != nil {
		return err
	}
	return rowsOne(tag, "temporal legacy rebind")
}

func (Store) LockStackTx(ctx context.Context, t tx.Tx, pid identity.PlayerID, item int64, now time.Time) (economy.StackState, bool, error) {
	var s economy.StackState
	err := t.QueryRow(ctx, `SELECT player_id,item_id,quantity,state_version,acquired_at,updated_at FROM player_item_stacks WHERE player_id=$1 AND item_id=$2 FOR UPDATE`, int64(pid), item).Scan((*int64)(&s.PlayerID), &s.ItemID, &s.Quantity, &s.StateVersion, &s.AcquiredAt, &s.UpdatedAt)
	if noRows(err) {
		return economy.StackState{}, false, nil
	}
	return s, err == nil, err
}
func (store Store) SaveStackTx(ctx context.Context, t tx.Tx, s economy.StackState, exists bool) error {
	if err := store.requireRetainedStackTx(ctx, t, s.PlayerID, s.ItemID, s.Quantity); err != nil {
		return err
	}
	if err := s.Validate(); err != nil {
		return err
	}
	if s.Quantity == 0 {
		if !exists {
			return nil // An absent zero balance must not manufacture a row.
		}
		var before int64
		err := t.QueryRow(ctx, `DELETE FROM player_item_stacks WHERE player_id=$1 AND item_id=$2 AND state_version=$3 RETURNING quantity`, int64(s.PlayerID), s.ItemID, s.StateVersion-1).Scan(&before)
		if noRows(err) {
			return fmt.Errorf("stack delete optimistic write affected 0 rows")
		}
		if err != nil {
			return err
		}
		return appendSpendTx(ctx, t, s.PlayerID, itemSpendResource(s.ItemID), s.UpdatedAt, before, s.StateVersion)
	}
	if !exists {
		tag, err := t.Exec(ctx, `INSERT INTO player_item_stacks(player_id,item_id,quantity,state_version,acquired_at,updated_at) VALUES($1,$2,$3,$4,$5,$6)`, int64(s.PlayerID), s.ItemID, s.Quantity, s.StateVersion, s.AcquiredAt.UTC(), s.UpdatedAt.UTC())
		if err != nil {
			return err
		}
		if err := rowsOne(tag, "stack insert"); err != nil {
			return err
		}
		return appendGainTx(ctx, t, s.PlayerID, itemGainResource(s.ItemID), s.UpdatedAt, s.Quantity, s.StateVersion)
	}
	var before int64
	err := t.QueryRow(ctx, `UPDATE player_item_stacks c SET quantity=$3,state_version=$4,updated_at=$5
		FROM (SELECT quantity FROM player_item_stacks WHERE player_id=$1 AND item_id=$2) o
		WHERE c.player_id=$1 AND c.item_id=$2 AND c.state_version=$6 RETURNING o.quantity`, int64(s.PlayerID), s.ItemID, s.Quantity, s.StateVersion, s.UpdatedAt.UTC(), s.StateVersion-1).Scan(&before)
	if noRows(err) {
		return fmt.Errorf("stack update optimistic write affected 0 rows")
	}
	if err != nil {
		return err
	}
	if before > s.Quantity {
		return appendSpendTx(ctx, t, s.PlayerID, itemSpendResource(s.ItemID), s.UpdatedAt, before-s.Quantity, s.StateVersion)
	}
	if s.Quantity > before {
		return appendGainTx(ctx, t, s.PlayerID, itemGainResource(s.ItemID), s.UpdatedAt, s.Quantity-before, s.StateVersion)
	}
	return nil
}

func (store Store) DeleteStackTx(ctx context.Context, t tx.Tx, s economy.StackState) error {
	if err := store.requireRetainedStackTx(ctx, t, s.PlayerID, s.ItemID, 0); err != nil {
		return err
	}
	var before int64
	err := t.QueryRow(ctx, `DELETE FROM player_item_stacks WHERE player_id=$1 AND item_id=$2 AND state_version=$3 RETURNING quantity`, int64(s.PlayerID), s.ItemID, s.StateVersion-1).Scan(&before)
	if noRows(err) {
		return fmt.Errorf("stack delete optimistic write affected 0 rows")
	}
	if err != nil {
		return err
	}
	return appendSpendTx(ctx, t, s.PlayerID, itemSpendResource(s.ItemID), s.UpdatedAt, before, s.StateVersion)
}

func (Store) LockProgressionTx(ctx context.Context, t tx.Tx, pid identity.PlayerID) (player.Progression, error) {
	var p player.Progression
	err := t.QueryRow(ctx, `SELECT player_id,level,exp,state_version,updated_at FROM player_progression WHERE player_id=$1 FOR UPDATE`, int64(pid)).Scan((*int64)(&p.PlayerID), &p.Level, &p.Exp, &p.StateVersion, &p.UpdatedAt)
	return p, err
}
func (Store) SaveProgressionTx(ctx context.Context, t tx.Tx, p player.Progression, old int64) error {
	tag, err := t.Exec(ctx, `UPDATE player_progression SET level=$2,exp=$3,state_version=$4,updated_at=$5 WHERE player_id=$1 AND state_version=$6`, int64(p.PlayerID), p.Level, p.Exp, p.StateVersion, p.UpdatedAt.UTC(), old)
	if err != nil {
		return err
	}
	if err := rowsOne(tag, "progression"); err != nil {
		return err
	}
	changes.Balance(ctx, "exp", p.Exp)
	changes.Balance(ctx, "lev", p.Level)
	return nil
}

func (Store) LockFunctionStateTx(ctx context.Context, t tx.Tx, pid identity.PlayerID) (int64, error) {
	var version int64
	err := t.QueryRow(ctx, `SELECT state_version FROM player_function_state_owners WHERE player_id=$1 FOR UPDATE`, int64(pid)).Scan(&version)
	return version, err
}

func (Store) InsertFunctionEligibilityTx(ctx context.Context, t tx.Tx, e player.FunctionEligibility) (bool, error) {
	if err := e.Validate(); err != nil {
		return false, err
	}
	tag, err := t.Exec(ctx, `INSERT INTO player_function_eligibility(player_id,function_id,content_revision,source_fact_key,eligible_at) VALUES($1,$2,$3,$4,$5) ON CONFLICT(player_id,function_id) DO NOTHING`, int64(e.PlayerID), e.FunctionID, e.ContentRevision, e.SourceFactKey, e.EligibleAt.UTC())
	if err != nil {
		return false, err
	}
	n := tag.RowsAffected()
	if n < 0 || n > 1 {
		return false, fmt.Errorf("function eligibility insert affected %d rows", n)
	}
	return n == 1, nil
}

func (Store) InsertFunctionUnlockTx(ctx context.Context, t tx.Tx, u player.FunctionUnlock) (bool, error) {
	if err := u.Validate(); err != nil {
		return false, err
	}
	var acknowledgedAt any = u.OpenedAt.UTC()
	if _, pending := player.FunctionAnnouncementAcknowledgement(u.FunctionID); pending {
		acknowledgedAt = nil
	}
	tag, err := t.Exec(ctx, `INSERT INTO player_function_unlocks(player_id,function_id,opened_at,source_fact_key,state_version,acknowledged_at) VALUES($1,$2,$3,$4,1,$5) ON CONFLICT(player_id,function_id) DO NOTHING`, int64(u.PlayerID), u.FunctionID, u.OpenedAt.UTC(), u.SourceFactKey, acknowledgedAt)
	if err != nil {
		return false, err
	}
	n := tag.RowsAffected()
	if n < 0 || n > 1 {
		return false, fmt.Errorf("function unlock insert affected %d rows", n)
	}
	if n == 1 {
		changes.FunctionOpened(ctx, u.FunctionID)
	}
	return n == 1, nil
}

// AcknowledgeFunctionAnnouncementTx clears the pending announcement of a
// function the client has now seen; an already acknowledged row is untouched.
func (Store) AcknowledgeFunctionAnnouncementTx(ctx context.Context, t tx.Tx, pid identity.PlayerID, functionID int64, now time.Time) error {
	if t == nil || !pid.Valid() || functionID <= 0 || now.IsZero() {
		return errors.New("invalid function acknowledgement")
	}
	_, err := t.Exec(ctx, `UPDATE player_function_unlocks SET acknowledged_at=$3 WHERE player_id=$1 AND function_id=$2 AND acknowledged_at IS NULL`, int64(pid), functionID, now.UTC())
	return err
}

// PendingFunctionAnnouncementIDs lists the announcements the client can still
// acknowledge and has not acknowledged, in ascending function order. Rows of
// functions without an acknowledgement cursor, or already passed by the saved
// story cursor, are not replayed.
func (s Store) PendingFunctionAnnouncementIDs(ctx context.Context, pid identity.PlayerID) ([]int64, error) {
	if s.Queryer == nil || !pid.Valid() {
		return nil, errors.New("invalid function announcement query")
	}
	var raw string
	var savedGuideID int64
	if err := s.Queryer.QueryRow(ctx, `SELECT COALESCE(jsonb_agg(function_id ORDER BY function_id),'[]'::jsonb)::text,
		COALESCE((SELECT guide_id FROM player_story_cursors WHERE player_id=$1),0)
		FROM player_function_unlocks WHERE player_id=$1 AND acknowledged_at IS NULL`, int64(pid)).Scan(&raw, &savedGuideID); err != nil {
		return nil, err
	}
	var ids []int64
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return nil, err
	}
	return player.ReplayableFunctionAnnouncements(ids, savedGuideID), nil
}

func (Store) AdvanceFunctionStateTx(ctx context.Context, t tx.Tx, pid identity.PlayerID, expected int64, now time.Time) error {
	if expected <= 0 || now.IsZero() {
		return errors.New("invalid function state advance")
	}
	tag, err := t.Exec(ctx, `UPDATE player_function_state_owners SET state_version=state_version+1,updated_at=$3 WHERE player_id=$1 AND state_version=$2`, int64(pid), expected, now.UTC())
	if err != nil {
		return err
	}
	return rowsOne(tag, "function state")
}

func (Store) AllocateMailWireIDTx(ctx context.Context, t tx.Tx, pid identity.PlayerID, ns mail.Namespace) (int64, error) {
	var id int64
	err := t.QueryRow(ctx, `INSERT INTO mail_namespace_counters(recipient_player_id,namespace,next_wire_id,state_version) VALUES($1,$2,2,1) ON CONFLICT(recipient_player_id,namespace) DO UPDATE SET next_wire_id=mail_namespace_counters.next_wire_id+1,state_version=mail_namespace_counters.state_version+1 RETURNING next_wire_id-1`, int64(pid), ns.String()).Scan(&id)
	return id, err
}

// MailTuningTx reads the operator overlay; found=false keeps the built-in durations.
func (Store) MailTuningTx(c context.Context, q tx.Queryer) (mail.Tuning, bool, error) {
	var raw string
	var version int16
	err := q.QueryRow(c, `SELECT payload::text,payload_version FROM mail_tuning`).Scan(&raw, &version)
	if errors.Is(err, kernelstore.ErrNoRows) {
		return mail.Tuning{}, false, nil
	}
	if err != nil {
		return mail.Tuning{}, false, err
	}
	var tuning mail.Tuning
	err = payload.Decode("mail_tuning", version, []byte(raw), &tuning)
	return tuning, true, err
}

// StampOverflowMailExpiryTx bounds one login's backlog so a large mailbox cannot
// hold the MID1 transaction; later logins stamp the remainder.
func (Store) StampOverflowMailExpiryTx(ctx context.Context, t tx.Tx, pid identity.PlayerID, expires time.Time) (int64, error) {
	tag, err := t.Exec(ctx, `UPDATE mail_records SET expires_at=$2,state_version=state_version+1
		WHERE mail_uuid IN (SELECT mail_uuid FROM mail_records
			WHERE recipient_player_id=$1 AND source_kind='GRANT_OVERFLOW' AND claimed_at IS NULL AND expires_at IS NULL
			ORDER BY created_at LIMIT 100)`, int64(pid), expires.UTC())
	if err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}
func (Store) InsertMailTx(ctx context.Context, t tx.Tx, r mail.Record) error {
	if err := r.Validate(); err != nil {
		return err
	}
	var expires any
	if r.ExpiresAt != nil {
		expires = r.ExpiresAt.UTC()
	}
	var afterRead any
	if r.ExpireAfterReadSeconds != nil {
		afterRead = *r.ExpireAfterReadSeconds
	}
	tag, err := t.Exec(ctx, `INSERT INTO mail_records(mail_uuid,recipient_player_id,namespace,wire_id,source_kind,source_key,category,title,sender,body,created_at,expires_at,expire_after_read_seconds,read_at,shown,claimed_at,platform_eligibility,compatibility_policy_version,state_version) VALUES($1::uuid,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13,NULL,$14,NULL,$15,$16,$17)`, r.MailUUID.String(), int64(r.Recipient), r.Address.Namespace.String(), r.Address.WireID, r.SourceKind, r.SourceKey, r.Category, r.Title, r.Sender, r.Body, r.CreatedAt.UTC(), expires, afterRead, r.Shown, r.Platform.String(), r.CompatibilityPolicyVersion, r.StateVersion)
	if err != nil {
		return err
	}
	if err = rowsOne(tag, "mail insert"); err != nil {
		return err
	}
	for _, a := range r.Attachments {
		meta, version, err := payload.Encode(a.Line.Metadata)
		if err != nil {
			return err
		}
		var key any
		if a.Line.ResourceKey != "" {
			key = a.Line.ResourceKey
		}
		var item any
		if a.Line.ItemID > 0 {
			item = a.Line.ItemID
		}
		tag, err = t.Exec(ctx, `INSERT INTO mail_attachments(mail_uuid,ordinal,grant_line_kind,resource_key,item_id,amount,metadata,payload_version) VALUES($1::uuid,$2,$3,$4,$5,$6,$7::jsonb,$8)`, r.MailUUID.String(), a.Ordinal, string(a.Line.Kind), key, item, a.Line.Amount, string(meta), version)
		if err != nil {
			return err
		}
		if err = rowsOne(tag, "mail attachment"); err != nil {
			return err
		}
	}
	return nil
}

const mailListJSON = `
WITH active AS (
 SELECT * FROM mail_records WHERE recipient_player_id=$1 AND shown AND (expires_at IS NULL OR expires_at>$2)
), page AS (
 SELECT * FROM active ORDER BY created_at DESC,namespace,wire_id DESC LIMIT $3
)
SELECT COALESCE((SELECT jsonb_agg(jsonb_build_object(
 'mail_uuid',p.mail_uuid::text,'recipient',p.recipient_player_id,'namespace',p.namespace,'wire_id',p.wire_id,
 'source_kind',p.source_kind,'source_key',p.source_key,'category',p.category,'title',p.title,'sender',p.sender,'body',p.body,
 'created_at',p.created_at,'expires_at',p.expires_at,'read_at',p.read_at,'shown',p.shown,'claimed_at',p.claimed_at,
 'platform',p.platform_eligibility,'policy',p.compatibility_policy_version,'state_version',p.state_version,
 'attachments',COALESCE((SELECT jsonb_agg(jsonb_build_object('ordinal',a.ordinal,'kind',a.grant_line_kind,'resource_key',a.resource_key,'item_id',a.item_id,'amount',a.amount,'metadata',a.metadata,'payload_version',a.payload_version) ORDER BY a.ordinal) FROM mail_attachments a WHERE a.mail_uuid=p.mail_uuid),'[]'::jsonb)
 ) ORDER BY p.created_at DESC,p.namespace,p.wire_id DESC)::text FROM page p),'[]'),
 (SELECT count(*) FROM active), (SELECT count(*) FROM active WHERE read_at IS NULL)`

func (s Store) ListMail(ctx context.Context, pid identity.PlayerID, now time.Time, limit int) ([]mail.Record, int64, int64, error) {
	if s.Queryer == nil {
		return nil, 0, 0, errors.New("nil I5 queryer")
	}
	return s.ListMailTx(ctx, s.Queryer, pid, now, limit)
}
func (Store) ListMailTx(ctx context.Context, q tx.Queryer, pid identity.PlayerID, now time.Time, limit int) ([]mail.Record, int64, int64, error) {
	var raw string
	var total, fresh int64
	if err := q.QueryRow(ctx, mailListJSON, int64(pid), now.UTC(), limit).Scan(&raw, &total, &fresh); err != nil {
		return nil, 0, 0, err
	}
	r, err := decodeMailRows([]byte(raw))
	return r, total, fresh, err
}

func (Store) LockMailTx(ctx context.Context, t tx.Tx, pid identity.PlayerID, addr mail.Address) (mail.Record, error) {
	var uuid, ns, sourceKind, sourceKey, title, sender, body, platform, policy string
	var rec, wire, category, version int64
	var created time.Time
	var expires, read, claimed *time.Time
	var afterRead *int64
	var shown bool
	err := t.QueryRow(ctx, `SELECT mail_uuid::text,recipient_player_id,namespace,wire_id,source_kind,source_key,category,title,sender,body,created_at,expires_at,expire_after_read_seconds,read_at,shown,claimed_at,platform_eligibility,compatibility_policy_version,state_version FROM mail_records WHERE recipient_player_id=$1 AND namespace=$2 AND wire_id=$3 FOR UPDATE`, int64(pid), addr.Namespace.String(), addr.WireID).Scan(&uuid, &rec, &ns, &wire, &sourceKind, &sourceKey, &category, &title, &sender, &body, &created, &expires, &afterRead, &read, &shown, &claimed, &platform, &policy, &version)
	if err != nil {
		if noRows(err) {
			return mail.Record{}, appi5.ErrMailNotFound
		}
		return mail.Record{}, err
	}
	var ar string
	if err := t.QueryRow(ctx, `SELECT COALESCE(jsonb_agg(jsonb_build_object('ordinal',ordinal,'kind',grant_line_kind,'resource_key',resource_key,'item_id',item_id,'amount',amount,'metadata',metadata,'payload_version',payload_version) ORDER BY ordinal),'[]'::jsonb)::text FROM mail_attachments WHERE mail_uuid=$1::uuid`, uuid).Scan(&ar); err != nil {
		return mail.Record{}, err
	}
	u, err := ids.ParseUUID(uuid)
	if err != nil {
		return mail.Record{}, err
	}
	n, err := namespace(ns)
	if err != nil {
		return mail.Record{}, err
	}
	p, err := platformValue(platform)
	if err != nil {
		return mail.Record{}, err
	}
	atts, err := decodeAttachments([]byte(ar))
	if err != nil {
		return mail.Record{}, err
	}
	return mail.Record{MailUUID: u, Recipient: identity.PlayerID(rec), Address: mail.Address{Namespace: n, WireID: wire}, SourceKind: sourceKind, SourceKey: sourceKey, Category: category, Title: title, Sender: sender, Body: body, CreatedAt: created.UTC(), ExpiresAt: utcPtr(expires), ExpireAfterReadSeconds: afterRead, ReadAt: utcPtr(read), Shown: shown, ClaimedAt: utcPtr(claimed), Platform: p, CompatibilityPolicyVersion: policy, StateVersion: version, Attachments: atts}, nil
}
func (Store) SaveMailStateTx(ctx context.Context, t tx.Tx, r mail.Record, old int64) error {
	tag, err := t.Exec(ctx, `UPDATE mail_records SET expires_at=$2,read_at=$3,shown=$4,claimed_at=$5,state_version=$6 WHERE mail_uuid=$1::uuid AND state_version=$7`, r.MailUUID.String(), r.ExpiresAt, r.ReadAt, r.Shown, r.ClaimedAt, r.StateVersion, old)
	if err != nil {
		return err
	}
	return rowsOne(tag, "mail state")
}

func (s Store) ListObjectives(ctx context.Context, pid identity.PlayerID, family objective.StockFamily, now time.Time) ([]objective.Instance, []appi5.ObjectiveDefinition, error) {
	if s.Queryer == nil {
		return nil, nil, errors.New("nil I5 queryer")
	}
	_ = family // Content-revision rows are family-resolved by the content owner.
	_ = now
	var raw string
	q := `SELECT COALESCE(jsonb_agg(jsonb_build_object(
'player_id',i.player_id,'program_id',i.program_id,'objective_id',i.objective_id,'generation_id',i.generation_id,
'definition_revision',i.definition_revision,'content_revision',COALESCE(i.content_revision,''),'legacy_definition',(i.content_revision IS NULL),
'progress',i.progress,'completed_at',i.completed_at,'claim_state',i.claim_state,'claimed_at',i.claimed_at,'state_version',i.state_version,
'family',COALESCE(d.stock_family,0),'strategy',COALESCE(d.strategy,''),'fact',COALESCE(d.accepted_fact_kind,''),'target',COALESCE(d.target,0),
'reward_plan',COALESCE(d.reward_plan,'{}'::jsonb),'huoyue',COALESCE(d.huoyue,0)) ORDER BY i.objective_id,i.generation_id),'[]'::jsonb)::text
FROM player_mission_instances i
LEFT JOIN objective_definitions d ON i.content_revision IS NULL AND d.program_id=i.program_id AND d.objective_id=i.objective_id AND d.definition_revision=i.definition_revision
WHERE i.player_id=$1`
	if err := s.Queryer.QueryRow(ctx, q, int64(pid)).Scan(&raw); err != nil {
		return nil, nil, err
	}
	return decodeObjectiveRows([]byte(raw))
}

// LockOpenObjectivesTx locks the player's incomplete, unclaimed objective rows for the fact port (I9_MODE_FOUNDATION_V1 MF3).
func (Store) LockOpenObjectivesTx(ctx context.Context, t tx.Tx, pid identity.PlayerID) ([]objective.Instance, []appi5.ObjectiveDefinition, error) {
	var raw string
	q := `WITH locked AS MATERIALIZED (
 SELECT i.* FROM player_mission_instances i
 WHERE i.player_id=$1 AND i.claim_state='UNCLAIMED' AND i.completed_at IS NULL
 ORDER BY i.objective_id,i.generation_id
 FOR UPDATE OF i
)
SELECT COALESCE(jsonb_agg(jsonb_build_object(
'player_id',i.player_id,'program_id',i.program_id,'objective_id',i.objective_id,'generation_id',i.generation_id,
'definition_revision',i.definition_revision,'content_revision',COALESCE(i.content_revision,''),'legacy_definition',(i.content_revision IS NULL),
'progress',i.progress,'completed_at',i.completed_at,'claim_state',i.claim_state,'claimed_at',i.claimed_at,'state_version',i.state_version,
'family',COALESCE(d.stock_family,0),'strategy',COALESCE(d.strategy,''),'fact',COALESCE(d.accepted_fact_kind,''),'target',COALESCE(d.target,0),
'reward_plan',COALESCE(d.reward_plan,'{}'::jsonb),'huoyue',COALESCE(d.huoyue,0)) ORDER BY i.objective_id,i.generation_id),'[]'::jsonb)::text
FROM locked i
LEFT JOIN objective_definitions d ON i.content_revision IS NULL AND d.program_id=i.program_id AND d.objective_id=i.objective_id AND d.definition_revision=i.definition_revision`
	if err := t.QueryRow(ctx, q, int64(pid)).Scan(&raw); err != nil {
		return nil, nil, err
	}
	return decodeObjectiveRows([]byte(raw))
}

func (Store) LockObjectiveTx(ctx context.Context, t tx.Tx, pid identity.PlayerID, family objective.StockFamily, objectiveID int64, generation string) (objective.Instance, appi5.ObjectiveDefinition, error) {
	_ = family // Verified by the application after exact definition resolution.
	var program, revision, contentRevision, claimState, strategy, fact, rewardJSON, gen string
	var p, oid, progress, version, fam, target, huoyue int64
	var completed, claimed *time.Time
	var legacy bool
	q := `SELECT i.player_id,i.program_id,i.objective_id,i.generation_id,i.definition_revision,COALESCE(i.content_revision,''),i.progress,i.completed_at,i.claim_state,i.claimed_at,i.state_version,
(i.content_revision IS NULL),COALESCE(d.stock_family,0),COALESCE(d.strategy,''),COALESCE(d.accepted_fact_kind,''),COALESCE(d.target,0),COALESCE(d.reward_plan,'{}'::jsonb)::text,COALESCE(d.huoyue,0)
FROM player_mission_instances i
LEFT JOIN objective_definitions d ON i.content_revision IS NULL AND d.program_id=i.program_id AND d.objective_id=i.objective_id AND d.definition_revision=i.definition_revision
WHERE i.player_id=$1 AND i.objective_id=$2 AND i.generation_id=$3
FOR UPDATE OF i`
	err := t.QueryRow(ctx, q, int64(pid), objectiveID, generation).Scan(&p, &program, &oid, &gen, &revision, &contentRevision, &progress, &completed, &claimState, &claimed, &version, &legacy, &fam, &strategy, &fact, &target, &rewardJSON, &huoyue)
	if err != nil {
		if noRows(err) {
			return objective.Instance{}, appi5.ObjectiveDefinition{}, appi5.ErrObjectiveNotFound
		}
		return objective.Instance{}, appi5.ObjectiveDefinition{}, err
	}
	return objectivePair(identity.PlayerID(p), program, oid, gen, revision, contentRevision, progress, completed, claimState, claimed, version, legacy, objective.StockFamily(fam), strategy, fact, target, []byte(rewardJSON), huoyue)
}

const lockObjectiveForClaimQuery = `WITH candidate AS MATERIALIZED (
 SELECT i.*
 FROM player_mission_instances i
 WHERE i.player_id=$1 AND i.objective_id=$2 AND ($3='' OR i.generation_id=$3)
 FOR UPDATE OF i
), unique_candidate AS (
 SELECT * FROM candidate WHERE (SELECT count(*) FROM candidate)=1
)
SELECT i.player_id,i.program_id,i.objective_id,i.generation_id,i.definition_revision,COALESCE(i.content_revision,''),i.progress,i.completed_at,i.claim_state,i.claimed_at,i.state_version,
(i.content_revision IS NULL),COALESCE(d.stock_family,0),COALESCE(d.strategy,''),COALESCE(d.accepted_fact_kind,''),COALESCE(d.target,0),COALESCE(d.reward_plan,'{}'::jsonb)::text,COALESCE(d.huoyue,0)
FROM unique_candidate i
LEFT JOIN objective_definitions d ON i.content_revision IS NULL AND d.program_id=i.program_id AND d.objective_id=i.objective_id AND d.definition_revision=i.definition_revision`

func (Store) LockObjectiveForClaimTx(ctx context.Context, t tx.Tx, pid identity.PlayerID, objectiveID int64, generationHint string) (objective.Instance, appi5.ObjectiveDefinition, error) {
	var program, revision, contentRevision, claimState, strategy, fact, rewardJSON, gen string
	var p, oid, progress, version, fam, target, huoyue int64
	var completed, claimed *time.Time
	var legacy bool
	err := t.QueryRow(ctx, lockObjectiveForClaimQuery, int64(pid), objectiveID, generationHint).Scan(&p, &program, &oid, &gen, &revision, &contentRevision, &progress, &completed, &claimState, &claimed, &version, &legacy, &fam, &strategy, &fact, &target, &rewardJSON, &huoyue)
	if err != nil {
		if noRows(err) {
			return objective.Instance{}, appi5.ObjectiveDefinition{}, appi5.ErrObjectiveNotFound
		}
		return objective.Instance{}, appi5.ObjectiveDefinition{}, err
	}
	return objectivePair(identity.PlayerID(p), program, oid, gen, revision, contentRevision, progress, completed, claimState, claimed, version, legacy, objective.StockFamily(fam), strategy, fact, target, []byte(rewardJSON), huoyue)
}

func (Store) SaveObjectiveTx(ctx context.Context, t tx.Tx, i objective.Instance, old int64) error {
	state := "UNCLAIMED"
	if i.ClaimState == objective.Claimed {
		state = "CLAIMED"
	}
	tag, err := t.Exec(ctx, `UPDATE player_mission_instances SET progress=$5,completed_at=$6,claim_state=$7,claimed_at=$8,state_version=$9 WHERE player_id=$1 AND program_id=$2 AND objective_id=$3 AND generation_id=$4 AND state_version=$10`, int64(i.PlayerID), i.ProgramID, i.ObjectiveID, i.GenerationID, i.Progress, i.CompletedAt, state, i.ClaimedAt, i.StateVersion, old)
	if err != nil {
		return err
	}
	return rowsOne(tag, "objective")
}

func (Store) LockRedeemByDigestTx(ctx context.Context, t tx.Tx, digest [32]byte) (appi5.RedeemCode, appi5.RedeemCampaign, grant.Plan, error) {
	var codeID, campaignID, codeKind, codeStatus, campStatus, subject, policy, rewardID, rewardJSON, audienceJSON string
	var useCount, stateVersion, perSubject int64
	var audienceVersion, rewardVersion int16
	var global, total *int64
	var starts, ends *time.Time
	q := `SELECT rc.code_id::text,rc.campaign_id::text,rc.code_kind,rc.global_use_limit,rc.use_count,rc.status,rc.state_version,c.status,c.redemption_subject,c.starts_at,c.ends_at,c.audience_policy::text,c.payload_version,c.reward_bundle_revision_id::text,c.total_cap,c.per_subject_cap,c.policy_version,b.grant_plan::text,b.payload_version FROM redeem_codes rc JOIN redeem_campaigns c ON c.campaign_id=rc.campaign_id JOIN redeem_reward_bundle_revisions b ON b.reward_bundle_revision_id=c.reward_bundle_revision_id WHERE rc.lookup_digest=$1 FOR UPDATE OF rc,c`
	err := t.QueryRow(ctx, q, digest[:]).Scan(&codeID, &campaignID, &codeKind, &global, &useCount, &codeStatus, &stateVersion, &campStatus, &subject, &starts, &ends, &audienceJSON, &audienceVersion, &rewardID, &total, &perSubject, &policy, &rewardJSON, &rewardVersion)
	if err != nil {
		return appi5.RedeemCode{}, appi5.RedeemCampaign{}, grant.Plan{}, err
	}
	ap, err := decodeAudience(audienceVersion, []byte(audienceJSON))
	if err != nil {
		return appi5.RedeemCode{}, appi5.RedeemCampaign{}, grant.Plan{}, err
	}
	st, err := campaignStatus(campStatus)
	if err != nil {
		return appi5.RedeemCode{}, appi5.RedeemCampaign{}, grant.Plan{}, err
	}
	sub, err := subjectType(subject)
	if err != nil {
		return appi5.RedeemCode{}, appi5.RedeemCampaign{}, grant.Plan{}, err
	}
	plan, err := decodeGrantPlanVersioned(rewardVersion, []byte(rewardJSON))
	if err != nil {
		return appi5.RedeemCode{}, appi5.RedeemCampaign{}, grant.Plan{}, err
	}
	code := appi5.RedeemCode{CodeID: codeID, CampaignID: campaignID, CodeKind: codeKind, GlobalUseLimit: global, UseCount: useCount, Status: codeStatus, StateVersion: stateVersion}
	camp := appi5.RedeemCampaign{CampaignID: campaignID, Campaign: redeem.Campaign{Status: st, Subject: sub, StartsAt: utcPtr(starts), EndsAt: utcPtr(ends), Audience: ap, PolicyVersion: policy}, RewardBundleRevisionID: rewardID, TotalCap: total, PerSubjectCap: perSubject}
	return code, camp, plan, nil
}
func (Store) FindRedemptionTx(ctx context.Context, t tx.Tx, codeID, subjectType, subjectID string, slot int64) (appi5.Redemption, bool, error) {
	var r appi5.Redemption
	var account, server int64
	var accountUUID string
	err := t.QueryRow(ctx, `SELECT redemption_id::text,code_id::text,subject_type,subject_id,redemption_slot,player_id,account_id::text,logical_server_id,reward_bundle_revision_id::text,grant_receipt_id::text,redeemed_at,request_platform_hint,policy_version FROM redeem_redemptions WHERE code_id=$1::uuid AND subject_type=$2 AND subject_id=$3 AND redemption_slot=$4`, codeID, subjectType, subjectID, slot).Scan(&r.RedemptionID, &r.CodeID, &r.SubjectType, &r.SubjectID, &r.Slot, (*int64)(&r.PlayerID), &accountUUID, &server, &r.RewardBundleRevisionID, &r.GrantReceiptID, &r.RedeemedAt, &r.Platform, &r.PolicyVersion)
	_ = account
	if noRows(err) {
		return appi5.Redemption{}, false, nil
	}
	if err != nil {
		return appi5.Redemption{}, false, err
	}
	u, err := ids.ParseUUID(accountUUID)
	if err != nil {
		return appi5.Redemption{}, false, err
	}
	aid, err := identity.AccountIDFrom(u)
	if err != nil {
		return appi5.Redemption{}, false, err
	}
	r.AccountID = aid
	r.LogicalServerID = identity.LogicalServerID(server)
	return r, true, nil
}
func (Store) CountCampaignRedemptionsTx(ctx context.Context, t tx.Tx, campaignID string) (int64, error) {
	var n int64
	err := t.QueryRow(ctx, `SELECT count(*) FROM redeem_redemptions r JOIN redeem_codes c ON c.code_id=r.code_id WHERE c.campaign_id=$1::uuid`, campaignID).Scan(&n)
	return n, err
}
func (Store) AdvanceRedeemCodeTx(ctx context.Context, t tx.Tx, c appi5.RedeemCode) error {
	tag, err := t.Exec(ctx, `UPDATE redeem_codes SET use_count=use_count+1,state_version=state_version+1,status=CASE WHEN global_use_limit IS NOT NULL AND use_count+1>=global_use_limit THEN 'EXHAUSTED' ELSE status END WHERE code_id=$1::uuid AND state_version=$2 AND status='ACTIVE' AND (global_use_limit IS NULL OR use_count<global_use_limit)`, c.CodeID, c.StateVersion)
	if err != nil {
		return err
	}
	return rowsOne(tag, "redeem code")
}

// InsertOperatorRedeemTx writes the immutable reward bundle, its campaign and
// the single code the operator distributes, all in the caller's transaction.
func (Store) InsertOperatorRedeemTx(ctx context.Context, t tx.Tx, insert appi5.RedeemInsert) error {
	planRaw, planVersion, err := payload.Encode(insert.Plan)
	if err != nil {
		return err
	}
	contentHash := sha256.Sum256(planRaw)
	tag, err := t.Exec(ctx, `INSERT INTO redeem_reward_bundle_revisions(reward_bundle_revision_id,grant_plan,content_hash,created_by,created_at,payload_version) VALUES($1::uuid,$2::jsonb,$3,$4,$5,$6)`, insert.BundleID, string(planRaw), contentHash[:], insert.CreatedBy, insert.CreatedAt.UTC(), planVersion)
	if err != nil {
		return err
	}
	if err := rowsOne(tag, "redeem bundle"); err != nil {
		return err
	}
	tag, err = t.Exec(ctx, `INSERT INTO redeem_campaigns(campaign_id,name,status,redemption_subject,starts_at,ends_at,audience_policy,reward_bundle_revision_id,total_cap,per_subject_cap,policy_version,created_by,created_at,activated_at,payload_version) VALUES($1::uuid,$2,'ACTIVE',$3,$4,$5,'{}'::jsonb,$6::uuid,$7,$8,$9,$10,$11,$11,$12)`, insert.CampaignID, insert.Name, insert.SubjectType, insert.StartsAt, insert.EndsAt, insert.BundleID, insert.TotalCap, insert.PerSubjectCap, insert.PolicyVersion, insert.CreatedBy, insert.CreatedAt.UTC(), payload.Current)
	if err != nil {
		return err
	}
	if err := rowsOne(tag, "redeem campaign"); err != nil {
		return err
	}
	tag, err = t.Exec(ctx, `INSERT INTO redeem_codes(code_id,campaign_id,lookup_digest,code_kind,use_count,status,created_at,state_version,code_display) VALUES($1::uuid,$2::uuid,$3,'PUBLIC_CAMPAIGN_CODE',0,'ACTIVE',$4,1,$5)`, insert.CodeID, insert.CampaignID, insert.Digest[:], insert.CreatedAt.UTC(), insert.Code)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" && pgErr.ConstraintName == "redeem_codes_lookup_digest_key" {
			return appi5.ErrRedeemCodeTaken
		}
		return err
	}
	return rowsOne(tag, "redeem code")
}

// DisableRedeemCodeTx disables one code and reports whether it existed. An
// already disabled code is an idempotent success.
func (Store) DisableRedeemCodeTx(ctx context.Context, t tx.Tx, digest [32]byte) (bool, error) {
	tag, err := t.Exec(ctx, `UPDATE redeem_codes SET status='DISABLED',state_version=state_version+1 WHERE lookup_digest=$1 AND status<>'DISABLED'`, digest[:])
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() > 0 {
		return true, nil
	}
	var one int
	err = t.QueryRow(ctx, `SELECT 1 FROM redeem_codes WHERE lookup_digest=$1`, digest[:]).Scan(&one)
	if noRows(err) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	return true, nil
}

// listRedeemSummaries is newest first; after is the last code_id of the page.
const listRedeemSummaries = `
WITH page AS (
 SELECT rc.code_id::text AS code_id, rc.campaign_id::text AS campaign_id, COALESCE(rc.code_display,'') AS code,
        rc.use_count, rc.status, c.starts_at, c.ends_at, c.total_cap, c.per_subject_cap, c.created_at,
        b.grant_plan::text AS plan_raw, b.payload_version AS plan_version
 FROM redeem_codes rc
 JOIN redeem_campaigns c ON c.campaign_id=rc.campaign_id
 JOIN redeem_reward_bundle_revisions b ON b.reward_bundle_revision_id=c.reward_bundle_revision_id
 WHERE $1::uuid IS NULL OR (c.created_at,rc.code_id) < (
   SELECT c2.created_at,rc2.code_id FROM redeem_codes rc2 JOIN redeem_campaigns c2 ON c2.campaign_id=rc2.campaign_id WHERE rc2.code_id=$1::uuid)
 ORDER BY c.created_at DESC,rc.code_id DESC
 LIMIT $2
)
SELECT COALESCE(jsonb_agg(jsonb_build_object(
 'code_id',p.code_id,'campaign_id',p.campaign_id,'code',p.code,'use_count',p.use_count,'state',p.status,
 'starts_at',p.starts_at,'ends_at',p.ends_at,'total_cap',p.total_cap,'per_subject_cap',p.per_subject_cap,
 'created_at',p.created_at,'plan_raw',p.plan_raw,'plan_version',p.plan_version) ORDER BY p.created_at DESC,p.code_id DESC),'[]'::jsonb)::text
FROM page p`

func (Store) ListRedeemSummariesTx(ctx context.Context, q tx.Queryer, after string, limit int) ([]appi5.RedeemSummary, error) {
	var cursor any
	if after != "" {
		cursor = after
	}
	var raw string
	if err := q.QueryRow(ctx, listRedeemSummaries, cursor, limit).Scan(&raw); err != nil {
		return nil, err
	}
	var rows []struct {
		CodeID        string     `json:"code_id"`
		CampaignID    string     `json:"campaign_id"`
		Code          string     `json:"code"`
		UseCount      int64      `json:"use_count"`
		State         string     `json:"state"`
		StartsAt      *time.Time `json:"starts_at"`
		EndsAt        *time.Time `json:"ends_at"`
		TotalCap      *int64     `json:"total_cap"`
		PerSubjectCap int64      `json:"per_subject_cap"`
		CreatedAt     time.Time  `json:"created_at"`
		PlanRaw       string     `json:"plan_raw"`
		PlanVersion   int16      `json:"plan_version"`
	}
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	out := make([]appi5.RedeemSummary, 0, len(rows))
	for _, row := range rows {
		plan, err := decodeGrantPlanVersioned(row.PlanVersion, []byte(row.PlanRaw))
		if err != nil {
			return nil, err
		}
		out = append(out, appi5.RedeemSummary{CodeID: row.CodeID, CampaignID: row.CampaignID, Code: row.Code, Lines: plan.Lines, StartsAt: utcPtr(row.StartsAt), EndsAt: utcPtr(row.EndsAt), TotalCap: row.TotalCap, PerSubjectCap: row.PerSubjectCap, UsedCount: row.UseCount, State: row.State, CreatedAt: row.CreatedAt.UTC()})
	}
	return out, nil
}

func (Store) InsertRedemptionTx(ctx context.Context, t tx.Tx, r appi5.Redemption) error {
	tag, err := t.Exec(ctx, `INSERT INTO redeem_redemptions(redemption_id,code_id,subject_type,subject_id,redemption_slot,player_id,account_id,logical_server_id,reward_bundle_revision_id,grant_receipt_id,redeemed_at,request_platform_hint,policy_version) VALUES($1::uuid,$2::uuid,$3,$4,$5,$6,$7::uuid,$8,$9::uuid,$10::uuid,$11,$12,$13)`, r.RedemptionID, r.CodeID, r.SubjectType, r.SubjectID, r.Slot, int64(r.PlayerID), r.AccountID.UUID().String(), int32(r.LogicalServerID), r.RewardBundleRevisionID, r.GrantReceiptID, r.RedeemedAt.UTC(), r.Platform, r.PolicyVersion)
	if err != nil {
		return err
	}
	return rowsOne(tag, "redemption")
}

// JSON decode helpers intentionally sit in the adapter: JSON is a PostgreSQL
// storage representation here, not a domain contract.
type attachJSON struct {
	Ordinal        int             `json:"ordinal"`
	Kind           string          `json:"kind"`
	ResourceKey    *string         `json:"resource_key"`
	ItemID         *int64          `json:"item_id"`
	Amount         int64           `json:"amount"`
	Metadata       json.RawMessage `json:"metadata"`
	PayloadVersion int16           `json:"payload_version"`
}

func decodeAttachments(raw []byte) ([]mail.Attachment, error) {
	var rows []attachJSON
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, err
	}
	out := make([]mail.Attachment, 0, len(rows))
	for _, x := range rows {
		var metadata map[string]string
		if err := payload.Decode("mail_attachments", x.PayloadVersion, x.Metadata, &metadata); err != nil {
			return nil, err
		}
		l := grant.Line{Kind: grant.LineKind(x.Kind), Amount: x.Amount, Metadata: metadata}
		if x.ResourceKey != nil {
			l.ResourceKey = *x.ResourceKey
		}
		if x.ItemID != nil {
			l.ItemID = *x.ItemID
		}
		a := mail.Attachment{Ordinal: x.Ordinal, Line: l}
		if err := a.Validate(); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, nil
}

type mailJSON struct {
	MailUUID     string       `json:"mail_uuid"`
	Recipient    int64        `json:"recipient"`
	Namespace    string       `json:"namespace"`
	WireID       int64        `json:"wire_id"`
	SourceKind   string       `json:"source_kind"`
	SourceKey    string       `json:"source_key"`
	Category     int64        `json:"category"`
	Title        string       `json:"title"`
	Sender       string       `json:"sender"`
	Body         string       `json:"body"`
	CreatedAt    time.Time    `json:"created_at"`
	ExpiresAt    *time.Time   `json:"expires_at"`
	ReadAt       *time.Time   `json:"read_at"`
	Shown        bool         `json:"shown"`
	ClaimedAt    *time.Time   `json:"claimed_at"`
	Platform     string       `json:"platform"`
	Policy       string       `json:"policy"`
	StateVersion int64        `json:"state_version"`
	Attachments  []attachJSON `json:"attachments"`
}

func decodeMailRows(raw []byte) ([]mail.Record, error) {
	var rows []mailJSON
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, err
	}
	out := make([]mail.Record, 0, len(rows))
	for _, x := range rows {
		u, err := ids.ParseUUID(x.MailUUID)
		if err != nil {
			return nil, err
		}
		ns, err := namespace(x.Namespace)
		if err != nil {
			return nil, err
		}
		pl, err := platformValue(x.Platform)
		if err != nil {
			return nil, err
		}
		ab, _ := json.Marshal(x.Attachments)
		atts, err := decodeAttachments(ab)
		if err != nil {
			return nil, err
		}
		r := mail.Record{MailUUID: u, Recipient: identity.PlayerID(x.Recipient), Address: mail.Address{Namespace: ns, WireID: x.WireID}, SourceKind: x.SourceKind, SourceKey: x.SourceKey, Category: x.Category, Title: x.Title, Sender: x.Sender, Body: x.Body, CreatedAt: x.CreatedAt.UTC(), ExpiresAt: utcPtr(x.ExpiresAt), ReadAt: utcPtr(x.ReadAt), Shown: x.Shown, ClaimedAt: utcPtr(x.ClaimedAt), Platform: pl, CompatibilityPolicyVersion: x.Policy, StateVersion: x.StateVersion, Attachments: atts}
		if err := r.Validate(); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, nil
}
func namespace(s string) (mail.Namespace, error) {
	switch s {
	case "NORMAL":
		return mail.Normal, nil
	case "REGION":
		return mail.Region, nil
	default:
		return 0, errors.New("invalid mail namespace")
	}
}
func platformValue(s string) (mail.PlatformEligibility, error) {
	switch s {
	case "ANY":
		return mail.AnyPlatform, nil
	case "ANDROID":
		return mail.AndroidOnly, nil
	case "IOS":
		return mail.IOSOnly, nil
	default:
		return 0, errors.New("invalid mail platform")
	}
}
func utcPtr(p *time.Time) *time.Time {
	if p == nil {
		return nil
	}
	x := p.UTC()
	return &x
}

type objectiveJSON struct {
	PlayerID         int64           `json:"player_id"`
	ProgramID        string          `json:"program_id"`
	ObjectiveID      int64           `json:"objective_id"`
	GenerationID     string          `json:"generation_id"`
	Revision         string          `json:"definition_revision"`
	ContentRevision  string          `json:"content_revision"`
	LegacyDefinition bool            `json:"legacy_definition"`
	Progress         int64           `json:"progress"`
	CompletedAt      *time.Time      `json:"completed_at"`
	ClaimState       string          `json:"claim_state"`
	ClaimedAt        *time.Time      `json:"claimed_at"`
	StateVersion     int64           `json:"state_version"`
	Family           int64           `json:"family"`
	Strategy         string          `json:"strategy"`
	Fact             string          `json:"fact"`
	Target           int64           `json:"target"`
	Reward           json.RawMessage `json:"reward_plan"`
	Huoyue           int64           `json:"huoyue"`
}

func decodeObjectiveRows(raw []byte) ([]objective.Instance, []appi5.ObjectiveDefinition, error) {
	var rows []objectiveJSON
	if err := json.Unmarshal(raw, &rows); err != nil {
		return nil, nil, err
	}
	is := make([]objective.Instance, 0, len(rows))
	ds := make([]appi5.ObjectiveDefinition, 0, len(rows))
	for _, x := range rows {
		i, d, err := objectivePair(identity.PlayerID(x.PlayerID), x.ProgramID, x.ObjectiveID, x.GenerationID, x.Revision, x.ContentRevision, x.Progress, x.CompletedAt, x.ClaimState, x.ClaimedAt, x.StateVersion, x.LegacyDefinition, objective.StockFamily(x.Family), x.Strategy, x.Fact, x.Target, x.Reward, x.Huoyue)
		if err != nil {
			return nil, nil, err
		}
		is = append(is, i)
		ds = append(ds, d)
	}
	return is, ds, nil
}
func objectivePair(pid identity.PlayerID, program string, oid int64, generation, revision, contentRevision string, progress int64, completed *time.Time, claimState string, claimed *time.Time, version int64, legacy bool, family objective.StockFamily, strategy, fact string, target int64, rewardRaw []byte, huoyue int64) (objective.Instance, appi5.ObjectiveDefinition, error) {
	cs := objective.Unclaimed
	if claimState == "CLAIMED" {
		cs = objective.Claimed
	}
	i := objective.Instance{PlayerID: pid, ProgramID: program, ObjectiveID: oid, GenerationID: generation, DefinitionRevision: revision, ContentRevision: contentRevision, Progress: progress, CompletedAt: utcPtr(completed), ClaimState: cs, ClaimedAt: utcPtr(claimed), StateVersion: version}
	if err := i.Validate(); err != nil {
		return objective.Instance{}, appi5.ObjectiveDefinition{}, err
	}
	if contentRevision != "" {
		if legacy {
			return objective.Instance{}, appi5.ObjectiveDefinition{}, errors.New("objective content/legacy marker mismatch")
		}
		return i, appi5.ObjectiveDefinition{}, nil
	}
	if !legacy {
		return objective.Instance{}, appi5.ObjectiveDefinition{}, errors.New("legacy objective definition missing")
	}
	st, err := objectiveStrategy(strategy)
	if err != nil {
		return objective.Instance{}, appi5.ObjectiveDefinition{}, err
	}
	plan, err := decodeGrantPlan(rewardRaw)
	if err != nil {
		return objective.Instance{}, appi5.ObjectiveDefinition{}, err
	}
	d := appi5.ObjectiveDefinition{Family: family, Definition: objective.Definition{ProgramID: program, ObjectiveID: oid, DefinitionRevision: revision, Strategy: st, AcceptedFactKind: fact, Target: target}, GenerationID: generation, Reward: plan, Huoyue: huoyue}
	if err := d.Definition.Validate(); err != nil {
		return objective.Instance{}, appi5.ObjectiveDefinition{}, err
	}
	return i, d, nil
}

func objectiveStrategy(s string) (objective.Strategy, error) {
	switch s {
	case "HIGH_WATER":
		return objective.HighWaterFromCanonicalState, nil
	case "COMMITTED_DELTA":
		return objective.CommittedDeltaFact, nil
	case "TEMPORAL_ENTITLEMENT":
		return objective.TemporalEntitlement, nil
	case "DOMAIN_VALIDATED":
		return objective.DomainSpecificValidatedFact, nil
	default:
		return 0, errors.New("unknown objective strategy")
	}
}
func decodeGrantPlan(raw []byte) (grant.Plan, error) {
	var p grant.Plan
	if err := json.Unmarshal(raw, &p); err != nil {
		return grant.Plan{}, err
	}
	return validateGrantPlan(p)
}

func decodeGrantPlanVersioned(version int16, raw []byte) (grant.Plan, error) {
	var p grant.Plan
	if err := payload.Decode("redeem_reward_bundle_revisions", version, raw, &p); err != nil {
		return grant.Plan{}, err
	}
	return validateGrantPlan(p)
}

func validateGrantPlan(p grant.Plan) (grant.Plan, error) {
	if p.Source.PolicyVersion == "" {
		return grant.Plan{}, errors.New("grant plan policy version missing")
	}
	if len(p.Lines) == 0 {
		return grant.Plan{}, errors.New("grant plan lines missing")
	}
	for _, l := range p.Lines {
		if err := l.Validate(); err != nil {
			return grant.Plan{}, err
		}
	}
	return p, nil
}

type audienceJSON struct {
	MinLevel       *int64  `json:"min_level"`
	MaxLevel       *int64  `json:"max_level"`
	LogicalServers []int32 `json:"logical_servers"`
}

func decodeAudience(version int16, raw []byte) (redeem.AudiencePolicy, error) {
	var x audienceJSON
	if len(raw) > 0 {
		if err := payload.Decode("redeem_campaigns", version, raw, &x); err != nil {
			return redeem.AudiencePolicy{}, err
		}
	}
	m := map[identity.LogicalServerID]struct{}{}
	for _, v := range x.LogicalServers {
		ls := identity.LogicalServerID(v)
		if !ls.Valid() {
			return redeem.AudiencePolicy{}, errors.New("invalid campaign logical server")
		}
		m[ls] = struct{}{}
	}
	return redeem.AudiencePolicy{MinLevel: x.MinLevel, MaxLevel: x.MaxLevel, LogicalServers: m}, nil
}
func campaignStatus(s string) (redeem.CampaignStatus, error) {
	switch s {
	case "DRAFT":
		return redeem.Draft, nil
	case "ACTIVE":
		return redeem.Active, nil
	case "DISABLED":
		return redeem.Disabled, nil
	case "EXPIRED":
		return redeem.Expired, nil
	default:
		return "", errors.New("invalid campaign status")
	}
}
func subjectType(s string) (redeem.SubjectType, error) {
	switch s {
	case "PLAYER":
		return redeem.PlayerSubject, nil
	case "ACCOUNT":
		return redeem.AccountSubject, nil
	case "PLAYER_ON_LOGICAL_SERVER":
		return redeem.PlayerOnLogicalServer, nil
	case "GLOBAL_SINGLE_USE":
		return redeem.GlobalSingleUse, nil
	default:
		return "", errors.New("invalid redeem subject")
	}
}

var _ appi5.Store = Store{}
var _ = strconv.IntSize

// LockPlayerLevelTx is the narrow I5-owned cross-domain level read. It locks
// canonical progression so a caller-owned transaction can make a stable
// admission decision without reading player_progression directly.
func (Store) LockPlayerLevelTx(ctx context.Context, t tx.Tx, pid identity.PlayerID) (int64, error) {
	p, err := (Store{}).LockProgressionTx(ctx, t, pid)
	if err != nil {
		return 0, err
	}
	return p.Level, nil
}

// PlayerType exposes the narrow I5-owned presentation read required by I7A.
// It deliberately returns the canonical int64 verbatim; no source-qualified
// PlayerType range exists in the active contract.
func (s Store) PlayerType(ctx context.Context, pid identity.PlayerID) (int64, bool, error) {
	if s.Queryer == nil || !pid.Valid() {
		return 0, false, errors.New("invalid player type read")
	}
	var rawPID int64
	var playerType int64
	err := s.Queryer.QueryRow(ctx, `SELECT player_id,player_type FROM player_profiles WHERE player_id=$1`, int64(pid)).Scan(&rawPID, &playerType)
	if noRows(err) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	if identity.PlayerID(rawPID) != pid {
		return 0, false, errors.New("player type owner mismatch")
	}
	return playerType, true, nil
}
