// Package skinconsume applies the event 1149 Skin Consume child rules
// (I11A_EVENT_SKINCONSUME_V1) in one receipt-bound transaction per purchase:
// actor fence, player root, the occurrence snapshot, the purchase row, the pure
// eligibility order, the crystal debit, the gift grant, the flag update and the
// reply. It also builds the MID 229 details and owns the settlement/purge arm.
package skinconsume

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/playerroot"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/skinconsume"
	"gxb.local/backend/v2/internal/domain/events/skinrun"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/eventskinconsume"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/receipt"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Store is the event 1149 purchase port.
type Store interface {
	ReadSkinconsumeStateTx(context.Context, tx.Queryer, identity.PlayerID, int64) (d.State, bool, error)
	LockSkinconsumeStateTx(context.Context, tx.Tx, identity.PlayerID, int64, d.State, time.Time) (d.State, error)
	SaveSkinconsumeStateTx(context.Context, tx.Tx, identity.PlayerID, int64, d.State, time.Time) error
	PurgeSkinconsumeSettledTx(context.Context, tx.Tx, time.Time, int) (int64, error)
}

// Occurrences is the events owner reads and locks the child needs.
type Occurrences interface {
	ActiveOccurrenceTx(context.Context, tx.Queryer, int64, int64, time.Time) (*events.Occurrence, error)
	LockOccurrenceSharedTx(context.Context, tx.Tx, int64) (*events.Occurrence, error)
	DefinitionTx(context.Context, tx.Queryer, int64, int64) (*appevents.DefinitionRecord, error)
}

// Content reads the pinned immutable catalogue.
type Content interface {
	ActiveRevision(context.Context, tx.Queryer) (string, error)
	EventSkinconsumeCatalogTx(context.Context, tx.Queryer, string) (eventskinconsume.Catalog, error)
}

// Runs reads the catalogue of an occurrence's pinned run (rule 6c).
type Runs interface {
	SkinRunTx(context.Context, tx.Queryer, int64) (*skinrun.Stored, error)
}

// Fence is the I5 actor fence.
type Fence interface {
	FenceActorTx(context.Context, tx.Tx, identity.ActorContext, time.Time) error
}

// Balances is the I5 scalar read the price gate uses before the debit.
type Balances interface {
	ReadScalarTx(context.Context, tx.Queryer, identity.PlayerID, string) (economy.ScalarBalance, bool, error)
}

// Privileges is the existing Commerce VIP reader.
type Privileges interface {
	SnapshotTx(context.Context, tx.Queryer, identity.PlayerID, time.Time) (appi5.PrivilegeSnapshot, error)
}

// Child is the event 1149 module: MID 229 details, the MID 3106 purchase and
// the MINIGAME settlement/purge arms.
type Child struct {
	Runner  tx.Runner
	Store   Store
	Events  Occurrences
	Content Content
	Fence   Fence
	Players playerroot.TxLocker
	// Exchange closes the crystal debit and the gift grant in one canonical lock
	// union before either side writes (D-07).
	Exchange    appevents.MaterialSettler
	Privileges  Privileges
	Balances    Balances
	Receipts    receipt.Store
	ReceiptRead receipt.Reader
	Runs        Runs
}

// awardRequest is the receipt identity and fingerprint of one purchase.
type awardRequest struct {
	ActivityID int64 `json:"activity_id"`
	AwardID    int64 `json:"award_id"`
}

// awardReply is the stored and served MID 3106 body.
type awardReply struct {
	Awards []map[string]any `json:"awards"`
}

func (c Child) ready() bool {
	return c.Runner.DB != nil && c.Store != nil && c.Events != nil && c.Content != nil && c.Fence != nil &&
		c.Players != nil && c.Exchange != nil && c.Privileges != nil && c.Balances != nil &&
		c.Receipts != nil && c.ReceiptRead != nil
}

func (c Child) catalog(ctx context.Context, q tx.Queryer) (eventskinconsume.Catalog, error) {
	revision, err := c.Content.ActiveRevision(ctx, q)
	if err != nil {
		return eventskinconsume.Catalog{}, err
	}
	catalog, err := c.Content.EventSkinconsumeCatalogTx(ctx, q, revision)
	if err != nil {
		return eventskinconsume.Catalog{}, err
	}
	if err := catalog.Validate(); err != nil {
		return eventskinconsume.Catalog{}, err
	}
	return catalog, nil
}

// catalogueFor uses the occurrence's pinned run when it carries one and the
// active content revision otherwise (rule 5: no pin keeps today's behaviour).
func (c Child) catalogueFor(ctx context.Context, q tx.Queryer, occurrence events.Occurrence) (eventskinconsume.Catalog, error) {
	runID, sha256, pinned := occurrence.RunPin()
	if !pinned {
		return c.catalog(ctx, q)
	}
	if c.Runs == nil {
		return eventskinconsume.Catalog{}, appevents.ErrUnavailable
	}
	stored, err := c.Runs.SkinRunTx(ctx, q, runID)
	if err != nil {
		return eventskinconsume.Catalog{}, err
	}
	if stored == nil || stored.SHA256 != sha256 || stored.Definition.ActivityID != occurrence.ActivityID {
		return eventskinconsume.Catalog{}, appevents.ErrUnavailable
	}
	catalogue, err := skinrun.CatalogueOf(stored.Definition)
	if err != nil {
		return eventskinconsume.Catalog{}, err
	}
	return catalogue, nil
}

// DetailsTx builds {"award_str":[flags]} without writing a row, so a player
// who never bought anything reads [0,0,0] (EVENTS_DISPLAY_SAFETY_V1).
func (c Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.ready() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != eventskinconsume.ActivityID {
		return nil, d.ErrInvalid
	}
	if _, err := c.catalogueFor(ctx, q, occurrence); err != nil {
		return nil, err
	}
	state, found, err := c.Store.ReadSkinconsumeStateTx(ctx, q, playerID, occurrence.ID)
	if err != nil {
		return nil, err
	}
	if !found {
		state = d.NewState()
	}
	flags := state.Details()
	cells := make([]any, len(flags))
	for index, flag := range flags {
		cells[index] = flag
	}
	return map[string]any{"award_str": cells}, nil
}

// ClaimMilestone answers the MID 3106 purchase. A replay of the same semantic
// operation resolves the stored receipt and grants nothing a second time
// (D11); a new operation for a bought row is a rule 2 refusal.
func (c Child) ClaimMilestone(ctx context.Context, a identity.ActorContext, activityID, awardID int64, _ int, op operation.Context) (appevents.ClaimResult, error) {
	if !c.ready() || !a.PlayerID.Valid() || op.ID.IsZero() || op.StartedAt.IsZero() || activityID != eventskinconsume.ActivityID || awardID <= 0 {
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
	request := awardRequest{ActivityID: activityID, AwardID: awardID}
	fingerprint, err := receipt.FingerprintRequest(request)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	id := receipt.Identity{OwnerKind: "player", OwnerKey: strconv.FormatInt(int64(a.PlayerID), 10), Domain: "events", Operation: "skinconsume-award", SemanticKey: op.ID.String()}
	var out appevents.ClaimResult
	_, err = c.Runner.Run(ctx, op, appevents.ClaimProfile(), tx.Options{Isolation: tx.Serializable}, appevents.ClaimRetry(), nil, func(txCtx context.Context, scope tx.Scope) error {
		at := scope.Operation.StartedAt
		if err := c.Fence.FenceActorTx(txCtx, scope.Tx, a, at); err != nil {
			return err
		}
		roots, err := c.Players.LockPlayerRootsTx(txCtx, scope.Tx, a.LogicalServerID, []identity.PlayerID{a.PlayerID})
		if err != nil {
			return err
		}
		if len(roots) != 1 {
			return fmt.Errorf("%w: the canonical player root is unavailable", appevents.ErrClaimRejected)
		}
		// D11: a replay resolves its stored receipt before any eligibility check,
		// so an operation that already succeeded stays replayable after the
		// occurrence closed and never grants twice.
		stored, found, err := c.Receipts.FindTx(txCtx, scope.Tx, id)
		if err != nil {
			return err
		}
		if found {
			if stored.RequestFingerprint != fingerprint {
				return &receipt.ConflictError{Identity: id}
			}
			var replay awardReply
			if err := json.Unmarshal(stored.ResultPayload, &replay); err != nil {
				return err
			}
			out = appevents.ClaimResult{Awards: replay.Awards}
			return nil
		}
		occurrence, err := c.Events.ActiveOccurrenceTx(txCtx, scope.Tx, int64(a.LogicalServerID), activityID, at)
		if err != nil {
			return err
		}
		if occurrence == nil {
			return fmt.Errorf("%w: the activity is not running", appevents.ErrClaimRejected)
		}
		locked, err := c.Events.LockOccurrenceSharedTx(txCtx, scope.Tx, occurrence.ID)
		if err != nil {
			return err
		}
		if locked == nil || locked.State(at) != events.PhaseRunning {
			return fmt.Errorf("%w: the activity is not running", appevents.ErrClaimRejected)
		}
		definition, err := c.Events.DefinitionTx(txCtx, scope.Tx, locked.ActivityID, locked.DefinitionRevision)
		if err != nil {
			return err
		}
		if definition == nil {
			return appevents.ErrUnavailable
		}
		if definition.Body.Archetype != events.ArchetypeMinigame {
			return fmt.Errorf("%w: this event archetype has no award", appevents.ErrClaimRejected)
		}
		op := scope.Operation
		var catalog eventskinconsume.Catalog
		if _, _, pinned := locked.RunPin(); pinned {
			// The occurrence's own run is the content pin (rule 6c); the
			// stored definition is immutable and its catalogue is recomputed
			// from it, so no revision lookup can drift mid-run.
			catalog, err = c.catalogueFor(txCtx, scope.Tx, *locked)
		} else {
			op, _, err = appevents.PinContentRevision(txCtx, scope.Operation, c.Content, scope.Tx)
			if err == nil {
				revision, _ := op.Policies.Get("content")
				catalog, err = c.Content.EventSkinconsumeCatalogTx(txCtx, scope.Tx, revision)
			}
		}
		if err != nil {
			return err
		}
		state, err := c.Store.LockSkinconsumeStateTx(txCtx, scope.Tx, a.PlayerID, locked.ID, d.NewState(), at)
		if err != nil {
			return err
		}
		snapshot, err := c.Privileges.SnapshotTx(txCtx, scope.Tx, a.PlayerID, at)
		if err != nil {
			return err
		}
		balance, hasBalance, err := c.Balances.ReadScalarTx(txCtx, scope.Tx, a.PlayerID, "crystal")
		if err != nil {
			return err
		}
		var crystal int64
		if hasBalance {
			crystal = balance.Amount
		}
		row, next, err := d.Purchase(catalog, state, awardID, snapshot.VIPLevel, crystal)
		if errors.Is(err, d.ErrInsufficientCrystal) {
			return economy.InsufficientBalance("crystal")
		}
		if errors.Is(err, d.ErrRefused) {
			return fmt.Errorf("%w: %v", appevents.ErrClaimRejected, err)
		}
		if err != nil {
			return err
		}
		lines, awards := giftPlan(row)
		if err := c.settleAward(txCtx, scope.Tx, a, locked.ID, row, lines, op); err != nil {
			return err
		}
		if err := c.Store.SaveSkinconsumeStateTx(txCtx, scope.Tx, a.PlayerID, locked.ID, next, at); err != nil {
			return err
		}
		out = appevents.ClaimResult{Awards: awards}
		raw, err := json.Marshal(awardReply{Awards: awards})
		if err != nil {
			return err
		}
		record, err := receipt.New(scope.Operation, id, eventskinconsume.PolicyID, "gxb.events.skinconsume.v1", raw, fingerprint)
		if err != nil {
			return err
		}
		record.PolicyVersion, record.ActorAccountUID, record.ContextID = eventskinconsume.PolicyID, string(a.AccountUID), a.ContextID.UUID()
		_, err = c.Receipts.PutTx(txCtx, scope.Tx, record)
		return err
	})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return out, nil
}

// settleAward closes the crystal debit and the gift grant in one canonical lock
// union before the purchase writes its state (D-07).
func (c Child) settleAward(ctx context.Context, t tx.Tx, a identity.ActorContext, occurrenceID int64, row eventskinconsume.Row, lines []grant.Line, op operation.Context) error {
	plan := grant.Plan{PlayerID: a.PlayerID, Source: grant.SourceIdentity{
		Domain: "events", Operation: "skinconsume-award", BusinessKey: fmt.Sprintf("event:%d:%d:skin:%d", occurrenceID, int64(a.PlayerID), row.ID),
		Occurrence: strconv.FormatInt(occurrenceID, 10), PolicyVersion: eventskinconsume.PolicyID,
	}, Lines: lines}
	prepared, err := c.Exchange.PrepareMaterialExchangeGrantTx(ctx, t, a, appi5.MaterialExchangeRequest{
		Cost:              appi5.MaterialCost{Scalars: []appi5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: row.Consume}}},
		Restoration:       plan,
		AllowOverflowMail: true,
	}, op)
	if err != nil {
		return err
	}
	_, err = c.Exchange.ApplyMaterialExchangeTx(ctx, t, prepared)
	return err
}

// giftPlan turns one catalogue row into I5 grant lines and the stock award rows
// the client's handleRewards reads: table_id, item_num, is_partner, to_stone
// (SelfPlayer.lua:4366-4381).
func giftPlan(row eventskinconsume.Row) ([]grant.Line, []map[string]any) {
	lines := make([]grant.Line, 0, len(row.Items))
	awards := make([]map[string]any, 0, len(row.Items))
	for _, item := range row.Items {
		lines = append(lines, grant.Line{Kind: grant.StackItem, ItemID: item.ItemID, Amount: item.ItemNum})
		awards = append(awards, map[string]any{"table_id": item.ItemID, "item_num": item.ItemNum, "is_partner": false, "to_stone": false})
	}
	return lines, awards
}

// SettleMinigameTx settles nothing: every purchase grants at once and there is
// no unclaimed award, so the caller marks the occurrence settled.
func (c Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if !c.ready() || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != eventskinconsume.ActivityID {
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
	return c.Store.PurgeSkinconsumeSettledTx(ctx, t, settledBefore, limit)
}

var (
	_ appevents.ActivityDetailBuilder = Child{}
	_ appevents.MinigameClaim         = Child{}
	_ appevents.MinigameChild         = Child{}
)
