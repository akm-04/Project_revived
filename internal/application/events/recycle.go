package events

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/receipt"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	RecycleMailSourceKind = "EVENT_RECYCLE"
	recycleOperationName  = "recycle"
	recycleOperationClass = "EVENTS_RECYCLE"
	recycleResultSchema   = "gxb.events.recycle.v1"

	// CurrencyClearOperationName is the receipt operation of a CPO-24 CLEAR
	// definition's occurrence-end wipe.
	CurrencyClearOperationName  = "currency_clear"
	currencyClearOperationClass = "EVENTS_CURRENCY_CLEAR"
	currencyClearResultSchema   = "gxb.events.currency_clear.v1"

	activityRecycleMailTitle  = "Items Unused Redeem"
	activityRecycleMailSender = "Headmaster"
	activityRecycleMailBody   = "Dear master, the event 『%s』 has been over. Now your unused items will be redeemed. Here are the details: %s. Thanks for your support~"
)

// RecycleItem is one leftover item's unit redemption price.
type RecycleItem struct {
	ItemID   int64  `json:"item_id"`
	Currency string `json:"currency"`
	Price    int64  `json:"price"`
}

// RecycleRule is one activity's immutable post-end redemption list.
type RecycleRule struct {
	ActivityID int64
	Name       string
	Items      []RecycleItem
}

// RecycleCatalog is the immutable generated post-end recycling catalogue.
type RecycleCatalog struct {
	rules    map[int64]RecycleRule
	excluded map[int64]struct{}
	digest   string
}

type recycleCatalogJSON struct {
	SchemaVersion       int               `json:"schema_version"`
	Sources             []recycleSource   `json:"sources"`
	ExcludedActivityIDs []int64           `json:"excluded_activity_ids"`
	Activities          []recycleActivity `json:"activities"`
}

type recycleSource struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

type recycleActivity struct {
	ActivityID int64         `json:"activity_id"`
	Name       string        `json:"name"`
	Items      []RecycleItem `json:"items"`
}

// ParseRecycleCatalog decodes and validates the generated catalogue once at
// startup. The returned value is immutable; Rule returns defensive copies.
func ParseRecycleCatalog(raw []byte) (RecycleCatalog, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	var body recycleCatalogJSON
	if err := decoder.Decode(&body); err != nil {
		return RecycleCatalog{}, fmt.Errorf("events: recycle catalogue: %w", err)
	}
	if err := decoder.Decode(&struct{}{}); err == nil {
		return RecycleCatalog{}, errors.New("events: trailing data after recycle catalogue")
	}
	if body.SchemaVersion != 1 {
		return RecycleCatalog{}, errors.New("events: unknown recycle catalogue schema")
	}
	if len(body.Sources) != 2 || body.Sources[0].Path != "data/tables/activity.lua" || body.Sources[1].Path != "data/tables/activity_eco_recycle.lua" {
		return RecycleCatalog{}, errors.New("events: recycle catalogue source pins are incomplete")
	}
	for _, source := range body.Sources {
		if digest, err := hex.DecodeString(source.SHA256); err != nil || len(digest) != sha256.Size {
			return RecycleCatalog{}, fmt.Errorf("events: recycle source %s has an invalid sha256", source.Path)
		}
	}
	if len(body.Activities) == 0 {
		return RecycleCatalog{}, errors.New("events: recycle catalogue has no activities")
	}
	excluded := make(map[int64]struct{}, len(body.ExcludedActivityIDs))
	for index, activityID := range body.ExcludedActivityIDs {
		if activityID <= 0 || index > 0 && activityID <= body.ExcludedActivityIDs[index-1] {
			return RecycleCatalog{}, errors.New("events: excluded recycle activities are not sorted and unique")
		}
		excluded[activityID] = struct{}{}
	}
	rules := make(map[int64]RecycleRule, len(body.Activities))
	for index, activity := range body.Activities {
		if activity.ActivityID <= 0 || index > 0 && activity.ActivityID <= body.Activities[index-1].ActivityID {
			return RecycleCatalog{}, errors.New("events: recycle activities are not sorted and unique")
		}
		if activity.Name == "" {
			return RecycleCatalog{}, fmt.Errorf("events: recycle activity %d has no name", activity.ActivityID)
		}
		if _, found := excluded[activity.ActivityID]; found {
			return RecycleCatalog{}, fmt.Errorf("events: recycle activity %d is both excluded and active", activity.ActivityID)
		}
		if len(activity.Items) == 0 {
			return RecycleCatalog{}, fmt.Errorf("events: recycle activity %d has no items", activity.ActivityID)
		}
		for itemIndex, item := range activity.Items {
			if item.ItemID <= 0 || itemIndex > 0 && item.ItemID <= activity.Items[itemIndex-1].ItemID {
				return RecycleCatalog{}, fmt.Errorf("events: recycle activity %d items are not sorted and unique", activity.ActivityID)
			}
			if item.Currency != "mana" && item.Currency != "crystal" {
				return RecycleCatalog{}, fmt.Errorf("events: recycle activity %d item %d has unknown currency %q", activity.ActivityID, item.ItemID, item.Currency)
			}
			if item.Price <= 0 {
				return RecycleCatalog{}, fmt.Errorf("events: recycle activity %d item %d has a non-positive price", activity.ActivityID, item.ItemID)
			}
		}
		rules[activity.ActivityID] = RecycleRule{
			ActivityID: activity.ActivityID,
			Name:       activity.Name,
			Items:      append([]RecycleItem(nil), activity.Items...),
		}
	}
	sum := sha256.Sum256(raw)
	return RecycleCatalog{rules: rules, excluded: excluded, digest: hex.EncodeToString(sum[:])}, nil
}

// Rule returns the activity's redemption rule and a defensive copy of its items.
func (catalog RecycleCatalog) Rule(activityID int64) (RecycleRule, bool) {
	rule, found := catalog.rules[activityID]
	if !found {
		return RecycleRule{}, false
	}
	rule.Items = append([]RecycleItem(nil), rule.Items...)
	return rule, true
}

// Excluded reports whether the catalogue deliberately placed an id with
// need_recycle=0 outside the recycle rules.
func (catalog RecycleCatalog) Excluded(activityID int64) bool {
	_, found := catalog.excluded[activityID]
	return found
}

// Digest is the sha256 of the raw generated catalogue.
func (catalog RecycleCatalog) Digest() string { return catalog.digest }

// StackReader is the read-only i5 stack seam.
type StackReader interface {
	ListStacksTx(context.Context, tx.Queryer, identity.PlayerID) ([]economy.StackState, error)
}

// StackDebiter is the shared i5 debit-only transaction seam. Planning locks
// the full debit before the caller's first mutation; applying writes the
// already-planned stacks afterwards.
type StackDebiter interface {
	PrepareMaterialDebitTx(context.Context, tx.Tx, identity.PlayerID, appi5.MaterialCost, operation.Context) (*appi5.PreparedMaterialDebit, error)
	ApplyMaterialDebitTx(context.Context, tx.Tx, *appi5.PreparedMaterialDebit) (appi5.MaterialDebitResult, error)
}

type recycleHeldItem struct {
	ItemID   int64  `json:"item_id"`
	Quantity int64  `json:"quantity"`
	Price    int64  `json:"price"`
	Currency string `json:"currency"`
	Amount   int64  `json:"amount"`
}

type recycleTotal struct {
	Currency string `json:"currency"`
	Amount   int64  `json:"amount"`
}

type recycleFingerprintBody struct {
	OccurrenceID int64         `json:"occurrence_id"`
	PlayerID     int64         `json:"player_id"`
	Catalog      string        `json:"catalog_sha256"`
	Items        []RecycleItem `json:"items"`
}

type recycleResultPayload struct {
	OccurrenceID int64             `json:"occurrence_id"`
	PlayerID     int64             `json:"player_id"`
	Catalog      string            `json:"catalog_sha256"`
	Items        []recycleHeldItem `json:"items"`
	Totals       []recycleTotal    `json:"totals"`
}

func (jobs Jobs) recycleLeftovers(ctx context.Context, op operation.Context, occurrence events.Occurrence, rule RecycleRule, at time.Time) error {
	if jobs.Stacks == nil || jobs.Debits == nil || jobs.Receipts == nil || jobs.Mail == nil {
		return ErrUnavailable
	}
	server := identity.LogicalServerID(occurrence.LogicalServerID)
	after := identity.PlayerID(0)
	pageSize := jobs.playerPage()
	for {
		players, err := jobs.playersAfter(ctx, op, server, after, pageSize)
		if err != nil {
			return err
		}
		if len(players) == 0 {
			return nil
		}
		for _, player := range players {
			playerID := player.PlayerID
			if err := jobs.write(ctx, op, "events-settlement-recycle", func(txCtx context.Context, scope tx.Scope) error {
				return jobs.recyclePlayer(txCtx, scope.Tx, op, occurrence, playerID, rule, at)
			}); err != nil {
				return err
			}
		}
		after = players[len(players)-1].PlayerID
		if len(players) < pageSize {
			return nil
		}
	}
}

func (jobs Jobs) recyclePlayer(ctx context.Context, transaction tx.Tx, op operation.Context, occurrence events.Occurrence, playerID identity.PlayerID, rule RecycleRule, at time.Time) error {
	receiptIdentity := recycleReceiptIdentity(occurrence.ID, playerID)
	fingerprint := recycleFingerprint(occurrence.ID, playerID, rule, jobs.Recycles.Digest())
	stored, found, err := jobs.Receipts.FindTx(ctx, transaction, receiptIdentity)
	if err != nil {
		return err
	}
	if found {
		if stored.RequestFingerprint != fingerprint {
			return &receipt.ConflictError{Identity: receiptIdentity}
		}
		return nil
	}
	stacks, err := jobs.Stacks.ListStacksTx(ctx, transaction, playerID)
	if err != nil {
		return err
	}
	held, err := collectRecycleHeld(stacks, rule)
	if err != nil {
		return err
	}
	if len(held) == 0 {
		return nil
	}
	lines, details, totals, err := recycleRedemption(held)
	if err != nil {
		return err
	}
	if err := jobs.Mail.LockRecipientsTx(ctx, transaction, []identity.PlayerID{playerID}); err != nil {
		return err
	}
	cost := appi5.MaterialCost{Stacks: make([]appi5.StackMaterialCost, 0, len(held))}
	for _, item := range held {
		cost.Stacks = append(cost.Stacks, appi5.StackMaterialCost{ItemID: item.ItemID, Amount: item.Quantity})
	}
	debit, err := jobs.Debits.PrepareMaterialDebitTx(ctx, transaction, playerID, cost, op)
	if err != nil {
		return err
	}
	key := fmt.Sprintf("%d:%d", occurrence.ID, int64(playerID))
	if _, _, err := jobs.Mail.DeliverTx(ctx, transaction, appi5.SettlementMailRequest{
		Recipient: playerID, SourceKind: RecycleMailSourceKind, SourceKey: key,
		Title: activityRecycleMailTitle, Sender: activityRecycleMailSender,
		Body:          fmt.Sprintf(activityRecycleMailBody, rule.Name, details),
		PolicyVersion: SettlementPolicyVersion, Lines: lines, At: at.UTC(),
	}); err != nil {
		return err
	}
	if _, err := jobs.Debits.ApplyMaterialDebitTx(ctx, transaction, debit); err != nil {
		return err
	}
	payload, err := json.Marshal(recycleResultPayload{
		OccurrenceID: occurrence.ID, PlayerID: int64(playerID), Catalog: jobs.Recycles.Digest(),
		Items: held, Totals: totals,
	})
	if err != nil {
		return err
	}
	record, err := receipt.New(op, receiptIdentity, recycleOperationClass, recycleResultSchema, payload, fingerprint)
	if err != nil {
		return err
	}
	record.PolicyVersion = SettlementPolicyVersion
	put, err := jobs.Receipts.PutTx(ctx, transaction, record)
	if err != nil {
		return err
	}
	if !put.Inserted && put.Receipt.RequestFingerprint != fingerprint {
		return &receipt.ConflictError{Identity: receiptIdentity}
	}
	return nil
}

type currencyClearHeldItem struct {
	ItemID   int64 `json:"item_id"`
	Quantity int64 `json:"quantity"`
}

type currencyClearFingerprintBody struct {
	OccurrenceID int64   `json:"occurrence_id"`
	PlayerID     int64   `json:"player_id"`
	ItemIDs      []int64 `json:"item_ids"`
}

type currencyClearResultPayload struct {
	OccurrenceID int64                   `json:"occurrence_id"`
	PlayerID     int64                   `json:"player_id"`
	Items        []currencyClearHeldItem `json:"items"`
}

// clearCurrency wipes a CLEAR definition's configured event currency stacks at
// occurrence end. It debits through the shared i5 path with no grant and no
// mail, so the items are destroyed rather than converted (CPO-24). The receipt
// makes a forced re-settlement a no-op.
func (jobs Jobs) clearCurrency(ctx context.Context, op operation.Context, occurrence events.Occurrence, itemIDs []int64) error {
	if jobs.Stacks == nil || jobs.Debits == nil || jobs.Receipts == nil {
		return ErrUnavailable
	}
	ordered := append([]int64(nil), itemIDs...)
	sort.Slice(ordered, func(left, right int) bool { return ordered[left] < ordered[right] })
	server := identity.LogicalServerID(occurrence.LogicalServerID)
	after := identity.PlayerID(0)
	pageSize := jobs.playerPage()
	for {
		players, err := jobs.playersAfter(ctx, op, server, after, pageSize)
		if err != nil {
			return err
		}
		if len(players) == 0 {
			return nil
		}
		for _, player := range players {
			playerID := player.PlayerID
			if err := jobs.write(ctx, op, "events-settlement-currency-clear", func(txCtx context.Context, scope tx.Scope) error {
				return jobs.clearPlayerCurrency(txCtx, scope.Tx, op, occurrence, playerID, ordered)
			}); err != nil {
				return err
			}
		}
		after = players[len(players)-1].PlayerID
		if len(players) < pageSize {
			return nil
		}
	}
}

func (jobs Jobs) clearPlayerCurrency(ctx context.Context, transaction tx.Tx, op operation.Context, occurrence events.Occurrence, playerID identity.PlayerID, itemIDs []int64) error {
	receiptIdentity := currencyClearReceiptIdentity(occurrence.ID, playerID)
	fingerprint := currencyClearFingerprint(occurrence.ID, playerID, itemIDs)
	stored, found, err := jobs.Receipts.FindTx(ctx, transaction, receiptIdentity)
	if err != nil {
		return err
	}
	if found {
		if stored.RequestFingerprint != fingerprint {
			return &receipt.ConflictError{Identity: receiptIdentity}
		}
		return nil
	}
	stacks, err := jobs.Stacks.ListStacksTx(ctx, transaction, playerID)
	if err != nil {
		return err
	}
	held := collectCurrencyClearHeld(stacks, itemIDs)
	if len(held) != 0 {
		cost := appi5.MaterialCost{Stacks: make([]appi5.StackMaterialCost, 0, len(held))}
		for _, item := range held {
			cost.Stacks = append(cost.Stacks, appi5.StackMaterialCost{ItemID: item.ItemID, Amount: item.Quantity})
		}
		debit, err := jobs.Debits.PrepareMaterialDebitTx(ctx, transaction, playerID, cost, op)
		if err != nil {
			return err
		}
		if _, err := jobs.Debits.ApplyMaterialDebitTx(ctx, transaction, debit); err != nil {
			return err
		}
	}
	// A zero balance still records the empty outcome: a retry after the player
	// acquires the currency must skip, not wipe a balance this pass never saw.
	payload, err := json.Marshal(currencyClearResultPayload{
		OccurrenceID: occurrence.ID, PlayerID: int64(playerID), Items: held,
	})
	if err != nil {
		return err
	}
	record, err := receipt.New(op, receiptIdentity, currencyClearOperationClass, currencyClearResultSchema, payload, fingerprint)
	if err != nil {
		return err
	}
	record.PolicyVersion = SettlementPolicyVersion
	put, err := jobs.Receipts.PutTx(ctx, transaction, record)
	if err != nil {
		return err
	}
	if !put.Inserted && put.Receipt.RequestFingerprint != fingerprint {
		return &receipt.ConflictError{Identity: receiptIdentity}
	}
	return nil
}

func currencyClearReceiptIdentity(occurrenceID int64, playerID identity.PlayerID) receipt.Identity {
	return receipt.Identity{
		OwnerKind: "player", OwnerKey: strconv.FormatInt(int64(playerID), 10),
		Domain: "events", Operation: CurrencyClearOperationName,
		SemanticKey: strconv.FormatInt(occurrenceID, 10),
	}
}

func currencyClearFingerprint(occurrenceID int64, playerID identity.PlayerID, itemIDs []int64) [32]byte {
	raw, err := json.Marshal(currencyClearFingerprintBody{
		OccurrenceID: occurrenceID, PlayerID: int64(playerID), ItemIDs: itemIDs,
	})
	if err != nil {
		return [32]byte{}
	}
	return sha256.Sum256(raw)
}

func collectCurrencyClearHeld(stacks []economy.StackState, itemIDs []int64) []currencyClearHeldItem {
	quantities := make(map[int64]int64, len(stacks))
	for _, stack := range stacks {
		if stack.Quantity > 0 {
			quantities[stack.ItemID] = stack.Quantity
		}
	}
	held := make([]currencyClearHeldItem, 0, len(itemIDs))
	for _, itemID := range itemIDs {
		if quantity := quantities[itemID]; quantity > 0 {
			held = append(held, currencyClearHeldItem{ItemID: itemID, Quantity: quantity})
		}
	}
	return held
}

func recycleReceiptIdentity(occurrenceID int64, playerID identity.PlayerID) receipt.Identity {
	return receipt.Identity{
		OwnerKind: "player", OwnerKey: strconv.FormatInt(int64(playerID), 10),
		Domain: "events", Operation: recycleOperationName,
		SemanticKey: strconv.FormatInt(occurrenceID, 10),
	}
}

func recycleFingerprint(occurrenceID int64, playerID identity.PlayerID, rule RecycleRule, catalogDigest string) [32]byte {
	raw, err := json.Marshal(recycleFingerprintBody{
		OccurrenceID: occurrenceID, PlayerID: int64(playerID), Catalog: catalogDigest, Items: rule.Items,
	})
	if err != nil {
		return [32]byte{}
	}
	return sha256.Sum256(raw)
}

func collectRecycleHeld(stacks []economy.StackState, rule RecycleRule) ([]recycleHeldItem, error) {
	quantities := make(map[int64]int64, len(stacks))
	for _, stack := range stacks {
		if stack.Quantity > 0 {
			quantities[stack.ItemID] = stack.Quantity
		}
	}
	held := make([]recycleHeldItem, 0, len(rule.Items))
	for _, item := range rule.Items {
		quantity := quantities[item.ItemID]
		if quantity == 0 {
			continue
		}
		if quantity > math.MaxInt64/item.Price {
			return nil, fmt.Errorf("events: recycle item %d amount overflows int64", item.ItemID)
		}
		held = append(held, recycleHeldItem{
			ItemID: item.ItemID, Quantity: quantity, Price: item.Price,
			Currency: item.Currency, Amount: quantity * item.Price,
		})
	}
	return held, nil
}

func recycleRedemption(held []recycleHeldItem) ([]grant.Line, string, []recycleTotal, error) {
	totalsByCurrency := make(map[string]int64, 2)
	for _, item := range held {
		total := totalsByCurrency[item.Currency]
		if item.Amount > math.MaxInt64-total {
			return nil, "", nil, fmt.Errorf("events: recycle %s total overflows int64", item.Currency)
		}
		totalsByCurrency[item.Currency] = total + item.Amount
	}
	currencies := make([]string, 0, len(totalsByCurrency))
	for currency := range totalsByCurrency {
		currencies = append(currencies, currency)
	}
	sort.Strings(currencies)
	lines := make([]grant.Line, 0, len(currencies))
	totals := make([]recycleTotal, 0, len(currencies))
	for _, currency := range currencies {
		lines = append(lines, grant.Line{Kind: grant.ScalarCurrency, ResourceKey: currency, Amount: totalsByCurrency[currency]})
		totals = append(totals, recycleTotal{Currency: currency, Amount: totalsByCurrency[currency]})
	}
	details := make([]string, 0, len(held))
	for _, item := range held {
		details = append(details, fmt.Sprintf("%d x %d = %d %s", item.ItemID, item.Quantity, item.Amount, item.Currency))
	}
	return lines, strings.Join(details, ", "), totals, nil
}
