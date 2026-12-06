package socialrecallstore

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	application "gxb.local/backend/v2/internal/application/socialrecall"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/logicalserver"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// ReturningReader projects the completed recall tasks event 1178 reads. The
// latest completed row whose target is the viewer is the durable "recall_time";
// the friends the viewer summoned are bounded to the occurrence window.
type ReturningReader struct{}

var _ application.ReturningReader = ReturningReader{}

func (ReturningReader) ReadReturningProjectionTx(ctx context.Context, query tx.Queryer, playerID identity.PlayerID, server identity.LogicalServerID, from, to time.Time, limit int) (application.ReturningProjection, error) {
	out := application.ReturningProjection{Summoned: []identity.PlayerID{}}
	if query == nil || !playerID.Valid() || !server.Valid() || logicalserver.PlayerRegion(playerID) != server || from.IsZero() || to.IsZero() || from.After(to) || limit <= 0 {
		return out, application.ErrRecallRead
	}
	from, to = from.UTC(), to.UTC()
	var callerID int64
	var completedAt time.Time
	err := query.QueryRow(ctx, `SELECT caller_player_id,completed_at FROM social_recall_tasks WHERE target_player_id=$1 AND logical_server_id=$2 AND status='COMPLETED' AND completed_at<=$3 ORDER BY completed_at DESC,caller_player_id DESC LIMIT 1`, int64(playerID), int32(server), to).Scan(&callerID, &completedAt)
	if err != nil && !errors.Is(err, kernelstore.ErrNoRows) {
		return out, err
	}
	if err == nil {
		caller := identity.PlayerID(callerID)
		if !caller.Valid() || caller == playerID || logicalserver.PlayerRegion(caller) != server {
			return out, application.ErrRecallRead
		}
		out.LastRecall = &application.ReturningRecall{PlayerID: caller, CompletedAt: completedAt.UTC()}
	}
	var raw string
	err = query.QueryRow(ctx, `SELECT COALESCE(jsonb_agg(target_player_id ORDER BY target_player_id),'[]'::jsonb)::text FROM (SELECT DISTINCT target_player_id FROM social_recall_tasks WHERE caller_player_id=$1 AND logical_server_id=$2 AND status='COMPLETED' AND completed_at>=$3 AND completed_at<=$4 ORDER BY target_player_id LIMIT $5) t`, int64(playerID), int32(server), from, to, limit).Scan(&raw)
	if err != nil {
		return out, err
	}
	var summoned []int64
	if err := json.Unmarshal([]byte(raw), &summoned); err != nil || len(summoned) > limit {
		return out, application.ErrRecallRead
	}
	for _, targetID := range summoned {
		target := identity.PlayerID(targetID)
		if !target.Valid() || target == playerID || logicalserver.PlayerRegion(target) != server {
			return out, application.ErrRecallRead
		}
		out.Summoned = append(out.Summoned, target)
	}
	return out, nil
}

var _ application.ReturningBindOwner = Store{}

// ReadReturningBindingTx reads the durable facts a bind must respect: an
// already completed (summoner, actor) pair, any summoner already bound to the
// actor inside the occurrence window, and whether a recall task targets the
// actor (a live reservation or an earlier completed recall).
func (Store) ReadReturningBindingTx(ctx context.Context, query tx.Queryer, actor, summoner identity.PlayerID, server identity.LogicalServerID, from, to time.Time) (application.ReturningBindingState, error) {
	var state application.ReturningBindingState
	if query == nil || !actor.Valid() || !summoner.Valid() || actor == summoner || !server.Valid() || from.IsZero() || to.IsZero() || from.After(to) {
		return state, application.ErrReturningFacts
	}
	var windowCaller int64
	err := query.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM social_recall_tasks WHERE caller_player_id=$2 AND target_player_id=$1 AND logical_server_id=$3 AND status='COMPLETED'), COALESCE((SELECT caller_player_id FROM social_recall_tasks WHERE target_player_id=$1 AND logical_server_id=$3 AND status='COMPLETED' AND completed_at>=$4 AND completed_at<=$5 ORDER BY completed_at DESC,caller_player_id DESC LIMIT 1),0), EXISTS(SELECT 1 FROM social_recall_tasks WHERE target_player_id=$1 AND logical_server_id=$3 AND ((status='COMPLETED' AND completed_at<=$5) OR (status='ACTIVE' AND started_at<=$5 AND expires_at>$5)))`, int64(actor), int64(summoner), int32(server), from.UTC(), to.UTC()).Scan(&state.PairCompleted, &windowCaller, &state.Summoned)
	if err != nil {
		return state, err
	}
	if windowCaller != 0 {
		state.Summoner = identity.PlayerID(windowCaller)
		if !state.Summoner.Valid() || logicalserver.PlayerRegion(state.Summoner) != server {
			return application.ReturningBindingState{}, application.ErrRecallRead
		}
		state.WindowBound = true
	}
	return state, nil
}

// InsertReturningBindingTx inserts the confirmed binding as one COMPLETED task.
// The row keeps the returning player as target and the summoner as caller, so
// every existing recall read sees one completed pair.
func (Store) InsertReturningBindingTx(ctx context.Context, transaction tx.Tx, binding application.ReturningBinding) error {
	if transaction == nil || binding.Validate() != nil {
		return application.ErrReturningFacts
	}
	tag, err := transaction.Exec(ctx, `INSERT INTO social_recall_tasks(operation_id,caller_player_id,target_player_id,logical_server_id,content_revision,policy_version,started_at,expires_at,status,completed_at,baseline_academy_level,baseline_owned_hero_count,baseline_charge_total,state_version,updated_at) VALUES($1,$2,$3,$4,$5,$6,$7,$8,'COMPLETED',$9,0,0,0,1,$9)`,
		binding.OperationID.String(), int64(binding.Summoner), int64(binding.Actor), int32(binding.LogicalServerID), binding.ContentRevision, binding.PolicyVersion, binding.StartedAt.UTC(), binding.ExpiresAt.UTC(), binding.CompletedAt.UTC())
	return checkedEffect(tag, err)
}
