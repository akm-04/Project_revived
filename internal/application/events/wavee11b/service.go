// Package wavee11b applies the Wave E11B gift activities on the shared event
// foundation: 1142 Valentine's gift (MIDs 2549/2550) and 1153 New White Day
// gift (MIDs 2551/2552). Every gift runs through the shared MutationRunner, so
// the operation receipt, the exact definition revision and the pinned
// catalogue answer a replay before any rule runs. Sends and receives are
// append-only claim rows; the two rank lists are bounded aggregates of them.
package wavee11b

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strings"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/playerdirectory"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee11b"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/mail"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	giveGiftAction = "give-gift"
	giveGiftSchema = "gxb.events.wavee11b.give_gift.v1"
)

// GiftRequest is the stock 2549/2551 body: player_id is the chosen friend,
// gift_index the 1-based misc table row and msg the 50-character note
// (ValentineGiveGiftAlertWindow.lua:79-85).
type GiftRequest struct {
	PlayerID  int64  `json:"player_id"`
	GiftIndex int64  `json:"gift_index"`
	Msg       string `json:"msg"`
}

// Claims is the shared claim-ledger write surface.
type Claims interface {
	ClaimChoiceCountsTx(context.Context, tx.Queryer, int64, int64, string) (int64, map[int]int64, error)
	InsertClaimTx(context.Context, tx.Tx, appevents.Claim) (appevents.Claim, bool, error)
	UpdateClaimReplyTx(context.Context, tx.Tx, appevents.Claim, json.RawMessage) error
}

// Catalogue resolves the givable item rows from the caller's pinned content.
type Catalogue interface {
	CheckRewardsTxAtRevision(context.Context, tx.Queryer, string, []events.RewardLine) error
}

// Directory reads the canonical player directory.
type Directory interface {
	ProfileTx(context.Context, tx.Queryer, identity.PlayerID) (playerdirectory.Profile, bool, error)
	ProfilesTx(context.Context, tx.Queryer, []identity.PlayerID) (map[identity.PlayerID]playerdirectory.Profile, error)
	ServerTx(context.Context, tx.Queryer, identity.PlayerID) (identity.LogicalServerID, bool, error)
}

// Ledger reads the bounded per-player gift standings of one occurrence.
type Ledger interface {
	GiftStandingsTx(context.Context, tx.Queryer, int64, string, int) ([]d.Standing, error)
}

// Occurrences reads the running occurrence of one compiled activity.
type Occurrences interface {
	ActiveOccurrenceTx(context.Context, tx.Queryer, int64, int64, time.Time) (*events.Occurrence, error)
}

// Clock reads authoritative time for the one read-only route.
type Clock interface {
	Now(context.Context) (time.Time, error)
}

// SettlementMail delivers the receiver's paired gift item by system mail and
// reserves the receiver's rank-610 mail namespace before the sender's debit.
type SettlementMail interface {
	LockRecipientsTx(context.Context, tx.Tx, []identity.PlayerID) error
	DeliverTx(context.Context, tx.Tx, appi5.SettlementMailRequest) (mail.Record, bool, error)
}

// Child is one gift activity. Mutations is a pointer so composition can attach
// the shared runner after the module list exists.
type Child struct {
	ActivityID  int64
	Claims      Claims
	Costs       appi5.TxMaterialCostDebiter
	Catalogue   Catalogue
	Directory   Directory
	Ledger      Ledger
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

func (c *Child) rankReady() bool {
	return c != nil && c.Ledger != nil && c.Directory != nil && c.Occurrences != nil &&
		c.Clock != nil && c.Reads.DB != nil
}

// CheckCatalogueTx proves the givable items resolve from the pinned revision.
func (c *Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || q == nil || activityID != c.ActivityID || revision == "" || c.Catalogue == nil {
		return appevents.ErrCatalogueMissing
	}
	itemIDs := d.GiftItemIDs(activityID)
	if len(itemIDs) == 0 {
		return appevents.ErrCatalogueMissing
	}
	lines := make([]events.RewardLine, 0, len(itemIDs))
	for _, itemID := range itemIDs {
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

// GiveGift serves MID 2549 or 2551. The client ignores the reply body
// (ValentineGiveGiftAlertWindow.lua:79-90), so the snapshot carries only the
// counts the server persists.
func (c *Child) GiveGift(ctx context.Context, actor identity.ActorContext, request GiftRequest, op operation.Context) (map[string]any, error) {
	if !c.mutationReady() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if err := d.ValidateGiftRequest(c.ActivityID, request.GiftIndex, request.Msg); err != nil {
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
		// I11A_EVENTS_V1 "Not in this contract": cross-server events (P3). The
		// stock friend list can show another region, but this server records the
		// receive credit in its own occurrence only.
		return nil, refused("the gift target is on another logical server")
	}
	itemID, ok := d.GiftItem(c.ActivityID, request.GiftIndex)
	if !ok {
		return nil, appevents.ErrClaimMalformed
	}
	receiverItemID, receiverItemFound := d.ReceiverItem(c.ActivityID, request.GiftIndex)
	// Reserve the recipient's rank-610 mail namespace before the sender's
	// rank-700+ item debit, so a concurrent auction bid on the same recipient
	// cannot take the locks in the opposite order (I7A1 global_order).
	if receiverItemFound && receiverItemID > 0 {
		if err := c.Mail.LockRecipientsTx(ctx, scope.Tx, []identity.PlayerID{target}); err != nil {
			return nil, err
		}
	}
	given, _, err := c.Claims.ClaimChoiceCountsTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, d.GivePeriod)
	if err != nil {
		return nil, err
	}
	senderClaim := appevents.Claim{
		PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: given + 1,
		Period: d.GivePeriod, Choice: int(request.GiftIndex), ClaimedAt: at.UTC(),
		GrantReceipt: businessKey(scope, "give", given+1),
	}
	stored, inserted, err := c.Claims.InsertClaimTx(ctx, scope.Tx, senderClaim)
	if err != nil {
		return nil, err
	}
	if !inserted {
		return nil, refused("the gift is already recorded")
	}
	cost := appi5.MaterialCost{Stacks: []appi5.StackMaterialCost{{ItemID: itemID, Amount: 1}}}
	if _, err := c.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID, cost, scope.GrantOperation); err != nil {
		return nil, err
	}
	receiverClaim := appevents.Claim{
		PlayerID: int64(target), OccurrenceID: scope.Occurrence.ID, Tier: receiveTier(scope, target),
		Period: d.ReceivePeriod, Choice: int(request.GiftIndex), ClaimedAt: at.UTC(),
		GrantReceipt: businessKey(scope, "receive", int64(target)),
	}
	if _, inserted, err := c.Claims.InsertClaimTx(ctx, scope.Tx, receiverClaim); err != nil {
		return nil, err
	} else if !inserted {
		return nil, refused("the receive credit is already recorded")
	}
	if receiverItemFound && receiverItemID > 0 {
		title := "Valentine's Gift"
		if c.ActivityID == d.Activity1153ID {
			title = "White Day Gift"
		}
		mailBody := "You received an event gift!"
		if trimmed := strings.TrimSpace(request.Msg); trimmed != "" {
			mailBody = mailBody + "\n" + trimmed
		}
		if _, _, err := c.Mail.DeliverTx(ctx, scope.Tx, appi5.SettlementMailRequest{
			Recipient:     target,
			SourceKind:    "EVENT_GIFT",
			SourceKey:     businessKey(scope, "mail", int64(target)),
			Title:         title,
			Sender:        "System",
			Body:          mailBody,
			PolicyVersion: d.PolicyID,
			Lines:         []grant.Line{{Kind: grant.StackItem, ItemID: receiverItemID, Amount: 1}},
			At:            at.UTC(),
		}); err != nil {
			return nil, err
		}
	}
	reply := map[string]any{"give_num": given + 1, "target_id": int64(target), "gift_index": request.GiftIndex}
	body, err := json.Marshal(reply)
	if err != nil {
		return nil, err
	}
	stored.PayloadVersion = 1
	if err := c.Claims.UpdateClaimReplyTx(ctx, scope.Tx, stored, body); err != nil {
		return nil, err
	}
	return body, nil
}

// receiveTier derives a positive tier from the operation entropy instead of a
// per-receiver count: concurrent senders can credit the same receiver without
// a receiver player-root lock, so no second-player lock order can deadlock. A
// 63-bit collision with another gift to the same receiver refuses and rolls
// back; it is not treated as a duplicate credit.
func receiveTier(scope appevents.MutationScope, target identity.PlayerID) int64 {
	derived := scope.GrantOperation.Derive("events.wavee11b.receive/v1", uint64(target))
	tier := int64(binary.BigEndian.Uint64(derived[:8]) & uint64(math.MaxInt64))
	if tier == 0 {
		return 1
	}
	return tier
}

// Rank serves MID 2550 or 2552: reply.all_rank_list[1] is the give board and
// [2] the receive board (ValentineGiftRankWindow.lua:90-99,101).
func (c *Child) Rank(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.rankReady() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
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
			give, err := c.Ledger.GiftStandingsTx(ctx, scope.Tx, occurrence.ID, d.GivePeriod, d.RankLimit)
			if err != nil {
				return err
			}
			receive, err := c.Ledger.GiftStandingsTx(ctx, scope.Tx, occurrence.ID, d.ReceivePeriod, d.RankLimit)
			if err != nil {
				return err
			}
			profiles, err := c.profiles(ctx, scope.Tx, give, receive)
			if err != nil {
				return err
			}
			out = map[string]any{"all_rank_list": []any{
				rankEntries(give, profiles, int64(actor.LogicalServerID)),
				rankEntries(receive, profiles, int64(actor.LogicalServerID)),
			}}
			return nil
		})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Child) profiles(ctx context.Context, q tx.Queryer, boards ...[]d.Standing) (map[identity.PlayerID]playerdirectory.Profile, error) {
	seen := make(map[identity.PlayerID]struct{})
	ids := make([]identity.PlayerID, 0)
	for _, board := range boards {
		for _, row := range board {
			playerID := identity.PlayerID(row.PlayerID)
			if _, duplicate := seen[playerID]; duplicate {
				continue
			}
			seen[playerID] = struct{}{}
			ids = append(ids, playerID)
		}
	}
	return c.Directory.ProfilesTx(ctx, q, ids)
}

func rankEntries(rows []d.Standing, profiles map[identity.PlayerID]playerdirectory.Profile, region int64) []any {
	out := make([]any, 0, len(rows))
	for _, row := range rows {
		profile, found := profiles[identity.PlayerID(row.PlayerID)]
		if !found {
			continue
		}
		out = append(out, map[string]any{
			"player_info": map[string]any{
				"player_id":       int64(profile.PlayerID),
				"player_name":     profile.Name,
				"lev":             profile.Level,
				"avatar_id":       profile.AvatarID,
				"avatar_frame_id": profile.AvatarFrameID,
				"conquer_lev":     profile.ConquerLevel,
				"conquer_loop_id": profile.ConquerLoopID,
				"region":          region,
			},
			"num": row.Count,
		})
	}
	return out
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
	return fmt.Sprintf("event:%d:%d:wavee11b-%s:%d:%s", scope.Occurrence.ID, int64(scope.Actor.PlayerID),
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

// Module is one gift activity's EA-17 registration. EXCHANGE is the archetype
// with no tier claim; the stock windows never send MID 231.
func Module(child *Child) appevents.Module {
	return appevents.Module{ActivityID: child.ActivityID, Archetype: events.ArchetypeExchange, Catalogue: child}
}

var _ appevents.CatalogueReadiness = (*Child)(nil)
