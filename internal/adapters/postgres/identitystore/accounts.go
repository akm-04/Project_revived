package identitystore

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"gxb.local/backend/v2/internal/application/identitylifecycle"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// shortcut: the substring search scans sdk_logins; add a trigram index if the
// login table grows past operator-tool scale.
const (
	listSDKLogins = `SELECT COALESCE(jsonb_agg(row),'[]'::jsonb)::text FROM (
SELECT jsonb_build_object(
  'login',l.login_display,
  'login_normalized',l.login_normalized,
  'account_uid',a.account_uid,
  'kind',a.account_kind,
  'created_at',l.created_at,
  'password_changed_at',l.password_changed_at,
  'players',COALESCE((SELECT jsonb_agg(jsonb_build_object('player_id',p.player_id,'server_id',p.logical_server_id) ORDER BY p.player_id) FROM players p WHERE p.account_id=a.account_id),'[]'::jsonb)
) AS row
FROM sdk_logins l JOIN accounts a ON a.account_id=l.account_id
WHERE ($1='' OR l.login_display ILIKE $1 ESCAPE '\' OR l.login_normalized ILIKE $1 ESCAPE '\')
  AND ($2='' OR l.login_normalized > $2)
ORDER BY l.login_normalized
LIMIT $3) page`

	updateSDKLoginPassword = `UPDATE sdk_logins SET password_algorithm=$2,password_iterations=$3,password_salt=$4,password_hash=$5,password_changed_at=$6 WHERE login_normalized=$1 AND account_id=$7`

	listLiveSessionIDsForAccount = `SELECT COALESCE(array_agg(session_id::text ORDER BY session_id),'{}'::text[]) FROM (SELECT session_id FROM account_sessions WHERE account_id=$1 AND revoked_at IS NULL AND session_id > $2::uuid ORDER BY session_id LIMIT $3) page`
)

type sdkLoginWire struct {
	Login             string                             `json:"login"`
	Normalized        string                             `json:"login_normalized"`
	AccountUID        string                             `json:"account_uid"`
	Kind              string                             `json:"kind"`
	CreatedAt         time.Time                          `json:"created_at"`
	PasswordChangedAt time.Time                          `json:"password_changed_at"`
	Players           []identitylifecycle.SDKLoginPlayer `json:"players"`
}

// ListSDKLoginsTx pages logins in ascending normalized login order, filtered by
// a case-insensitive search on the display or normalized login. It never selects
// password material.
func (Store) ListSDKLoginsTx(ctx context.Context, q tx.Queryer, filter identitylifecycle.SDKLoginFilter) ([]identitylifecycle.SDKLoginRow, error) {
	if q == nil || filter.Limit < 1 {
		return nil, errors.New("invalid sdk login read")
	}
	search := ""
	if value := strings.TrimSpace(filter.Search); value != "" {
		search = "%" + escapeLoginSearch(value) + "%"
	}
	var raw string
	if err := q.QueryRow(ctx, listSDKLogins, search, filter.After, filter.Limit).Scan(&raw); err != nil {
		return nil, err
	}
	var wire []sdkLoginWire
	if err := json.Unmarshal([]byte(raw), &wire); err != nil {
		return nil, err
	}
	out := make([]identitylifecycle.SDKLoginRow, 0, len(wire))
	for _, row := range wire {
		out = append(out, identitylifecycle.SDKLoginRow{
			Login: row.Login, LoginNormalized: row.Normalized, AccountUID: row.AccountUID, Kind: row.Kind,
			CreatedAt: row.CreatedAt.UTC(), PasswordChangedAt: row.PasswordChangedAt.UTC(), Players: row.Players,
		})
	}
	return out, nil
}

func escapeLoginSearch(value string) string {
	replacer := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return replacer.Replace(value)
}

// UpdateSDKLoginPasswordTx replaces one login's password record and advances
// password_changed_at. The caller has already locked the account.
func (Store) UpdateSDKLoginPasswordTx(ctx context.Context, transaction tx.Tx, normalized string, account identity.AccountID, algorithm string, iterations int, saltHex, hashHex string, at time.Time) (bool, error) {
	if transaction == nil || normalized == "" || account.UUID().IsZero() || algorithm == "" || iterations <= 0 || saltHex == "" || hashHex == "" || at.IsZero() {
		return false, errors.New("invalid sdk password update")
	}
	tag, err := transaction.Exec(ctx, updateSDKLoginPassword, normalized, algorithm, iterations, saltHex, hashHex, at.UTC(), account.UUID().String())
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// ListLiveSessionIDsForAccountTx pages an account's live sessions in ascending
// session id order after `after`.
func (Store) ListLiveSessionIDsForAccountTx(ctx context.Context, q tx.Queryer, account identity.AccountID, after identity.SessionID, limit int) ([]identity.SessionID, error) {
	if q == nil || account.UUID().IsZero() || limit < 1 {
		return nil, errors.New("invalid account session page")
	}
	var pages []string
	if err := q.QueryRow(ctx, listLiveSessionIDsForAccount, account.UUID().String(), after.UUID().String(), limit).Scan(&pages); err != nil {
		return nil, err
	}
	return parseSessionIDs(pages)
}
