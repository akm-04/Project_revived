package events

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	appi5 "gxb.local/backend/v2/internal/application/i5"
	eventscontent "gxb.local/backend/v2/internal/content/events"
	"gxb.local/backend/v2/internal/domain/economy"
	domainevents "gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/mail"
	"gxb.local/backend/v2/internal/foundation/clock"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/policy"
	"gxb.local/backend/v2/internal/foundation/receipt"
	"gxb.local/backend/v2/internal/foundation/tx"
)

var recycleAt = time.Date(2026, 12, 4, 10, 0, 0, 0, time.UTC)

func shippedRecycleCatalog(t *testing.T) RecycleCatalog {
	t.Helper()
	raw, err := eventscontent.RecycleCatalog()
	if err != nil {
		t.Fatal(err)
	}
	catalog, err := ParseRecycleCatalog(raw)
	if err != nil {
		t.Fatal(err)
	}
	return catalog
}

func recycleOperationContext(t *testing.T, at time.Time) operation.Context {
	t.Helper()
	op, err := operation.Factory{Clock: clock.Fixed{T: at}}.New(policy.Set{})
	if err != nil {
		t.Fatal(err)
	}
	return op
}

type recyclePlayerSource struct {
	players []PlayerRef
}

func (source recyclePlayerSource) PlayersOfServerAfterTx(_ context.Context, _ tx.Queryer, _ identity.LogicalServerID, after identity.PlayerID, limit int) ([]PlayerRef, error) {
	out := make([]PlayerRef, 0, len(source.players))
	for _, player := range source.players {
		if player.PlayerID > after {
			out = append(out, player)
		}
		if len(out) == limit {
			break
		}
	}
	return out, nil
}

type recycleStackReader struct {
	stacks map[int64][]economy.StackState
	calls  int
	err    error
}

func (reader *recycleStackReader) ListStacksTx(_ context.Context, _ tx.Queryer, pid identity.PlayerID) ([]economy.StackState, error) {
	reader.calls++
	if reader.err != nil {
		return nil, reader.err
	}
	return append([]economy.StackState(nil), reader.stacks[int64(pid)]...), nil
}

type recycleDebiter struct {
	prepareCalls int
	applyCalls   int
	costs        []appi5.MaterialCost
	order        *[]string
	prepareErr   error
	applyErr     error
}

func (debiter *recycleDebiter) PrepareMaterialDebitTx(_ context.Context, _ tx.Tx, _ identity.PlayerID, cost appi5.MaterialCost, _ operation.Context) (*appi5.PreparedMaterialDebit, error) {
	debiter.prepareCalls++
	if debiter.order != nil {
		*debiter.order = append(*debiter.order, "debit-prepare")
	}
	debiter.costs = append(debiter.costs, cost)
	if debiter.prepareErr != nil {
		return nil, debiter.prepareErr
	}
	return &appi5.PreparedMaterialDebit{}, nil
}

func (debiter *recycleDebiter) ApplyMaterialDebitTx(_ context.Context, _ tx.Tx, _ *appi5.PreparedMaterialDebit) (appi5.MaterialDebitResult, error) {
	debiter.applyCalls++
	if debiter.order != nil {
		*debiter.order = append(*debiter.order, "debit-apply")
	}
	return appi5.MaterialDebitResult{}, debiter.applyErr
}

type recycleReceipts struct {
	*extensionReceipts
	order *[]string
}

func (store *recycleReceipts) PutTx(ctx context.Context, transaction tx.Tx, record receipt.Receipt) (receipt.PutResult, error) {
	if store.order != nil {
		*store.order = append(*store.order, "receipt")
	}
	return store.extensionReceipts.PutTx(ctx, transaction, record)
}

type recycleMailer struct {
	order      *[]string
	delivered  []appi5.SettlementMailRequest
	lockCalls  int
	lockErr    error
	deliverErr error
}

func (mailer *recycleMailer) LockRecipientsTx(_ context.Context, _ tx.Tx, _ []identity.PlayerID) error {
	mailer.lockCalls++
	if mailer.order != nil {
		*mailer.order = append(*mailer.order, "mail-lock")
	}
	return mailer.lockErr
}

func (mailer *recycleMailer) DeliverTx(_ context.Context, _ tx.Tx, request appi5.SettlementMailRequest) (mail.Record, bool, error) {
	if mailer.order != nil {
		*mailer.order = append(*mailer.order, "mail")
	}
	if mailer.deliverErr != nil {
		return mail.Record{}, false, mailer.deliverErr
	}
	mailer.delivered = append(mailer.delivered, request)
	return mail.Record{}, false, nil
}

func newRecycleJobs(catalog RecycleCatalog, stacks StackReader, debits StackDebiter, mailer Mailer, receipts receipt.Store) Jobs {
	return Jobs{
		Runner:     tx.Runner{DB: &extensionDB{}},
		Operations: operation.Factory{Clock: clock.Fixed{T: recycleAt}},
		Players:    recyclePlayerSource{players: []PlayerRef{{PlayerID: 7, Level: 10}}},
		Mail:       mailer,
		Recycles:   catalog,
		Stacks:     stacks,
		Debits:     debits,
		Receipts:   receipts,
		PlayerPage: 200,
	}
}

func recycleOccurrence() domainevents.Occurrence {
	return domainevents.Occurrence{ID: 77, LogicalServerID: 4, ActivityID: 1177}
}

func TestRecycleCatalogShippedRules(t *testing.T) {
	catalog := shippedRecycleCatalog(t)
	rule, found := catalog.Rule(1177)
	if !found || rule.Name != "Frost Adventure" || len(rule.Items) != 5 {
		t.Fatalf("rule 1177 = %+v, found %v", rule, found)
	}
	if rule.Items[0].ItemID != 50001692 || rule.Items[0].Price != 8000 || rule.Items[0].Currency != "mana" {
		t.Fatalf("rule 1177 first item = %+v", rule.Items[0])
	}
	rule.Items[0].Price = 1
	again, _ := catalog.Rule(1177)
	if again.Items[0].Price != 8000 {
		t.Fatal("Rule exposed the catalogue's backing items")
	}
	if digest, err := hex.DecodeString(catalog.Digest()); err != nil || len(digest) != sha256.Size {
		t.Fatalf("catalogue digest = %q", catalog.Digest())
	}
}

func TestRecycleExcludesNeedRecycleZero(t *testing.T) {
	catalog := shippedRecycleCatalog(t)
	if _, found := catalog.Rule(1144); found {
		t.Fatal("activity 1144 has need_recycle=0 and must not recycle")
	}
	if !catalog.Excluded(1144) {
		t.Fatal("activity 1144 must be recorded as deliberately excluded")
	}
	if catalog.Excluded(1177) {
		t.Fatal("activity 1177 must not be excluded")
	}
}

func TestRecycleZeroBalanceIsNoOp(t *testing.T) {
	catalog := shippedRecycleCatalog(t)
	rule, _ := catalog.Rule(1177)
	mailer := &recycleMailer{}
	debiter := &recycleDebiter{}
	receipts := newExtensionReceipts()
	jobs := newRecycleJobs(catalog, &recycleStackReader{stacks: map[int64][]economy.StackState{
		7: {{PlayerID: 7, ItemID: 50001003, Quantity: 3}},
	}}, debiter, mailer, receipts)
	if err := jobs.recycleLeftovers(context.Background(), recycleOperationContext(t, recycleAt), recycleOccurrence(), rule, recycleAt); err != nil {
		t.Fatal(err)
	}
	if len(mailer.delivered) != 0 || mailer.lockCalls != 0 || debiter.prepareCalls != 0 || len(receipts.byKey) != 0 {
		t.Fatalf("zero balance must do nothing: mail=%d lock=%d debit=%d receipts=%d", len(mailer.delivered), mailer.lockCalls, debiter.prepareCalls, len(receipts.byKey))
	}
}

func TestRecycleMailsAndDebitsOnceDeterministically(t *testing.T) {
	catalog := shippedRecycleCatalog(t)
	rule, _ := catalog.Rule(1177)
	stacks := &recycleStackReader{stacks: map[int64][]economy.StackState{
		7: {
			{PlayerID: 7, ItemID: 50001692, Quantity: 2},
			{PlayerID: 7, ItemID: 50001693, Quantity: 1},
			{PlayerID: 7, ItemID: 50001003, Quantity: 9},
		},
	}}
	order := []string{}
	mailer := &recycleMailer{order: &order}
	debiter := &recycleDebiter{order: &order}
	receipts := newExtensionReceipts()
	jobs := newRecycleJobs(catalog, stacks, debiter, mailer, receipts)
	op := recycleOperationContext(t, recycleAt)
	occurrence := recycleOccurrence()
	if err := jobs.recycleLeftovers(context.Background(), op, occurrence, rule, recycleAt); err != nil {
		t.Fatal(err)
	}
	if len(mailer.delivered) != 1 || debiter.prepareCalls != 1 || len(receipts.byKey) != 1 {
		t.Fatalf("first run mail=%d debit=%d receipts=%d", len(mailer.delivered), debiter.prepareCalls, len(receipts.byKey))
	}
	delivered := mailer.delivered[0]
	if delivered.Title != activityRecycleMailTitle || delivered.Sender != activityRecycleMailSender || delivered.SourceKind != RecycleMailSourceKind || delivered.SourceKey != "77:7" {
		t.Fatalf("mail envelope = %+v", delivered)
	}
	wantBody := fmt.Sprintf(activityRecycleMailBody, "Frost Adventure", "50001692 x 2 = 16000 mana, 50001693 x 1 = 8000 mana")
	if delivered.Body != wantBody {
		t.Fatalf("mail body = %q, want %q", delivered.Body, wantBody)
	}
	if len(delivered.Lines) != 1 || delivered.Lines[0].Kind != grant.ScalarCurrency || delivered.Lines[0].ResourceKey != "mana" || delivered.Lines[0].Amount != 24000 {
		t.Fatalf("mail lines = %+v", delivered.Lines)
	}
	if got := debiter.costs[0].Stacks; len(got) != 2 || got[0].ItemID != 50001692 || got[0].Amount != 2 || got[1].ItemID != 50001693 || got[1].Amount != 1 {
		t.Fatalf("debit stacks = %+v", got)
	}
	reads := stacks.calls
	if err := jobs.recycleLeftovers(context.Background(), op, occurrence, rule, recycleAt); err != nil {
		t.Fatal(err)
	}
	if len(mailer.delivered) != 1 || debiter.prepareCalls != 1 || stacks.calls != reads {
		t.Fatalf("replay must skip before reading: mail=%d debit=%d stack reads=%d/%d", len(mailer.delivered), debiter.prepareCalls, stacks.calls, reads)
	}
}

func TestRecycleLockOrderMailBeforeDebit(t *testing.T) {
	catalog := shippedRecycleCatalog(t)
	rule, _ := catalog.Rule(1177)
	order := []string{}
	mailer := &recycleMailer{order: &order}
	debiter := &recycleDebiter{order: &order}
	receipts := &recycleReceipts{extensionReceipts: newExtensionReceipts(), order: &order}
	jobs := newRecycleJobs(catalog, &recycleStackReader{stacks: map[int64][]economy.StackState{
		7: {{PlayerID: 7, ItemID: 50001692, Quantity: 1}},
	}}, debiter, mailer, receipts)
	if err := jobs.recycleLeftovers(context.Background(), recycleOperationContext(t, recycleAt), recycleOccurrence(), rule, recycleAt); err != nil {
		t.Fatal(err)
	}
	want := []string{"mail-lock", "debit-prepare", "mail", "debit-apply", "receipt"}
	if strings.Join(order, ",") != strings.Join(want, ",") {
		t.Fatalf("lock/effect order = %v, want %v", order, want)
	}
}

func TestRecycleReceiptFingerprintConflictFailsClosed(t *testing.T) {
	catalog := shippedRecycleCatalog(t)
	rule, _ := catalog.Rule(1177)
	receipts := newExtensionReceipts()
	id := recycleReceiptIdentity(77, 7)
	receipts.byKey[receiptKey(id)] = receipt.Receipt{Identity: id, RequestFingerprint: [32]byte{1}}
	mailer := &recycleMailer{}
	debiter := &recycleDebiter{}
	jobs := newRecycleJobs(catalog, &recycleStackReader{stacks: map[int64][]economy.StackState{
		7: {{PlayerID: 7, ItemID: 50001692, Quantity: 1}},
	}}, debiter, mailer, receipts)
	err := jobs.recycleLeftovers(context.Background(), recycleOperationContext(t, recycleAt), recycleOccurrence(), rule, recycleAt)
	var conflict *receipt.ConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("conflict error = %v", err)
	}
	if len(mailer.delivered) != 0 || debiter.prepareCalls != 0 {
		t.Fatalf("a fingerprint conflict must not deliver or debit: mail=%d debit=%d", len(mailer.delivered), debiter.prepareCalls)
	}
}

func TestRecycleOverflowGuard(t *testing.T) {
	catalog := shippedRecycleCatalog(t)
	rule, _ := catalog.Rule(1177)
	mailer := &recycleMailer{}
	debiter := &recycleDebiter{}
	jobs := newRecycleJobs(catalog, &recycleStackReader{stacks: map[int64][]economy.StackState{
		7: {{PlayerID: 7, ItemID: 50001692, Quantity: math.MaxInt64}},
	}}, debiter, mailer, newExtensionReceipts())
	err := jobs.recycleLeftovers(context.Background(), recycleOperationContext(t, recycleAt), recycleOccurrence(), rule, recycleAt)
	if err == nil || !strings.Contains(err.Error(), "overflow") {
		t.Fatalf("overflow error = %v", err)
	}
	if len(mailer.delivered) != 0 || debiter.prepareCalls != 0 {
		t.Fatalf("overflow must not deliver or debit: mail=%d debit=%d", len(mailer.delivered), debiter.prepareCalls)
	}
}

func TestRecycleCurrencyTotalOverflowGuard(t *testing.T) {
	rule := RecycleRule{ActivityID: 1, Name: "Overflow", Items: []RecycleItem{
		{ItemID: 50001692, Currency: "mana", Price: 8000},
		{ItemID: 50001693, Currency: "mana", Price: 8000},
	}}
	held, err := collectRecycleHeld([]economy.StackState{
		{ItemID: 50001692, Quantity: math.MaxInt64 / 8000},
		{ItemID: 50001693, Quantity: 1},
	}, rule)
	if err != nil {
		t.Fatalf("each item amount fits int64: %v", err)
	}
	if _, _, _, err := recycleRedemption(held); err == nil || !strings.Contains(err.Error(), "total overflows") {
		t.Fatalf("currency total overflow error = %v", err)
	}
}

func TestCurrencyClearWipesOnlyConfiguredItemsWithoutConversion(t *testing.T) {
	stacks := &recycleStackReader{stacks: map[int64][]economy.StackState{
		7: {
			{PlayerID: 7, ItemID: 50001692, Quantity: 3},
			{PlayerID: 7, ItemID: 50001003, Quantity: 9},
		},
	}}
	mailer := &recycleMailer{}
	debiter := &recycleDebiter{}
	receipts := newExtensionReceipts()
	jobs := newRecycleJobs(RecycleCatalog{}, stacks, debiter, mailer, receipts)
	op := recycleOperationContext(t, recycleAt)
	occurrence := recycleOccurrence()
	if err := jobs.clearCurrency(context.Background(), op, occurrence, []int64{50001692, 50001693}); err != nil {
		t.Fatal(err)
	}
	if len(mailer.delivered) != 0 {
		t.Fatalf("CLEAR must not convert currency to mail: %+v", mailer.delivered)
	}
	if debiter.prepareCalls != 1 || debiter.applyCalls != 1 {
		t.Fatalf("clear debit prepare/apply = %d/%d, want 1/1", debiter.prepareCalls, debiter.applyCalls)
	}
	got := debiter.costs[0].Stacks
	if len(got) != 1 || got[0].ItemID != 50001692 || got[0].Amount != 3 {
		t.Fatalf("clear debit = %+v, want only the configured 3x50001692", got)
	}
	if len(receipts.byKey) != 1 {
		t.Fatalf("clear receipts = %d, want 1", len(receipts.byKey))
	}
	reads := stacks.calls
	if err := jobs.clearCurrency(context.Background(), op, occurrence, []int64{50001692, 50001693}); err != nil {
		t.Fatal(err)
	}
	if debiter.prepareCalls != 1 || stacks.calls != reads {
		t.Fatalf("replay must skip before reading: debit=%d stack reads=%d/%d", debiter.prepareCalls, stacks.calls, reads)
	}
}

// TestCurrencyClearZeroBalanceRecordsReceipt: a player with no configured
// currency on the first pass still gets the empty receipt, so a retry after
// acquiring the item skips instead of wiping the new balance (CPO-24).
func TestCurrencyClearZeroBalanceRecordsReceipt(t *testing.T) {
	mailer := &recycleMailer{}
	debiter := &recycleDebiter{}
	receipts := newExtensionReceipts()
	stacks := &recycleStackReader{stacks: map[int64][]economy.StackState{
		7: {{PlayerID: 7, ItemID: 50001003, Quantity: 3}},
	}}
	jobs := newRecycleJobs(RecycleCatalog{}, stacks, debiter, mailer, receipts)
	op := recycleOperationContext(t, recycleAt)
	occurrence := recycleOccurrence()
	if err := jobs.clearCurrency(context.Background(), op, occurrence, []int64{50001692}); err != nil {
		t.Fatal(err)
	}
	if debiter.prepareCalls != 0 || len(mailer.delivered) != 0 {
		t.Fatalf("zero balance must write no debit or mail: debit=%d mail=%d", debiter.prepareCalls, len(mailer.delivered))
	}
	stored, found := receipts.byKey[receiptKey(currencyClearReceiptIdentity(occurrence.ID, 7))]
	if !found {
		t.Fatal("a zero-balance clear must record the empty receipt")
	}
	var result currencyClearResultPayload
	if err := json.Unmarshal(stored.ResultPayload, &result); err != nil {
		t.Fatal(err)
	}
	if len(result.Items) != 0 || result.PlayerID != 7 || result.OccurrenceID != occurrence.ID {
		t.Fatalf("empty clear receipt = %+v", result)
	}
	stacks.stacks[7] = append(stacks.stacks[7], economy.StackState{PlayerID: 7, ItemID: 50001692, Quantity: 2})
	if err := jobs.clearCurrency(context.Background(), op, occurrence, []int64{50001692}); err != nil {
		t.Fatal(err)
	}
	if debiter.prepareCalls != 0 {
		t.Fatalf("a retry after the empty receipt wiped the acquired balance: debit calls = %d", debiter.prepareCalls)
	}
}

func TestCurrencyClearReceiptFingerprintConflictFailsClosed(t *testing.T) {
	receipts := newExtensionReceipts()
	id := currencyClearReceiptIdentity(77, 7)
	receipts.byKey[receiptKey(id)] = receipt.Receipt{Identity: id, RequestFingerprint: [32]byte{1}}
	debiter := &recycleDebiter{}
	jobs := newRecycleJobs(RecycleCatalog{}, &recycleStackReader{stacks: map[int64][]economy.StackState{
		7: {{PlayerID: 7, ItemID: 50001692, Quantity: 1}},
	}}, debiter, &recycleMailer{}, receipts)
	err := jobs.clearCurrency(context.Background(), recycleOperationContext(t, recycleAt), recycleOccurrence(), []int64{50001693})
	var conflict *receipt.ConflictError
	if !errors.As(err, &conflict) {
		t.Fatalf("conflict error = %v", err)
	}
	if debiter.prepareCalls != 0 {
		t.Fatalf("a fingerprint conflict must not debit: %d", debiter.prepareCalls)
	}
}

func TestCurrencyCarryoverActionHarmonizesWithRecycle(t *testing.T) {
	cases := []struct {
		name        string
		carryover   domainevents.CurrencyCarryover
		catalogRule bool
		wantClear   bool
		wantRecycle bool
	}{
		{"omitted keeps the T0058 recycle", "", true, false, true},
		{"omitted with no rule does nothing", "", false, false, false},
		{"explicit keep opts out of recycle", domainevents.CurrencyCarryoverKeep, true, false, false},
		{"clear wipes instead of recycling", domainevents.CurrencyCarryoverClear, true, true, false},
	}
	for _, testCase := range cases {
		t.Run(testCase.name, func(t *testing.T) {
			clear, recycle := currencyCarryoverAction(testCase.carryover, testCase.catalogRule)
			if clear != testCase.wantClear || recycle != testCase.wantRecycle {
				t.Fatalf("clear/recycle = %v/%v, want %v/%v", clear, recycle, testCase.wantClear, testCase.wantRecycle)
			}
		})
	}
}
