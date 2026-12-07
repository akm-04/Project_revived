package wavee14d

import (
	"context"
	"encoding/json"
	"fmt"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	d "gxb.local/backend/v2/internal/domain/events/wavee14d"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/operation"
)

// SendRequest is MID 3053's selection.
type SendRequest struct {
	ToPlayer  int64
	IDs       []int64
	Nums      []int64
	ShowPoint int64
}

// PartySend serves MID 3053: the server recomputes the base and the extra
// sender points and ignores the client's show_point.
func (c *Child) PartySend(ctx context.Context, actor identity.ActorContext, request SendRequest, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if request.ToPlayer <= 0 || request.ToPlayer == int64(actor.PlayerID) {
		return nil, appevents.ErrClaimMalformed
	}
	if err := d.ValidatePartyGifts(request.IDs, request.Nums); err != nil {
		return nil, ruleError(err)
	}
	return c.run(ctx, actor, op, partySendAction, "party_send", mustJSON(request),
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			return c.partySendBody(ctx, scope, request)
		})
}

func (c *Child) partySendBody(ctx context.Context, scope appevents.MutationScope, request SendRequest) (json.RawMessage, error) {
	if err := c.requireRunning(scope); err != nil {
		return nil, err
	}
	recipient := identity.PlayerID(request.ToPlayer)
	profiles, err := c.Directory.ProfilesTx(ctx, scope.Tx, []identity.PlayerID{recipient})
	if err != nil {
		return nil, err
	}
	if _, found := profiles[recipient]; !found {
		return nil, refused("the recipient does not exist")
	}
	base, costs, err := d.PartyGiftBase(request.IDs, request.Nums)
	if err != nil {
		return nil, ruleError(err)
	}
	at := scope.TimedOperation.DecisionAt()
	receivedTotal, today, err := c.partyReceived(ctx, scope.Tx, recipient, scope.Occurrence.ID, at)
	if err != nil {
		return nil, err
	}
	extra := d.PartyExtraSenderPoints(today, base)
	sender, senderStored, err := c.loadParty(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return nil, err
	}
	material := appi5.MaterialCost{Stacks: make([]appi5.StackMaterialCost, 0, len(costs))}
	for _, cost := range costs {
		material.Stacks = append(material.Stacks, appi5.StackMaterialCost{ItemID: cost.ItemID, Amount: cost.Amount})
	}
	if _, err := c.Costs.DebitMaterialCostTx(ctx, scope.Tx, scope.Actor.PlayerID, material, scope.GrantOperation); err != nil {
		return nil, err
	}
	sender.SendPoint += base + extra
	if err := c.saveBody(ctx, scope, scope.Actor.PlayerID, 1, d.PartyPeriod, "party_state", senderStored, sender.Normalize()); err != nil {
		return nil, err
	}
	if _, _, err := c.Claims.InsertClaimTx(ctx, scope.Tx, appevents.Claim{
		PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: sender.SendPoint,
		Period: d.PartySendPeriod, Choice: 1, ClaimedAt: at.UTC(),
		GrantReceipt: fmt.Sprintf("event:1232:%d:%d:send:%d", scope.Occurrence.ID, int64(scope.Actor.PlayerID), sender.SendPoint),
		AwardBody:    json.RawMessage(`{}`), PayloadVersion: 1,
	}); err != nil {
		return nil, err
	}
	items := make([]int64, 0, len(request.IDs))
	for _, id := range request.IDs {
		gift, _ := d.PartyGiftOf(id)
		items = append(items, gift.ItemID)
	}
	entry := partyLogEntry{
		FromPlayer: int64(scope.Actor.PlayerID), Items: items, Nums: append([]int64(nil), request.Nums...),
		SendPoint: base + extra, ReceivePoint: receivedTotal + base, Base: base, Time: at.Unix(),
	}
	logBody, err := json.Marshal(entry)
	if err != nil {
		return nil, err
	}
	// shortcut: the log tier is a per-operation random positive id; a 63-bit
	// collision on the same recipient is negligible until a rebuild adds a
	// recipient log counter.
	logTier := int64(drawValue(scope.GrantOperation, "events.wavee14d.party.log/v1", 0) & 0x7fffffffffffffff)
	if logTier == 0 {
		logTier = 1
	}
	if _, _, err := c.Claims.InsertClaimTx(ctx, scope.Tx, appevents.Claim{
		PlayerID: int64(recipient), OccurrenceID: scope.Occurrence.ID, Tier: logTier,
		Period: d.PartyLogPeriod, Choice: 1, ClaimedAt: at.UTC(),
		GrantReceipt: fmt.Sprintf("event:1232:%d:%d:party_log:%d", scope.Occurrence.ID, int64(recipient), logTier),
		AwardBody:    logBody, PayloadVersion: 1,
	}); err != nil {
		return nil, err
	}
	return json.RawMessage(`{}`), nil
}

// PartyAward serves MID 3054: one both-threshold party award.
func (c *Child) PartyAward(ctx context.Context, actor identity.ActorContext, awardID int64, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if _, found := d.PartyAwardOf(awardID); !found {
		return nil, appevents.ErrClaimMalformed
	}
	return c.run(ctx, actor, op, partyAwardAction, "party_award", mustJSON(map[string]int64{"award_id": awardID}),
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			return c.partyAwardBody(ctx, scope, awardID)
		})
}

func (c *Child) partyAwardBody(ctx context.Context, scope appevents.MutationScope, awardID int64) (json.RawMessage, error) {
	if err := c.requireRunning(scope); err != nil {
		return nil, err
	}
	send, receive, err := c.partyPoints(ctx, scope)
	if err != nil {
		return nil, err
	}
	award, _ := d.PartyAwardOf(awardID)
	if !d.PartyAwardUnlocked(award, send, receive) {
		return nil, refused("the award is not unlocked")
	}
	claim, err := c.Claims.ClaimTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, awardID, d.PartyAwardPeriod)
	if err != nil {
		return nil, err
	}
	if claim != nil {
		return nil, refused("the award is already claimed")
	}
	granted, err := c.grantPartyAward(ctx, scope, award)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"awards": granted})
}

// PartyAllAward serves MID 3072: every unlocked unclaimed party award.
func (c *Child) PartyAllAward(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	return c.run(ctx, actor, op, partyAllAwardAction, "party_all_award", mustJSON(map[string]any{}),
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			return c.partyAllAwardBody(ctx, scope)
		})
}

func (c *Child) partyAllAwardBody(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
	if err := c.requireRunning(scope); err != nil {
		return nil, err
	}
	send, receive, err := c.partyPoints(ctx, scope)
	if err != nil {
		return nil, err
	}
	awards := make([]map[string]any, 0, 8)
	for _, award := range d.PartyAwards {
		claim, err := c.Claims.ClaimTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, award.ID, d.PartyAwardPeriod)
		if err != nil {
			return nil, err
		}
		if claim != nil || !d.PartyAwardUnlocked(award, send, receive) {
			continue
		}
		granted, err := c.grantPartyAward(ctx, scope, award)
		if err != nil {
			return nil, err
		}
		awards = append(awards, granted...)
	}
	return json.Marshal(map[string]any{"awards": awards})
}

func (c *Child) partyPoints(ctx context.Context, scope appevents.MutationScope) (int64, int64, error) {
	sender, _, err := c.loadParty(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return 0, 0, err
	}
	total, _, err := c.partyReceived(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID, scope.TimedOperation.DecisionAt())
	if err != nil {
		return 0, 0, err
	}
	return sender.SendPoint, total, nil
}

func (c *Child) grantPartyAward(ctx context.Context, scope appevents.MutationScope, award d.PartyAward) ([]map[string]any, error) {
	lines, ok := d.GiftLines(award.GiftID)
	if !ok {
		return nil, appevents.ErrUnavailable
	}
	granted, err := c.grantLines(ctx, scope, "party_award", award.ID, lines)
	if err != nil {
		return nil, err
	}
	if _, _, err := c.Claims.InsertClaimTx(ctx, scope.Tx, appevents.Claim{
		PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: award.ID,
		Period: d.PartyAwardPeriod, Choice: 1, ClaimedAt: scope.TimedOperation.DecisionAt().UTC(),
		GrantReceipt: fmt.Sprintf("event:1232:%d:%d:party_award:%d", scope.Occurrence.ID, int64(scope.Actor.PlayerID), award.ID),
		AwardBody:    json.RawMessage(`{}`), PayloadVersion: 1,
	}); err != nil {
		return nil, err
	}
	return granted, nil
}

// PartyCollectionAward serves MID 3077: the full eight-item set unlocks one
// gift.
func (c *Child) PartyCollectionAward(ctx context.Context, actor identity.ActorContext, op operation.Context) (map[string]any, error) {
	if !c.ready() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	return c.run(ctx, actor, op, partyCollectionAction, "party_collection", mustJSON(map[string]any{}),
		func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
			return c.partyCollectionBody(ctx, scope)
		})
}

func (c *Child) partyCollectionBody(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
	if err := c.requireRunning(scope); err != nil {
		return nil, err
	}
	party, stored, err := c.loadParty(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence.ID)
	if err != nil {
		return nil, err
	}
	if party.CollectionAwarded {
		return nil, refused("the collection award is already claimed")
	}
	stacks, err := c.Inventory.ListStacksTx(ctx, scope.Tx, scope.Actor.PlayerID)
	if err != nil {
		return nil, err
	}
	owned := make(map[int64]bool, len(stacks))
	for _, stack := range stacks {
		if stack.Quantity > 0 {
			owned[stack.ItemID] = true
		}
	}
	for _, itemID := range d.PartyGiftItems() {
		if !owned[itemID] {
			return nil, refused("the gift collection is incomplete")
		}
	}
	lines, ok := d.GiftLines(d.PartyCollectionGiftID)
	if !ok {
		return nil, appevents.ErrUnavailable
	}
	granted, err := c.grantLines(ctx, scope, "party_collection", 1, lines)
	if err != nil {
		return nil, err
	}
	party.CollectionAwarded = true
	if err := c.saveBody(ctx, scope, scope.Actor.PlayerID, 1, d.PartyPeriod, "party_state", stored, party.Normalize()); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"awards": granted})
}
