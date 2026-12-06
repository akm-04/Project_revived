package wavee12a

import (
	"errors"
	"strings"
	"testing"
)

func TestPresentItemsMatchClientMisc(t *testing.T) {
	want := []int64{60001139, 60001137, 60001140}
	got := PresentItemIDs()
	if len(got) != len(want) {
		t.Fatalf("items = %v", got)
	}
	for index, itemID := range want {
		if got[index] != itemID || !PresentItem(itemID) {
			t.Fatalf("item %d = %d present=%v", index, got[index], PresentItem(itemID))
		}
	}
	if PresentItem(60001138) {
		t.Fatal("accepted a non-table item")
	}
	if GiveLimit != 5 {
		t.Fatalf("give limit = %d", GiveLimit)
	}
}

func TestValidateRequest(t *testing.T) {
	if err := ValidateRequest(60001139, 1, "hi"); err != nil {
		t.Fatalf("valid request: %v", err)
	}
	if err := ValidateRequest(60001140, GiveLimit, strings.Repeat("好", MaxMessageRunes)); err != nil {
		t.Fatalf("boundary request: %v", err)
	}
	for name, err := range map[string]error{
		"foreign item":   ValidateRequest(60001138, 1, ""),
		"zero count":     ValidateRequest(60001139, 0, ""),
		"over the cap":   ValidateRequest(60001139, GiveLimit+1, ""),
		"long message":   ValidateRequest(60001139, 1, strings.Repeat("x", MaxMessageRunes+1)),
		"invalid UTF-8":  ValidateRequest(60001139, 1, string([]byte{0xff})),
		"nul in message": ValidateRequest(60001139, 1, "a\x00b"),
	} {
		if !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s error = %v", name, err)
		}
	}
}

func TestValidateTarget(t *testing.T) {
	if err := ValidateTarget(7, 8); err != nil {
		t.Fatalf("different players: %v", err)
	}
	if err := ValidateTarget(7, 7); !errors.Is(err, ErrRefused) {
		t.Fatalf("self gift error = %v", err)
	}
	if err := ValidateTarget(7, 0); !errors.Is(err, ErrInvalid) {
		t.Fatalf("missing target error = %v", err)
	}
}

func TestLimits(t *testing.T) {
	if err := CheckGiveLimit(0, GiveLimit); err != nil {
		t.Fatalf("full first send: %v", err)
	}
	if err := CheckGiveLimit(GiveLimit, 1); !errors.Is(err, ErrRefused) {
		t.Fatalf("over sender cap error = %v", err)
	}
	if err := CheckReceiveLimit(0, GiveLimit); err != nil {
		t.Fatalf("fresh recipient: %v", err)
	}
	if err := CheckReceiveLimit(GiveLimit, 1); !errors.Is(err, ErrRefused) {
		t.Fatalf("over recipient cap error = %v", err)
	}
}

func TestDetailsAndState(t *testing.T) {
	details := Details(State{GiveNum: 3})
	base, ok := details["base_info"].(map[string]any)
	if !ok || base["give_num"] != int64(3) {
		t.Fatalf("details = %#v", details)
	}
	if got := (State{GiveNum: -4}).Normalize().GiveNum; got != 0 {
		t.Fatalf("negative normalize = %d", got)
	}
	if got := (State{GiveNum: GiveLimit + 2}).Normalize().GiveNum; got != GiveLimit {
		t.Fatalf("over normalize = %d", got)
	}
}
