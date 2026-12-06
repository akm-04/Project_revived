package logicalserver

import (
	"errors"
	"testing"
	"time"
)

func TestFirstOpenedAtNeverResets(t *testing.T) {
	now := time.Unix(100, 0).UTC()
	s := Server{ID: 1, Name: "Server 1", NextPlayerID: 125001, MaxPlayerID: 199999, StateVersion: 1}
	o, e := ApplyLifecycle(s, Open, now)
	if e != nil || o.FirstOpenedAt == nil {
		t.Fatal(e)
	}
	m, e := ApplyLifecycle(o, Maintenance, now.Add(time.Hour))
	if e != nil {
		t.Fatal(e)
	}
	o2, e := ApplyLifecycle(m, Open, now.Add(2*time.Hour))
	if e != nil {
		t.Fatal(e)
	}
	if !o2.FirstOpenedAt.Equal(*o.FirstOpenedAt) {
		t.Fatal("maintenance/reopen reset server age")
	}
}

func TestRetiredServerIsTerminalAndRepeatIsIdempotent(t *testing.T) {
	now := time.Unix(200, 0).UTC()
	s := Server{ID: 1, Name: "Server 1", NextPlayerID: 125001, MaxPlayerID: 199999, StateVersion: 3}
	r, err := ApplyLifecycle(s, Retired, now)
	if err != nil {
		t.Fatal(err)
	}
	if r.RetiredAt == nil || !r.RetiredAt.Equal(now) || r.DirectoryVisible || r.ExistingLoginAllowed || r.NewCharacterAllowed {
		t.Fatalf("retired=%+v", r)
	}
	again, err := ApplyLifecycle(r, Retired, now.Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	if again.StateVersion != r.StateVersion || !again.RetiredAt.Equal(*r.RetiredAt) {
		t.Fatalf("repeat changed tombstone: before=%+v after=%+v", r, again)
	}
	if _, err := ApplyLifecycle(r, Open, now.Add(2*time.Hour)); !errors.Is(err, ErrServerRetired) {
		t.Fatalf("reopen err=%v", err)
	}
}

func TestRetiredServerValidationRejectsAdmissionFlags(t *testing.T) {
	now := time.Unix(300, 0).UTC()
	s := Server{ID: 1, Name: "Server 1", NextPlayerID: 125001, MaxPlayerID: 199999, StateVersion: 2, RetiredAt: &now, DirectoryVisible: true}
	if err := s.Validate(); err == nil {
		t.Fatal("retired visible server validated")
	}
}

func TestNewServerSeedsTheStockBand(t *testing.T) {
	at := time.Unix(500, 0).UTC()
	visible, err := NewServer(7, "Seven", true, at)
	if err != nil {
		t.Fatal(err)
	}
	if visible.ID != 7 || visible.Name != "Seven" || !visible.DirectoryVisible || !visible.ExistingLoginAllowed || !visible.NewCharacterAllowed {
		t.Fatalf("visible = %+v", visible)
	}
	if visible.FirstOpenedAt == nil || !visible.FirstOpenedAt.Equal(at) || !visible.CreatedAt.Equal(at) {
		t.Fatalf("visible timestamps = %+v", visible)
	}
	if visible.NextPlayerID != BandMin(7) || visible.MaxPlayerID != BandMax(7) {
		t.Fatalf("visible band = %+v", visible)
	}
	hidden, err := NewServer(8, "Eight", false, at)
	if err != nil {
		t.Fatal(err)
	}
	if hidden.DirectoryVisible || hidden.ExistingLoginAllowed || hidden.NewCharacterAllowed || hidden.FirstOpenedAt != nil {
		t.Fatalf("hidden = %+v", hidden)
	}
	if _, err := NewServer(0, "None", true, at); err == nil {
		t.Fatal("server id zero was accepted")
	}
}

func TestPlanRetirementRefusesTheFourthVisibleServer(t *testing.T) {
	at := time.Unix(600, 0).UTC()
	server := Server{ID: 1, Name: "Server 1", DirectoryVisible: true, ExistingLoginAllowed: true, NewCharacterAllowed: true, NextPlayerID: 125001, MaxPlayerID: 199999, StateVersion: 1}
	if _, err := PlanRetirement(server, MinimumVisibleServers, at); !errors.Is(err, ErrMinimumVisibleServers) {
		t.Fatalf("err = %v", err)
	}
	retired, err := PlanRetirement(server, MinimumVisibleServers+1, at)
	if err != nil {
		t.Fatal(err)
	}
	if retired.RetiredAt == nil || !retired.RetiredAt.Equal(at) || retired.DirectoryVisible || retired.ExistingLoginAllowed || retired.NewCharacterAllowed {
		t.Fatalf("retired = %+v", retired)
	}
	again, err := PlanRetirement(retired, 1, at.Add(time.Hour))
	if err != nil || again.StateVersion != retired.StateVersion {
		t.Fatalf("repeat = %+v err=%v", again, err)
	}
	hidden := server
	hidden.DirectoryVisible = false
	hidden.ExistingLoginAllowed = false
	hidden.NewCharacterAllowed = false
	if _, err := PlanRetirement(hidden, 1, at); err != nil {
		t.Fatalf("an invisible server hit the visible floor: %v", err)
	}
}
