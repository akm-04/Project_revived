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
//
// LVBU_TOURNAMENT is the one sampled family whose frozen authority scope is not
// a logical server: I11A_EVENT_LVBU_L3_V1 section 1 pins the event occurrence
// id, so its rows are the only bare numeric scopes the bench accepts
// (CLIENT_BATTLE_ROUTE_V3 amendment 2026-12-01). ZHUGE_ENEMY freezes a bare
// occurrence id too but is outside the sampled set.
//
// shortcut: an LVBU sample is not filtered by logical server, because the
// attempt row carries only the occurrence and joining the event owner's table
// is forbidden across owners; replay is deterministic and reads no player
// state. Upgrade when an occurrence-to-server projection is exposed to combat.
const benchSettledAttemptsSQL = `
SELECT COALESCE(json_agg(row_to_json(sample)),'[]'::json) FROM (
  SELECT attempt_id::text AS attempt_id,snapshot_hash,rules_corpus_version
  FROM combat_attempts
  WHERE domain_kind=$1
    AND (authority_scope IN ($2,'GLOBAL') OR (domain_kind='LVBU_TOURNAMENT' AND authority_scope ~ '^[0-9]+$'))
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
