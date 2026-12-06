package auction

import (
	"errors"
	"testing"
	"time"

	"gxb.local/backend/v2/internal/domain/identity"
)

func lotWith(buyer identity.PlayerID, price int64, start time.Time, end time.Time) Lot {
	return Lot{
		ID: 1, AuctionType: AuctionTypeGlobal, Position: 1, ItemID: 50001380, ItemNum: 1,
		Currency: CurrencyCrystal, StartPrice: 100, CurrentPrice: price, CurrentBuyer: buyer,
		StartAt: start, EndAt: end, Status: StatusOpen,
	}
}

// TestMinimumBidIsCeilOnePercent proves the increment the client computes with
// math.ceil(now_price * 1.01) (AuctionBiddingWindow.lua:47) and the initial-bid
// exception the owner ruled (2026-12-06 #5c).
func TestMinimumBidIsCeilOnePercent(t *testing.T) {
	now := time.Unix(10_000, 0).UTC()
	lot := lotWith(0, 100, now.Add(-time.Hour), now.Add(time.Hour))
	minimum, err := lot.MinimumBid()
	if err != nil || minimum != 100 {
		t.Fatalf("initial minimum %d %v, want 100", minimum, err)
	}

	bidder := identity.PlayerID(100001)
	for _, test := range []struct {
		price int64
		want  int64
	}{
		{price: 1, want: 2},
		{price: 99, want: 100},
		{price: 100, want: 101},
		{price: 101, want: 103},
		{price: 102, want: 104},
	} {
		lot.CurrentBuyer = bidder
		lot.CurrentPrice = test.price
		got, err := lot.MinimumBid()
		if err != nil || got != test.want {
			t.Fatalf("minimum after %d = %d %v, want %d", test.price, got, err, test.want)
		}
	}
}

// TestBidIncrementBoundary accepts the exact ceil and rejects ceil-1.
func TestBidIncrementBoundary(t *testing.T) {
	now := time.Unix(10_000, 0).UTC()
	bidder := identity.PlayerID(100001)
	lot := lotWith(bidder, 102, now.Add(-time.Hour), now.Add(time.Hour))

	if err := lot.ValidateBid(103, now); !errors.Is(err, ErrBidTooLow) {
		t.Fatalf("ceil-1 bid error %v, want ErrBidTooLow", err)
	}
	if err := lot.ValidateBid(104, now); err != nil {
		t.Fatalf("exact ceil bid refused: %v", err)
	}
}

// TestExclusiveDeadline proves now == end_at is refused and one nanosecond
// earlier is accepted (owner ruling 2026-12-06 #5b).
func TestExclusiveDeadline(t *testing.T) {
	end := time.Unix(20_000, 0).UTC()
	lot := lotWith(0, 100, end.Add(-time.Hour), end)

	if err := lot.ValidateBid(100, end); !errors.Is(err, ErrEnded) {
		t.Fatalf("bid at end_at error %v, want ErrEnded", err)
	}
	if err := lot.ValidateBid(100, end.Add(-time.Nanosecond)); err != nil {
		t.Fatalf("bid before end_at refused: %v", err)
	}
	if err := lot.ValidateBid(100, lot.StartAt.Add(-time.Nanosecond)); !errors.Is(err, ErrNotOpen) {
		t.Fatalf("bid before start error %v, want ErrNotOpen", err)
	}
}

// TestSameBidderReservesDifference proves ruling #5a (difference-only escrow)
// and that a displaced bidder's full escrow is released.
func TestSameBidderReservesDifference(t *testing.T) {
	bidder := identity.PlayerID(100001)
	lot := lotWith(bidder, 100, time.Unix(0, 0), time.Unix(1000, 0))

	delta, err := lot.EscrowDelta(bidder, 102)
	if err != nil || delta != 2 {
		t.Fatalf("same-bidder delta %d %v, want 2", delta, err)
	}
	delta, err = lot.EscrowDelta(identity.PlayerID(200001), 102)
	if err != nil || delta != 102 {
		t.Fatalf("new-bidder delta %d %v, want 102", delta, err)
	}
	if _, err = lot.EscrowDelta(bidder, 100); !errors.Is(err, ErrBidTooLow) {
		t.Fatalf("equal re-bid error %v, want ErrBidTooLow", err)
	}
	if released := lot.EscrowReleased(); released != 100 {
		t.Fatalf("released %d, want 100", released)
	}

	empty := lotWith(0, 100, time.Unix(0, 0), time.Unix(1000, 0))
	if delta, err = empty.EscrowDelta(bidder, 100); err != nil || delta != 100 {
		t.Fatalf("initial delta %d %v, want 100", delta, err)
	}
	if released := empty.EscrowReleased(); released != 0 {
		t.Fatalf("empty released %d, want 0", released)
	}
}

// TestPriceBound keeps the next increment inside int64.
func TestPriceBound(t *testing.T) {
	lot := lotWith(0, MaxBidPrice, time.Unix(0, 0), time.Unix(1000, 0))
	if err := lot.ValidateBid(MaxBidPrice+1, time.Unix(1, 0)); !errors.Is(err, ErrInvalid) {
		t.Fatalf("overflow bid error %v, want ErrInvalid", err)
	}
	lot.CurrentBuyer = identity.PlayerID(1)
	if _, err := lot.MinimumBid(); err != nil {
		t.Fatalf("maximum price minimum: %v", err)
	}

	request := CreateRequest{AuctionType: AuctionTypeGlobal, Position: 1, ItemID: 1, ItemNum: 1, Currency: CurrencyCrystal,
		StartPrice: MaxBidPrice, StartAt: time.Unix(0, 0), EndAt: time.Unix(1, 0)}
	if err := request.Validate(); err != nil {
		t.Fatalf("maximum start price refused: %v", err)
	}
	request.StartPrice = MaxBidPrice + 1
	if err := request.Validate(); !errors.Is(err, ErrInvalid) {
		t.Fatalf("overflow start price error %v, want ErrInvalid", err)
	}
}

// TestWindowWithinSchedule proves the packaged misc schedule profile
// (auction_start_time 18000 / auction_end_time 77400 UTC+8 seconds-of-day).
func TestWindowWithinSchedule(t *testing.T) {
	zone := time.FixedZone("UTC+8", int(utc8OffsetSeconds))
	day := time.Date(2026, time.January, 1, 0, 0, 0, 0, zone)
	at := func(hour, minute, second int) time.Time {
		return day.Add(time.Duration(hour)*time.Hour + time.Duration(minute)*time.Minute + time.Duration(second)*time.Second).UTC()
	}
	for name, window := range map[string]struct {
		start, end time.Time
		want       bool
	}{
		"full packaged window": {start: at(5, 0, 0), end: at(21, 30, 0), want: true},
		"hour inside":          {start: at(6, 0, 0), end: at(7, 0, 0), want: true},
		"opens before 05:00":   {start: at(4, 59, 59), end: at(6, 0, 0), want: false},
		"closes after 21:30":   {start: at(6, 0, 0), end: at(21, 30, 1), want: false},
		"crosses midnight":     {start: at(21, 0, 0), end: at(29, 0, 0), want: false},
		"empty window":         {start: at(6, 0, 0), end: at(6, 0, 0), want: false},
		"zero time":            {start: time.Time{}, end: at(6, 0, 0), want: false},
	} {
		if got := WindowWithinSchedule(window.start, window.end); got != window.want {
			t.Fatalf("%s: got %v want %v", name, got, window.want)
		}
	}
}

func TestCreateRequestValidation(t *testing.T) {
	start := time.Unix(1000, 0)
	valid := CreateRequest{AuctionType: AuctionTypeGlobal, Position: 3, ItemID: 50001380, ItemNum: 1,
		Currency: CurrencyCrystal, StartPrice: 100, StartAt: start, EndAt: start.Add(time.Hour)}
	if err := valid.Validate(); err != nil {
		t.Fatalf("valid request refused: %v", err)
	}
	for name, mutate := range map[string]func(*CreateRequest){
		"type":       func(r *CreateRequest) { r.AuctionType = 3 },
		"position":   func(r *CreateRequest) { r.Position = 4 },
		"item":       func(r *CreateRequest) { r.ItemID = 0 },
		"quantity":   func(r *CreateRequest) { r.ItemNum = 0 },
		"currency":   func(r *CreateRequest) { r.Currency = 3 },
		"price":      func(r *CreateRequest) { r.StartPrice = 0 },
		"window":     func(r *CreateRequest) { r.EndAt = r.StartAt },
		"start time": func(r *CreateRequest) { r.StartAt = time.Time{} },
	} {
		request := valid
		mutate(&request)
		if err := request.Validate(); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s: error %v, want ErrInvalid", name, err)
		}
	}
}
