//go:build postgres

package playerdisplay_test

import (
	"testing"
	"time"

	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	app "gxb.local/backend/v2/internal/application/campaign"
	"gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/changes"
)

// TestI9_12VoyageMissionAdvancesOnVoyageTrialNative proves mission 10030 (task_req
// 125, "Finish any mission in Voyage 3 times") moves once per Voyage trial win,
// from both the battle settlement and the trial sweep, through the production
// objective fact port and the materializer the production composition uses.
func TestI9_12VoyageMissionAdvancesOnVoyageTrialNative(t *testing.T) {
	p := pool(t)
	s := campaignMode(t, p)
	at := prophecyDay(time.Now())
	s.Timed.Binder.Time = trialSweepClock{at: at}
	s.Facts = i5.ObjectiveFacts{Owner: missionOwner(p), Open: i5store.Store{Queryer: p}}

	a, revision := trialSweepActor(t, p, s, at)
	if got := missionProgress(t, p, a.PlayerID, 10030); got != 1 {
		t.Fatalf("Voyage mission after one trial clear = %d, want 1", got)
	}
	lines := []grant.Line{{Kind: grant.StackItem, ItemID: 50001013, Amount: 5}}
	if _, err := compositeI5(p).AdminGrant(ctx, authority().Operator, a.PlayerID, uuid().String(), "I9_12_MISSION_DAILY", lines, opPinned(revision)); err != nil {
		t.Fatal(err)
	}
	tracked, _ := changes.Track(ctx)
	if _, err := s.Sweep(tracked, a, app.Sweep{CampaignID: 16001, Type: 16, Count: 1, Kind: 1}, op()); err != nil {
		t.Fatal("trial sweep", err)
	}
	if got := missionProgress(t, p, a.PlayerID, 10030); got != 2 {
		t.Fatalf("Voyage mission after a swept Voyage trial = %d, want 2", got)
	}
}

// TestI9_12VoyageMissionDoesNotAdvanceOnLossNative pins the owner rule: a lost
// Voyage stage counts nothing for 10030.
func TestI9_12VoyageMissionDoesNotAdvanceOnLossNative(t *testing.T) {
	p := pool(t)
	s := campaignMode(t, p)
	at := prophecyDay(time.Now())
	s.Timed.Binder.Time = trialSweepClock{at: at}
	s.Facts = i5.ObjectiveFacts{Owner: missionOwner(p), Open: i5store.Store{Queryer: p}}

	a, _, team := trialActor(t, p, s, at)
	if _, err := s.Fight(ctx, a, app.Fight{CampaignID: 16001, Type: 16, Formation: team}, op()); err != nil {
		t.Fatal("trial fight", err)
	}
	tracked, _ := changes.Track(ctx)
	if _, err := s.Result(tracked, a, app.Result{CampaignID: 16001, Type: 16, Star: 0, Formation: team}, op()); err != nil {
		t.Fatal("trial loss", err)
	}
	if got := missionProgress(t, p, a.PlayerID, 10030); got != 0 {
		t.Fatalf("Voyage mission after a lost trial = %d, want 0", got)
	}
}

// TestI9_12VoyageSweepCountsOncePerActionNative proves one sweep action counts
// one Voyage finish even when it sweeps several runs (I9_11_TRIAL_SWEEP_V1 T6,
// owner rule 2026-11-28). Two trial uses are consumed, but 10030 advances once.
func TestI9_12VoyageSweepCountsOncePerActionNative(t *testing.T) {
	p := pool(t)
	s := campaignMode(t, p)
	at := prophecyDay(time.Now())
	s.Timed.Binder.Time = trialSweepClock{at: at}
	s.Facts = i5.ObjectiveFacts{Owner: missionOwner(p), Open: i5store.Store{Queryer: p}}
	s.Privileges = fixedVIP(4)

	a, revision, _ := trialActor(t, p, s, at)
	day := modes.Day(at)
	exec(t, p, `INSERT INTO campaign_players(player_id,normal_bonus_id,super_bonus_id,pending_generation,last_generation,state_version,updated_at)VALUES($1,0,0,'','',1,clock_timestamp()) ON CONFLICT(player_id) DO NOTHING`, int64(a.PlayerID))
	exec(t, p, `INSERT INTO campaign_nodes(player_id,campaign_id,star,win_day,wins,reset_day,resets,partner_drop)VALUES($1,16001,3,$2,1,$2,0,false) ON CONFLICT(player_id,campaign_id) DO UPDATE SET star=3`, int64(a.PlayerID), day)
	lines := []grant.Line{{Kind: grant.StackItem, ItemID: 50001013, Amount: 5}}
	if _, err := compositeI5(p).AdminGrant(ctx, authority().Operator, a.PlayerID, uuid().String(), "I9_12_MISSION_DAILY", lines, opPinned(revision)); err != nil {
		t.Fatal(err)
	}
	tracked, _ := changes.Track(ctx)
	if _, err := s.Sweep(tracked, a, app.Sweep{CampaignID: 16001, Type: 16, Count: 2, Kind: 1}, op()); err != nil {
		t.Fatal("trial sweep", err)
	}
	if got := trialUsed(t, p, a.PlayerID); got != 2 {
		t.Fatalf("sweep consumed %d trial uses, want 2", got)
	}
	if got := missionProgress(t, p, a.PlayerID, 10030); got != 1 {
		t.Fatalf("Voyage mission after a two-run sweep = %d, want 1", got)
	}
}
