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
}
