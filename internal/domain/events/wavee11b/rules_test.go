package wavee11b

import (
	"errors"
	"strings"
	"testing"
)

func TestGiftTablesMatchClientMisc(t *testing.T) {
	for _, testCase := range []struct {
		activityID int64
		items      []int64
	}{
		{activityID: Activity1142ID, items: []int64{50001519, 50001520}},
		{activityID: Activity1153ID, items: []int64{50001560}},
	} {
		gift, found := GiftOf(testCase.activityID)
		if !found || len(gift.ItemIDs) != len(testCase.items) {
			t.Fatalf("activity %d gift = %+v", testCase.activityID, gift)
		}
		for index, itemID := range testCase.items {
			got, ok := GiftItem(testCase.activityID, int64(index+1))
			if !ok || got != itemID {
				t.Fatalf("activity %d gift_index %d = %d", testCase.activityID, index+1, got)
			}
		}
		if _, ok := GiftItem(testCase.activityID, int64(len(testCase.items)+1)); ok {
			t.Fatalf("activity %d accepted an out-of-range gift index", testCase.activityID)
		}
	}
}

func TestValidateGiftRequest(t *testing.T) {
	if err := ValidateGiftRequest(Activity1142ID, 1, "hi"); err != nil {
		t.Fatalf("valid 1142 request: %v", err)
	}
	if err := ValidateGiftRequest(Activity1153ID, 1, strings.Repeat("好", MaxMessageRunes)); err != nil {
		t.Fatalf("50 multi-byte runes: %v", err)
	}
	if err := ValidateGiftRequest(Activity1142ID, 3, ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("out-of-range index error = %v", err)
	}
	if err := ValidateGiftRequest(Activity1153ID, 2, ""); !errors.Is(err, ErrInvalid) {
		t.Fatalf("1153 second index error = %v", err)
	}
	if err := ValidateGiftRequest(Activity1142ID, 1, strings.Repeat("x", MaxMessageRunes+1)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("long message error = %v", err)
	}
	if err := ValidateGiftRequest(Activity1142ID, 1, string([]byte{0xff})); !errors.Is(err, ErrInvalid) {
		t.Fatalf("invalid UTF-8 error = %v", err)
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
