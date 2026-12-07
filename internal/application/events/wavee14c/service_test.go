package wavee14c

import (
	"context"
	"errors"
	"strconv"
	"testing"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/application/playerdirectory"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee14c"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
)

func eventsOccurrence() events.Occurrence {
	return events.Occurrence{ID: 1}
}

func TestMissionBodyKeepsTableOrder(t *testing.T) {
	state := d.NewState()
	for index, mission := range d.Missions {
		key := strconv.FormatInt(mission.ID, 10)
		state.MissionCounts[key] = int64(index + 1)
		state.MissionLevels[key] = int64(index + 2)
	}
	state.MissionClaimed = true
	body := missionBody(state)
	ids, _ := body["mission_ids"].([]int64)
	counts, _ := body["mission_counts"].([]int64)
	levels, _ := body["mission_levs"].([]int64)
	if len(ids) != len(d.Missions) || len(counts) != len(d.Missions) || len(levels) != len(d.Missions) {
		t.Fatalf("arrays = %d/%d/%d, want %d", len(ids), len(counts), len(levels), len(d.Missions))
	}
	for index, mission := range d.Missions {
		if ids[index] != mission.ID || counts[index] != int64(index+1) || levels[index] != int64(index+2) {
			t.Fatalf("mission %d row = %d/%d/%d", index, ids[index], counts[index], levels[index])
		}
	}
	if body["is_award"] != int64(1) {
		t.Fatalf("is_award = %v", body["is_award"])
	}
}

func TestSettlementScoresApplyMiscCoefficients(t *testing.T) {
	damage, timeScore, alive, total, carry := settlementScores(100000, 40, 1)
	if damage != 1000 || timeScore != (d.BossTimeLimit-40)*300 || alive != -2000 {
		t.Fatalf("scores = %d/%d/%d", damage, timeScore, alive)
	}
	if total != damage+timeScore+alive || carry != total*3/10 {
		t.Fatalf("total/carry = %d/%d", total, carry)
	}
	_, _, _, clamped, _ := settlementScores(0, d.BossTimeLimit+50, 5)
	if clamped != 0 {
		t.Fatalf("negative total = %d, want 0", clamped)
	}
}

func TestSingleMonstersAlwaysReportThreeSlots(t *testing.T) {
	rows := singleMonsters(d.SingleState{})
	if len(rows) != d.SingleMonsterCount {
		t.Fatalf("rows = %d, want %d", len(rows), d.SingleMonsterCount)
	}
	first, _ := rows[0].(map[string]any)
	if first["monster_id"] != d.SingleMonsterIDs[0] || first["is_dead"] != int64(0) {
		t.Fatalf("first slot = %#v", first)
	}
}

func TestDeadHeroIDsFollowsStatusFlags(t *testing.T) {
	dead := deadHeroIDs([]int64{11, 22, 33}, "0|1|1")
	if len(dead) != 2 || dead[0] != 22 || dead[1] != 33 {
		t.Fatalf("dead = %#v", dead)
	}
	if len(deadHeroIDs([]int64{11}, "1|1")) != 1 {
		t.Fatal("status flags beyond the formation must be ignored")
	}
}

func TestFormationStringRoundTrips(t *testing.T) {
	if got := formationString([]int64{7, 8, 9}); got != "7|8|9" {
		t.Fatalf("formation = %q", got)
	}
}

func TestRoomBodyJoinsProfiles(t *testing.T) {
	room := d.NewRoom(4, 100)
	room, _ = room.AddMember(101)
	profiles := map[identity.PlayerID]playerdirectory.Profile{
		100: {Name: "Owner", Level: 9, ConquerLevel: 3, AvatarID: 5},
		101: {Name: "Guest", Level: 7, ConquerLevel: 2, AvatarID: 6},
	}
	body := roomBody(room, profiles)
	if body["room_id"] != int64(4) || body["owner"] != int64(100) || body["is_public"] != int64(1) {
		t.Fatalf("room body = %#v", body)
	}
	infos, _ := body["member_infos"].([]any)
	if len(infos) != 2 {
		t.Fatalf("member infos = %d", len(infos))
	}
	guest, _ := infos[1].(map[string]any)
	if guest["player_name"] != "Guest" || guest["lev"] != int64(7) {
		t.Fatalf("guest = %#v", guest)
	}
}

func TestRankEntriesJoinProfiles(t *testing.T) {
	rows := []appevents.RankEntry{{PlayerID: 100, Rank: 1, Score: 500}}
	profiles := map[identity.PlayerID]playerdirectory.Profile{100: {Name: "Ranker", Level: 12}}
	entries := rankEntries(rows, profiles, 3)
	first, _ := entries[0].(map[string]any)
	info, _ := first["player_info"].(map[string]any)
	if first["score"] != int64(500) || info["region"] != int64(3) || info["player_name"] != "Ranker" {
		t.Fatalf("entry = %#v", first)
	}
	if scoreOf(rows, 100) != 500 || scoreOf(rows, 101) != 0 {
		t.Fatal("scoreOf did not read the board")
	}
}

func TestChildWithoutPortsRefusesEveryRoute(t *testing.T) {
	child := &Child{}
	actor := identity.ActorContext{PlayerID: 1, LogicalServerID: 2}
	op := operation.Context{}
	calls := map[string]func() error{
		"Info":        func() error { _, err := child.Info(context.Background(), actor, op); return err },
		"CampInfo":    func() error { _, err := child.CampInfo(context.Background(), actor, op); return err },
		"MissionInfo": func() error { _, err := child.MissionInfo(context.Background(), actor, op); return err },
		"RoomList":    func() error { _, err := child.RoomList(context.Background(), actor, op); return err },
		"ShopInfo":    func() error { _, err := child.ShopInfo(context.Background(), actor, op); return err },
		"BossInfo":    func() error { _, err := child.BossInfo(context.Background(), actor, op); return err },
		"RankList":    func() error { _, err := child.RankList(context.Background(), actor, op); return err },
		"StartFight": func() error {
			_, err := child.StartFight(context.Background(), actor, StartFightRequest{}, op)
			return err
		},
		"FightResult": func() error {
			_, err := child.FightResult(context.Background(), actor, FightResultRequest{}, op)
			return err
		},
		"FirstEnter":   func() error { _, err := child.FirstEnter(context.Background(), actor, op); return err },
		"MissionAward": func() error { _, err := child.MissionAward(context.Background(), actor, op); return err },
		"MissionChat":  func() error { _, err := child.MissionChat(context.Background(), actor, op); return err },
		"Gacha":        func() error { _, err := child.Gacha(context.Background(), actor, 1, op); return err },
		"Exchange":     func() error { _, err := child.Exchange(context.Background(), actor, ExchangeRequest{}, op); return err },
		"GetAward":     func() error { _, err := child.GetAward(context.Background(), actor, GetAwardRequest{}, op); return err },
		"SetRoomPublic": func() error {
			_, err := child.SetRoomPublic(context.Background(), actor, RoomRequest{}, op)
			return err
		},
		"CreateRoom":    func() error { _, err := child.CreateRoom(context.Background(), actor, op); return err },
		"JoinRoom":      func() error { _, err := child.JoinRoom(context.Background(), actor, RoomRequest{}, op); return err },
		"QuickJoinRoom": func() error { _, err := child.QuickJoinRoom(context.Background(), actor, op); return err },
		"ExitRoom":      func() error { _, err := child.ExitRoom(context.Background(), actor, op); return err },
		"KickMember":    func() error { _, err := child.KickMember(context.Background(), actor, FriendRequest{}, op); return err },
		"InviteFriend": func() error {
			_, err := child.InviteFriend(context.Background(), actor, FriendRequest{}, op)
			return err
		},
		"EnterSingleFight": func() error { _, err := child.EnterSingleFight(context.Background(), actor, op); return err },
		"StartSingleFight": func() error {
			_, err := child.StartSingleFight(context.Background(), actor, PosRequest{}, op)
			return err
		},
		"SingleFightResult": func() error {
			_, err := child.SingleFightResult(context.Background(), actor, PosRequest{}, op)
			return err
		},
		"EndSingleFight": func() error { _, err := child.EndSingleFight(context.Background(), actor, op); return err },
		"EnterTeamFight": func() error { _, err := child.EnterTeamFight(context.Background(), actor, op); return err },
		"StartTeamFight": func() error {
			_, err := child.StartTeamFight(context.Background(), actor, PosRequest{}, op)
			return err
		},
		"TeamFightResult": func() error {
			_, err := child.TeamFightResult(context.Background(), actor, PosRequest{}, op)
			return err
		},
		"FinishTeamFight": func() error { _, err := child.FinishTeamFight(context.Background(), actor, op); return err },
	}
	for name, call := range calls {
		if err := call(); !errors.Is(err, appevents.ErrUnavailable) {
			t.Errorf("%s error = %v, want ErrUnavailable", name, err)
		}
	}
}

func TestDetailsAndMinigameSettlementAreInert(t *testing.T) {
	child := &Child{}
	if _, err := child.DetailsTx(context.Background(), nil, 1, eventsOccurrence(), time.Now()); !errors.Is(err, appevents.ErrUnavailable) {
		t.Fatalf("details without a query = %v, want ErrUnavailable", err)
	}
	if err := child.SettleMinigameTx(context.Background(), nil, eventsOccurrence(), time.Now()); !errors.Is(err, appevents.ErrUnavailable) {
		t.Fatalf("settle without time = %v", err)
	}
	if deleted, err := child.PurgeMinigameTx(context.Background(), nil, time.Now(), 10); err != nil || deleted != 0 {
		t.Fatalf("purge = %d, %v", deleted, err)
	}
}

func TestRuleErrorMapsDomainErrors(t *testing.T) {
	if !errors.Is(ruleError(d.ErrInvalid), appevents.ErrClaimMalformed) {
		t.Fatal("ErrInvalid did not map to ErrClaimMalformed")
	}
	if !errors.Is(ruleError(d.ErrRefused), appevents.ErrClaimRejected) {
		t.Fatal("ErrRefused did not map to ErrClaimRejected")
	}
}
