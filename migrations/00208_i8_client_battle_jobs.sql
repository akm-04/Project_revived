-- +goose Up
-- owner: Combat
-- CLIENT_BATTLE_ROUTE_V3 ruling 11: durable client battle jobs and the
-- versioned evidence codec column. Existing resolutions become evidence
-- version 1 through the column default; nothing is rewritten, backfilled or
-- re-addressed.
CREATE TABLE combat_client_jobs (
 attempt_id uuid PRIMARY KEY REFERENCES combat_attempts(attempt_id) ON DELETE CASCADE,
 mode text NOT NULL CHECK(char_length(mode) BETWEEN 1 AND 64),
 engine_abi text NOT NULL CHECK(engine_abi ~ '^GXB_CLIENT_ENGINE_V[0-9]{1,4}$'),
 corpus_id text NOT NULL CHECK(corpus_id ~ '^[0-9a-f]{64}$'),
 transform_id text NOT NULL CHECK(char_length(transform_id) BETWEEN 1 AND 128),
 snapshot_hash text NOT NULL CHECK(snapshot_hash ~ '^[0-9a-f]{64}$'),
 prepared_input_hash text NOT NULL CHECK(prepared_input_hash ~ '^[0-9a-f]{64}$'),
 stream_policy text NOT NULL CHECK(stream_policy='MRG32K3A_CLIENT_V1'),
 seed bigint[] NOT NULL CHECK(cardinality(seed)=6 AND array_position(seed,NULL) IS NULL AND 0 <= ALL(seed) AND 4294967295 >= ALL(seed)),
 issued_at timestamptz NOT NULL,
 deadline timestamptz NOT NULL,
 state text NOT NULL CHECK(state IN ('ISSUED','UPLOADED','DECLINED','EXPIRED')),
 fallback text CHECK(fallback IS NULL OR fallback='SERVER'),
 decline_reason text CHECK(decline_reason IS NULL OR decline_reason IN ('TIMEOUT','MEMORY','SELF_TEST','LOAD_ERROR','RUNTIME_ERROR','STREAM_ARGUMENT')),
 device_id text CHECK(device_id IS NULL OR char_length(device_id) BETWEEN 1 AND 256),
 engine_ms bigint CHECK(engine_ms IS NULL OR engine_ms BETWEEN 0 AND 600000),
 CHECK(deadline>issued_at),
 CHECK((state='DECLINED')=(decline_reason IS NOT NULL)),
 CHECK((state IN ('DECLINED','EXPIRED') AND fallback='SERVER') OR (state NOT IN ('DECLINED','EXPIRED') AND fallback IS NULL)),
 CHECK(state NOT IN ('UPLOADED','DECLINED') OR engine_ms IS NOT NULL)
);
ALTER TABLE combat_resolutions ADD COLUMN evidence_version integer NOT NULL DEFAULT 1 CHECK(evidence_version IN (1,2));
