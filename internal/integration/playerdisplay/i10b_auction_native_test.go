//go:build postgres

package playerdisplay_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
	"testing"
	"time"

	pg "gxb.local/backend/v2/internal/adapters/postgres"
	"gxb.local/backend/v2/internal/adapters/postgres/contentstore"
	"gxb.local/backend/v2/internal/adapters/postgres/i5store"
	"gxb.local/backend/v2/internal/adapters/postgres/kernelstore"
	"gxb.local/backend/v2/internal/adapters/postgres/nativebirth"
	"gxb.local/backend/v2/internal/adapters/stockruntime"
	appauction "gxb.local/backend/v2/internal/application/auction"
	gen "gxb.local/backend/v2/internal/application/generation"
	"gxb.local/backend/v2/internal/domain/auction"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/mail"
	"gxb.local/backend/v2/internal/foundation/tx"
	"gxb.local/backend/v2/internal/protocol/httpedge"
	"gxb.local/backend/v2/internal/protocol/replyconformance"
)

// auctionClock is the test's authoritative decision time. The production
// composition binds postgres.AuthoritativeTime; the native test moves this
// clock onto the exclusive end_at boundary.
type auctionClock struct{ at time.Time }

func (c *auctionClock) Now(context.Context) (time.Time, error) { return c.at, nil }

const auctionStackItem = int64(50001004)

func TestI10BAuctionNative(t *testing.T) {
	database := pool(t)
	revision := installed(t, database)
	first := bornOn(t, database, nativebirth.PersistBare, 1)
	second := bornOn(t, database, nativebirth.PersistBare, 2)
	exec(t, database, "UPDATE player_profiles SET display_name=$2 WHERE player_id=$1", int64(first.PlayerID), "AuctionAlpha")
	exec(t, database, "UPDATE player_profiles SET display_name=$2 WHERE player_id=$1", int64(second.PlayerID), "AuctionBeta")
	exec(t, database, "UPDATE player_directory_profiles SET name=$2 WHERE player_id=$1", int64(first.PlayerID), "AuctionAlpha")
	exec(t, database, "UPDATE player_directory_profiles SET name=$2 WHERE player_id=$1", int64(second.PlayerID), "AuctionBeta")

	startAt, endAt, base := auctionWindow()
	clock := &auctionClock{at: base}
	composition := auctionComposition(t, database, clock, first)
	service := composition.Service
	lot := auctionLot(t, database, service, startAt, endAt)
	t.Cleanup(func() {
		exec(t, database, "DELETE FROM auction_bids WHERE lot_id=$1", lot.ID)
		exec(t, database, "DELETE FROM auction_lots WHERE lot_id=$1", lot.ID)
	})

	firstDispatcher := composition.Dispatcher
	secondDispatcher := stockruntime.AuctionDispatcher{Authority: playtestAuthority{actor: second}, Service: service}

	info := firstDispatcher.Dispatch(ctx, i911bRequest(first, 2336, map[string]any{"auction_type": int64(2)}, opPinned(revision)))
	if info.HTTPStatus != http.StatusOK {
		t.Fatalf("auction info status %d body %#v", info.HTTPStatus, info.Body)
	}
	replyconformance.Check(t, 2336, info.Body)
	opening := auctionRows(t, info.Body)
	if len(opening) != 1 {
		t.Fatalf("opening lot rows %#v", info.Body)
	}
	firstRow, _ := opening[0].(map[string]any)
	if number(t, firstRow["item_id"]) != auctionStackItem ||
		number(t, firstRow["now_price"]) != 100 || number(t, firstRow["is_done"]) != 0 {
		t.Fatalf("opening lot %#v", info.Body)
	}

	// A bids the start price, then raises by exactly the 1% increment: only the
	// difference may leave A's balance (owner ruling 2026-12-06 #5a).
	bid(t, firstDispatcher, first, revision, 100, http.StatusOK)
	bid(t, firstDispatcher, first, revision, 102, http.StatusOK)
	if got := auctionCurrency(t, database, first.PlayerID); got != 898 {
		t.Fatalf("same-bidder escrow %d, want 898", got)
	}
	if auctionRefundCount(t, database, first.PlayerID) != 0 {
		t.Fatal("same bidder refunded its own raise")
	}

	// B outbids from another logical server: A's full escrow is released as a
	// unique refund entitlement, B reserves the whole bid.
	outbid := i911bRequest(second, 2338, map[string]any{"auction_type": int64(2), "auction_pos": int64(1), "price": int64(104)}, opPinned(revision))
	outbidReply := secondDispatcher.Dispatch(ctx, outbid)
	if outbidReply.HTTPStatus != http.StatusOK {
		t.Fatalf("outbid status %d body %#v", outbidReply.HTTPStatus, outbidReply.Body)
	}
	replyconformance.Check(t, 2338, outbidReply.Body)
	if got := auctionCurrency(t, database, second.PlayerID); got != 896 {
		t.Fatalf("new bidder escrow %d, want 896", got)
	}
	refund := auctionMail(t, database, first.PlayerID, "AUCTION_REFUND")
	if refund.SourceKey != fmt.Sprintf("lot:%d:2", lot.ID) {
		t.Fatalf("refund source key %q", refund.SourceKey)
	}

	// R6 replay: the same operation returns the stored answer and debits once.
	replay := secondDispatcher.Dispatch(ctx, outbid)
	if replay.HTTPStatus != http.StatusOK || replay.Body["auction_info"] == nil {
		t.Fatalf("replay status %d body %#v", replay.HTTPStatus, replay.Body)
	}
	firstJSON, _ := json.Marshal(outbidReply.Body)
	replayJSON, _ := json.Marshal(replay.Body)
	if string(firstJSON) != string(replayJSON) {
		t.Fatalf("replay body %s != %s", replayJSON, firstJSON)
	}
	if got := auctionCurrency(t, database, second.PlayerID); got != 896 {
		t.Fatalf("replay debited again: %d", got)
	}
	if got := auctionMailCount(t, database, first.PlayerID, "AUCTION_REFUND"); got != 1 {
		t.Fatalf("refund mails %d, want 1", got)
	}

	// The second server sees the same global lot row.
	seen := secondDispatcher.Dispatch(ctx, i911bRequest(second, 2336, map[string]any{"auction_type": int64(2)}, opPinned(revision)))
	if seen.HTTPStatus != http.StatusOK {
		t.Fatalf("cross-server info status %d body %#v", seen.HTTPStatus, seen.Body)
	}
	rows := auctionRows(t, seen.Body)
	if len(rows) != 1 {
		t.Fatalf("cross-server lot rows %#v", seen.Body)
	}
	seenRow, _ := rows[0].(map[string]any)
	if number(t, seenRow["now_price"]) != 104 || number(t, seenRow["now_buyer"]) != int64(second.PlayerID) {
		t.Fatalf("cross-server lot %#v", seen.Body)
	}
	name, _ := seenRow["buyer_info"].(map[string]any)
	if name == nil || name["player_name"] != "AuctionBeta" {
		t.Fatalf("buyer_info %#v", seenRow)
	}

	log := firstDispatcher.Dispatch(ctx, i911bRequest(first, 2337, map[string]any{"auction_type": int64(2), "auction_pos": int64(1)}, opPinned(revision)))
	if log.HTTPStatus != http.StatusOK {
		t.Fatalf("log status %d body %#v", log.HTTPStatus, log.Body)
	}
	entries, _ := log.Body["log_list"].([]any)
	if len(entries) != 3 {
		t.Fatalf("log entries %#v", log.Body)
	}
	newest, _ := entries[0].(map[string]any)
	if number(t, newest["price"]) != 104 || newest["player_name"] != "AuctionBeta" || newest["region"] == "" {
		t.Fatalf("newest log row %#v", newest)
	}

	// The refund entitlement returns A's released escrow on claim.
	claims := genuineGrants(database)
	if _, err := claims.ClaimMail(ctx, first, refund.Address, opPinned(revision)); err != nil {
		t.Fatalf("claim refund: %v", err)
	}
	if got := auctionCurrency(t, database, first.PlayerID); got != 1000 {
		t.Fatalf("refund claim balance %d, want 1000", got)
	}

	// The deadline is exclusive (owner ruling 2026-12-06 #5b): bidding at
	// now == end_at is refused and reserves nothing.
	clock.at = endAt
	late := secondDispatcher.Dispatch(ctx, i911bRequest(second, 2338, map[string]any{"auction_type": int64(2), "auction_pos": int64(1), "price": int64(106)}, opPinned(revision)))
	if late.HTTPStatus != http.StatusConflict {
		t.Fatalf("bid at end_at status %d body %#v", late.HTTPStatus, late.Body)
	}
	if got := auctionCurrency(t, database, second.PlayerID); got != 896 {
		t.Fatalf("late bid reserved %d", got)
	}
	if got := auctionBidCount(t, database, lot.ID); got != 3 {
		t.Fatalf("late bid recorded: %d rows", got)
	}

	// Settlement at the same boundary delivers the item once and is idempotent.
	settled, err := service.Settle(ctx, lot.ID, opPinned(revision))
	if err != nil {
		t.Fatalf("settle: %v", err)
	}
	if settled["status"] != string(auction.StatusSettled) || settled["delivered"] != true || number(t, settled["winner"]) != int64(second.PlayerID) {
		t.Fatalf("settlement %#v", settled)
	}
	again, err := service.Settle(ctx, lot.ID, opPinned(revision))
	if err != nil {
		t.Fatalf("second settle: %v", err)
	}
	if again["status"] != string(auction.StatusSettled) || again["delivered"] != true || number(t, again["lot_id"]) != lot.ID {
		t.Fatalf("repeated settlement %#v", again)
	}
	if got := auctionMailCount(t, database, second.PlayerID, "AUCTION_WIN"); got != 1 {
		t.Fatalf("winner mails %d, want 1", got)
	}

	win := auctionMail(t, database, second.PlayerID, "AUCTION_WIN")
	if _, err = claims.ClaimMail(ctx, second, win.Address, opPinned(revision)); err != nil {
		t.Fatalf("claim win: %v", err)
	}
	if got := stackQuantity(t, database, second.PlayerID, auctionStackItem); got != 1 {
		t.Fatalf("winner stack %d, want 1", got)
	}
}

func auctionComposition(t *testing.T, database *pg.Pool, clock *auctionClock, actor identity.ActorContext) stockruntime.AuctionComposition {
	t.Helper()
	return stockruntime.NewAuctionComposition(stockruntime.AuctionDependencies{
		Timed:       gen.TimedRunner{Binder: gen.Binder{Time: clock}, Runner: tx.Runner{DB: database}},
		Fresh:       database,
		Content:     contentstore.Store{},
		Values:      i5store.Store{Queryer: database},
		Receipts:    kernelstore.Store{},
		ReceiptRead: kernelstore.Reader{Queryer: database},
		Authority:   playtestAuthority{actor: actor},
	})
}

func auctionLot(t *testing.T, database *pg.Pool, service appauction.Service, startAt, endAt time.Time) auction.Lot {
	t.Helper()
	transaction, err := database.Begin(ctx, tx.Options{Isolation: tx.Serializable})
	if err != nil {
		t.Fatal(err)
	}
	defer transaction.Rollback(ctx)
	lot, err := service.CreateTx(ctx, transaction, auction.CreateRequest{
		AuctionType: auction.AuctionTypeGlobal, Position: 1,
		ItemID: auctionStackItem, ItemNum: 1, Currency: auction.CurrencyCrystal,
		StartPrice: 100, StartAt: startAt, EndAt: endAt,
	}, startAt)
	if err != nil {
		t.Fatalf("create lot: %v", err)
	}
	if err = transaction.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	return lot
}

func bid(t *testing.T, dispatcher stockruntime.AuctionDispatcher, actor identity.ActorContext, revision string, price int64, want int) {
	t.Helper()
	response := dispatcher.Dispatch(ctx, i911bRequest(actor, 2338, map[string]any{"auction_type": int64(2), "auction_pos": int64(1), "price": price}, opPinned(revision)))
	if response.HTTPStatus != want {
		t.Fatalf("bid %d status %d body %#v", price, response.HTTPStatus, response.Body)
	}
	if want == http.StatusOK {
		replyconformance.Check(t, 2338, response.Body)
	}
}

func auctionRows(t *testing.T, body map[string]any) []any {
	t.Helper()
	rows, ok := body["auction_list"].([]any)
	if !ok {
		t.Fatalf("auction_list %#v", body)
	}
	return rows
}

func auctionCurrency(t *testing.T, database *pg.Pool, player identity.PlayerID) int64 {
	t.Helper()
	var amount int64
	if err := database.Raw().QueryRow(ctx, "SELECT amount FROM player_currency_balances WHERE player_id=$1 AND resource_key='crystal'", int64(player)).Scan(&amount); err != nil {
		t.Fatal(err)
	}
	return amount
}

func auctionMail(t *testing.T, database *pg.Pool, player identity.PlayerID, sourceKind string) mail.Record {
	t.Helper()
	for _, record := range auctionMails(t, database, player) {
		if record.SourceKind == sourceKind {
			return record
		}
	}
	t.Fatalf("no %s mail for %d", sourceKind, player)
	return mail.Record{}
}

func auctionMailCount(t *testing.T, database *pg.Pool, player identity.PlayerID, sourceKind string) int {
	t.Helper()
	count := 0
	for _, record := range auctionMails(t, database, player) {
		if record.SourceKind == sourceKind {
			count++
		}
	}
	return count
}

func auctionRefundCount(t *testing.T, database *pg.Pool, player identity.PlayerID) int {
	t.Helper()
	return auctionMailCount(t, database, player, "AUCTION_REFUND")
}

func auctionMails(t *testing.T, database *pg.Pool, player identity.PlayerID) []mail.Record {
	t.Helper()
	records, _, _, err := (i5store.Store{Queryer: database}).ListMail(ctx, player, time.Now().UTC(), 50)
	if err != nil {
		t.Fatal(err)
	}
	return records
}

func auctionBidCount(t *testing.T, database *pg.Pool, lotID int64) int {
	t.Helper()
	var count int
	if err := database.Raw().QueryRow(ctx, "SELECT count(*) FROM auction_bids WHERE lot_id=$1", lotID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	return count
}

// auctionWindow is a lot window from the packaged misc schedule: 05:00 to 21:30
// UTC+8 (auction_start_time 18000, auction_end_time 77400).
func auctionWindow() (time.Time, time.Time, time.Time) {
	zone := time.FixedZone("UTC+8", 8*60*60)
	now := time.Now().In(zone)
	start := time.Date(now.Year(), now.Month(), now.Day(), 5, 0, 0, 0, zone)
	end := time.Date(now.Year(), now.Month(), now.Day(), 21, 30, 0, 0, zone)
	return start.UTC(), end.UTC(), start.Add(time.Hour).UTC()
}

func cleanupAuctionLot(t *testing.T, database *pg.Pool, lotID int64) {
	t.Cleanup(func() {
		exec(t, database, "DELETE FROM auction_bids WHERE lot_id=$1", lotID)
		exec(t, database, "DELETE FROM auction_lots WHERE lot_id=$1", lotID)
	})
}

func auctionLedgerSnapshot(t *testing.T, database *pg.Pool, player identity.PlayerID) (spend, gain, crystalDay int64) {
	t.Helper()
	if err := database.Raw().QueryRow(ctx, "SELECT COALESCE(SUM(amount),0) FROM player_spend_events WHERE player_id=$1 AND resource='scalar:crystal'", int64(player)).Scan(&spend); err != nil {
		t.Fatal(err)
	}
	if err := database.Raw().QueryRow(ctx, "SELECT COALESCE(SUM(amount),0) FROM player_gain_events WHERE player_id=$1 AND resource='scalar:crystal'", int64(player)).Scan(&gain); err != nil {
		t.Fatal(err)
	}
	if err := database.Raw().QueryRow(ctx, "SELECT COALESCE(SUM(spent),0) FROM player_crystal_spend_days WHERE player_id=$1", int64(player)).Scan(&crystalDay); err != nil {
		t.Fatal(err)
	}
	return spend, gain, crystalDay
}

func cancelAuctionLot(t *testing.T, database *pg.Pool, service appauction.Service, lotID int64, at time.Time) map[string]any {
	t.Helper()
	transaction, err := database.Begin(ctx, tx.Options{Isolation: tx.Serializable})
	if err != nil {
		t.Fatal(err)
	}
	defer transaction.Rollback(ctx)
	reply, err := service.CancelTx(ctx, transaction, lotID, at)
	if err != nil {
		t.Fatalf("cancel lot: %v", err)
	}
	if err = transaction.Commit(ctx); err != nil {
		t.Fatal(err)
	}
	return reply
}

// TestI10BAuctionLedgerExclusion proves D08:29: bid escrow is neither
// qualifying spend nor earned income, so a bid -> outbid -> refund loop cannot
// farm spend/gain objectives.
func TestI10BAuctionLedgerExclusion(t *testing.T) {
	database := pool(t)
	revision := installed(t, database)
	leader := bornOn(t, database, nativebirth.PersistBare, 1)
	outbidder := bornOn(t, database, nativebirth.PersistBare, 2)
	startAt, endAt, base := auctionWindow()
	clock := &auctionClock{at: base}
	composition := auctionComposition(t, database, clock, leader)
	lot := auctionLot(t, database, composition.Service, startAt, endAt)
	cleanupAuctionLot(t, database, lot.ID)

	leaderDispatcher := composition.Dispatcher
	outbidderDispatcher := stockruntime.AuctionDispatcher{Authority: playtestAuthority{actor: outbidder}, Service: composition.Service}
	leaderSpend, leaderGain, leaderDay := auctionLedgerSnapshot(t, database, leader.PlayerID)
	outbidderSpend, outbidderGain, outbidderDay := auctionLedgerSnapshot(t, database, outbidder.PlayerID)

	bid(t, leaderDispatcher, leader, revision, 100, http.StatusOK)
	if got := auctionCurrency(t, database, leader.PlayerID); got != 900 {
		t.Fatalf("escrow balance %d, want 900", got)
	}
	bid(t, outbidderDispatcher, outbidder, revision, 104, http.StatusOK)
	if got := auctionCurrency(t, database, outbidder.PlayerID); got != 896 {
		t.Fatalf("outbid escrow %d, want 896", got)
	}
	refund := auctionMail(t, database, leader.PlayerID, "AUCTION_REFUND")
	if _, err := genuineGrants(database).ClaimMail(ctx, leader, refund.Address, opPinned(revision)); err != nil {
		t.Fatalf("claim refund: %v", err)
	}
	if got := auctionCurrency(t, database, leader.PlayerID); got != 1000 {
		t.Fatalf("refund claim balance %d, want 1000", got)
	}

	for _, snapshot := range []struct {
		name    string
		player  identity.PlayerID
		spend   int64
		gain    int64
		crystal int64
	}{
		{name: "leader", player: leader.PlayerID, spend: leaderSpend, gain: leaderGain, crystal: leaderDay},
		{name: "outbidder", player: outbidder.PlayerID, spend: outbidderSpend, gain: outbidderGain, crystal: outbidderDay},
	} {
		spend, gain, crystalDay := auctionLedgerSnapshot(t, database, snapshot.player)
		if spend != snapshot.spend {
			t.Fatalf("%s spend events %d, want unchanged %d", snapshot.name, spend, snapshot.spend)
		}
		if gain != snapshot.gain {
			t.Fatalf("%s gain events %d, want unchanged %d", snapshot.name, gain, snapshot.gain)
		}
		if crystalDay != snapshot.crystal {
			t.Fatalf("%s daily crystal spend %d, want unchanged %d", snapshot.name, crystalDay, snapshot.crystal)
		}
	}
}

// TestI10BAuctionConcurrentBids races two bidders on one lot. The lot row lock
// must serialize them: the second bidder's higher price wins, at most one
// refund is minted, and both wallets match the accepted bids exactly.
func TestI10BAuctionConcurrentBids(t *testing.T) {
	database := pool(t)
	revision := installed(t, database)
	first := bornOn(t, database, nativebirth.PersistBare, 1)
	second := bornOn(t, database, nativebirth.PersistBare, 2)
	startAt, endAt, base := auctionWindow()
	clock := &auctionClock{at: base}
	composition := auctionComposition(t, database, clock, first)
	lot := auctionLot(t, database, composition.Service, startAt, endAt)
	cleanupAuctionLot(t, database, lot.ID)

	firstDispatcher := composition.Dispatcher
	secondDispatcher := stockruntime.AuctionDispatcher{Authority: playtestAuthority{actor: second}, Service: composition.Service}
	results := make([]httpedge.Response, 2)
	start := make(chan struct{})
	var wait sync.WaitGroup
	wait.Add(2)
	go func() {
		defer wait.Done()
		<-start
		results[0] = firstDispatcher.Dispatch(ctx, i911bRequest(first, 2338, map[string]any{"auction_type": int64(2), "auction_pos": int64(1), "price": int64(120)}, opPinned(revision)))
	}()
	go func() {
		defer wait.Done()
		<-start
		results[1] = secondDispatcher.Dispatch(ctx, i911bRequest(second, 2338, map[string]any{"auction_type": int64(2), "auction_pos": int64(1), "price": int64(150)}, opPinned(revision)))
	}()
	close(start)
	wait.Wait()

	if results[1].HTTPStatus != http.StatusOK {
		t.Fatalf("second bid status %d body %#v", results[1].HTTPStatus, results[1].Body)
	}
	replyconformance.Check(t, 2338, results[1].Body)
	firstAccepted := results[0].HTTPStatus == http.StatusOK
	if !firstAccepted && results[0].HTTPStatus != http.StatusConflict {
		t.Fatalf("first bid status %d body %#v", results[0].HTTPStatus, results[0].Body)
	}
	if firstAccepted {
		replyconformance.Check(t, 2338, results[0].Body)
	}

	var buyer, price int64
	if err := database.Raw().QueryRow(ctx, "SELECT current_buyer,current_price FROM auction_lots WHERE lot_id=$1", lot.ID).Scan(&buyer, &price); err != nil {
		t.Fatal(err)
	}
	if buyer != int64(second.PlayerID) || price != 150 {
		t.Fatalf("final leader %d price %d, want %d/150", buyer, price, second.PlayerID)
	}
	wantBids := 1
	if firstAccepted {
		wantBids = 2
	}
	if got := auctionBidCount(t, database, lot.ID); got != wantBids {
		t.Fatalf("bid rows %d, want %d", got, wantBids)
	}
	if got := auctionCurrency(t, database, second.PlayerID); got != 850 {
		t.Fatalf("second wallet %d, want 850", got)
	}
	if got := auctionRefundCount(t, database, second.PlayerID); got != 0 {
		t.Fatalf("second bidder refunds %d, want 0", got)
	}
	if firstAccepted {
		if got := auctionCurrency(t, database, first.PlayerID); got != 880 {
			t.Fatalf("first wallet %d, want 880 after a released escrow", got)
		}
		if got := auctionRefundCount(t, database, first.PlayerID); got != 1 {
			t.Fatalf("first bidder refunds %d, want 1", got)
		}
		return
	}
	if got := auctionCurrency(t, database, first.PlayerID); got != 1000 {
		t.Fatalf("rejected first wallet %d, want 1000", got)
	}
	if got := auctionRefundCount(t, database, first.PlayerID); got != 0 {
		t.Fatalf("rejected first refunds %d, want 0", got)
	}
}

// TestI10BAuctionCancelRefundsLeaderOnce cancels a lot with an active leader:
// exactly one refund entitlement, CANCELLED on repeat, and no winner mail.
func TestI10BAuctionCancelRefundsLeaderOnce(t *testing.T) {
	database := pool(t)
	revision := installed(t, database)
	leader := bornOn(t, database, nativebirth.PersistBare, 1)
	startAt, endAt, base := auctionWindow()
	clock := &auctionClock{at: base}
	composition := auctionComposition(t, database, clock, leader)
	lot := auctionLot(t, database, composition.Service, startAt, endAt)
	cleanupAuctionLot(t, database, lot.ID)
	bid(t, composition.Dispatcher, leader, revision, 100, http.StatusOK)

	reply := cancelAuctionLot(t, database, composition.Service, lot.ID, base)
	if reply["status"] != string(auction.StatusCancelled) || number(t, reply["refunded"]) != 100 {
		t.Fatalf("cancel reply %#v", reply)
	}
	if got := auctionRefundCount(t, database, leader.PlayerID); got != 1 {
		t.Fatalf("refund mails %d, want 1", got)
	}
	again := cancelAuctionLot(t, database, composition.Service, lot.ID, base)
	if again["status"] != string(auction.StatusCancelled) || number(t, again["refunded"]) != 0 {
		t.Fatalf("repeated cancel %#v", again)
	}
	if got := auctionRefundCount(t, database, leader.PlayerID); got != 1 {
		t.Fatalf("repeated cancel refund mails %d, want 1", got)
	}
	if got := auctionMailCount(t, database, leader.PlayerID, "AUCTION_WIN"); got != 0 {
		t.Fatalf("winner mails after cancel %d, want 0", got)
	}
	var status string
	if err := database.Raw().QueryRow(ctx, "SELECT status FROM auction_lots WHERE lot_id=$1", lot.ID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != string(auction.StatusCancelled) {
		t.Fatalf("lot status %q, want CANCELLED", status)
	}
}

// TestI10BAuctionSettleUnsoldCloses settles an expired lot with no bids: it
// closes without a winner or refund entitlement.
func TestI10BAuctionSettleUnsoldCloses(t *testing.T) {
	database := pool(t)
	revision := installed(t, database)
	actor := bornOn(t, database, nativebirth.PersistBare, 1)
	startAt, endAt, _ := auctionWindow()
	clock := &auctionClock{at: endAt}
	composition := auctionComposition(t, database, clock, actor)
	lot := auctionLot(t, database, composition.Service, startAt, endAt)
	cleanupAuctionLot(t, database, lot.ID)

	reply, err := composition.Service.Settle(ctx, lot.ID, opPinned(revision))
	if err != nil {
		t.Fatalf("settle unsold: %v", err)
	}
	if reply["status"] != string(auction.StatusClosed) || reply["delivered"] != false {
		t.Fatalf("unsold settlement %#v", reply)
	}
	if got := auctionMailCount(t, database, actor.PlayerID, "AUCTION_WIN"); got != 0 {
		t.Fatalf("winner mails %d, want 0", got)
	}
	if got := auctionMailCount(t, database, actor.PlayerID, "AUCTION_REFUND"); got != 0 {
		t.Fatalf("refund mails %d, want 0", got)
	}
	var status string
	if err := database.Raw().QueryRow(ctx, "SELECT status FROM auction_lots WHERE lot_id=$1", lot.ID).Scan(&status); err != nil {
		t.Fatal(err)
	}
	if status != string(auction.StatusClosed) {
		t.Fatalf("lot status %q, want CLOSED", status)
	}
}
