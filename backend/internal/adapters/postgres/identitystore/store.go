// Package identitystore is the PostgreSQL adapter for canonical identity
// lifecycle tables. It intentionally exposes owner-specific operations only.
package identitystore

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	lockAccount                  = `SELECT account_id::text,account_uid,status,created_at,disabled_at,liveness_version FROM accounts WHERE account_id=$1 FOR UPDATE`
	findBinding                  = `SELECT binding_id::text,account_id::text,provider_key,subject_normalized,linked_at,disabled_at FROM account_provider_bindings WHERE provider_key=$1 AND subject_normalized=$2 FOR UPDATE`
	insertBinding                = `INSERT INTO account_provider_bindings(binding_id,account_id,provider_key,subject_normalized,linked_at,disabled_at) VALUES($1,$2,$3,$4,$5,$6)`
	insertSession                = `INSERT INTO account_sessions(session_id,account_id,auth_profile,issued_at,absolute_expires_at,idle_timeout_seconds,last_activity_at,revoked_at,revocation_reason,liveness_version) VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10)`
	insertSessionCredential      = `INSERT INTO account_session_credentials(credential_id,session_id,kind,digest,issued_at,expires_at,revoked_at) VALUES($1,$2,$3,$4,$5,$6,$7)`
	lockSession                  = `SELECT session_id::text,account_id::text,auth_profile,issued_at,absolute_expires_at,idle_timeout_seconds,last_activity_at,revoked_at,revocation_reason,liveness_version FROM account_sessions WHERE session_id=$1 FOR UPDATE`
	lockLiveContext              = `SELECT context_id::text,session_id::text,account_id::text,logical_server_id,player_id,context_generation,created_at,ended_at,end_reason,liveness_version FROM gameplay_contexts WHERE session_id=$1 AND ended_at IS NULL FOR UPDATE`
	saveRevokedSession           = `UPDATE account_sessions SET revoked_at=$2,revocation_reason=$3,liveness_version=$4 WHERE session_id=$1 AND liveness_version=$5`
	saveEndedContext             = `UPDATE gameplay_contexts SET ended_at=$2,end_reason=$3,liveness_version=$4 WHERE context_id=$1 AND liveness_version=$5 AND ended_at IS NULL`
	revokeSessionCredentials     = `UPDATE account_session_credentials SET revoked_at=$2 WHERE session_id=$1 AND revoked_at IS NULL`
	revokeGameplayCredentials    = `UPDATE gameplay_context_credentials SET revoked_at=$2 WHERE session_id=$1 AND revoked_at IS NULL`
	touchSessionActivity         = `UPDATE account_sessions SET last_activity_at=$3 WHERE session_id=$1 AND revoked_at IS NULL AND idle_timeout_seconds IS NOT NULL AND last_activity_at <= $2 AND (absolute_expires_at IS NULL OR absolute_expires_at > $3) AND (idle_timeout_seconds <= 0 OR last_activity_at + make_interval(secs => idle_timeout_seconds::double precision) > $3)`
	listIdleExpiredSessions      = `SELECT COALESCE(array_agg(session_id::text ORDER BY session_id),'{}'::text[]) FROM (SELECT s.session_id FROM account_sessions s WHERE s.revoked_at IS NULL AND s.idle_timeout_seconds IS NOT NULL AND s.last_activity_at + make_interval(secs => s.idle_timeout_seconds::double precision) <= $1 AND s.session_id > $2 ORDER BY s.session_id LIMIT $3) page`
	revokeIdleExpiredSessions    = `WITH expired AS (UPDATE account_sessions SET revoked_at=$2,revocation_reason=$3,liveness_version=liveness_version+1 WHERE session_id = ANY($1::uuid[]) AND revoked_at IS NULL AND idle_timeout_seconds IS NOT NULL AND last_activity_at + make_interval(secs => idle_timeout_seconds::double precision) <= $2 RETURNING session_id) SELECT COALESCE(jsonb_agg(session_id::text ORDER BY session_id),'[]'::jsonb)::text FROM expired`
	listLivePlayerSessions       = `SELECT COALESCE(jsonb_agg(session_id::text ORDER BY session_id),'[]'::jsonb)::text FROM (SELECT DISTINCT c.session_id FROM gameplay_contexts c JOIN account_sessions s ON s.session_id=c.session_id WHERE c.player_id=$1 AND s.revoked_at IS NULL AND c.ended_at IS NULL) live`
	findLivePlayerSessions       = `SELECT COALESCE(array_agg(session_id::text ORDER BY created_at DESC), '{}'::text[]) FROM gameplay_contexts WHERE player_id=$1 AND ended_at IS NULL`
	findLiveSessionIDsForPlayers = `SELECT COALESCE(array_agg(session_id::text ORDER BY session_id), '{}'::text[]) FROM (SELECT DISTINCT s.session_id FROM gameplay_contexts c JOIN account_sessions s ON s.session_id=c.session_id WHERE c.player_id = ANY($1::bigint[]) AND s.revoked_at IS NULL AND c.ended_at IS NULL) live`
	listLiveSessionIDs           = `SELECT COALESCE(array_agg(session_id::text ORDER BY session_id), '{}'::text[]) FROM (SELECT s.session_id FROM account_sessions s WHERE s.revoked_at IS NULL AND s.session_id > $2 AND ($1::int IS NULL OR EXISTS (SELECT 1 FROM gameplay_contexts c WHERE c.session_id=s.session_id AND c.logical_server_id=$1 AND c.ended_at IS NULL)) ORDER BY s.session_id LIMIT $3) page`
	revokeSessionsSet            = `UPDATE account_sessions SET revoked_at=$2,revocation_reason=$3,liveness_version=liveness_version+1 WHERE session_id = ANY($1::uuid[]) AND revoked_at IS NULL`
	endContextsSet               = `UPDATE gameplay_contexts SET ended_at=$2,end_reason=$3,liveness_version=liveness_version+1 WHERE session_id = ANY($1::uuid[]) AND ended_at IS NULL`
	revokeSessionCredsSet        = `UPDATE account_session_credentials SET revoked_at=$2 WHERE session_id = ANY($1::uuid[]) AND revoked_at IS NULL`
	revokeGameplayCredsSet       = `UPDATE gameplay_context_credentials SET revoked_at=$2 WHERE session_id = ANY($1::uuid[]) AND revoked_at IS NULL`
)

type Store struct{}

func (Store) LockAccountTx(ctx context.Context, t tx.Tx, id identity.AccountID) (identity.Account, error) {
	if t == nil {
		return identity.Account{}, errors.New("nil transaction")
	}
	var aid, uid, status string
	var created time.Time
	var disabled any
	var lv int64
	if err := t.QueryRow(ctx, lockAccount, id.UUID().String()).Scan(&aid, &uid, &status, &created, &disabled, &lv); err != nil {
		return identity.Account{}, err
	}
	parsed, err := parseAccountID(aid)
	if err != nil {
		return identity.Account{}, err
	}
	dis, err := nullableTime(disabled)
	if err != nil {
		return identity.Account{}, err
	}
	st := identity.AccountStatus(0)
	switch status {
	case "ACTIVE":
		st = identity.AccountActive
	case "DISABLED":
		st = identity.AccountDisabled
	default:
		return identity.Account{}, errors.New("stored account status invalid")
	}
	return identity.Account{ID: parsed, UID: identity.AccountUID(uid), Status: st, CreatedAt: created.UTC(), DisabledAt: dis, LivenessVersion: lv}, nil
}
func (Store) FindProviderBindingTx(ctx context.Context, t tx.Tx, p identity.ProviderPrincipal) (*identity.ProviderBinding, error) {
	var bid, aid, provider, subject string
	var linked time.Time
	var disabled any
	err := t.QueryRow(ctx, findBinding, p.ProviderKey, p.SubjectNormalized).Scan(&bid, &aid, &provider, &subject, &linked, &disabled)
	if errors.Is(err, kernelstore.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	bID, err := parseBindingID(bid)
	if err != nil {
		return nil, err
	}
	aID, err := parseAccountID(aid)
	if err != nil {
		return nil, err
	}
	dis, err := nullableTime(disabled)
	if err != nil {
		return nil, err
	}
	b := identity.ProviderBinding{ID: bID, AccountID: aID, Principal: identity.ProviderPrincipal{ProviderKey: provider, SubjectNormalized: subject}, LinkedAt: linked.UTC(), DisabledAt: dis}
	return &b, nil
}
func (Store) InsertProviderBindingTx(ctx context.Context, t tx.Tx, b identity.ProviderBinding) error {
	_, err := t.Exec(ctx, insertBinding, b.ID.UUID().String(), b.AccountID.UUID().String(), b.Principal.ProviderKey, b.Principal.SubjectNormalized, b.LinkedAt.UTC(), optionalTime(b.DisabledAt))
	return err
}
func (Store) InsertSessionTx(ctx context.Context, t tx.Tx, s identity.Session) error {
	var idle any
	if s.IdleTimeoutSeconds != nil {
		idle = *s.IdleTimeoutSeconds
	}
	_, err := t.Exec(ctx, insertSession, s.ID.UUID().String(), s.AccountID.UUID().String(), string(s.AuthProfile), s.IssuedAt.UTC(), optionalTime(s.AbsoluteExpiresAt), idle, s.LastActivityAt.UTC(), optionalTime(s.RevokedAt), optionalString(s.RevocationReason), s.LivenessVersion)
	return err
}
func (Store) InsertSessionCredentialTx(ctx context.Context, t tx.Tx, c identity.SessionCredential) error {
	kind := ""
	switch c.Kind {
	case identity.CredentialSID:
		kind = "SID"
	case identity.CredentialLoginToken:
		kind = "LOGIN_TOKEN"
	default:
		return errors.New("invalid session credential kind")
	}
	_, err := t.Exec(ctx, insertSessionCredential, c.ID.UUID().String(), c.SessionID.UUID().String(), kind, c.Digest[:], c.IssuedAt.UTC(), optionalTime(c.ExpiresAt), optionalTime(c.RevokedAt))
	return err
}
func (Store) LockSessionTx(ctx context.Context, t tx.Tx, id identity.SessionID) (identity.Session, error) {
	var sid, aid, profile string
	var issued, last time.Time
	var abs, idle, revoked, reason any
	var lv int64
	if err := t.QueryRow(ctx, lockSession, id.UUID().String()).Scan(&sid, &aid, &profile, &issued, &abs, &idle, &last, &revoked, &reason, &lv); err != nil {
		return identity.Session{}, err
	}
	sID, err := parseSessionID(sid)
	if err != nil {
		return identity.Session{}, err
	}
	aID, err := parseAccountID(aid)
	if err != nil {
		return identity.Session{}, err
	}
	at, err := nullableTime(abs)
	if err != nil {
		return identity.Session{}, err
	}
	rt, err := nullableTime(revoked)
	if err != nil {
		return identity.Session{}, err
	}
	idleSec, err := nullableInt64(idle)
	if err != nil {
		return identity.Session{}, err
	}
	rsn, err := nullableString(reason)
	if err != nil {
		return identity.Session{}, err
	}
	return identity.Session{ID: sID, AccountID: aID, AuthProfile: identity.AuthProfile(profile), IssuedAt: issued.UTC(), AbsoluteExpiresAt: at, IdleTimeoutSeconds: idleSec, LastActivityAt: last.UTC(), RevokedAt: rt, RevocationReason: rsn, LivenessVersion: lv}, nil
}
func (Store) LockLiveContextTx(ctx context.Context, t tx.Tx, sid identity.SessionID) (*identity.GameplayContext, error) {
	var cid, session, account string
	var region int32
	var player, generation, lv int64
	var created time.Time
	var ended, reason any
	err := t.QueryRow(ctx, lockLiveContext, sid.UUID().String()).Scan(&cid, &session, &account, &region, &player, &generation, &created, &ended, &reason, &lv)
	if errors.Is(err, kernelstore.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	cID, err := parseContextID(cid)
	if err != nil {
		return nil, err
	}
	sID, err := parseSessionID(session)
	if err != nil {
		return nil, err
	}
	aID, err := parseAccountID(account)
	if err != nil {
		return nil, err
	}
	et, err := nullableTime(ended)
	if err != nil {
		return nil, err
	}
	rsn, err := nullableString(reason)
	if err != nil {
		return nil, err
	}
	c := identity.GameplayContext{ID: cID, SessionID: sID, AccountID: aID, LogicalServerID: identity.LogicalServerID(region), PlayerID: identity.PlayerID(player), ContextGeneration: generation, CreatedAt: created.UTC(), EndedAt: et, EndReason: rsn, LivenessVersion: lv}
	return &c, nil
}

// LiveSessionIDsForPlayerTx lists the player's sessions that still hold a live
// context, so a caller can revoke them through the lifecycle operations below.
func (Store) LiveSessionIDsForPlayerTx(ctx context.Context, q tx.Queryer, player identity.PlayerID) ([]identity.SessionID, error) {
	var raw string
	if err := q.QueryRow(ctx, listLivePlayerSessions, int64(player)).Scan(&raw); err != nil {
		return nil, err
	}
	var ids []string
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		return nil, err
	}
	out := make([]identity.SessionID, 0, len(ids))
	for _, id := range ids {
		session, err := parseSessionID(id)
		if err != nil {
			return nil, err
		}
		out = append(out, session)
	}
	return out, nil
}
func (Store) SaveRevokedSessionTx(ctx context.Context, t tx.Tx, s identity.Session, expected int64) error {
	tag, err := t.Exec(ctx, saveRevokedSession, s.ID.UUID().String(), optionalTime(s.RevokedAt), optionalString(s.RevocationReason), s.LivenessVersion, expected)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return errors.New("session revocation version lost")
	}
	return nil
}
func (Store) SaveEndedContextTx(ctx context.Context, t tx.Tx, c identity.GameplayContext, expected int64) error {
	tag, err := t.Exec(ctx, saveEndedContext, c.ID.UUID().String(), optionalTime(c.EndedAt), optionalString(c.EndReason), c.LivenessVersion, expected)
	if err != nil {
		return err
	}
	if tag.RowsAffected() != 1 {
		return errors.New("context revocation version lost")
	}
	return nil
}
func (Store) RevokeSessionCredentialsTx(ctx context.Context, t tx.Tx, sid identity.SessionID, at time.Time) error {
	_, err := t.Exec(ctx, revokeSessionCredentials, sid.UUID().String(), at.UTC())
	return err
}
func (Store) RevokeGameplayCredentialsTx(ctx context.Context, t tx.Tx, sid identity.SessionID, at time.Time) error {
	_, err := t.Exec(ctx, revokeGameplayCredentials, sid.UUID().String(), at.UTC())
	return err
}
func (Store) TouchSessionActivityTx(ctx context.Context, t tx.Tx, sid identity.SessionID, cutoff, now time.Time) (bool, error) {
	tag, err := t.Exec(ctx, touchSessionActivity, sid.UUID().String(), cutoff.UTC(), now.UTC())
	if err != nil {
		return false, err
	}
	return tag.RowsAffected() == 1, nil
}

// ListIdleExpiredSessionIDsTx pages unrevoked sessions whose idle timeout has
// elapsed, in ascending id order after `after`.
func (Store) ListIdleExpiredSessionIDsTx(ctx context.Context, q tx.Queryer, now time.Time, after identity.SessionID, limit int) ([]identity.SessionID, error) {
	if q == nil || now.IsZero() || limit <= 0 {
		return nil, errors.New("idle expiry page requires a queryer, time and positive limit")
	}
	var raw []string
	if err := q.QueryRow(ctx, listIdleExpiredSessions, now.UTC(), after.UUID().String(), limit).Scan(&raw); err != nil {
		return nil, err
	}
	return parseSessionIDs(raw)
}

// RevokeIdleExpiredSessionsTx revokes the still-expired sessions of one batch
// and ends their children in the identity revocation order: session, live
// context, then both credential families. A session touched since the page was
// read is no longer expired and is left alone.
func (Store) RevokeIdleExpiredSessionsTx(ctx context.Context, t tx.Tx, sessions []identity.SessionID, now time.Time) (int64, error) {
	if t == nil || len(sessions) == 0 || now.IsZero() {
		return 0, errors.New("idle expiry revocation requires a transaction, targets and time")
	}
	ids := make([]string, 0, len(sessions))
	for _, session := range sessions {
		ids = append(ids, session.UUID().String())
	}
	var raw string
	if err := t.QueryRow(ctx, revokeIdleExpiredSessions, ids, now.UTC(), identity.RevocationReasonIdleExpired).Scan(&raw); err != nil {
		return 0, err
	}
	var revoked []string
	if err := json.Unmarshal([]byte(raw), &revoked); err != nil {
		return 0, err
	}
	if len(revoked) == 0 {
		return 0, nil
	}
	if _, err := t.Exec(ctx, endContextsSet, revoked, now.UTC(), identity.RevocationReasonIdleExpired); err != nil {
		return 0, err
	}
	if _, err := t.Exec(ctx, revokeSessionCredsSet, revoked, now.UTC()); err != nil {
		return 0, err
	}
	if _, err := t.Exec(ctx, revokeGameplayCredsSet, revoked, now.UTC()); err != nil {
		return 0, err
	}
	return int64(len(revoked)), nil
}

// FindLiveSessionsByPlayer lists the sessions that still hold a live gameplay
// context for one player. An operator command that names a player resolves the
// revocation target through the identities owner, never by guessing a session.
func (Store) FindLiveSessionsByPlayer(ctx context.Context, q tx.Queryer, player identity.PlayerID) ([]identity.SessionID, error) {
	if q == nil || !player.Valid() {
		return nil, errors.New("player id required")
	}
	var raw []string
	if err := q.QueryRow(ctx, findLivePlayerSessions, int64(player)).Scan(&raw); err != nil {
		return nil, err
	}
	out := make([]identity.SessionID, 0, len(raw))
	for _, value := range raw {
		sessionID, err := parseSessionID(value)
		if err != nil {
			return nil, err
		}
		out = append(out, sessionID)
	}
	return out, nil
}

// FindLiveSessionIDsForPlayersTx resolves the live sessions of every named
// player; a player without a live context contributes nothing.
func (Store) FindLiveSessionIDsForPlayersTx(ctx context.Context, q tx.Queryer, players []identity.PlayerID) ([]identity.SessionID, error) {
	if q == nil || len(players) == 0 {
		return nil, errors.New("player ids required")
	}
	raw := make([]int64, 0, len(players))
	for _, player := range players {
		if !player.Valid() {
			return nil, errors.New("player id required")
		}
		raw = append(raw, int64(player))
	}
	var pages []string
	if err := q.QueryRow(ctx, findLiveSessionIDsForPlayers, raw).Scan(&pages); err != nil {
		return nil, err
	}
	return parseSessionIDs(pages)
}

// ListLiveSessionIDsTx pages live sessions in ascending id order. The caller
// passes the last seen id (zero to start) and revokes the page before asking
// for the next one, so a batch never grows past limit.
func (Store) ListLiveSessionIDsTx(ctx context.Context, q tx.Queryer, server *identity.LogicalServerID, after identity.SessionID, limit int) ([]identity.SessionID, error) {
	if q == nil || limit <= 0 {
		return nil, errors.New("live session page requires a positive limit")
	}
	var serverID any
	if server != nil {
		if !server.Valid() {
			return nil, errors.New("logical server id required")
		}
		serverID = int32(*server)
	}
	var pages []string
	if err := q.QueryRow(ctx, listLiveSessionIDs, serverID, after.UUID().String(), limit).Scan(&pages); err != nil {
		return nil, err
	}
	return parseSessionIDs(pages)
}

// RevokeSessionsTx revokes one batch of sessions and their child rows in the
// identity lock order: session, then live context, then both credential
// families. The count is the sessions that were still live.
func (Store) RevokeSessionsTx(ctx context.Context, t tx.Tx, sessions []identity.SessionID, at time.Time, reason string) (int64, error) {
	if t == nil || len(sessions) == 0 || at.IsZero() || reason == "" {
		return 0, errors.New("session revocation requires a transaction, targets, time and reason")
	}
	ids := make([]string, 0, len(sessions))
	for _, session := range sessions {
		ids = append(ids, session.UUID().String())
	}
	tag, err := t.Exec(ctx, revokeSessionsSet, ids, at.UTC(), reason)
	if err != nil {
		return 0, err
	}
	if _, err := t.Exec(ctx, endContextsSet, ids, at.UTC(), reason); err != nil {
		return 0, err
	}
	if _, err := t.Exec(ctx, revokeSessionCredsSet, ids, at.UTC()); err != nil {
		return 0, err
	}
	if _, err := t.Exec(ctx, revokeGameplayCredsSet, ids, at.UTC()); err != nil {
		return 0, err
	}
	return tag.RowsAffected(), nil
}

func parseSessionIDs(pages []string) ([]identity.SessionID, error) {
	out := make([]identity.SessionID, 0, len(pages))
	for _, value := range pages {
		session, err := parseSessionID(value)
		if err != nil {
			return nil, err
		}
		out = append(out, session)
	}
	return out, nil
}

func parseAccountID(s string) (identity.AccountID, error) {
	u, e := ids.ParseUUID(s)
	if e != nil {
		return identity.AccountID{}, fmt.Errorf("account uuid: %w", e)
	}
	return identity.AccountIDFrom(u)
}
func parseSessionID(s string) (identity.SessionID, error) {
	u, e := ids.ParseUUID(s)
	if e != nil {
		return identity.SessionID{}, fmt.Errorf("session uuid: %w", e)
	}
	return identity.SessionIDFrom(u)
}
func parseContextID(s string) (identity.ContextID, error) {
	u, e := ids.ParseUUID(s)
	if e != nil {
		return identity.ContextID{}, fmt.Errorf("context uuid: %w", e)
	}
	return identity.ContextIDFrom(u)
}
func parseBindingID(s string) (identity.BindingID, error) {
	u, e := ids.ParseUUID(s)
	if e != nil {
		return identity.BindingID{}, fmt.Errorf("binding uuid: %w", e)
	}
	return identity.BindingIDFrom(u)
}
func optionalTime(t *time.Time) any {
	if t == nil {
		return nil
	}
	return t.UTC()
}
func optionalString(s string) any {
	if s == "" {
		return nil
	}
	return s
}
func nullableTime(v any) (*time.Time, error) {
	if v == nil {
		return nil, nil
	}
	switch x := v.(type) {
	case time.Time:
		y := x.UTC()
		return &y, nil
	case *time.Time:
		if x == nil {
			return nil, nil
		}
		y := x.UTC()
		return &y, nil
	default:
		return nil, fmt.Errorf("unexpected nullable time %T", v)
	}
}
func nullableString(v any) (string, error) {
	if v == nil {
		return "", nil
	}
	switch x := v.(type) {
	case string:
		return x, nil
	case *string:
		if x == nil {
			return "", nil
		}
		return *x, nil
	default:
		return "", fmt.Errorf("unexpected nullable string %T", v)
	}
}
func nullableInt64(v any) (*int64, error) {
	if v == nil {
		return nil, nil
	}
	switch x := v.(type) {
	case int64:
		y := x
		return &y, nil
	case int32:
		y := int64(x)
		return &y, nil
	case *int64:
		if x == nil {
			return nil, nil
		}
		y := *x
		return &y, nil
	default:
		return nil, fmt.Errorf("unexpected nullable int64 %T", v)
	}
}
