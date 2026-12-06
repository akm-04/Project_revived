package playerdata

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func testRoot(t *testing.T) string {
	t.Helper()
	directory, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for {
		if _, err := os.Stat(filepath.Join(directory, "docs", "data", "PLAYER_RESTORE_PLAN.json")); err == nil {
			return directory
		}
		parent := filepath.Dir(directory)
		if parent == directory {
			t.Fatal("backend root not found")
		}
		directory = parent
	}
}

func TestCloneCatalogSelectsOwnStateAndSkipsSharedRows(t *testing.T) {
	catalog, err := LoadCloneCatalog(testRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	selected, err := catalog.SelectedTables()
	if err != nil {
		t.Fatal(err)
	}
	chosen := make(map[string]bool, len(selected))
	for _, table := range selected {
		chosen[table.Table] = true
	}
	for _, table := range []string{"players", "player_profiles", "player_progression", "player_heroes", "player_item_stacks", "player_currency_balances", "commerce_privilege_roots", "player_dorm_rooms"} {
		if !chosen[table] {
			t.Fatalf("own state table %s is not cloned", table)
		}
	}
	for _, table := range []string{"mail_records", "mail_attachments", "social_friendships", "arena_players", "arena_matches", "ranking_board_scores", "guild_campaign_applications", "player_profile_comments", "friend_dm_roots", "player_public_profile_media_current", "conquer_school_reports", "conquer_school_report_views"} {
		if chosen[table] {
			t.Fatalf("shared table %s is cloned", table)
		}
	}
}

func TestRewriteCloneRowRemapsPlayerServerAndGeneratedUUID(t *testing.T) {
	rewrite := cloneRewrite{SourcePlayerID: 100001, TargetPlayerID: 200042, SourceServerID: 1, TargetServerID: 2, AccountUID: "new-account", Name: "Clone Name"}
	row := json.RawMessage(`{"player_id":100001,"logical_server_id":1,"record_id":"11111111-1111-1111-1111-111111111111","wins":3}`)
	updated, err := rewriteCloneRow("player_event_lvbu_record", []string{"player_id"}, row, rewrite, []string{"record_id"}, map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(updated, &fields); err != nil {
		t.Fatal(err)
	}
	if string(fields["player_id"]) != "200042" {
		t.Fatalf("player_id = %s", fields["player_id"])
	}
	if string(fields["logical_server_id"]) != "2" {
		t.Fatalf("logical_server_id = %s", fields["logical_server_id"])
	}
	if string(fields["record_id"]) == `"11111111-1111-1111-1111-111111111111"` {
		t.Fatal("generated uuid primary key was not remapped")
	}
}

func TestRewriteCloneRowSetsNameAndPlayerIdentity(t *testing.T) {
	rewrite := cloneRewrite{SourcePlayerID: 100001, TargetPlayerID: 200042, SourceServerID: 1, TargetServerID: 2, AccountUID: "new-account", Name: "Clone Name"}
	profile := json.RawMessage(`{"player_id":100001,"display_name":"Old Name"}`)
	updated, err := rewriteCloneRow("player_profiles", []string{"player_id"}, profile, rewrite, []string{"player_id"}, map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(updated, &fields); err != nil {
		t.Fatal(err)
	}
	if string(fields["player_id"]) != "200042" || string(fields["display_name"]) != `"Clone Name"` {
		t.Fatalf("profile row = %s", updated)
	}
	playerRow := json.RawMessage(`{"player_id":100001,"account_id":"old-account","logical_server_id":1,"created_at":"2026-01-01T00:00:00Z"}`)
	updated, err = rewriteCloneRow("players", []string{"player_id"}, playerRow, rewrite, []string{"player_id"}, map[string]string{})
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(updated, &fields); err != nil {
		t.Fatal(err)
	}
	if string(fields["player_id"]) != "200042" || string(fields["account_id"]) != `"new-account"` || string(fields["logical_server_id"]) != "2" {
		t.Fatalf("players row = %s", updated)
	}
}
