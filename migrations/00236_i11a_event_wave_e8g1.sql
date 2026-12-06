-- +goose Up
-- owner: events
-- I11A_EVENTS_WAVE_E8G1_V1 section 1: event 1085 New Year Blessing wish
-- board, one row per player per occurrence. msg is the client-bounded 50-rune
-- blessing the bullet screen (MID 1398) and the award window read. The row is
-- purged 15 days after the occurrence is settled.
CREATE TABLE event_newyear_blessing_wish (
 occurrence_id bigint NOT NULL REFERENCES event_occurrences (id) ON DELETE CASCADE,
 player_id bigint NOT NULL REFERENCES players (player_id),
 msg text NOT NULL CHECK (char_length(msg) BETWEEN 1 AND 50),
 sent_at timestamptz NOT NULL,
 PRIMARY KEY (occurrence_id, player_id)
);
-- Serves both the 2-second bullet-screen recency poll (ORDER BY sent_at DESC LIMIT 60)
-- and the bounded occurrence purge without sorting the growing wish set.
CREATE INDEX event_newyear_blessing_wish_recent ON event_newyear_blessing_wish (occurrence_id, sent_at DESC, player_id DESC);

-- owner: events
-- I11A_EVENTS_WAVE_E8G1_V1 section 2: event 1147 Cao Zhi's Exam Paper state,
-- one row per player per occurrence. day is the 05:00 GMT+8 game day the paper
-- belongs to; quiz_ids the five question ids, quiz_ans the five submitted
-- options (0 = unanswered), quiz_count the client's remaining question count
-- and left_times the one paper the day grants. The row is purged 15 days after
-- the occurrence is settled.
CREATE TABLE event_text_paper_quiz_state (
 occurrence_id bigint NOT NULL REFERENCES event_occurrences (id) ON DELETE CASCADE,
 player_id bigint NOT NULL REFERENCES players (player_id),
 day bigint NOT NULL,
 quiz_ids jsonb NOT NULL DEFAULT '[]'::jsonb
  CHECK (jsonb_typeof(quiz_ids) = 'array' AND jsonb_array_length(quiz_ids) <= 5),
 quiz_ans jsonb NOT NULL DEFAULT '[0,0,0,0,0]'::jsonb
  CHECK (jsonb_typeof(quiz_ans) = 'array' AND jsonb_array_length(quiz_ans) = 5),
 quiz_count bigint NOT NULL DEFAULT 0 CHECK (quiz_count BETWEEN 0 AND 5),
 left_times bigint NOT NULL DEFAULT 1 CHECK (left_times BETWEEN 0 AND 1),
 updated_at timestamptz NOT NULL,
 PRIMARY KEY (occurrence_id, player_id)
);
CREATE INDEX event_text_paper_quiz_state_occurrence ON event_text_paper_quiz_state (occurrence_id);

-- owner: events
-- I11A_EVENTS_WAVE_E8G1_V1 section 3: event 1170 Voice Actor Quiz answer board,
-- one row per player per game day per occurrence. ids is the six partner ids
-- the client sent, names the six submitted CV names and correct the
-- right-answer count that selects the daily gift. The row is purged 15 days
-- after the occurrence is settled.
CREATE TABLE event_cv_link_state (
 occurrence_id bigint NOT NULL REFERENCES event_occurrences (id) ON DELETE CASCADE,
 player_id bigint NOT NULL REFERENCES players (player_id),
 day bigint NOT NULL,
 ids jsonb NOT NULL CHECK (jsonb_typeof(ids) = 'array' AND jsonb_array_length(ids) = 6),
 names jsonb NOT NULL CHECK (jsonb_typeof(names) = 'array' AND jsonb_array_length(names) = 6),
 correct bigint NOT NULL CHECK (correct BETWEEN 0 AND 6),
 answered_at timestamptz NOT NULL,
 PRIMARY KEY (occurrence_id, player_id, day)
);
CREATE INDEX event_cv_link_state_occurrence ON event_cv_link_state (occurrence_id);
