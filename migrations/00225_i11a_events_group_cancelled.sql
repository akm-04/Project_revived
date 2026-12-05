-- +goose Up
-- owner: events
-- T0075: allow CANCELLED on event_global_groups (with ended_at set so new
-- servers stop joining) and backfill existing groups whose occurrences are
-- all cancelled.

-- +goose StatementBegin
DO $$
DECLARE
    c record;
BEGIN
    FOR c IN
        SELECT conname
        FROM pg_constraint
        WHERE conrelid = 'event_global_groups'::regclass
          AND contype = 'c'
          AND pg_get_constraintdef(oid) LIKE '%ENDED%'
    LOOP
        EXECUTE format('ALTER TABLE event_global_groups DROP CONSTRAINT %I', c.conname);
    END LOOP;
END $$;
-- +goose StatementEnd

ALTER TABLE event_global_groups
    ADD CONSTRAINT event_global_groups_state_check
        CHECK (state IN ('SCHEDULED', 'RUNNING', 'ENDED', 'CANCELLED')),
    ADD CONSTRAINT event_global_groups_ended_at_check
        CHECK ((state IN ('ENDED', 'CANCELLED')) = (ended_at IS NOT NULL));

UPDATE event_global_groups g
SET state = 'CANCELLED',
    ended_at = (SELECT MAX(o.cancelled_at) FROM event_occurrences o WHERE o.global_group_id = g.id),
    revision = g.revision + 1
WHERE g.state IN ('SCHEDULED', 'RUNNING')
  AND EXISTS (SELECT 1 FROM event_occurrences o WHERE o.global_group_id = g.id)
  AND NOT EXISTS (SELECT 1 FROM event_occurrences o WHERE o.global_group_id = g.id AND o.cancelled_at IS NULL);
