package combatstore

import (
	"context"
	"encoding/json"

	app "gxb.local/backend/v2/internal/application/combat"
	d "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/tx"
)

var _ app.BenchSampleStore = Store{}

// benchSettledAttemptsSQL selects the newest settled attempts of one mode
// family on one logical server for the phase-timing harness. It is read-only
// and bounded by the caller's sample count; the partial terminal index scopes
// the scan to the family, and started_at is the sample order. Server-scoped
// families use "server:<id>"; competition modes (ARENA, ARENA_PLAYOFFS,
// ONE_ON_ONE, ACADEMY_LEAGUE) freeze their attempts under the global
// competition scope, so that scope is always eligible too. Only
// server-resolved trusts qualify: a client-attested terminal attempt never
// carries a server resolution the harness could replay as a reference.
const benchSettledAttemptsSQL = `
SELECT COALESCE(json_agg(row_to_json(sample)),'[]'::json) FROM (
  SELECT attempt_id::text AS attempt_id,snapshot_hash,rules_corpus_version
  FROM combat_attempts
  WHERE domain_kind=$1
    AND authority_scope IN ($2,'GLOBAL')
    AND state='TERMINAL' AND resolver_status='READY'
    AND resolution_hash IS NOT NULL
    AND trust_profile_id IN ('SERVER_REPORT_AUTHORITATIVE_V1','SERVER_ISSUED_CLIENT_OR_SERVER_V1')
  ORDER BY started_at DESC,attempt_id
  LIMIT $3
) sample`

// benchSettledAttemptsByOwnerSQL selects the newest settled attempts of one
// owner-scoped mode family through the logical server that owns the attempt
// actor (EVENT_BATTLE_BRIDGE_V1 H6). A mode whose frozen authority scope is an
// occurrence id belongs to one logical server; player_id/100000 is the
// registered logical-server encoding, so a foreign server's run is never
// sampled (lead ruling A-263). Filters, ordering and limit match
// benchSettledAttemptsSQL.
const benchSettledAttemptsByOwnerSQL = `
SELECT COALESCE(json_agg(row_to_json(sample)),'[]'::json) FROM (
  SELECT attempt_id::text AS attempt_id,snapshot_hash,rules_corpus_version
  FROM combat_attempts
  WHERE domain_kind=$1
    AND $2>0 AND actor_player_id/100000=$2
    AND state='TERMINAL' AND resolver_status='READY'
    AND resolution_hash IS NOT NULL
    AND trust_profile_id IN ('SERVER_REPORT_AUTHORITATIVE_V1','SERVER_ISSUED_CLIENT_OR_SERVER_V1')
  ORDER BY started_at DESC,attempt_id
  LIMIT $3
) sample`

// BenchSettledAttemptsTx reads at most perMode settled attempts of one family.
func (Store) BenchSettledAttemptsTx(c context.Context, q tx.Queryer, family, authorityScope string, perMode int) ([]app.BenchSample, error) {
	if q == nil || family == "" || authorityScope == "" || perMode < 1 || perMode > d.BenchMaxPerMode {
		return nil, d.ErrInvalid
	}
	var raw string
	if err := q.QueryRow(c, benchSettledAttemptsSQL, family, authorityScope, perMode).Scan(&raw); err != nil {
		return nil, err
	}
	return decodeBenchSamples(raw)
}

// BenchSettledAttemptsByOwnerTx reads at most perMode settled attempts of one
// owner-scoped family on the logical server that owns the attempt actor.
func (Store) BenchSettledAttemptsByOwnerTx(c context.Context, q tx.Queryer, family string, ownerServer int64, perMode int) ([]app.BenchSample, error) {
	if q == nil || family == "" || ownerServer <= 0 || perMode < 1 || perMode > d.BenchMaxPerMode {
		return nil, d.ErrInvalid
	}
	var raw string
	if err := q.QueryRow(c, benchSettledAttemptsByOwnerSQL, family, ownerServer, perMode).Scan(&raw); err != nil {
		return nil, err
	}
	return decodeBenchSamples(raw)
}

func decodeBenchSamples(raw string) ([]app.BenchSample, error) {
	var rows []struct {
		AttemptID     string `json:"attempt_id"`
		SnapshotHash  string `json:"snapshot_hash"`
		RulesCorpusID string `json:"rules_corpus_version"`
	}
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	samples := make([]app.BenchSample, 0, len(rows))
	for _, row := range rows {
		attemptID, err := ids.ParseUUID(row.AttemptID)
		if err != nil || !d.ValidHash(row.SnapshotHash) || !d.ValidHash(row.RulesCorpusID) {
			return nil, d.ErrIntegrity
		}
		samples = append(samples, app.BenchSample{AttemptID: attemptID, SnapshotHash: row.SnapshotHash, RulesCorpusID: row.RulesCorpusID})
	}
	return samples, nil
}
