package topfloor

import (
	"testing"
	"time"

	"gxb.local/backend/v2/internal/domain/identity"
	d "gxb.local/backend/v2/internal/domain/topfloor"
)

func TestFormationCarriesPetAndIdentity(t *testing.T) {
	pet := map[string]any{"pet_id": int64(7), "table_id": int64(20001001)}
	view := d.Display{Occupant: d.Occupant{Player: identity.PlayerID(100001)}, Rank: 4, Name: "defender", Level: 60, Wins: 2, Pet: pet}
	row := Formation(view)
	if row["rank"] != int64(4) || row["win"] != int64(2) || row["is_robot"] != false || row["table_id"] != int64(1) {
		t.Fatalf("formation identity %+v", row)
	}
	got, ok := row["pet"].(map[string]any)
	if !ok || got["pet_id"] != int64(7) || got["table_id"] != int64(20001001) {
		t.Fatalf("formation pet %#v", row["pet"])
	}
}

func TestSealHeroFieldsFollowTheSwitch(t *testing.T) {
	enemy := d.Display{Occupant: d.Occupant{Player: identity.PlayerID(100001)}, SealTableID: 10001001}
	player := d.Player{BestRank: 3, SealTableID: 10001002}
	closed := Arena(player, 4, []d.Display{enemy}, time.Unix(1700000000, 0), false)
	if closed["is_ban_open"] != int64(0) || closed["ban_hero_id"] != int64(0) {
		t.Fatalf("closed arena seal fields %#v", closed)
	}
	open := Arena(player, 4, []d.Display{enemy}, time.Unix(1700000000, 0), true)
	if open["is_ban_open"] != int64(1) || open["ban_hero_id"] != int64(10001002) {
		t.Fatalf("open arena seal fields %#v", open)
	}
	if row := open["enemies"].([]map[string]any)[0]; row["ban_hero_id"] != int64(10001001) {
		t.Fatalf("enemy seal field %#v", row)
	}
}
