-- +goose Up
-- owner: gmquestion
-- T0087 (CPO-13) operator GM inbox: one answer row per question, served in
-- MID 4 after its question as talker_id 10000, and the one global G2 catcher
-- switch. Questions stay immutable; a second answer replaces the row and the
-- operator command audit keeps the text it displaced.
CREATE TABLE player_gm_answers (
 question_id uuid PRIMARY KEY REFERENCES player_gm_questions(operation_id) ON DELETE CASCADE,
 message text NOT NULL CHECK(octet_length(message) BETWEEN 1 AND 4096),
 answered_at timestamptz NOT NULL,
 answered_command text NOT NULL CHECK(char_length(answered_command) BETWEEN 1 AND 128),
 automatic boolean NOT NULL DEFAULT false
);
CREATE TABLE gm_catcher_mode (
 singleton boolean PRIMARY KEY DEFAULT true CHECK(singleton),
 mode text NOT NULL CHECK(mode IN ('off','allow-list','everyone')),
 allowed_uids jsonb NOT NULL CHECK(jsonb_typeof(allowed_uids)='array' AND jsonb_array_length(allowed_uids)<=1000),
 updated_command text NOT NULL CHECK(char_length(updated_command) BETWEEN 1 AND 128),
 updated_at timestamptz NOT NULL,
 CHECK((mode='allow-list') OR jsonb_array_length(allowed_uids)=0),
 CHECK((mode<>'allow-list') OR jsonb_array_length(allowed_uids)>0)
);
INSERT INTO gm_catcher_mode(singleton,mode,allowed_uids,updated_command,updated_at) VALUES(true,'off','[]'::jsonb,'factory','2000-01-01T00:00:00Z');
-- The operator inbox reads newest first across players, and per server; the
-- per-player history index stays the MID 4 path.
CREATE INDEX player_gm_questions_operator_all ON player_gm_questions(asked_at DESC,operation_id DESC);
CREATE INDEX player_gm_questions_operator_server ON player_gm_questions(logical_server_id,asked_at DESC,operation_id DESC);