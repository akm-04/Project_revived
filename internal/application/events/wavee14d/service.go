// Package wavee14d applies event 1232, the 5th Anniversary Party: the monopoly
// journey (MIDs 3040, 3045), the ceremony capsule gacha (3041-3044), the server
// boss (3046-3052) and the party gift board (3053-3078). Per-player state,
// gift logs, boards and claims are rows of the shared claim ledger, so the wave
// adds no migration.
package wavee14d

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/playerdirectory"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee14d"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	gachaLockAction       = "fifth-anni-gacha-lock"
	gachaDrawAction       = "fifth-anni-gacha-draw"
	gachaRefreshAction    = "fifth-anni-gacha-refresh"
	gachaBuyAction        = "fifth-anni-gacha-buy"
	monopolyMoveAction    = "fifth-anni-monopoly-move"
	bossStartAction       = "fifth-anni-boss-start"
	bossResultAction      = "fifth-anni-boss-result"
	bossBuyAction         = "fifth-anni-boss-buy"
	bossAwardAction       = "fifth-anni-boss-award"
	bossAllAwardAction    = "fifth-anni-boss-all-award"
	partySendAction       = "fifth-anni-party-send"
	partyAwardAction      = "fifth-anni-party-award"
	partyAllAwardAction   = "fifth-anni-party-all-award"
	partyCollectionAction = "fifth-anni-party-collection"

	schemaSuffix = ".v1"
)

// Claims is the shared claim-ledger surface the child needs.
type Claims interface {
	ClaimTx(context.Context, tx.Queryer, int64, int64, int64, string) (*appevents.Claim, error)
	ClaimRowsTx(context.Context, tx.Queryer, int64, int64, string) ([]appevents.Claim, error)
	InsertClaimTx(context.Context, tx.Tx, appevents.Claim) (appevents.Claim, bool, error)
	UpdateClaimReplyTx(context.Context, tx.Tx, appevents.Claim, json.RawMessage) error
}

// ListClaims reads one player's claim rows of one period, oldest tier first.
func (c *Child) ListClaims(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64, period string) ([]appevents.Claim, error) {
	return c.Claims.ClaimRowsTx(ctx, q, int64(playerID), occurrenceID, period)
}

// Board reads the occurrence-level aggregates the claim ledger holds.
type Board interface {
	WaveE13AHurtTotalTx(context.Context, tx.Queryer, int64, string) (int64, error)
	WaveE13AHurtRankTx(context.Context, tx.Queryer, int64, string, int) ([]appevents.RankEntry, error)
	WaveE13APlayerRankTx(context.Context, tx.Queryer, int64, string, identity.PlayerID) (int64, error)
	WaveE14DParticipantsTx(context.Context, tx.Queryer, int64, string) ([]identity.PlayerID, error)
}

// Occurrences reads the running occurrence of the activity.
type Occurrences interface {
	ActiveOccurrenceTx(context.Context, tx.Queryer, int64, int64, time.Time) (*events.Occurrence, error)
}

// Directory reads the canonical player cards and one bounded server page.
type Directory interface {
	ProfilesTx(context.Context, tx.Queryer, []identity.PlayerID) (map[identity.PlayerID]playerdirectory.Profile, error)
	ServerPlayerIDsTx(context.Context, tx.Queryer, identity.LogicalServerID, int) ([]identity.PlayerID, error)
}

// Inventory reads the item stacks the collection board counts.
type Inventory interface {
	ListStacksTx(context.Context, tx.Queryer, identity.PlayerID) ([]economy.StackState, error)
}

// Costs debits diamonds and gift stacks through i5.
type Costs interface {
	DebitMaterialCostTx(context.Context, tx.Tx, identity.PlayerID, appi5.MaterialCost, operation.Context) (appi5.MaterialDebitResult, error)
}

// Clock reads PostgreSQL authoritative time for the read-only routes.
type Clock interface {
	Now(context.Context) (time.Time, error)
}

// Catalogue proves the pinned revision carries every compiled reward table.
type Catalogue interface {
	CheckRewardsTxAtRevision(context.Context, tx.Queryer, string, []events.RewardLine) error
}

// Child is activity 1232's application surface. Mutations is a pointer so the
// composition root attaches the shared runner after the module list exists.
type Child struct {
	Claims       Claims
	Board        Board
	Occurrences  Occurrences
	Directory    Directory
	Inventory    Inventory
	Costs        Costs
	Catalogue    Catalogue
	Mail         appi5.SettlementMail
	Entitlements appevents.Entitlements
	Clock        Clock
	Reads        tx.Runner
	Mutations    *appevents.MutationRunner
}

// LockRequest is the capsule's optional pool selection.
type LockRequest struct {
	Pools [][]int64
}

// FightRequest is the 3046/3047 team payload both boss MIDs share.
type FightRequest struct {
	Formation []int64
	Damage    int64
}

func (c *Child) ready() bool {
	return c != nil && c.Claims != nil && c.Board != nil && c.Occurrences != nil && c.Directory != nil &&
		c.Inventory != nil && c.Costs != nil && c.Entitlements.Claims != nil && c.Entitlements.Grant.Grants != nil &&
		c.Mutations != nil && c.Reads.DB != nil
}

func (c *Child) readReady() bool {
	return c != nil && c.Claims != nil && c.Board != nil && c.Occurrences != nil && c.Directory != nil &&
		c.Inventory != nil && c.Clock != nil && c.Reads.DB != nil
}

// CheckCatalogueTx proves the compiled tables and the gift rows they grant are
// intact. The tables are compiled, so any non-empty pinned revision is the
// whole requirement, matching wavee12b.
func (c *Child) CheckCatalogueTx(_ context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || q == nil || activityID != d.ActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	if err := d.ValidateTables(); err != nil {
		return appevents.ErrUnavailable
	}
	return nil
}

// DetailsTx is the MID 229 identity of the activity. The stock windows read
// their own MIDs, so the generic details object carries only the activity id.
func (c *Child) DetailsTx(_ context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if c == nil || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != d.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	return map[string]any{"activity_id": d.ActivityID}, nil
}

// SettleMinigameTx settles nothing itself: the boss rank and the party rank are
// delivered one recipient at a time through RankedPageTx so a large server does
// not settle in one transaction.
func (c *Child) SettleMinigameTx(context.Context, tx.Tx, events.Occurrence, time.Time) error {
	return nil
}

// PurgeMinigameTx deletes nothing: all state lives in the kept claim ledger.
func (*Child) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

// Module registers activity 1232 as a MINIGAME child of the shared runtime.
func Module(child *Child) appevents.Module {
	return appevents.Module{
		ActivityID: d.ActivityID,
		Archetype:  events.ArchetypeMinigame,
		Details:    child,
		Minigame:   child,
		Catalogue:  child,
	}
}

func (c *Child) run(ctx context.Context, actor identity.ActorContext, op operation.Context, action, schema string, parameters json.RawMessage, body appevents.MutationBody) (map[string]any, error) {
	raw, err := c.Mutations.Run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: d.ActivityID, Action: action, Parameters: parameters,
		ResultSchema: "gxb.events.wavee14d." + schema + schemaSuffix, PolicyVersion: d.PolicyID,
	}, body)
	if err != nil {
		return nil, err
	}
	var reply map[string]any
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, err
	}
	return reply, nil
}

func (c *Child) readRun(ctx context.Context, op operation.Context, body func(context.Context, tx.Scope) error) error {
	_, err := c.Reads.Run(ctx, op, appi5.DefaultProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil, body)
	return err
}

func (c *Child) openOccurrence(ctx context.Context, q tx.Queryer, server identity.LogicalServerID, at time.Time) (*events.Occurrence, error) {
	occurrence, err := c.Occurrences.ActiveOccurrenceTx(ctx, q, int64(server), d.ActivityID, at)
	if err != nil {
		return nil, err
	}
	if occurrence == nil || !occurrence.Active(at) {
		return nil, refused("the fifth anniversary party is not running")
	}
	return occurrence, nil
}

// loadBody reads one claim row and decodes its body into into. A missing row is
// reported by a nil claim and ok false.
func (c *Child) loadBody(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID, tier int64, period string, into any) (*appevents.Claim, bool, error) {
	claim, err := c.Claims.ClaimTx(ctx, q, int64(playerID), occurrenceID, tier, period)
	if err != nil {
		return nil, false, err
	}
	if claim == nil || len(claim.AwardBody) == 0 {
		return nil, false, nil
	}
	if err := json.Unmarshal(claim.AwardBody, into); err != nil {
		return nil, false, err
	}
	return claim, true, nil
}

// saveBody inserts or updates one claim row. key gives the row receipt its
// stable suffix.
func (c *Child) saveBody(ctx context.Context, scope appevents.MutationScope, playerID identity.PlayerID, tier int64, period, key string, stored *appevents.Claim, body any) error {
	raw, err := json.Marshal(body)
	if err != nil {
		return err
	}
	if stored != nil {
		stored.PayloadVersion = 1
		return c.Claims.UpdateClaimReplyTx(ctx, scope.Tx, *stored, raw)
	}
	_, _, err = c.Claims.InsertClaimTx(ctx, scope.Tx, appevents.Claim{
		PlayerID: int64(playerID), OccurrenceID: scope.Occurrence.ID, Tier: tier, Period: period,
		Choice: 1, ClaimedAt: scope.TimedOperation.DecisionAt().UTC(),
		GrantReceipt: fmt.Sprintf("event:1232:%d:%d:%s", scope.Occurrence.ID, int64(playerID), key),
		AwardBody:    raw, PayloadVersion: 1,
	})
	return err
}

func (c *Child) requireRunning(scope appevents.MutationScope) error {
	if !scope.Occurrence.Active(scope.TimedOperation.DecisionAt()) {
		return refused("the activity is not running")
	}
	return nil
}

func ruleError(err error) error {
	switch {
	case errors.Is(err, d.ErrInvalid):
		return appevents.ErrClaimMalformed
	case errors.Is(err, d.ErrRefused):
		return fmt.Errorf("%w: %v", appevents.ErrClaimRejected, err)
	default:
		return err
	}
}

func refused(reason string) error {
	return fmt.Errorf("%w: %s", appevents.ErrClaimRejected, reason)
}

func mustJSON(value any) json.RawMessage {
	raw, _ := json.Marshal(value)
	return raw
}

func isAwardFlags(claimed map[int64]bool) []int64 {
	out := make([]int64, 0, len(claimed))
	for id := int64(1); id <= 8; id++ {
		if claimed[id] {
			out = append(out, 1)
		} else {
			out = append(out, 0)
		}
	}
	return out
}

func mailLines(lines []events.RewardLine) []grant.Line {
	out := make([]grant.Line, 0, len(lines))
	for _, line := range lines {
		if line.Amount <= 0 {
			continue
		}
		if line.Kind == events.RewardKindItem {
			out = append(out, grant.Line{Kind: grant.StackItem, ItemID: line.ItemID, Amount: line.Amount})
		} else {
			out = append(out, grant.Line{Kind: grant.ScalarCurrency, ResourceKey: line.ResourceKey, Amount: line.Amount})
		}
	}
	return out
}

func dayOf(at time.Time) int64 { return modes.Day(at) }

var (
	_ appevents.ActivityDetailBuilder = (*Child)(nil)
	_ appevents.MinigameChild         = (*Child)(nil)
)
