-- +goose Up
-- owner: Combat
-- CLIENT_BATTLE_DEFAULT_NO_SILENT_FALLBACK_V1 ruling 3: a declined or expired
-- client job records the tuning's fallback, which may be NONE (the client
-- battle fails visibly) or SERVER (the server re-runs it). The job also keeps
-- the reason it expired, so route status can report the last reasons. No
-- existing job row is rewritten: an old SERVER fallback stays valid and its
-- empty expiry reason reads as unknown.

-- +goose StatementBegin
DO $$
DECLARE
    c record;
BEGIN
    FOR c IN
        SELECT conname
        FROM pg_constraint
        WHERE conrelid = 'combat_client_jobs'::regclass
          AND contype = 'c'
          AND pg_get_constraintdef(oid) LIKE '%fallback%'
    LOOP
        EXECUTE format('ALTER TABLE combat_client_jobs DROP CONSTRAINT %I', c.conname);
    END LOOP;
END $$;
-- +goose StatementEnd

ALTER TABLE combat_client_jobs
 ADD CONSTRAINT combat_client_jobs_fallback_check
  CHECK(fallback IS NULL OR fallback IN ('SERVER','NONE')),
 ADD CONSTRAINT combat_client_jobs_fallback_decision_check
  CHECK((state IN ('DECLINED','EXPIRED') AND fallback IN ('SERVER','NONE')) OR (state NOT IN ('DECLINED','EXPIRED') AND fallback IS NULL));

ALTER TABLE combat_client_jobs
 ADD COLUMN expiry_reason text CHECK(expiry_reason IS NULL OR char_length(expiry_reason) BETWEEN 1 AND 64);

ALTER TABLE combat_client_jobs
 ADD CONSTRAINT combat_client_jobs_expiry_reason_state_check CHECK(state='EXPIRED' OR expiry_reason IS NULL);
