// Package wavee12a applies Wave E12A activity 1117, the Two Years senior's
// gift (MID 2407 ANNI_GIVE_GIFTS), on the shared event foundation. A gift
// debits the sender's stack, delivers system mail to the recipient and records
// the sender's occurrence counter and one receive row per delivered unit in
// the shared claim ledger, so the wave adds no migration.
package wavee12a

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/playerdirectory"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee12a"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/mail"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	giveGiftAction = "give-gift"
	giveGiftSchema = "gxb.events.wavee12a.give_gift.v1"

	mailTitle = "Senior's Gift"
	mailBody  = "You received an event gift!"
)

// GiftRequest is the stock 2407 body (TwoYearsGiveAlertWindow.lua:134-141):
// player_id is the chosen friend, item_id one of misc anni2_present_item,
// item_num the count and msg the 50-rune note.
type GiftRequest struct {
	PlayerID int64  `json:"player_id"`
	ItemID   int64  `json:"item_id"`
	ItemNum  int64  `json:"item_num"`
	Msg      string `json:"msg"`
}

// Claims is the shared claim-ledger read/write surface.
type Claims interface {
	RecentClaimsTx(context.Context, tx.Queryer, int64, int64, string, int) ([]appevents.Claim, error)
	ClaimChoiceCountsTx(context.Context, tx.Queryer, int64, int64, string) (int64, map[int]int64, error)
	InsertClaimTx(context.Context, tx.Tx, appevents.Claim) (appevents.Claim, bool, error)
	UpdateClaimReplyTx(context.Context, tx.Tx, appevents.Claim, json.RawMessage) error
}

// Catalogue resolves the giftable item rows from the caller's pinned content.
type Catalogue interface {
	CheckRewardsTxAtRevision(context.Context, tx.Queryer, string, []events.RewardLine) error
}

// Directory reads the canonical player directory.
type Directory interface {
	ProfileTx(context.Context, tx.Queryer, identity.PlayerID) (playerdirectory.Profile, bool, error)
	ServerTx(context.Context, tx.Queryer, identity.PlayerID) (identity.LogicalServerID, bool, error)
}

// SettlementMail delivers the recipient's paired gift item by system mail and
// reserves the recipient's rank-610 mail namespace before the sender's debit.
type SettlementMail interface {
	LockRecipientsTx(context.Context, tx.Tx, []identity.PlayerID) error
	DeliverTx(context.Context, tx.Tx, appi5.SettlementMailRequest) (mail.Record, bool, error)
}

// Costs is the I5 prepare/apply debit seam: the caller closes every debit lock
// and effect before its first mutation, then applies the prepared debit.
type Costs interface {
	PrepareMaterialDebitTx(context.Context, tx.Tx, identity.PlayerID, appi5.MaterialCost, operation.Context) (*appi5.PreparedMaterialDebit, error)
	ApplyMaterialDebitTx(context.Context, tx.Tx, *appi5.PreparedMaterialDebit) (appi5.MaterialDebitResult, error)
}

// Occurrences reads the running occurrence of one compiled activity.
type Occurrences interface {
	ActiveOccurrenceTx(context.Context, tx.Queryer, int64, int64, time.Time) (*events.Occurrence, error)
}

// Clock reads authoritative time for the read-only route.
type Clock interface {
	Now(context.Context) (time.Time, error)
}

// Child is activity 1117. Mutations is a pointer so composition can attach the
// shared runner after the module list exists.
type Child struct {
	ActivityID  int64
	Claims      Claims
	Costs       Costs
	Catalogue   Catalogue
	Directory   Directory
	Mail        SettlementMail
	Occurrences Occurrences
	Clock       Clock
	Reads       tx.Runner
	Mutations   *appevents.MutationRunner
}

func (c *Child) mutationReady() bool {
	return c != nil && c.Claims != nil && c.Costs != nil && c.Catalogue != nil &&
		c.Directory != nil && c.Mail != nil && c.Mutations != nil
}

func (c *Child) readReady() bool {
	return c != nil && c.Claims != nil && c.Directory != nil && c.Occurrences != nil &&
		c.Clock != nil && c.Reads.DB != nil
}

func (c *Child) detailsReady() bool {
	return c != nil && c.Claims != nil
}

// DetailsTx builds the MID 229/234 details object from indexed reads only.
func (c *Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() ||
		occurrence.ActivityID != c.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	state, err := c.loadState(ctx, q, playerID, occurrence.ID)
	if err != nil {
		return nil, err
	}
	return d.Details(state), nil
}

// ExactDetailsTx pins the details projection to the occurrence's exact
// definition revision and content; an absent content pin is refused (X3).
func (c *Child) ExactDetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, definition appevents.DefinitionRecord, at time.Time) (map[string]any, error) {
	if definition.ContentRevision == "" {
		return nil, appevents.ErrCatalogueMissing
	}
	if err := c.CheckCatalogueTx(ctx, q, occurrence.ActivityID, definition.ContentRevision); err != nil {
		return nil, err
	}
	return c.DetailsTx(ctx, q, playerID, occurrence, at)
}

// CheckCatalogueTx proves the three giftable items resolve from the pinned
// revision.
func (c *Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || q == nil || activityID != c.ActivityID || revision == "" || c.Catalogue == nil {
		return appevents.ErrCatalogueMissing
	}
	lines := make([]events.RewardLine, 0, len(d.PresentItems))
	for _, itemID := range d.PresentItemIDs() {
		lines = append(lines, events.RewardLine{Kind: events.RewardKindItem, ItemID: itemID, Amount: 1})
	}
	if err := c.Catalogue.CheckRewardsTxAtRevision(ctx, q, revision, lines); err != nil {
		if errors.Is(err, economy.ErrUnknownResource) {
			return appevents.ErrCatalogueMissing
		}
		return err
	}
	return nil
}

// GiveGift serves MID 2407. The client ignores the reply body and adds item_num
// to its local details.base_info.give_num, so the reply repeats the counter.
func (c *Child) GiveGift(ctx context.Context, actor identity.ActorContext, request GiftRequest, op operation.Context) (map[string]any, error) {
	if !c.mutationReady() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if err := d.ValidateRequest(request.ItemID, request.ItemNum, request.Msg); err != nil {
		return nil, ruleError(err)
	}
	if err := d.ValidateTarget(int64(actor.PlayerID), request.PlayerID); err != nil {
		return nil, ruleError(err)
	}
	parameters, err := json.Marshal(request)
	if err != nil {
		return nil, err
	}
	return c.run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: giveGiftAction, Parameters: parameters,
		ResultSchema: giveGiftSchema, PolicyVersion: d.PolicyID,
	}, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.giveGiftBody(ctx, scope, request)
	})
}

func (c *Child) giveGiftBody(ctx context.Context, scope appevents.MutationScope, request GiftRequest) (json.RawMessage, error) {
	at := scope.TimedOperation.DecisionAt()
	if !scope.Occurrence.Active(at) || scope.Occurrence.ActivityID != c.ActivityID {
		return nil, refused("the activity is not running")
	}
	if err := d.ValidateRequest(request.ItemID, request.ItemNum, request.Msg); err != nil {
		return nil, ruleError(err)
	}
	if err := d.ValidateTarget(int64(scope.Actor.PlayerID), request.PlayerID); err != nil {
		return nil, ruleError(err)
	}
	target := identity.PlayerID(request.PlayerID)
	if _, found, err := c.Directory.ProfileTx(ctx, scope.Tx, target); err != nil {
		return nil, err
	} else if !found {
		return nil, refused("the gift target does not exist")
	}
	server, found, err := c.Directory.ServerTx(ctx, scope.Tx, target)
	if err != nil {
		return nil, err
	}
	if !found || server != scope.Actor.LogicalServerID {
		return nil, refused("the gift target is on another logical server")
	}
	state, stored, found, err := c.loadStateWithRow(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return nil, err
	}
	if err := d.CheckGiveLimit(state.GiveNum, request.ItemNum); err != nil {
		return nil, ruleError(err)
	}
	received, _, err := c.Claims.ClaimChoiceCountsTx(ctx, scope.Tx, int64(target), scope.Occurrence.ID, d.ReceivePeriod)
	if err != nil {
		return nil, err
	}
	if err := d.CheckReceiveLimit(received, request.ItemNum); err != nil {
		return nil, ruleError(err)
	}
	cost := appi5.MaterialCost{Stacks: []appi5.StackMaterialCost{{ItemID: request.ItemID, Amount: request.ItemNum}}}
	// D01 prepare-before-mutation: reserve the recipient's rank-610 mail
	// namespace and close the sender's rank-700+ debit plan before the first
	// claim or state write (I7A1_TRANSACTION_LOCK_EFFECT_CONTRACT global_order).
	if err := c.Mail.LockRecipientsTx(ctx, scope.Tx, []identity.PlayerID{target}); err != nil {
		return nil, err
	}
	prepared, err := c.Costs.PrepareMaterialDebitTx(ctx, scope.Tx, scope.Actor.PlayerID, cost, scope.GrantOperation)
	if err != nil {
		return nil, err
	}
	for index := int64(0); index < request.ItemNum; index++ {
		tier := received + index + 1
		receiverClaim := appevents.Claim{
			PlayerID: int64(target), OccurrenceID: scope.Occurrence.ID, Tier: tier,
			Period: d.ReceivePeriod, Choice: 1, ClaimedAt: at.UTC(),
			GrantReceipt: fmt.Sprintf("event:%d:%d:wavee12a-receive:%d", scope.Occurrence.ID, int64(target), tier),
		}
		if _, inserted, err := c.Claims.InsertClaimTx(ctx, scope.Tx, receiverClaim); err != nil {
			return nil, err
		} else if !inserted {
			return nil, refused("the received gift is already recorded")
		}
	}
	state.GiveNum += request.ItemNum
	if err := c.saveState(ctx, scope, state, stored, found); err != nil {
		return nil, err
	}
	body := mailBody
	if trimmed := strings.TrimSpace(request.Msg); trimmed != "" {
		body = trimmed
	}
	if _, _, err := c.Mail.DeliverTx(ctx, scope.Tx, appi5.SettlementMailRequest{
		Recipient:     target,
		SourceKind:    "EVENT_GIFT",
		SourceKey:     businessKey(scope, "mail", int64(target)),
		Title:         mailTitle,
		Sender:        "System",
		Body:          body,
		PolicyVersion: d.PolicyID,
		Lines:         []grant.Line{{Kind: grant.StackItem, ItemID: request.ItemID, Amount: request.ItemNum}},
		At:            at.UTC(),
	}); err != nil {
		return nil, err
	}
	if _, err := c.Costs.ApplyMaterialDebitTx(ctx, scope.Tx, prepared); err != nil {
		return nil, err
	}
	reply, err := json.Marshal(d.Details(state))
	if err != nil {
		return nil, err
	}
	return reply, nil
}

// FriendLimit serves MID 2408 GIVE_FRIEND_LIMIT: reply.recieve_num is how many
// units the chosen friend has already received in this occurrence, the value
// TwoYearsGiveAlertWindow.lua:159-197 reads before sending.
func (c *Child) FriendLimit(ctx context.Context, actor identity.ActorContext, target identity.PlayerID, op operation.Context) (map[string]any, error) {
	if !c.readReady() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() || !target.Valid() {
		return nil, appevents.ErrUnavailable
	}
	at, err := c.Clock.Now(ctx)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	_, err = c.Reads.Run(ctx, op, appi5.DefaultProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true},
		tx.RetryPolicy{MaxAttempts: 1}, nil, func(ctx context.Context, scope tx.Scope) error {
			occurrence, err := c.Occurrences.ActiveOccurrenceTx(ctx, scope.Tx, int64(actor.LogicalServerID), c.ActivityID, at)
			if err != nil {
				return err
			}
			if occurrence == nil {
				return refused("the activity is not running")
			}
			if _, found, err := c.Directory.ProfileTx(ctx, scope.Tx, target); err != nil {
				return err
			} else if !found {
				return refused("the gift target does not exist")
			}
			server, found, err := c.Directory.ServerTx(ctx, scope.Tx, target)
			if err != nil {
				return err
			}
			if !found || server != actor.LogicalServerID {
				return refused("the gift target is on another logical server")
			}
			received, _, err := c.Claims.ClaimChoiceCountsTx(ctx, scope.Tx, int64(target), occurrence.ID, d.ReceivePeriod)
			if err != nil {
				return err
			}
			out = map[string]any{"recieve_num": received}
			return nil
		})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Child) loadState(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64) (d.State, error) {
	state, _, _, err := c.loadStateWithRow(ctx, q, playerID, occurrenceID)
	return state, err
}

func (c *Child) loadStateWithRow(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrenceID int64) (d.State, appevents.Claim, bool, error) {
	rows, err := c.Claims.RecentClaimsTx(ctx, q, int64(playerID), occurrenceID, d.StatePeriod, 1)
	if err != nil {
		return d.State{}, appevents.Claim{}, false, err
	}
	if len(rows) == 0 || len(rows[0].AwardBody) == 0 {
		return d.NewState(), appevents.Claim{}, false, nil
	}
	var state d.State
	if err := json.Unmarshal(rows[0].AwardBody, &state); err != nil {
		return d.State{}, appevents.Claim{}, false, err
	}
	return state.Normalize(), rows[0], true, nil
}

// saveState stores the whole mutable counter in one claim row. The
// MutationRunner holds the player root lock, so the read-update pair cannot
// interleave.
func (c *Child) saveState(ctx context.Context, scope appevents.MutationScope, state d.State, stored appevents.Claim, found bool) error {
	body, err := json.Marshal(state.Normalize())
	if err != nil {
		return err
	}
	if !found {
		claim := appevents.Claim{
			PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: 1,
			Period: d.StatePeriod, Choice: 1, ClaimedAt: scope.TimedOperation.DecisionAt().UTC(),
			GrantReceipt: fmt.Sprintf("event:%d:%d:state", scope.Occurrence.ID, int64(scope.Actor.PlayerID)),
			AwardBody:    body, PayloadVersion: 1,
		}
		inserted, won, err := c.Claims.InsertClaimTx(ctx, scope.Tx, claim)
		if err != nil {
			return err
		}
		if won {
			return nil
		}
		stored = inserted
	}
	stored.PayloadVersion = 1
	return c.Claims.UpdateClaimReplyTx(ctx, scope.Tx, stored, body)
}

func (c *Child) run(ctx context.Context, actor identity.ActorContext, op operation.Context, request appevents.MutationRequest, body appevents.MutationBody) (map[string]any, error) {
	raw, err := c.Mutations.Run(ctx, actor, op, request, body)
	if err != nil {
		return nil, err
	}
	var reply map[string]any
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, err
	}
	return reply, nil
}

func businessKey(scope appevents.MutationScope, label string, key int64) string {
	return fmt.Sprintf("event:%d:%d:wavee12a-%s:%d:%s", scope.Occurrence.ID, int64(scope.Actor.PlayerID),
		label, key, scope.TimedOperation.Operation().ID.String())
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

// Module is activity 1117's EA-17 registration: the details projection, the
// pinned catalogue gate and the EXCHANGE archetype with no MID 231 tier.
func Module(child *Child) appevents.Module {
	return appevents.Module{ActivityID: child.ActivityID, Archetype: events.ArchetypeExchange, Details: child, Catalogue: child}
}

var (
	_ appevents.CatalogueReadiness    = (*Child)(nil)
	_ appevents.ActivityDetailBuilder = (*Child)(nil)
)
