package eventstore

import (
	"context"
	"errors"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
)

var (
	_ appevents.FactReads  = Store{}
	_ appevents.FactWriter = Store{}
	_ appevents.FactPurger = Store{}
)

const hasRunningOccurrence = `SELECT EXISTS(
	SELECT 1 FROM event_occurrences
	WHERE logical_server_id=$1 AND cancelled_at IS NULL AND settled_at IS NULL
	AND starts_at <= $2 AND (ends_at IS NULL OR ends_at > $2)
)`

// HasRunningOccurrenceTx reports whether the server has an occurrence RUNNING at
// at. It is a plain read of the event_occurrences_open_server partial index and
// never takes FOR SHARE or FOR UPDATE.
func (Store) HasRunningOccurrenceTx(ctx context.Context, query tx.Queryer, server identity.LogicalServerID, at time.Time) (bool, error) {
	if query == nil || !server.Valid() || at.IsZero() {
		return false, errInvalid
	}
	var running bool
	if err := query.QueryRow(ctx, hasRunningOccurrence, int64(server), at.UTC()).Scan(&running); err != nil {
		return false, err
	}
	return running, nil
}

const insertPlayerFact = `INSERT INTO event_player_facts(
	player_id,fact_key,kind,source_domain,source_business_key,delta,value,occurred_at)
VALUES($1,$2,$3,$4,$5,$6,$7,$8)
ON CONFLICT (player_id, fact_key) DO NOTHING`

// InsertPlayerFactTx appends one fact; a duplicate (player, fact_key) writes
// nothing and returns inserted false.
func (Store) InsertPlayerFactTx(ctx context.Context, transaction tx.Tx, row appevents.PlayerFactRow) (bool, error) {
	if transaction == nil || !row.PlayerID.Valid() || row.FactKey == "" || row.Kind == "" || row.SourceDomain == "" || row.SourceBusinessKey == "" || row.OccurredAt.IsZero() {
		return false, errInvalid
	}
	effect, err := transaction.Exec(ctx, insertPlayerFact,
		int64(row.PlayerID), row.FactKey, row.Kind, row.SourceDomain, row.SourceBusinessKey,
		row.Delta, row.Value, row.OccurredAt.UTC())
	if err != nil {
		return false, err
	}
	return effect != nil && effect.RowsAffected() == 1, nil
}

// factWindow reports whether the query may run: an empty or inverted window is
// zero rows, not an error.
func factWindow(query tx.Queryer, playerID identity.PlayerID, kind string) error {
	if query == nil || !playerID.Valid() || kind == "" {
		return errInvalid
	}
	return nil
}

// SumFactDeltaTx sums delta over the half-open [from, to) window. It is a
// lock-free indexed read of the caller's snapshot.
func (Store) SumFactDeltaTx(ctx context.Context, query tx.Queryer, playerID identity.PlayerID, kind string, from, to time.Time) (int64, error) {
	if err := factWindow(query, playerID, kind); err != nil {
		return 0, err
	}
	if !to.After(from) {
		return 0, nil
	}
	var total int64
	if err := query.QueryRow(ctx, `SELECT COALESCE(SUM(delta),0) FROM event_player_facts
		WHERE player_id=$1 AND kind=$2 AND occurred_at>=$3 AND occurred_at<$4`,
		int64(playerID), kind, from.UTC(), to.UTC()).Scan(&total); err != nil {
		return 0, err
	}
	return total, nil
}

// SumFactDeltaByDomainsTx sums delta of one kind over the half-open [from, to)
// window for the named source domains only. An empty domain set is zero. It is
// a lock-free indexed read of the caller's snapshot.
func (Store) SumFactDeltaByDomainsTx(ctx context.Context, query tx.Queryer, playerID identity.PlayerID, kind string, domains []string, from, to time.Time) (int64, error) {
	if err := factWindow(query, playerID, kind); err != nil {
		return 0, err
	}
	if len(domains) == 0 || !to.After(from) {
		return 0, nil
	}
	var total int64
	if err := query.QueryRow(ctx, `SELECT COALESCE(SUM(delta),0) FROM event_player_facts
		WHERE player_id=$1 AND kind=$2 AND source_domain=ANY($3) AND occurred_at>=$4 AND occurred_at<$5`,
		int64(playerID), kind, domains, from.UTC(), to.UTC()).Scan(&total); err != nil {
		return 0, err
	}
	return total, nil
}

// CountFactDaysTx counts the game days in the half-open [from, to) window
// whose summed delta of one kind reaches threshold. A game day begins at
// 05:00 GMT+8, which is the instant shifted three hours and bucketed by the
// UTC day. It is one lock-free indexed read, so the day count is not capped.
func (Store) CountFactDaysTx(ctx context.Context, query tx.Queryer, playerID identity.PlayerID, kind string, threshold int64, from, to time.Time) (int64, error) {
	if err := factWindow(query, playerID, kind); err != nil {
		return 0, err
	}
	if !to.After(from) {
		return 0, nil
	}
	var days int64
	if err := query.QueryRow(ctx, `SELECT COUNT(*) FROM (
		SELECT date_trunc('day', occurred_at + interval '3 hours') AS game_day
		FROM event_player_facts
		WHERE player_id=$1 AND kind=$2 AND occurred_at>=$3 AND occurred_at<$4
		GROUP BY game_day
		HAVING SUM(delta)>=$5
	) qualified`,
		int64(playerID), kind, from.UTC(), to.UTC(), threshold).Scan(&days); err != nil {
		return 0, err
	}
	return days, nil
}

// MaxFactValueTx reads the high-water value over the half-open [from, to)
// window. It is a lock-free indexed read of the caller's snapshot.
func (Store) MaxFactValueTx(ctx context.Context, query tx.Queryer, playerID identity.PlayerID, kind string, from, to time.Time) (int64, error) {
	if err := factWindow(query, playerID, kind); err != nil {
		return 0, err
	}
	if !to.After(from) {
		return 0, nil
	}
	var value int64
	if err := query.QueryRow(ctx, `SELECT COALESCE(MAX(value),0) FROM event_player_facts
		WHERE player_id=$1 AND kind=$2 AND occurred_at>=$3 AND occurred_at<$4`,
		int64(playerID), kind, from.UTC(), to.UTC()).Scan(&value); err != nil {
		return 0, err
	}
	return value, nil
}

// CountFactsTx counts the facts of one kind over the half-open [from, to)
// window. It is a lock-free indexed read of the caller's snapshot.
func (Store) CountFactsTx(ctx context.Context, query tx.Queryer, playerID identity.PlayerID, kind string, from, to time.Time) (int64, error) {
	if err := factWindow(query, playerID, kind); err != nil {
		return 0, err
	}
	if !to.After(from) {
		return 0, nil
	}
	var count int64
	if err := query.QueryRow(ctx, `SELECT COUNT(*) FROM event_player_facts
		WHERE player_id=$1 AND kind=$2 AND occurred_at>=$3 AND occurred_at<$4`,
		int64(playerID), kind, from.UTC(), to.UTC()).Scan(&count); err != nil {
		return 0, err
	}
	return count, nil
}

const purgeEventPlayerFacts = `DELETE FROM event_player_facts WHERE ctid IN (
	SELECT ctid FROM event_player_facts WHERE occurred_at < $1 ORDER BY occurred_at LIMIT $2
)`

// PurgeEventPlayerFactsBeforeTx deletes at most limit facts older than cutoff
// and returns how many rows went. Repeated batches empty the backlog.
func (Store) PurgeEventPlayerFactsBeforeTx(ctx context.Context, transaction tx.Tx, cutoff time.Time, limit int) (int64, error) {
	if transaction == nil || cutoff.IsZero() || limit < 1 {
		return 0, errInvalid
	}
	effect, err := transaction.Exec(ctx, purgeEventPlayerFacts, cutoff.UTC(), limit)
	if err != nil {
		return 0, err
	}
	if effect == nil {
		return 0, errors.New("eventstore: fact purge wrote no result")
	}
	return effect.RowsAffected(), nil
}
