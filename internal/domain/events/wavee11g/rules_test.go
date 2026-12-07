package wavee11g

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestPacketIDRoundTrips(t *testing.T) {
	for _, test := range []struct {
		player  int64
		ordinal int64
	}{
		{1, 1}, {42, 7}, {1000000007, MaxPacketOrdinal},
	} {
		packetID := PacketID(test.player, test.ordinal)
		if packetID <= 0 {
			t.Fatalf("PacketID(%d,%d) = %d", test.player, test.ordinal, packetID)
		}
		player, ordinal, ok := SplitPacketID(packetID)
		if !ok || player != test.player || ordinal != test.ordinal {
			t.Fatalf("SplitPacketID(%d) = %d,%d,%v", packetID, player, ordinal, ok)
		}
	}
	for _, invalid := range []struct{ player, ordinal int64 }{{0, 1}, {1, 0}, {1, MaxPacketOrdinal + 1}, {-1, 1}} {
		if PacketID(invalid.player, invalid.ordinal) != 0 {
			t.Fatalf("PacketID(%d,%d) should refuse", invalid.player, invalid.ordinal)
		}
	}
	for _, invalid := range []int64{0, -1, 1} {
		if _, _, ok := SplitPacketID(invalid); ok {
			t.Fatalf("SplitPacketID(%d) should refuse", invalid)
		}
	}
}

func TestGrabSharePaysExactlyThePool(t *testing.T) {
	for _, tier := range Tiers {
		for number := int64(1); number <= MaxSend; number++ {
			pool := PacketMoney(tier, number)
			slots := PacketSlots(tier, number)
			total := int64(0)
			for ordinal := int64(1); ordinal <= slots; ordinal++ {
				share, ok := GrabShare(pool, slots, ordinal)
				if !ok {
					t.Fatalf("tier %d number %d ordinal %d refused", tier.ID, number, ordinal)
				}
				if share < tier.MinPerGrab {
					t.Fatalf("tier %d share %d below min %d", tier.ID, share, tier.MinPerGrab)
				}
				total += share
			}
			if total != pool {
				t.Fatalf("tier %d number %d paid %d of %d", tier.ID, number, total, pool)
			}
		}
	}
	if _, ok := GrabShare(10, 0, 1); ok {
		t.Fatal("zero slots should refuse")
	}
	if _, ok := GrabShare(10, 5, 0); ok {
		t.Fatal("ordinal zero should refuse")
	}
	if _, ok := GrabShare(10, 5, 6); ok {
		t.Fatal("ordinal past the slots should refuse")
	}
}

func TestValidateSendAndContent(t *testing.T) {
	if tier, err := ValidateSend(ActivityRedEnvelopeID, 4, 10); err != nil || tier.ID != 4 {
		t.Fatalf("valid send = %#v %v", tier, err)
	}
	for _, test := range []struct {
		activity, tier, number int64
	}{
		{1036, 0, 1}, {1036, 6, 1}, {1036, 1, 0}, {1036, 1, 11}, {1051, 1, 2}, {9999, 1, 1},
	} {
		if _, err := ValidateSend(test.activity, test.tier, test.number); !errors.Is(err, ErrInvalid) {
			t.Fatalf("ValidateSend(%d,%d,%d) = %v", test.activity, test.tier, test.number, err)
		}
	}
	if err := ValidateContent("hello"); err != nil {
		t.Fatal(err)
	}
	for _, invalid := range []string{"", strings.Repeat("a", ContentRunes+1), "bad\nline"} {
		if err := ValidateContent(invalid); !errors.Is(err, ErrInvalid) {
			t.Fatalf("ValidateContent(%q) = %v", invalid, err)
		}
	}
}

func TestSelfStatesAndWindow(t *testing.T) {
	if RedPacketSelfState(-3) != 0 || RedPacketSelfState(4) != 4 {
		t.Fatal("red packet self state")
	}
	if SakuraSelfState(0, false) != 0 || SakuraSelfState(1, false) != 1 || SakuraSelfState(1, true) != 2 {
		t.Fatal("sakura self state")
	}
	sentAt := time.Unix(1_000, 0)
	if PacketExpired(sentAt, sentAt.Add(time.Duration(ExpireSeconds-1)*time.Second)) {
		t.Fatal("packet expired too early")
	}
	if PacketExpired(sentAt, sentAt.Add(time.Duration(ExpireSeconds)*time.Second)) {
		t.Fatal("packet expired at the exact two-hour boundary")
	}
	if !PacketExpired(sentAt, sentAt.Add(time.Duration(ExpireSeconds+1)*time.Second)) {
		t.Fatal("packet did not expire after the two-hour window")
	}
	if PacketFinished(sentAt, sentAt, 5, 5) != true {
		t.Fatal("finished at the last slot")
	}
	if PacketFinished(sentAt, sentAt.Add(time.Second), 4, 5) != false {
		t.Fatal("unfinished packet")
	}
	if RemainingGrabs(3) != DailyGrabLimit-3 || RemainingGrabs(DailyGrabLimit+4) != 0 {
		t.Fatal("remaining grabs")
	}
}

func TestStockKindsAreActivityScoped(t *testing.T) {
	if StockKind(ActivityRedEnvelopeID, 2) == StockKind(ActivitySakuraPacketID, 2) {
		t.Fatal("stock kinds collide across activities")
	}
	if StockKind(ActivityRedEnvelopeID, 2) != "events.wavee11g.red_packet_stock.2" {
		t.Fatalf("red stock kind = %q", StockKind(ActivityRedEnvelopeID, 2))
	}
}
