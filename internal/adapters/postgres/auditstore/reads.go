package auditstore

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"gxb.local/backend/v2/internal/application/operator"
	"gxb.local/backend/v2/internal/foundation/tx"
)

var errInvalid = errors.New("audit store: invalid input")

const listEvents = `SELECT COALESCE(jsonb_agg(jsonb_build_object(
	'id',id,'occurred_at',occurred_at,'recorded_at',recorded_at,
	'actor_kind',actor_kind,'actor_id',actor_id,'action',action,
	'target_kind',target_kind,'target_key',target_key,'outcome',outcome,
	'correlation_id',correlation_id,'policy_version',policy_version)
	ORDER BY recorded_at DESC, id DESC),'[]'::jsonb)::text
FROM (
	SELECT id,occurred_at,recorded_at,actor_kind,actor_id,action,target_kind,target_key,outcome,correlation_id,policy_version
	FROM operator_audit_events
	WHERE ($1::timestamptz IS NULL OR recorded_at >= $1)
	  AND ($2::timestamptz IS NULL OR recorded_at <= $2)
	  AND ($3 = '' OR actor_id = $3)
	  AND ($4::timestamptz IS NULL OR (recorded_at, id) < ($4::timestamptz, $5::bigint))
	ORDER BY recorded_at DESC, id DESC
	LIMIT $6
) page`

// ListEventsTx returns at most filter.Limit admin audit rows, newest first. The
// range and cursor use recorded_at, the column migration 00170 indexes.
func (Store) ListEventsTx(ctx context.Context, query tx.Queryer, filter operator.AuditFilter) ([]operator.AdminEvent, error) {
	if query == nil {
		return nil, errInvalid
	}
	var cursorAt *time.Time
	var cursorID int64
	if filter.AdminCursor != nil {
		at := filter.AdminCursor.RecordedAt.UTC()
		cursorAt, cursorID = &at, filter.AdminCursor.ID
	}
	var raw string
	if err := query.QueryRow(ctx, listEvents, filter.From, filter.To, filter.Principal, cursorAt, cursorID, filter.Limit).Scan(&raw); err != nil {
		return nil, err
	}
	var events []operator.AdminEvent
	if err := json.Unmarshal([]byte(raw), &events); err != nil {
		return nil, err
	}
	return events, nil
}
