// Package petgift applies event 1057 Pet Gift child rules
// (I11A_EVENTS_X33_FAMILIES_V1 section 4) in the shared transactional
// mutation runtime: the per-occurrence purchase counts, the VIP and limit gate,
// the deterministic drop-group draw, and the atomic crystal debit plus gift
// grant. It owns no receipt, lock, occurrence, definition or content logic; the
// events foundation provides all of those.
package petgift

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/petgift"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/eventpetgift"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Store is the event 1057 purchase port.
type Store interface {
	ReadPetgiftStateTx(context.Context, tx.Queryer, identity.PlayerID, int64) (d.State, bool, error)
	LockPetgiftStateTx(context.Context, tx.Tx, identity.PlayerID, int64, d.State, time.Time) (d.State, error)
	SavePetgiftStateTx(context.Context, tx.Tx, identity.PlayerID, int64, d.State, time.Time) error
	PurgePetgiftSettledTx(context.Context, tx.Tx, time.Time, int) (int64, error)
}

// Content reads the pinned immutable catalogue.
type Content interface {
	ActiveRevision(context.Context, tx.Queryer) (string, error)
	EventPetgiftCatalogTx(context.Context, tx.Queryer, string) (eventpetgift.Catalog, error)
}

// Balances is the I5 scalar read the price gate uses before the debit.
type Balances interface {
	ReadScalarTx(context.Context, tx.Queryer, identity.PlayerID, string) (economy.ScalarBalance, bool, error)
}

// Privileges is the existing Commerce VIP reader.
type Privileges interface {
	SnapshotTx(context.Context, tx.Queryer, identity.PlayerID, time.Time) (appi5.PrivilegeSnapshot, error)
}

// Child is the event 1057 module: MID 229 details, the MID 231 purchase and the
// MINIGAME settlement/purge arms.
type Child struct {
	Store      Store
	Content    Content
	Exchange   appevents.MaterialSettler
	Privileges Privileges
	Balances   Balances
}

func (c Child) ready() bool {
	return c.Store != nil && c.Content != nil && c.Exchange != nil && c.Privileges != nil && c.Balances != nil
}

func (c Child) catalog(ctx context.Context, q tx.Queryer, revision string) (eventpetgift.Catalog, error) {
	catalog, err := c.Content.EventPetgiftCatalogTx(ctx, q, revision)
	if err != nil {
		return eventpetgift.Catalog{}, err
	}
	if err := catalog.Validate(); err != nil {
		return eventpetgift.Catalog{}, err
	}
	return catalog, nil
}

// DetailsTx builds buy_nums from the active revision; ExactDetailsTx is the
// path MID 229 uses, so this fallback only runs for a caller without a pinned
// definition.
func (c Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.ready() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != eventpetgift.ActivityID {
		return nil, d.ErrInvalid
	}
	revision, err := c.Content.ActiveRevision(ctx, q)
	if err != nil {
		return nil, err
	}
	return c.details(ctx, q, playerID, occurrence, revision)
}

// ExactDetailsTx builds {"buy_nums":[...]} from the occurrence's pinned
// definition revision without writing a row, so a player who never bought
// anything reads eighteen zeros (EVENTS_DISPLAY_SAFETY_V1).
func (c Child) ExactDetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, definition appevents.DefinitionRecord, at time.Time) (map[string]any, error) {
	if !c.ready() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != eventpetgift.ActivityID ||
		definition.ActivityID != eventpetgift.ActivityID || definition.ContentRevision == "" {
		return nil, d.ErrInvalid
	}
	return c.details(ctx, q, playerID, occurrence, definition.ContentRevision)
}

func (c Child) details(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, revision string) (map[string]any, error) {
	if _, err := c.catalog(ctx, q, revision); err != nil {
		return nil, err
	}
	state, found, err := c.Store.ReadPetgiftStateTx(ctx, q, playerID, occurrence.ID)
	if err != nil {
		return nil, err
	}
	if !found {
		state = d.NewState()
	}
	counts := state.Details()
	cells := make([]any, len(counts))
	for index, count := range counts {
		cells[index] = count
	}
	return map[string]any{"buy_nums": cells}, nil
}

// CheckCatalogueTx is the scheduling gate: the pinned revision must carry a
// valid event 1057 catalogue.
func (c Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if !c.ready() || q == nil || activityID != eventpetgift.ActivityID || len(revision) != 64 {
		return appevents.ErrCatalogueMissing
	}
	catalog, err := c.catalog(ctx, q, revision)
	if errors.Is(err, eventpetgift.ErrUnavailable) {
		return appevents.ErrCatalogueMissing
	}
	if err != nil {
		return err
	}
	if catalog.ActivityID != activityID {
		return appevents.ErrCatalogueMissing
	}
	return nil
}

// ClaimRewardTx answers the MID 231 purchase. The shared MutationRunner already
// resolved any exact replay before eligibility and pinned the occurrence,
// definition, content revision and grant operation, so this method only applies
// the row rules and settles the debit plus the gift.
func (c Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !c.ready() || request.ActivityID != eventpetgift.ActivityID || scope.Tx == nil || !scope.Actor.PlayerID.Valid() {
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
	// The client sends no choice for this shop (Activity1057.lua:296-301); a
	// selection the shipped row set cannot express is a 400, not a silent pick.
	if !request.HasAward || request.AwardID <= 0 || request.Choice != 0 || len(request.ChoiceIDs) > 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || scope.Occurrence.ID <= 0 || scope.Occurrence.ActivityID != eventpetgift.ActivityID ||
		scope.Occurrence.State(at) != events.PhaseRunning || scope.Definition.Body.Archetype != events.ArchetypeMinigame {
		return appevents.ClaimResult{}, refused("the activity is not running")
	}
	catalog, err := c.catalog(ctx, scope.Tx, scope.ContentRevision)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	state, err := c.Store.LockPetgiftStateTx(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, d.NewState(), at)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	snapshot, err := c.Privileges.SnapshotTx(ctx, scope.Tx, scope.Actor.PlayerID, at)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	balance, hasBalance, err := c.Balances.ReadScalarTx(ctx, scope.Tx, scope.Actor.PlayerID, "crystal")
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	var crystal int64
	if hasBalance {
		crystal = balance.Amount
	}
	row, next, err := d.Purchase(catalog, state, request.AwardID, snapshot.VIPLevel, crystal)
	if errors.Is(err, d.ErrInsufficientCrystal) {
		return appevents.ClaimResult{}, economy.InsufficientBalance("crystal")
	}
	if errors.Is(err, d.ErrRefused) {
		return appevents.ClaimResult{}, refused(err.Error())
	}
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	lines, awards, err := rewardPlan(catalog, row, scope.TimedOperation.Operation().ID.String())
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if err := c.settle(ctx, scope, row, lines); err != nil {
		return appevents.ClaimResult{}, err
	}
	if err := c.Store.SavePetgiftStateTx(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, next, at); err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: awards}, nil
}

// settle closes the crystal debit and the fixed-plus-rolled gift in one
// canonical lock union before the purchase writes its state.
func (c Child) settle(ctx context.Context, scope appevents.MutationScope, row eventpetgift.Row, lines []grant.Line) error {
	// The same row can be bought again while it is unlimited or under its
	// limit, so the inner grant's business key names the operation as well.
	plan := grant.Plan{PlayerID: scope.Actor.PlayerID, Source: grant.SourceIdentity{
		Domain: "events", Operation: "petgift-award",
		BusinessKey: fmt.Sprintf("event:%d:%d:petgift:%d:%s", scope.Occurrence.ID, int64(scope.Actor.PlayerID), row.ID, scope.TimedOperation.Operation().ID.String()),
		Occurrence:  strconv.FormatInt(scope.Occurrence.ID, 10), PolicyVersion: eventpetgift.PolicyID,
	}, Lines: lines}
	prepared, err := c.Exchange.PrepareMaterialExchangeGrantTx(ctx, scope.Tx, scope.Actor, appi5.MaterialExchangeRequest{
		Cost:              appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: row.DiscountPrice}}},
		Restoration:       plan,
		AllowOverflowMail: true,
	}, scope.GrantOperation)
	if err != nil {
		return err
	}
	_, err = c.Exchange.ApplyMaterialExchangeTx(ctx, scope.Tx, prepared)
	return err
}

// rewardPlan expands one catalogue row into I5 grant lines and the stock award
// rows handleRewards reads: table_id, item_num, is_partner, to_stone, plus the
// currency icon key for mana (SelfPlayer.lua:4366-4381). The random row appends
// its operation-bound draw.
func rewardPlan(catalog eventpetgift.Catalog, row eventpetgift.Row, operationID string) ([]grant.Line, []map[string]any, error) {
	lines := make([]grant.Line, 0, len(row.Items)+2)
	awards := make([]map[string]any, 0, len(row.Items)+2)
	for _, item := range row.Items {
		lines = append(lines, grant.Line{Kind: grant.StackItem, ItemID: item.ItemID, Amount: item.ItemNum})
		awards = append(awards, itemAward(item.ItemID, item.ItemNum))
	}
	if row.Mana > 0 {
		lines = append(lines, grant.Line{Kind: grant.ScalarCurrency, ResourceKey: "mana", Amount: row.Mana})
		awards = append(awards, map[string]any{"table_id": int64(-1), "item_num": row.Mana, "mana": row.Mana})
	}
	drop, drew, err := d.Draw(catalog, row, operationID)
	if err != nil {
		return nil, nil, err
	}
	if drew {
		lines = append(lines, grant.Line{Kind: grant.StackItem, ItemID: drop.ItemID, Amount: drop.ItemNum})
		awards = append(awards, itemAward(drop.ItemID, drop.ItemNum))
	}
	return lines, awards, nil
}

func itemAward(itemID, amount int64) map[string]any {
	return map[string]any{"table_id": itemID, "item_num": amount, "is_partner": false, "to_stone": false}
}

func refused(reason string) error {
	return fmt.Errorf("%w: %s", appevents.ErrClaimRejected, reason)
}

// SettleMinigameTx settles nothing: every purchase grants at once and there is
// no unclaimed award, so the caller marks the occurrence settled.
func (c Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if !c.ready() || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != eventpetgift.ActivityID {
		return d.ErrInvalid
	}
	return nil
}

// PurgeMinigameTx deletes one bounded batch of purchase rows 15 days after
// their occurrence settled (EA-16 ruling 13).
func (c Child) PurgeMinigameTx(ctx context.Context, t tx.Tx, settledBefore time.Time, limit int) (int64, error) {
	if !c.ready() || t == nil || settledBefore.IsZero() || limit <= 0 {
		return 0, d.ErrInvalid
	}
	return c.Store.PurgePetgiftSettledTx(ctx, t, settledBefore, limit)
}

var (
	_ appevents.ActivityDetailBuilder      = Child{}
	_ appevents.ExactActivityDetailBuilder = Child{}
	_ appevents.TransactionalClaims        = Child{}
	_ appevents.MinigameChild              = Child{}
	_ appevents.CatalogueReadiness         = Child{}
)
