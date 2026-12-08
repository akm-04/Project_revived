// Package stoneexchange applies event 1229's Contract Exchange rules
// (I11A_EVENTS_WAVE_E5_V1 section 1.1): the eight activity_de_exchange.lua
// rows, the MID 229 buy_times projection and the MID 3033 purchase, which
// debits the contract ticket and grants the partner's contract stone inside
// one transaction. It keeps no state table, so it adds no migration.
package stoneexchange

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/stoneexchange"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/summon"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	buyAction = "buy"
	buySchema = "gxb.events.stoneexchange.buy.v1"
)

// Claims reads and reserves the shared claim ledger rows of one occurrence.
type Claims interface {
	ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error)
	InsertClaimTx(context.Context, tx.Tx, appevents.Claim) (appevents.Claim, bool, error)
}

// Heroes resolves the pinned content's hero contract stone. The summon
// catalogue carries the client hero:stoneID(partner_id) mapping.
type Heroes interface {
	SummonCatalogTx(context.Context, tx.Queryer, string) (summon.Catalog, error)
}

// Child is event 1229's module: MID 229 details and the MID 3033 purchase.
// Mutations is a pointer so composition can attach the shared runner after the
// module list exists.
type Child struct {
	Claims    Claims
	Heroes    Heroes
	Grant     appevents.ChoiceGrant
	Mutations *appevents.MutationRunner
}

func (c *Child) ready() bool {
	return c != nil && c.Claims != nil && c.Heroes != nil && c.Grant.Exchange != nil
}

func (c *Child) claimReady() bool {
	return c.ready() && c.Mutations != nil
}

// DetailsTx builds the MID 229 object from indexed reads only; it never
// inserts a claim or writes inventory.
func (c *Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.ready() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != d.ActivityID {
		return nil, d.ErrInvalid
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, q, int64(playerID), occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	return d.Details(d.Counts(recordsOf(claims)))
}

// Buy serves MID 3033 ACTIVITY_STONE_EXCHANGE_BUY. The stock client sends
// {id, time} and assigns the awards array (ActivityDeExchangeWindow.lua:255-262).
func (c *Child) Buy(ctx context.Context, actor identity.ActorContext, op operation.Context, rowID, amount int64) (map[string]any, error) {
	if !c.claimReady() || !actor.PlayerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if _, found := d.RowOf(rowID); !found || amount <= 0 {
		return nil, appevents.ErrClaimMalformed
	}
	parameters, err := json.Marshal(map[string]any{"id": rowID, "time": amount})
	if err != nil {
		return nil, err
	}
	mutation := appevents.MutationRequest{ActivityID: d.ActivityID, Action: buyAction,
		Parameters: parameters, ResultSchema: buySchema, PolicyVersion: d.PolicyID}
	raw, err := c.Mutations.Run(ctx, actor, op, mutation, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.buy(ctx, scope, rowID, amount)
	})
	if err != nil {
		return nil, err
	}
	var reply map[string]any
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, err
	}
	return reply, nil
}

func (c *Child) buy(ctx context.Context, scope appevents.MutationScope, rowID, amount int64) (json.RawMessage, error) {
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || scope.Occurrence.ID <= 0 || scope.Occurrence.ActivityID != d.ActivityID ||
		scope.Occurrence.State(at) != events.PhaseRunning || scope.Definition.Body.Archetype != events.ArchetypeMinigame {
		return nil, refused("the activity is not running")
	}
	row, found := d.RowOf(rowID)
	if !found {
		return nil, appevents.ErrClaimMalformed
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	records := recordsOf(claims)
	bought := d.Counts(records)[row.ID-1]
	if err := d.ValidateBuy(row, amount, bought); err != nil {
		return nil, refused(err.Error())
	}
	hero, found, err := c.contractStone(ctx, scope.Tx, scope.ContentRevision, row.PartnerID)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, appevents.ErrCatalogueMissing
	}
	businessKey := ""
	for ordinal := bought + 1; ordinal <= bought+amount; ordinal++ {
		period := d.BuyPeriod(ordinal)
		if businessKey == "" {
			businessKey = buyReceipt(scope.Occurrence.ID, int64(scope.Actor.PlayerID), row.ID, period)
		}
		_, inserted, err := c.Claims.InsertClaimTx(ctx, scope.Tx, appevents.Claim{
			PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: row.ID, Period: period,
			Choice: 1, ClaimedAt: at.UTC(), GrantReceipt: buyReceipt(scope.Occurrence.ID, int64(scope.Actor.PlayerID), row.ID, period),
		})
		if err != nil {
			return nil, err
		}
		if !inserted {
			return nil, refused("that exchange was already settled")
		}
	}
	lines := []events.RewardLine{{Kind: events.RewardKindItem, ItemID: d.TicketID(row), Amount: amount}}
	cost := appi5.MaterialCost{Stacks: []appi5.StackMaterialCost{{ItemID: hero, Amount: amount * d.Rate}}}
	awards, err := c.Grant.SettlePurchaseTx(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence, lines, cost,
		scope.ContentRevision, businessKey, true)
	if err != nil {
		return nil, err
	}
	var award map[string]any
	if len(awards) > 0 {
		award = awards[0]
	}
	return json.Marshal(map[string]any{"awards": award})
}

// CheckCatalogueTx is the pinned-catalogue gate: every offered partner must
// resolve its contract stone from the definition's exact content revision.
func (c *Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if !c.ready() || q == nil || activityID != d.ActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	for _, row := range d.Rows() {
		_, found, err := c.contractStone(ctx, q, revision, row.PartnerID)
		if err != nil {
			if errors.Is(err, summon.ErrUnavailable) {
				return appevents.ErrCatalogueMissing
			}
			return err
		}
		if !found {
			return appevents.ErrCatalogueMissing
		}
	}
	return nil
}

func (c *Child) contractStone(ctx context.Context, q tx.Queryer, revision string, partnerID int64) (int64, bool, error) {
	if revision == "" {
		return 0, false, appevents.ErrCatalogueMissing
	}
	catalog, err := c.Heroes.SummonCatalogTx(ctx, q, revision)
	if err != nil {
		return 0, false, err
	}
	hero, found := catalog.Hero(partnerID)
	if !found || hero.StoneItemID <= 0 {
		return 0, false, nil
	}
	return hero.StoneItemID, true, nil
}

// SettleMinigameTx settles nothing: every purchase grants at once and the claim
// ledger keeps its rows forever (EA-16 ruling 13).
func (c *Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if !c.ready() || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != d.ActivityID {
		return d.ErrInvalid
	}
	return nil
}

// PurgeMinigameTx deletes nothing: the activity owns no state table to purge.
func (c *Child) PurgeMinigameTx(ctx context.Context, t tx.Tx, settledBefore time.Time, limit int) (int64, error) {
	if !c.ready() || t == nil || settledBefore.IsZero() || limit <= 0 {
		return 0, d.ErrInvalid
	}
	return 0, nil
}

func recordsOf(claims []appevents.Claim) []d.Record {
	out := make([]d.Record, 0, len(claims))
	for _, claim := range claims {
		out = append(out, d.Record{Tier: claim.Tier, Period: claim.Period})
	}
	return out
}

func buyReceipt(occurrenceID, playerID, rowID int64, period string) string {
	return "events:stoneexchange:" + strconv.FormatInt(occurrenceID, 10) + ":" + strconv.FormatInt(playerID, 10) +
		":" + strconv.FormatInt(rowID, 10) + ":" + period
}

func refused(reason string) error {
	return fmt.Errorf("%w: %s", appevents.ErrClaimRejected, reason)
}

var (
	_ appevents.ActivityDetailBuilder = (*Child)(nil)
	_ appevents.MinigameChild         = (*Child)(nil)
	_ appevents.CatalogueReadiness    = (*Child)(nil)
)
