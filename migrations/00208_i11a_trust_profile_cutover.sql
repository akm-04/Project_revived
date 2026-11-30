-- +goose Up
-- owner: Combat
-- CLIENT_BATTLE_ROUTE_V3 ruling 1 cutover (A239). Registers the
-- SERVER_ISSUED_CLIENT_OR_SERVER_V1 trust profile alongside the five PASS748
-- profiles: it is server-resolved (a new attempt is PENDING, never
-- NOT_REQUIRED), it never supersedes and it never ends SUPERSEDED, so both
-- non-supersession guards must treat it exactly like
-- SERVER_REPORT_AUTHORITATIVE_V1. The attempt row's entropy policy widens to
-- the client stream so a CLIENT_CAPABLE attempt records the policy its frozen
-- snapshot carries (CLIENT_BATTLE_ROUTE_V3 ruling 13). No row is rewritten:
-- every existing attempt keeps its profile and HMAC policy, and its terminal
-- replay is unchanged.
ALTER TABLE combat_attempts DROP CONSTRAINT combat_attempts_trust_profile_id_check;
ALTER TABLE combat_attempts ADD CONSTRAINT combat_attempts_trust_profile_id_check CHECK(trust_profile_id IN ('SERVER_REPORT_AUTHORITATIVE_V1','SERVER_ISSUED_CLIENT_OR_SERVER_V1','CLIENT_SUMMARY_ATTESTED_V1','CLIENT_FULL_REPORT_ATTESTED_V1','SERVER_ENTROPY_CLIENT_DERIVED_V1','PRACTICE_NO_VALUE_V1'));
ALTER TABLE combat_attempts DROP CONSTRAINT combat_attempts_server_resolution;
ALTER TABLE combat_attempts ADD CONSTRAINT combat_attempts_server_resolution CHECK((trust_profile_id IN ('SERVER_REPORT_AUTHORITATIVE_V1','SERVER_ISSUED_CLIENT_OR_SERVER_V1'))=(resolver_status<>'NOT_REQUIRED'));
ALTER TABLE combat_attempts DROP CONSTRAINT combat_attempts_supersede_chain;
ALTER TABLE combat_attempts ADD CONSTRAINT combat_attempts_supersede_chain CHECK(supersedes_attempt_id IS NULL OR (supersedes_attempt_id<>attempt_id AND trust_profile_id NOT IN ('SERVER_REPORT_AUTHORITATIVE_V1','SERVER_ISSUED_CLIENT_OR_SERVER_V1')));
ALTER TABLE combat_attempts DROP CONSTRAINT combat_attempts_superseded_kind;
ALTER TABLE combat_attempts ADD CONSTRAINT combat_attempts_superseded_kind CHECK(terminal_kind IS DISTINCT FROM 'SUPERSEDED' OR trust_profile_id NOT IN ('SERVER_REPORT_AUTHORITATIVE_V1','SERVER_ISSUED_CLIENT_OR_SERVER_V1'));
ALTER TABLE combat_attempts DROP CONSTRAINT combat_attempts_entropy_policy_version_check;
ALTER TABLE combat_attempts ADD CONSTRAINT combat_attempts_entropy_policy_version_check CHECK(entropy_policy_version IN ('HMAC_SHA256_COUNTER_LUA_RANDOM_COMPAT_V1','MRG32K3A_CLIENT_V1'));
