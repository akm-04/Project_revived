// Package auction owns the I10B auction policy: the shared lot state machine,
// the bid increment and escrow arithmetic, and the client reply shape.
//
// MIDs: 2336 GET_AUCTION_INFO_BY_TYPE, 2337 GET_AUCTION_LOG, 2338
// AUCTION_BIDDING (tmp/virtualclient/src_64/app/common/network/mid.lua:752-754).
package auction

import (
	"errors"
	"time"

	"gxb.local/backend/v2/internal/domain/identity"
)

const (
	// PolicyID is the receipt policy version of every auction command.
	PolicyID = "I10B_AUCTION_V1"
	// ReceiptClass is the kernel receipt class of an accepted bid.
	ReceiptClass = "I10B_AUCTION"
	// LockRankLotRow is the lot row rank: above compat 470, below the I5
	// economy and mail suffix (610, 700+); see LEAD_SEAMS_I9-11 V2 section 2.
	LockRankLotRow uint16 = 480
	// MaxPositions is misc auction_max_pos (data/tables/misc.lua:4684-4687).
	MaxPositions int64 = 3
	// MaxBidPrice keeps ceil(1.01*price) and its successor inside int64.
	MaxBidPrice int64 = (1<<63 - 1 - 99) / 101
)

// The packaged auction schedule is misc auction_start_time=18000 and
// auction_end_time=77400 (data/tables/misc.lua:4666-4676), seconds of day in
// the source UTC+8 profile: bidding opens at 05:00 and closes at 21:30. D08
// requires the runtime to use these packaged values rather than invent a
// universal window.
const (
	auctionStartSecondOfDay int64 = 18_000
	auctionEndSecondOfDay   int64 = 77_400
	utc8OffsetSeconds       int64 = 8 * 60 * 60
	dayLengthSeconds        int64 = 24 * 60 * 60
)

// WindowWithinSchedule reports whether a lot's [start, end) opens and closes
// inside the packaged daily auction window. A lot may not open before 05:00,
// close after 21:30, or cross a UTC+8 midnight (which also bounds its duration
// by the 59400-second window).
func WindowWithinSchedule(start, end time.Time) bool {
	if start.IsZero() || end.IsZero() || !end.After(start) {
		return false
	}
	startSecond, startDay := utc8SecondOfDay(start)
	endSecond, endDay := utc8SecondOfDay(end)
	if startDay != endDay {
		return false
	}
	return startSecond >= auctionStartSecondOfDay && startSecond < auctionEndSecondOfDay &&
		endSecond > startSecond && endSecond <= auctionEndSecondOfDay
}

func utc8SecondOfDay(at time.Time) (int64, int64) {
	shifted := at.UTC().Unix() + utc8OffsetSeconds
	return shifted % dayLengthSeconds, shifted / dayLengthSeconds
}

// AuctionType is the client request field auction_type. The stock auction room
// hides its switch button (AuctionRoomWindow.lua:262), so only the global type
// is reachable; local stays defined but inactive.
type AuctionType int64

const (
	AuctionTypeLocal  AuctionType = 1
	AuctionTypeGlobal AuctionType = 2
)

func (t AuctionType) Valid() bool { return t == AuctionTypeLocal || t == AuctionTypeGlobal }

// CurrencyType is xyd.currencyType MANA/CRYSTAL (enums.lua:971-972).
type CurrencyType int64

const (
	CurrencyMana    CurrencyType = 1
	CurrencyCrystal CurrencyType = 2
)

func (c CurrencyType) Valid() bool { return c == CurrencyMana || c == CurrencyCrystal }

// ScalarKey is the canonical I5 scalar resource key of a currency.
func (c CurrencyType) ScalarKey() (string, bool) {
	switch c {
	case CurrencyMana:
		return "mana", true
	case CurrencyCrystal:
		return "crystal", true
	}
	return "", false
}

// Status is the durable lot state. PLANNED is represented by an OPEN lot whose
// start_at is still in the future; settlement closes bidding.
type Status string

const (
	StatusOpen      Status = "OPEN"
	StatusSettled   Status = "SETTLED"
	StatusClosed    Status = "CLOSED"
	StatusCancelled Status = "CANCELLED"
)

var (
	ErrInvalid      = errors.New("auction: invalid request")
	ErrRefused      = errors.New("auction: refused")
	ErrNotOpen      = errors.New("auction: lot is not open")
	ErrEnded        = errors.New("auction: deadline reached")
	ErrBidTooLow    = errors.New("auction: bid below the minimum")
	ErrNotDue       = errors.New("auction: lot is not due for settlement")
	ErrPositionBusy = errors.New("auction: position already has an open lot")
	ErrUnavailable  = errors.New("auction: unavailable")
)

// Lot is one auction lot. The D08 invariant keeps the lot revision, the
// leading escrow and the buyer identity in one row so a bid, a refund and the
// winner delivery are decided under one row lock.
type Lot struct {
	ID          int64
	AuctionType AuctionType
	Position    int64
	ItemID      int64
	ItemNum     int64
	Currency    CurrencyType
	StartPrice  int64
	// CurrentPrice is the start price before the first bid, then the leading
	// bid. It is also the exact amount escrowed for CurrentBuyer.
	CurrentPrice     int64
	CurrentBuyer     identity.PlayerID
	CurrentBuyerName string
	StartAt          time.Time
	EndAt            time.Time
	Status           Status
	Revision         int64
	CreatedAt        time.Time
	UpdatedAt        time.Time
}

// Bid is one accepted bid, snapshotted for MID 2337 (client reads time,
// region, player_name and price: AuctionBiddingWindow.lua:23-25).
type Bid struct {
	LotID      int64
	Revision   int64
	PlayerID   identity.PlayerID
	PlayerName string
	RegionName string
	Price      int64
	At         time.Time
}

// CreateRequest is an operator lot. Times are the lot's own open window; only
// type 2 (global) is active in Profile 1 (owner ruling 2026-12-06 #5d).
type CreateRequest struct {
	AuctionType AuctionType
	Position    int64
	ItemID      int64
	ItemNum     int64
	Currency    CurrencyType
	StartPrice  int64
	StartAt     time.Time
	EndAt       time.Time
}

func (r CreateRequest) Validate() error {
	if !r.AuctionType.Valid() || r.Position < 1 || r.Position > MaxPositions {
		return ErrInvalid
	}
	if r.ItemID <= 0 || r.ItemNum <= 0 || !r.Currency.Valid() {
		return ErrInvalid
	}
	if r.StartPrice <= 0 || r.StartPrice > MaxBidPrice {
		return ErrInvalid
	}
	if r.StartAt.IsZero() || r.EndAt.IsZero() || !r.EndAt.After(r.StartAt) {
		return ErrInvalid
	}
	return nil
}

// BiddingOpen reports whether the lot accepts a bid at now: status OPEN and
// start_at <= now < end_at (owner ruling 2026-12-06 #5b: exclusive deadline).
func (l Lot) BiddingOpen(now time.Time) bool {
	return l.Status == StatusOpen && !now.Before(l.StartAt) && now.Before(l.EndAt)
}

// MinimumBid is start_price for the first bid and ceil(1.01*current price)
// afterwards (AuctionBiddingWindow.lua:41,51,67,141-142,384,393; owner ruling #5c).
func (l Lot) MinimumBid() (int64, error) {
	if l.CurrentPrice <= 0 || l.CurrentPrice > MaxBidPrice {
		return 0, ErrInvalid
	}
	if !l.CurrentBuyer.Valid() {
		return l.StartPrice, nil
	}
	return (l.CurrentPrice*101 + 99) / 100, nil
}

// ValidateBid decides one client bid: the amount must be at least the minimum
// increment and the exclusive deadline must not have been reached.
func (l Lot) ValidateBid(price int64, now time.Time) error {
	if price <= 0 || price > MaxBidPrice {
		return ErrInvalid
	}
	if !l.BiddingOpen(now) {
		if l.Status == StatusOpen && !now.Before(l.EndAt) {
			return ErrEnded
		}
		return ErrNotOpen
	}
	minimum, err := l.MinimumBid()
	if err != nil {
		return err
	}
	if price < minimum {
		return ErrBidTooLow
	}
	return nil
}

// EscrowDelta is the amount a bid debits. A same-bidder increase reserves the
// difference only (owner ruling 2026-12-06 #5a); every other bidder reserves
// the full price because their previous escrow was already refunded.
func (l Lot) EscrowDelta(bidder identity.PlayerID, price int64) (int64, error) {
	if !l.CurrentBuyer.Valid() || bidder != l.CurrentBuyer {
		return price, nil
	}
	if price <= l.CurrentPrice {
		return 0, ErrBidTooLow
	}
	return price - l.CurrentPrice, nil
}

// EscrowReleased is the amount refunded when the current leader is displaced
// or the lot is cancelled: exactly the leading bid.
func (l Lot) EscrowReleased() int64 {
	if !l.CurrentBuyer.Valid() {
		return 0
	}
	return l.CurrentPrice
}
