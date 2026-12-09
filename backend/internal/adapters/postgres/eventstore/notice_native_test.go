//go:build postgres

package eventstore_test

import (
	"context"
	"strconv"
	"strings"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres/eventstore"
	domainevents "gxb.local/backend/v2/internal/domain/events"
)

func TestNoticeWindowReturnsLiveScheduledAndClaimableOccurrences(t *testing.T) {
	pool := e1Pool(t)
	c := context.Background()
	at := time.Now().UTC().Truncate(time.Microsecond)
	stamp := time.Now().UnixNano() % 100_000_000
	baseActivityID := int64(400_000_000) + stamp
	server := int32(8000) + int32(stamp%1000)
	serverID := int64(server)
	raw := pool.Raw()
	if _, err := raw.Exec(c, `INSERT INTO logical_servers(logical_server_id,name,directory_visible,existing_login_allowed,new_character_allowed,next_player_id,max_player_id,created_at) VALUES($1,'notice window',$2,$2,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, server, true, serverID*100000+25001, (serverID+1)*100000-1, at); err != nil {
		t.Fatal(err)
	}
	occurrences := []struct {
		name       string
		startsAt   time.Time
		endsAt     time.Time
		claimUntil time.Time
		want       bool
	}{
		{"running", at.Add(-30 * time.Minute), at.Add(30 * time.Minute), at.Add(time.Hour), true},
		{"scheduled", at.Add(2 * time.Hour), at.Add(3 * time.Hour), at.Add(4 * time.Hour), true},
		{"claim window", at.Add(-2 * time.Hour), at.Add(-time.Hour), at.Add(2 * time.Hour), true},
		{"ended", at.Add(-3 * time.Hour), at.Add(-2 * time.Hour), at.Add(-90 * time.Minute), false},
	}
	wanted := map[int64]bool{}
	for index, occurrence := range occurrences {
		activityID := baseActivityID + int64(index)
		command := "notice-window-" + strconv.FormatInt(activityID, 10)
		if _, err := raw.Exec(c, `INSERT INTO operator_commands(semantic_key,module_command,payload_sha256,principal,role,scope,reason,state,created_at,finished_at) VALUES($1,'events.deploy',$2,'test','root','global','test','APPLIED',$3,$3) ON CONFLICT DO NOTHING`, command, strings.Repeat("a", 64), at); err != nil {
			t.Fatal(err)
		}
		body := `{"activity_id":` + strconv.FormatInt(activityID, 10) + `,"revision":1,"archetype":"DISPLAY","client_requirements":{},"default_days":1}`
		if _, err := raw.Exec(c, `INSERT INTO event_definitions(activity_id,revision,body,sha256,deployed_by_command,deployed_at) VALUES($1,1,$2::jsonb,$3,$4,$5) ON CONFLICT DO NOTHING`, activityID, body, strings.Repeat("b", 64), command, at); err != nil {
			t.Fatal(err)
		}
		if _, err := raw.Exec(c, `INSERT INTO event_occurrences(logical_server_id,activity_id,definition_revision,starts_at,ends_at,claim_until,source,created_at) VALUES($1,$2,1,$3,$4,$5,'OPERATOR',$6)`, server, activityID, occurrence.startsAt, occurrence.endsAt, occurrence.claimUntil, at); err != nil {
			t.Fatalf("%s: %v", occurrence.name, err)
		}
		if occurrence.want {
			wanted[activityID] = true
		}
	}

	// A global group is copied to each server that can take it, so a copy on
	// another server must never stand in for a local row that was skipped or
	// cancelled.
	deployNoticeDefinition := func(activityID int64) {
		t.Helper()
		command := "notice-window-" + strconv.FormatInt(activityID, 10)
		if _, err := raw.Exec(c, `INSERT INTO operator_commands(semantic_key,module_command,payload_sha256,principal,role,scope,reason,state,created_at,finished_at) VALUES($1,'events.deploy',$2,'test','root','global','test','APPLIED',$3,$3) ON CONFLICT DO NOTHING`, command, strings.Repeat("a", 64), at); err != nil {
			t.Fatal(err)
		}
		body := `{"activity_id":` + strconv.FormatInt(activityID, 10) + `,"revision":1,"archetype":"DISPLAY","client_requirements":{},"default_days":1}`
		if _, err := raw.Exec(c, `INSERT INTO event_definitions(activity_id,revision,body,sha256,deployed_by_command,deployed_at) VALUES($1,1,$2::jsonb,$3,$4,$5) ON CONFLICT DO NOTHING`, activityID, body, strings.Repeat("b", 64), command, at); err != nil {
			t.Fatal(err)
		}
	}
	groupActivityIDs := []int64{baseActivityID + 10, baseActivityID + 11, baseActivityID + 12}
	for _, activityID := range groupActivityIDs {
		deployNoticeDefinition(activityID)
	}
	otherServer := serverID + 1
	if _, err := raw.Exec(c, `INSERT INTO logical_servers(logical_server_id,name,directory_visible,existing_login_allowed,new_character_allowed,next_player_id,max_player_id,created_at) VALUES($1,'notice window other',$2,$2,$2,$3,$4,$5) ON CONFLICT DO NOTHING`, int32(otherServer), true, otherServer*100000+25001, (otherServer+1)*100000-1, at); err != nil {
		t.Fatal(err)
	}
	insertGroup := func(activityID int64) int64 {
		t.Helper()
		var id int64
		if err := raw.QueryRow(c, `INSERT INTO event_global_groups(activity_id,definition_revision,starts_at,ends_at,state,revision,created_at) VALUES($1,1,$2,$3,'RUNNING',1,$2) RETURNING id`, activityID, at.Add(-time.Minute), at.Add(time.Hour)).Scan(&id); err != nil {
			t.Fatal(err)
		}
		return id
	}
	if _, err := raw.Exec(c, `INSERT INTO operator_commands(semantic_key,module_command,payload_sha256,principal,role,scope,reason,state,created_at,finished_at) VALUES('test-cancel','events.cancel',repeat('0',64),'test','root','global','notice window test','APPLIED',$1,$1) ON CONFLICT (semantic_key) DO NOTHING`, at); err != nil {
		t.Fatal(err)
	}
	insertGroupOccurrence := func(logicalServer, groupID, activityID int64, cancelledAt time.Time) {
		t.Helper()
		var cancelled *time.Time
		var cancelledBy *string
		if !cancelledAt.IsZero() {
			cancelled = &cancelledAt
			command := "test-cancel"
			cancelledBy = &command
		}
		if _, err := raw.Exec(c, `INSERT INTO event_occurrences(logical_server_id,activity_id,definition_revision,starts_at,ends_at,claim_until,source,created_at,global_group_id,cancelled_at,cancelled_by_command) VALUES($1,$2,1,$3,$4,$5,'OPERATOR',$6,$7,$8,$9)`,
			int32(logicalServer), activityID, at.Add(-time.Minute), at.Add(time.Hour), at.Add(2*time.Hour), at, groupID, cancelled, cancelledBy); err != nil {
			t.Fatal(err)
		}
	}
	localGroup := insertGroup(baseActivityID + 10)
	insertGroupOccurrence(serverID, localGroup, baseActivityID+10, time.Time{})
	remoteGroup := insertGroup(baseActivityID + 11)
	insertGroupOccurrence(otherServer, remoteGroup, baseActivityID+11, time.Time{})
	cancelledGroup := insertGroup(baseActivityID + 12)
	insertGroupOccurrence(serverID, cancelledGroup, baseActivityID+12, at)
	insertGroupOccurrence(otherServer, cancelledGroup, baseActivityID+12, time.Time{})

	rows, err := eventstore.Store{}.NoticeWindowTx(c, pool, serverID, at)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[int64]domainevents.Phase{}
	for _, row := range rows {
		if row.ActivityID >= baseActivityID && row.ActivityID <= baseActivityID+3 {
			seen[row.ActivityID] = row.State(at)
		}
	}
	for activityID := range wanted {
		phase, found := seen[activityID]
		if !found {
			t.Fatalf("activity %d is missing from the window", activityID)
		}
		if phase != domainevents.PhaseRunning && phase != domainevents.PhaseScheduled && phase != domainevents.PhaseClaimWindow {
			t.Fatalf("activity %d in phase %s", activityID, phase)
		}
	}
	if _, found := seen[baseActivityID+3]; found {
		t.Fatal("an ended occurrence must not be in the window")
	}
	localGroupSeen, cancelledGroupSeen := false, false
	for _, row := range rows {
		switch row.ActivityID {
		case baseActivityID + 10:
			if row.LogicalServerID != serverID {
				t.Fatalf("the local group copy came from server %d", row.LogicalServerID)
			}
			localGroupSeen = true
		case baseActivityID + 11:
			t.Fatalf("a remote group copy leaked onto server %d", serverID)
		case baseActivityID + 12:
			if row.LogicalServerID != serverID {
				t.Fatalf("a remote group copy leaked onto server %d", serverID)
			}
			cancelledGroupSeen = true
		}
	}
	if !localGroupSeen || !cancelledGroupSeen {
		t.Fatalf("local group copies missing: local=%v cancelled=%v", localGroupSeen, cancelledGroupSeen)
	}
}
