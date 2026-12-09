-- +goose Up
-- owner: events
-- I11A_EVENTS_SIX_FOUNDATION_V1 F1/F3: an immutable definition may pin the
-- catalogue revision its economics were validated against; legacy definitions
-- stay NULL (no backfill, no implicit active-content fallback). The claim
-- ledger's stored choice widens to ten for the new family; generic definition
-- tiers stay 1..3 and each child enforces its own row arity.
ALTER TABLE event_definitions
 ADD COLUMN content_revision text NULL REFERENCES gxb_content_revisions (revision_id) ON DELETE RESTRICT;

ALTER TABLE player_event_claims DROP CONSTRAINT player_event_claims_choice_check;
ALTER TABLE player_event_claims ADD CONSTRAINT player_event_claims_choice_check CHECK (choice BETWEEN 1 AND 10);
