//go:build postgres

package playerdisplay_test

// T0101: the A-270 room completion must survive two robustness gaps. A poisoned
// attempt (one whose completion fails permanently) is skipped so the good
// attempt after it still settles on the same tick. A due attempt whose room row
// was purged reaches a terminal instead of being rescanned forever: co-op and
// Fantasy settle the frozen roster without the room, occult records an explicit
// terminal because its settlement describes the room.

import (
	"testing"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	appadventure "gxb.local/backend/v2/internal/application/adventure"
	il "gxb.local/backend/v2/internal/application/illusion"
	oc "gxb.local/backend/v2/internal/application/occult"
	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/foundation/ids"
)

// t0101PoisonRoomAttempt stores an older attempt of the same mode whose locator
// freezes an unparseable room id. Only the skip keeps the good attempt behind it
// in the same oldest-first scan.
func t0101PoisonRoomAttempt(t *testing.T, p *pg.Pool, good cd.Attempt) ids.UUID {
	t.Helper()
	poisoned, err := ids.NewUUID()
	if err != nil {
		t.Fatal(err)
	}
	exec(t, p, `INSERT INTO combat_locator_roots(domain_kind,authority_scope,domain_locator)
SELECT domain_kind,authority_scope,'room:0' FROM combat_attempts WHERE attempt_id=$1`, good.ID.String())
	exec(t, p, `INSERT INTO combat_attempts(attempt_id,domain_kind,authority_scope,domain_locator,actor_player_id,gameplay_context_id,generation_ref,start_fingerprint,trust_profile_id,trust_profile_version,snapshot_hash,rules_corpus_version,entropy_policy_version,entropy_key_version,resolver_status,state,started_at,result_deadline,state_version)
SELECT $1,domain_kind,authority_scope,'room:0',actor_player_id,gameplay_context_id,generation_ref,start_fingerprint,trust_profile_id,trust_profile_version,snapshot_hash,rules_corpus_version,entropy_policy_version,entropy_key_version,'PENDING','STAGED',started_at-interval '1 minute',result_deadline,1
FROM combat_attempts WHERE attempt_id=$2`, poisoned.String(), good.ID.String())
	exec(t, p, `INSERT INTO combat_client_jobs(attempt_id,mode,engine_abi,corpus_id,transform_id,snapshot_hash,prepared_input_hash,stream_policy,seed,issued_at,deadline,state,fallback,decline_reason,device_id,engine_ms)
SELECT $1,mode,engine_abi,corpus_id,transform_id,snapshot_hash,prepared_input_hash,stream_policy,seed,clock_timestamp()-interval '2 minutes',clock_timestamp()-interval '1 second',state,fallback,decline_reason,device_id,engine_ms
FROM combat_client_jobs WHERE attempt_id=$2`, poisoned.String(), good.ID.String())
	return poisoned
}

// t0101PurgeRoom deletes the room row and its seats, the purge the completion
// races against.
func t0101PurgeRoom(t *testing.T, p *pg.Pool, roomID int64) {
	t.Helper()
	exec(t, p, `DELETE FROM shared_room_seats WHERE room_id=$1`, roomID)
	exec(t, p, `DELETE FROM shared_rooms WHERE room_id=$1`, roomID)
}

func t0101DueAttempt(t *testing.T, p *pg.Pool, start func() error) cd.Attempt {
	t.Helper()
	t0069SlowClientRoute(t, p)
	t0075ServerRouteAtEnd(t, p)
	job := t0069Deferral(t, start()).Jobs[0]
	attempt := t0066ReadAttempt(t, p, job.AttemptID)
	t0075FreezesClientAttempt(t, p, attempt)
	t0097ExpireDeadline(t, p, attempt.ID)
	return attempt
}

func TestT0101IllusionTeamPoisonedAttemptNative(t *testing.T) {
	f := newT0097Illusion(t)
	header := t0075HeaderContext(t)
	attempt := t0101DueAttempt(t, f.pool, func() error { return f.start(header) })
	poisoned := t0101PoisonRoomAttempt(t, f.pool, attempt)
	t0097Reconcile(t, il.Reconciler{Service: f.mode})
	resolved := t0066ReadAttempt(t, f.pool, attempt.ID)
	t0097FallbackResolution(t, f.pool, resolved)
	if settlements := t0097Settlements(t, f.pool, attempt.ID.String()); settlements != 3 {
		t.Fatalf("the good attempt behind the poisoned one settled %d members", settlements)
	}
	if stuck := t0066ReadAttempt(t, f.pool, poisoned); stuck.State != cd.Staged {
		t.Fatalf("the poisoned attempt changed state: %s", stuck.State)
	}
}

func TestT0101AdventureCoopPoisonedAttemptNative(t *testing.T) {
	f := newT0097Coop(t)
	header := t0075HeaderContext(t)
	attempt := t0101DueAttempt(t, f.pool, func() error { return f.start(header) })
	poisoned := t0101PoisonRoomAttempt(t, f.pool, attempt)
	t0097Reconcile(t, appadventure.Reconciler{Service: f.mode})
	resolved := t0066ReadAttempt(t, f.pool, attempt.ID)
	t0097FallbackResolution(t, f.pool, resolved)
	if settlements := t0097Settlements(t, f.pool, attempt.ID.String()); settlements != 3 {
		t.Fatalf("the good attempt behind the poisoned one settled %d members", settlements)
	}
	if stuck := t0066ReadAttempt(t, f.pool, poisoned); stuck.State != cd.Staged {
		t.Fatalf("the poisoned attempt changed state: %s", stuck.State)
	}
}

func TestT0101OccultTeamPoisonedAttemptNative(t *testing.T) {
	f := newT0097Occult(t)
	header := t0075HeaderContext(t)
	attempt := t0101DueAttempt(t, f.pool, func() error { return f.start(header) })
	poisoned := t0101PoisonRoomAttempt(t, f.pool, attempt)
	t0097Reconcile(t, oc.Reconciler{Service: f.mode})
	resolved := t0066ReadAttempt(t, f.pool, attempt.ID)
	t0097FallbackResolution(t, f.pool, resolved)
	if settlements := t0097Settlements(t, f.pool, attempt.ID.String()); settlements != 3 {
		t.Fatalf("the good attempt behind the poisoned one settled %d members", settlements)
	}
	if stuck := t0066ReadAttempt(t, f.pool, poisoned); stuck.State != cd.Staged {
		t.Fatalf("the poisoned attempt changed state: %s", stuck.State)
	}
}

func TestT0101IllusionTeamPurgedRoomNative(t *testing.T) {
	f := newT0097Illusion(t)
	header := t0075HeaderContext(t)
	attempt := t0101DueAttempt(t, f.pool, func() error { return f.start(header) })
	frozen := t0097FrozenMembers(t, f.pool, attempt.ID)
	t0101PurgeRoom(t, f.pool, f.roomID)
	t0097Reconcile(t, il.Reconciler{Service: f.mode})
	resolved := t0066ReadAttempt(t, f.pool, attempt.ID)
	t0097FallbackResolution(t, f.pool, resolved)
	if settlements := t0097Settlements(t, f.pool, attempt.ID.String()); settlements != 3 {
		t.Fatalf("the purged-room tick settled %d frozen members", settlements)
	}
	if results := scalar(t, f.pool, "SELECT count(*) FROM illusion_occurrence_results WHERE player_id=ANY($1::bigint[])", frozen); results != 3 {
		t.Fatalf("the purged-room tick credited %d frozen members", results)
	}
	t0097Reconcile(t, il.Reconciler{Service: f.mode})
	if settlements := t0097Settlements(t, f.pool, attempt.ID.String()); settlements != 3 {
		t.Fatalf("a second tick settled %d members", settlements)
	}
	if results := scalar(t, f.pool, "SELECT count(*) FROM illusion_occurrence_results WHERE player_id=ANY($1::bigint[])", frozen); results != 3 {
		t.Fatalf("a second tick credited %d members", results)
	}
}

func TestT0101AdventureCoopPurgedRoomNative(t *testing.T) {
	f := newT0097Coop(t)
	header := t0075HeaderContext(t)
	attempt := t0101DueAttempt(t, f.pool, func() error { return f.start(header) })
	frozen := t0097FrozenMembers(t, f.pool, attempt.ID)
	t0101PurgeRoom(t, f.pool, f.roomID)
	t0097Reconcile(t, appadventure.Reconciler{Service: f.mode})
	resolved := t0066ReadAttempt(t, f.pool, attempt.ID)
	t0097FallbackResolution(t, f.pool, resolved)
	if settlements := t0097Settlements(t, f.pool, attempt.ID.String()); settlements != 3 {
		t.Fatalf("the purged-room tick settled %d frozen members", settlements)
	}
	if mails := scalar(t, f.pool, "SELECT count(*) FROM mail_records WHERE source_kind='ADVENTURE_ILLUSION' AND source_key=$1", attempt.ID.String()); mails != 3 {
		t.Fatalf("the purged-room tick mailed %d frozen members", mails)
	}
	if reports := scalar(t, f.pool, "SELECT count(*) FROM adventure_reports WHERE report_id=$1", attempt.ID.String()); reports != 1 {
		t.Fatalf("the purged-room tick stored %d reports", reports)
	}
	if members := t0097FrozenMembers(t, f.pool, attempt.ID); len(members) != len(frozen) {
		t.Fatalf("the frozen roster changed: %v -> %v", frozen, members)
	}
	t0097Reconcile(t, appadventure.Reconciler{Service: f.mode})
	if settlements := t0097Settlements(t, f.pool, attempt.ID.String()); settlements != 3 {
		t.Fatalf("a second tick settled %d members", settlements)
	}
	if mails := scalar(t, f.pool, "SELECT count(*) FROM mail_records WHERE source_kind='ADVENTURE_ILLUSION' AND source_key=$1", attempt.ID.String()); mails != 3 {
		t.Fatalf("a second tick mailed %d members", mails)
	}
	if reports := scalar(t, f.pool, "SELECT count(*) FROM adventure_reports WHERE report_id=$1", attempt.ID.String()); reports != 1 {
		t.Fatalf("a second tick stored %d reports", reports)
	}
}

func TestT0101OccultTeamPurgedRoomNative(t *testing.T) {
	f := newT0097Occult(t)
	header := t0075HeaderContext(t)
	attempt := t0101DueAttempt(t, f.pool, func() error { return f.start(header) })
	t0101PurgeRoom(t, f.pool, f.roomID)
	t0097Reconcile(t, oc.Reconciler{Service: f.mode})
	resolved := t0066ReadAttempt(t, f.pool, attempt.ID)
	t0097FallbackResolution(t, f.pool, resolved)
	if resolved.TerminalKind != "OCCULT_TEAM_ROOM_PURGED" {
		t.Fatalf("the purged-room terminal kind is %q", resolved.TerminalKind)
	}
	if settlements := t0097Settlements(t, f.pool, attempt.ID.String()); settlements != 0 {
		t.Fatalf("the purged-room tick recorded %d member settlements without a room", settlements)
	}
	version := resolved.StateVersion
	t0097Reconcile(t, oc.Reconciler{Service: f.mode})
	if again := t0066ReadAttempt(t, f.pool, attempt.ID); again.StateVersion != version || again.TerminalKind != resolved.TerminalKind {
		t.Fatalf("a second tick changed the terminal: %+v -> %+v", resolved, again)
	}
	if settlements := t0097Settlements(t, f.pool, attempt.ID.String()); settlements != 0 {
		t.Fatalf("a second tick recorded %d member settlements", settlements)
	}
}
