// Package wavee11g applies the Wave E11G packet activities on the shared event
// foundation: 1036 New Year Red Envelope (MIDs 235-238 and 1795) and 1051
// Sakura Lucky Packet (MIDs 249-252). Every mutation runs through the shared
// MutationRunner, so the operation receipt, the exact definition revision and
// the pinned catalogue answer a replay before any rule runs. Packets, grabs
// and logs are claim rows; the sendable stock is an occurrence-scoped event
// fact. The package adds no table of its own.
package wavee11g

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/playerdirectory"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee11g"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/payload"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	sendAction = "send-packet"
	grabAction = "grab-packet"
	sendSchema = "gxb.events.wavee11g.send.v1"
	grabSchema = "gxb.events.wavee11g.grab.v1"

	// ReadDetails, ReadLog and ReadRank select the read surface.
	ReadDetails = "details"
	ReadLog     = "log"
	ReadRank    = "rank"

	packetSend int64 = 1
	packetDone int64 = 2

	packetTable = "player_event_claims"
)

// SendRequest is the stock send body. 1036 carries a number of envelopes
// (SendEnvelopeWindow.lua:38-46); 1051 sends exactly one
// (SendPacketWindow.lua:44-48).
type SendRequest struct {
	Tier    int64
	Number  int64
	Content string
}

// ReadRequest selects one read surface: the info list, the grab log or the
// 1795 board.
type ReadRequest struct {
	Kind     string
	PacketID int64
}

// Claims reads and writes the shared claim ledger of one occurrence.
type Claims interface {
	ClaimTx(context.Context, tx.Queryer, int64, int64, int64, string) (*appevents.Claim, error)
	InsertClaimTx(context.Context, tx.Tx, appevents.Claim) (appevents.Claim, bool, error)
	RecentOccurrencePeriodClaimsWithBodyTx(context.Context, tx.Queryer, int64, string, int) ([]appevents.Claim, error)
	PacketGrabRowsTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error)
	PlayerPeriodClaimCountsTx(context.Context, tx.Queryer, int64, int64, string, int) (map[int64]int64, error)
	PlayerPacketLastOrdinalsTx(context.Context, tx.Queryer, int64, int64, string) (map[int]int64, error)
	CountPlayerPeriodClaimsBetweenTx(context.Context, tx.Queryer, int64, int64, string, time.Time, time.Time) (int64, error)
	PacketStandingsTx(context.Context, tx.Queryer, int64, string, int) ([]d.Standing, error)
	PlayerPacketStandingTx(context.Context, tx.Queryer, int64, int64, string) (d.Standing, bool, error)
}

// Facts reads the occurrence-scoped stock ledger and appends the send debit.
type Facts interface {
	SumFactDeltaTx(context.Context, tx.Queryer, identity.PlayerID, string, time.Time, time.Time) (int64, error)
	InsertPlayerFactTx(context.Context, tx.Tx, appevents.PlayerFactRow) (bool, error)
}

// Directory reads the canonical player profiles the wires render.
type Directory interface {
	ProfilesTx(context.Context, tx.Queryer, []identity.PlayerID) (map[identity.PlayerID]playerdirectory.Profile, error)
}

// Charges reads the player's qualifying paid diamonds per distinct charge row
// value over one occurrence window. Each separate row is decomposed on its own,
// so no positive stock fact is written for recharge. Nil keeps a fixture that
// seeds its own stock working.
type Charges interface {
	PlayerChargeTiersTx(context.Context, tx.Queryer, identity.PlayerID, time.Time, time.Time) (map[int64]int64, error)
}

// Occurrences reads the running occurrence of one compiled activity.
type Occurrences interface {
	ActiveOccurrenceTx(context.Context, tx.Queryer, int64, int64, time.Time) (*events.Occurrence, error)
}

// Clock reads authoritative time for the read routes.
type Clock interface {
	Now(context.Context) (time.Time, error)
}

// Child is one packet activity. Mutations is a pointer so composition can
// attach the shared runner after the module list exists.
type Child struct {
	ActivityID   int64
	Claims       Claims
	Facts        Facts
	Directory    Directory
	Occurrences  Occurrences
	Charges      Charges
	Clock        Clock
	Entitlements appevents.Entitlements
	Reads        tx.Runner
	Mutations    *appevents.MutationRunner
}

func (c *Child) mutationReady() bool {
	return c != nil && c.Claims != nil && c.Facts != nil && c.Directory != nil &&
		c.Entitlements.Grant.Grants != nil && c.Mutations != nil
}

func (c *Child) readReady() bool {
	return c != nil && c.Claims != nil && c.Directory != nil && c.Occurrences != nil &&
		c.Clock != nil && c.Reads.DB != nil
}

// CheckCatalogueTx proves the pinned revision exists for this activity. The
// packets grant only crystal, which needs no gift row, so there is nothing to
// expand; the gate still refuses a missing revision.
func (c *Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || q == nil || activityID != c.ActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	return nil
}

// Send serves MID 235 or 249. The reply is {packet_id}; a send never pays a
// reward, so no awards array is emitted.
func (c *Child) Send(ctx context.Context, actor identity.ActorContext, request SendRequest, op operation.Context) (map[string]any, error) {
	if !c.mutationReady() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if _, err := d.ValidateSend(c.ActivityID, request.Tier, request.Number); err != nil {
		return nil, ruleError(err)
	}
	if err := d.ValidateContent(request.Content); err != nil {
		return nil, ruleError(err)
	}
	parameters, err := json.Marshal(map[string]any{"id": request.Tier, "num": request.Number, "content": request.Content})
	if err != nil {
		return nil, err
	}
	return c.run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: sendAction, Parameters: parameters,
		ResultSchema: sendSchema, PolicyVersion: d.PolicyID,
	}, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.sendBody(ctx, scope, request)
	})
}

func (c *Child) sendBody(ctx context.Context, scope appevents.MutationScope, request SendRequest) (json.RawMessage, error) {
	at := scope.TimedOperation.DecisionAt()
	if !scope.Occurrence.Active(at) || scope.Occurrence.ActivityID != c.ActivityID {
		return nil, refused("the activity is not running")
	}
	tier, err := d.ValidateSend(c.ActivityID, request.Tier, request.Number)
	if err != nil {
		return nil, ruleError(err)
	}
	if err := d.ValidateContent(request.Content); err != nil {
		return nil, ruleError(err)
	}
	stock, err := c.stock(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence, tier.ID, at)
	if err != nil {
		return nil, err
	}
	if stock < request.Number {
		return nil, refused("there are not enough packets left to send")
	}
	if c.ActivityID == d.ActivitySakuraPacketID {
		sent, err := c.Claims.PlayerPacketLastOrdinalsTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, d.PacketPeriod)
		if err != nil {
			return nil, err
		}
		if sent[int(tier.ID)] > 0 {
			return nil, refused("this packet tier was already sent")
		}
	}
	var awards []map[string]any
	// 1036 pays reward_sticker of the sticker item for every envelope sent
	// (activity_redpackets.lua:8-49; RED_ENVELOPE_RULE_TEXT notice 3). The
	// grant closes its own locks before the first stock or claim write.
	if c.ActivityID == d.ActivityRedEnvelopeID && tier.RewardSticker > 0 {
		lines := []events.RewardLine{{Kind: events.RewardKindItem, ItemID: d.StickerItemID, Amount: tier.RewardSticker * request.Number}}
		businessKey := fmt.Sprintf("events:e11g:%d:%d:send:%d:%s", scope.Occurrence.ID, int64(scope.Actor.PlayerID), tier.ID, scope.TimedOperation.Operation().ID.String())
		awards, err = c.Entitlements.Grant.GrantLines(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence, lines, scope.ContentRevision, businessKey)
		if err != nil {
			return nil, err
		}
	}
	debit := appevents.PlayerFactRow{
		PlayerID: scope.Actor.PlayerID,
		FactKey:  fmt.Sprintf("events.wavee11g:%d:%d:debit:%d:%s", scope.Occurrence.ID, c.ActivityID, tier.ID, scope.TimedOperation.Operation().ID.String()),
		Kind:     d.StockKind(c.ActivityID, tier.ID), SourceDomain: "events",
		SourceBusinessKey: fmt.Sprintf("wavee11g-send:%d:%s", scope.Occurrence.ID, scope.TimedOperation.Operation().ID.String()),
		Delta:             -request.Number, OccurredAt: at.UTC(),
	}
	inserted, err := c.Facts.InsertPlayerFactTx(ctx, scope.Tx, debit)
	if err != nil {
		return nil, err
	}
	if !inserted {
		return nil, refused("the packet send is already recorded")
	}
	counts, err := c.Claims.PlayerPeriodClaimCountsTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, d.PacketPeriod, 64)
	if err != nil {
		return nil, err
	}
	ordinal := sumCounts(counts) + 1
	packetID := d.PacketID(int64(scope.Actor.PlayerID), ordinal)
	if packetID == 0 {
		return nil, refused("the sender has no packet ids left in this occurrence")
	}
	body, version, err := payload.Encode(packetBody{
		Tier: tier.ID, Number: request.Number, TotalMoney: d.PacketMoney(tier, request.Number),
		Slots: d.PacketSlots(tier, request.Number), Min: tier.MinPerGrab,
		Content: request.Content, SenderPlayerID: int64(scope.Actor.PlayerID),
	})
	if err != nil {
		return nil, err
	}
	if _, inserted, err := c.Claims.InsertClaimTx(ctx, scope.Tx, appevents.Claim{
		PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: ordinal,
		Period: d.PacketPeriod, Choice: int(tier.ID), ClaimedAt: at.UTC(),
		GrantReceipt: claimReceipt(scope.Occurrence.ID, int64(scope.Actor.PlayerID), d.PacketPeriod, ordinal),
		AwardBody:    body, PayloadVersion: version,
	}); err != nil {
		return nil, err
	} else if !inserted {
		return nil, refused("the packet send is already recorded")
	}
	reply := map[string]any{"packet_id": packetID}
	if awards != nil {
		reply["awards"] = awards
	}
	return json.Marshal(reply)
}

// Grab serves MID 236 or 250. An already-grabbed, exhausted or expired packet
// answers 200 with packet_info and no award, because the stock window only
// reads the reply on OK (RedEnvelopeWindow.lua:169-222, LuckyPacketWindow.lua:127-172).
func (c *Child) Grab(ctx context.Context, actor identity.ActorContext, packetID int64, op operation.Context) (map[string]any, error) {
	if !c.mutationReady() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	if _, _, ok := d.SplitPacketID(packetID); !ok {
		return nil, appevents.ErrClaimMalformed
	}
	parameters, err := json.Marshal(map[string]int64{"packet_id": packetID})
	if err != nil {
		return nil, err
	}
	return c.run(ctx, actor, op, appevents.MutationRequest{
		ActivityID: c.ActivityID, Action: grabAction, Parameters: parameters,
		ResultSchema: grabSchema, PolicyVersion: d.PolicyID,
	}, func(ctx context.Context, scope appevents.MutationScope) (json.RawMessage, error) {
		return c.grabBody(ctx, scope, packetID)
	})
}

func (c *Child) grabBody(ctx context.Context, scope appevents.MutationScope, packetID int64) (json.RawMessage, error) {
	at := scope.TimedOperation.DecisionAt()
	// A live, unexpired packet stays grabbable after the occurrence ends: the
	// stock windows open an envelope until its age passes two hours
	// (RedEnvelopeWindow.lua:141-142, LuckyPacketWindow.lua:129). Sends stay
	// RUNNING-only.
	if scope.Occurrence.ActivityID != c.ActivityID {
		return nil, refused("the activity is not running")
	}
	senderID, ordinal, ok := d.SplitPacketID(packetID)
	if !ok {
		return nil, appevents.ErrClaimMalformed
	}
	packet, err := c.Claims.ClaimTx(ctx, scope.Tx, senderID, scope.Occurrence.ID, ordinal, d.PacketPeriod)
	if err != nil {
		return nil, err
	}
	if packet == nil {
		return nil, refused("the packet is not in this occurrence")
	}
	var body packetBody
	if err := payload.Decode(packetTable, packet.PayloadVersion, packet.AwardBody, &body); err != nil {
		return nil, err
	}
	tier, known := d.TierOf(body.Tier)
	if !known {
		return nil, appevents.ErrUnavailable
	}
	views, err := c.loadPackets(ctx, scope.Tx, []appevents.Claim{*packet}, at)
	if err != nil {
		return nil, err
	}
	if len(views) != 1 {
		return nil, appevents.ErrUnavailable
	}
	view := views[0]
	info := view.object
	limited, err := c.dailyLimitReached(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence, at)
	if err != nil {
		return nil, err
	}
	if d.PacketExpired(packet.ClaimedAt, at) || grabbedBy(view.grabs, int64(scope.Actor.PlayerID)) ||
		int64(len(view.grabs)) >= body.Slots || limited {
		return marshalNoAward(c.ActivityID, info), nil
	}
	grabOrdinal := int64(len(view.grabs)) + 1
	share, ok := d.GrabShare(body.TotalMoney, body.Slots, grabOrdinal)
	if !ok || share < tier.MinPerGrab {
		return nil, appevents.ErrUnavailable
	}
	grabBody, version, err := payload.Encode(grabBody{
		PacketID: packetID, Tier: body.Tier, GrabMoney: share, GrabOrdinal: grabOrdinal,
		SenderPlayerID: body.SenderPlayerID,
	})
	if err != nil {
		return nil, err
	}
	if _, inserted, err := c.Claims.InsertClaimTx(ctx, scope.Tx, appevents.Claim{
		PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: packetID,
		Period: d.GrabPeriod, Choice: int(body.Tier), ClaimedAt: at.UTC(),
		GrantReceipt: claimReceipt(scope.Occurrence.ID, int64(scope.Actor.PlayerID), d.GrabPeriod, grabOrdinal),
		AwardBody:    grabBody, PayloadVersion: version,
	}); err != nil {
		return nil, err
	} else if !inserted {
		return marshalNoAward(c.ActivityID, info), nil
	}
	lines := []events.RewardLine{{Kind: events.RewardKindCurrency, ResourceKey: d.RewardResourceCrystal, Amount: share}}
	if c.ActivityID == d.ActivityRedEnvelopeID {
		sticker, err := c.grabSticker(ctx, scope, at)
		if err != nil {
			return nil, err
		}
		if sticker {
			lines = append(lines, events.RewardLine{Kind: events.RewardKindItem, ItemID: d.StickerItemID, Amount: 1})
		}
	}
	businessKey := fmt.Sprintf("events:e11g:%d:%d:grab:%d:%d", scope.Occurrence.ID, int64(scope.Actor.PlayerID), packetID, grabOrdinal)
	awards, err := c.Entitlements.Grant.GrantLines(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence, lines, scope.ContentRevision, businessKey)
	if err != nil {
		return nil, err
	}
	refreshed, err := c.loadPackets(ctx, scope.Tx, []appevents.Claim{*packet}, at)
	if err != nil {
		return nil, err
	}
	reply := map[string]any{
		"award_money": share, "awards": awards,
		"packet_info": refreshed[0].object,
	}
	return json.Marshal(reply)
}

// Read serves the read-only MIDs: 237/251 info, 238/252 log and 1795 rank. It
// opens one repeatable-read read-only transaction.
func (c *Child) Read(ctx context.Context, actor identity.ActorContext, request ReadRequest, op operation.Context) (map[string]any, error) {
	if !c.readReady() || !actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() {
		return nil, appevents.ErrUnavailable
	}
	at, err := c.Clock.Now(ctx)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	_, err = c.Reads.Run(ctx, op, appi5.DefaultProfile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, tx.RetryPolicy{MaxAttempts: 1}, nil, func(ctx context.Context, scope tx.Scope) error {
		occurrence, err := c.Occurrences.ActiveOccurrenceTx(ctx, scope.Tx, int64(actor.LogicalServerID), c.ActivityID, at)
		if err != nil {
			return err
		}
		if occurrence == nil {
			return refused("the activity is not running")
		}
		switch request.Kind {
		case ReadDetails:
			out, err = c.detailsTx(ctx, scope.Tx, actor, *occurrence, at)
		case ReadLog:
			out, err = c.logTx(ctx, scope.Tx, actor, *occurrence, request.PacketID, at)
		case ReadRank:
			out, err = c.rankTx(ctx, scope.Tx, actor, *occurrence)
		default:
			return appevents.ErrClaimMalformed
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

func (c *Child) detailsTx(ctx context.Context, q tx.Queryer, actor identity.ActorContext, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	claims, err := c.Claims.RecentOccurrencePeriodClaimsWithBodyTx(ctx, q, occurrence.ID, d.PacketPeriod, d.ListLimit)
	if err != nil {
		return nil, err
	}
	views, err := c.loadPackets(ctx, q, claims, at)
	if err != nil {
		return nil, err
	}
	objects := make([]any, 0, len(views))
	for _, view := range views {
		objects = append(objects, view.object)
	}
	last, err := c.Claims.PlayerPacketLastOrdinalsTx(ctx, q, int64(actor.PlayerID), occurrence.ID, d.PacketPeriod)
	if err != nil {
		return nil, err
	}
	selfInfo, lastPackets, err := c.selfState(ctx, q, actor.PlayerID, occurrence, at, last)
	if err != nil {
		return nil, err
	}
	reply := map[string]any{"self_info": selfInfo, "red_packets": objects, "last_packets": lastPackets}
	if c.ActivityID != d.ActivityRedEnvelopeID {
		return reply, nil
	}
	grabbed, err := c.grabbedToday(ctx, q, actor.PlayerID, occurrence, at)
	if err != nil {
		return nil, err
	}
	reply["grab_times"] = d.RemainingGrabs(grabbed)
	return reply, nil
}

func (c *Child) logTx(ctx context.Context, q tx.Queryer, actor identity.ActorContext, occurrence events.Occurrence, packetID int64, at time.Time) (map[string]any, error) {
	if packetID <= 0 {
		return nil, appevents.ErrClaimMalformed
	}
	senderID, ordinal, ok := d.SplitPacketID(packetID)
	if !ok {
		return nil, appevents.ErrClaimMalformed
	}
	packet, err := c.Claims.ClaimTx(ctx, q, senderID, occurrence.ID, ordinal, d.PacketPeriod)
	if err != nil {
		return nil, err
	}
	if packet == nil {
		return nil, refused("the packet is not in this occurrence")
	}
	var body packetBody
	if err := payload.Decode(packetTable, packet.PayloadVersion, packet.AwardBody, &body); err != nil {
		return nil, err
	}
	grabs, err := c.Claims.PacketGrabRowsTx(ctx, q, occurrence.ID, packetID, d.MaxGrabsPerPacket)
	if err != nil {
		return nil, err
	}
	profiles, err := c.Directory.ProfilesTx(ctx, q, grabPlayerIDs(grabs))
	if err != nil {
		return nil, err
	}
	logList := make([]any, 0, len(grabs))
	for _, grab := range grabs {
		var grabBody grabBody
		if err := payload.Decode(packetTable, grab.PayloadVersion, grab.AwardBody, &grabBody); err != nil {
			return nil, err
		}
		profile := profiles[identity.PlayerID(grab.PlayerID)]
		logList = append(logList, map[string]any{
			"grab_money": grabBody.GrabMoney, "player_id": grab.PlayerID, "player_name": profile.Name,
			"avatar_id": profile.AvatarID, "avatar_frame_id": profile.AvatarFrameID,
			"conquer_lev": profile.ConquerLevel, "conquer_loop_id": profile.ConquerLoopID,
		})
	}
	reply := map[string]any{"log_list": logList}
	if c.ActivityID == d.ActivityRedEnvelopeID {
		reply["num"] = body.Number
	}
	return reply, nil
}

func (c *Child) rankTx(ctx context.Context, q tx.Queryer, actor identity.ActorContext, occurrence events.Occurrence) (map[string]any, error) {
	standings, err := c.Claims.PacketStandingsTx(ctx, q, occurrence.ID, d.PacketPeriod, d.RankLimit)
	if err != nil {
		return nil, err
	}
	ids := make([]identity.PlayerID, 0, len(standings)+1)
	for _, row := range standings {
		ids = append(ids, identity.PlayerID(row.PlayerID))
	}
	ids = append(ids, actor.PlayerID)
	profiles, err := c.Directory.ProfilesTx(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	rows := make([]any, 0, len(standings))
	for _, row := range standings {
		profile, found := profiles[identity.PlayerID(row.PlayerID)]
		if !found {
			continue
		}
		rows = append(rows, map[string]any{
			"player_id": row.PlayerID, "player_name": profile.Name, "lev": profile.Level,
			"avatar_id": profile.AvatarID, "avatar_frame_id": profile.AvatarFrameID,
			"conquer_lev": profile.ConquerLevel, "conquer_loop_id": profile.ConquerLoopID,
			"point": row.Score,
		})
	}
	myRank := map[string]any{"rank": int64(0), "score": int64(0)}
	if mine, found, err := c.Claims.PlayerPacketStandingTx(ctx, q, occurrence.ID, int64(actor.PlayerID), d.PacketPeriod); err != nil {
		return nil, err
	} else if found {
		myRank = map[string]any{"rank": mine.Rank, "score": mine.Score}
	}
	return map[string]any{"rank_list": rows, "my_rank": myRank}, nil
}

type packetBody struct {
	Tier           int64  `json:"tier"`
	Number         int64  `json:"num"`
	TotalMoney     int64  `json:"total_money"`
	Slots          int64  `json:"slots"`
	Min            int64  `json:"min"`
	Content        string `json:"content"`
	SenderPlayerID int64  `json:"sender_player_id"`
}

type grabBody struct {
	PacketID       int64 `json:"packet_id"`
	Tier           int64 `json:"tier"`
	GrabMoney      int64 `json:"grab_money"`
	GrabOrdinal    int64 `json:"grab_ordinal"`
	SenderPlayerID int64 `json:"sender_player_id"`
}

type packetView struct {
	claim  appevents.Claim
	body   packetBody
	grabs  []appevents.Claim
	object map[string]any
}

func (c *Child) loadPackets(ctx context.Context, q tx.Queryer, claims []appevents.Claim, at time.Time) ([]packetView, error) {
	views := make([]packetView, 0, len(claims))
	seen := make(map[identity.PlayerID]struct{})
	for _, claim := range claims {
		if len(claim.AwardBody) == 0 {
			continue
		}
		var body packetBody
		if err := payload.Decode(packetTable, claim.PayloadVersion, claim.AwardBody, &body); err != nil {
			return nil, err
		}
		packetID := d.PacketID(claim.PlayerID, claim.Tier)
		grabs, err := c.Claims.PacketGrabRowsTx(ctx, q, claim.OccurrenceID, packetID, d.MaxGrabsPerPacket)
		if err != nil {
			return nil, err
		}
		senderID := body.SenderPlayerID
		if senderID <= 0 {
			senderID = claim.PlayerID
		}
		body.SenderPlayerID = senderID
		views = append(views, packetView{claim: claim, body: body, grabs: grabs})
		seen[identity.PlayerID(senderID)] = struct{}{}
		for _, grab := range grabs {
			seen[identity.PlayerID(grab.PlayerID)] = struct{}{}
		}
	}
	ids := make([]identity.PlayerID, 0, len(seen))
	for id := range seen {
		ids = append(ids, id)
	}
	profiles, err := c.Directory.ProfilesTx(ctx, q, ids)
	if err != nil {
		return nil, err
	}
	for index := range views {
		views[index].object = c.packetObject(views[index], profiles, at)
	}
	return views, nil
}

func (c *Child) packetObject(view packetView, profiles map[identity.PlayerID]playerdirectory.Profile, at time.Time) map[string]any {
	sender := profiles[identity.PlayerID(view.body.SenderPlayerID)]
	grabPlayers := make([]any, 0, len(view.grabs))
	luckyID := int64(0)
	luckyMoney := int64(-1)
	for _, grab := range view.grabs {
		grabPlayers = append(grabPlayers, grab.PlayerID)
		var body grabBody
		if len(grab.AwardBody) == 0 || payload.Decode(packetTable, grab.PayloadVersion, grab.AwardBody, &body) != nil {
			continue
		}
		if body.GrabMoney > luckyMoney {
			luckyMoney = body.GrabMoney
			luckyID = grab.PlayerID
		}
	}
	kind := packetSend
	if d.PacketFinished(view.claim.ClaimedAt, at, int64(len(view.grabs)), view.body.Slots) {
		kind = packetDone
	}
	luckyName := ""
	if luckyID > 0 {
		luckyName = profiles[identity.PlayerID(luckyID)].Name
	}
	return map[string]any{
		"type": kind, "packet_id": d.PacketID(view.claim.PlayerID, view.claim.Tier), "id": view.body.Tier,
		"player_id": view.body.SenderPlayerID, "player_name": sender.Name,
		"avatar_id": sender.AvatarID, "avatar_frame_id": sender.AvatarFrameID,
		"conquer_lev": sender.ConquerLevel, "conquer_loop_id": sender.ConquerLoopID,
		"content": view.body.Content, "grab_players": grabPlayers,
		"time": view.claim.ClaimedAt.Unix(), "offset_time": offsetSeconds(view.claim.ClaimedAt, at),
		"lucky_player": luckyName,
	}
}

func (c *Child) selfState(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time, last map[int]int64) ([]any, []any, error) {
	selfInfo := make([]any, d.TierCount)
	lastPackets := make([]any, d.TierCount)
	for index, tier := range d.Tiers {
		stock, err := c.stock(ctx, q, playerID, occurrence, tier.ID, at)
		if err != nil {
			return nil, nil, err
		}
		if c.ActivityID == d.ActivityRedEnvelopeID {
			selfInfo[index] = d.RedPacketSelfState(stock)
		} else {
			selfInfo[index] = d.SakuraSelfState(stock, last[int(tier.ID)] > 0)
		}
		if ordinal := last[int(tier.ID)]; ordinal > 0 {
			lastPackets[index] = d.PacketID(int64(playerID), ordinal)
		} else {
			lastPackets[index] = int64(0)
		}
	}
	return selfInfo, lastPackets, nil
}

// stock sums the [occurrence start, decision time) window only: a charge
// appended after the decision instant never counts for an earlier send.
func (c *Child) stock(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, tier int64, at time.Time) (int64, error) {
	from := occurrence.StartsAt.UTC()
	to := at.UTC()
	if !to.After(from) {
		return 0, nil
	}
	stock, err := c.Facts.SumFactDeltaTx(ctx, q, playerID, d.StockKind(c.ActivityID, tier), from, to)
	if err != nil {
		return 0, err
	}
	if c.Charges != nil {
		chargeTo := to
		if occurrence.EndsAt != nil && occurrence.EndsAt.Before(chargeTo) {
			chargeTo = occurrence.EndsAt.UTC()
		}
		if chargeTo.After(from) {
			tiers, err := c.Charges.PlayerChargeTiersTx(ctx, q, playerID, from, chargeTo)
			if err != nil {
				return 0, err
			}
			stock += d.RechargePacketTiers(tiers)[tier]
		}
	}
	if stock < 0 {
		return 0, nil
	}
	return stock, nil
}

func (c *Child) dailyLimitReached(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (bool, error) {
	if c.ActivityID != d.ActivityRedEnvelopeID {
		return false, nil
	}
	grabbed, err := c.grabbedToday(ctx, q, playerID, occurrence, at)
	if err != nil {
		return false, err
	}
	return grabbed >= d.DailyGrabLimit, nil
}

func (c *Child) grabbedToday(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (int64, error) {
	day := modes.Day(at)
	return c.Claims.CountPlayerPeriodClaimsBetweenTx(ctx, q, int64(playerID), occurrence.ID, d.GrabPeriod,
		modes.DayBegins(day), modes.DayBegins(day+1))
}

// grabSticker applies misc.lua activity_redpacket_sticker_rate: one roll per
// grab, capped at activity_redpacket_sticker_limit a day. The cap is a separate
// daily limit, so it never consumes the redpackets_get_limit grab allowance.
func (c *Child) grabSticker(ctx context.Context, scope appevents.MutationScope, at time.Time) (bool, error) {
	day := modes.Day(at)
	granted, err := c.Claims.CountPlayerPeriodClaimsBetweenTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, d.StickerPeriod,
		modes.DayBegins(day), modes.DayBegins(day+1))
	if err != nil {
		return false, err
	}
	if granted >= d.StickerGrabDailyLimit {
		return false, nil
	}
	derived := scope.GrantOperation.Derive("events.wavee11g.sticker/v1", 0)
	if !d.StickerRoll(binary.BigEndian.Uint64(derived[:8])) {
		return false, nil
	}
	claim := appevents.Claim{
		PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: granted + 1,
		Period: d.StickerPeriod, Choice: 1, ClaimedAt: at.UTC(),
		GrantReceipt: fmt.Sprintf("events:e11g:%d:%d:sticker:%d", scope.Occurrence.ID, int64(scope.Actor.PlayerID), granted+1),
	}
	if _, inserted, err := c.Claims.InsertClaimTx(ctx, scope.Tx, claim); err != nil {
		return false, err
	} else if !inserted {
		return false, refused("the sticker reward is already recorded")
	}
	return true, nil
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

func marshalNoAward(activityID int64, info map[string]any) json.RawMessage {
	body := map[string]any{"packet_info": info}
	if activityID == d.ActivityRedEnvelopeID {
		body["awards"] = []map[string]any{}
	}
	raw, _ := json.Marshal(body)
	return raw
}

func grabbedBy(grabs []appevents.Claim, playerID int64) bool {
	for _, grab := range grabs {
		if grab.PlayerID == playerID {
			return true
		}
	}
	return false
}

func grabPlayerIDs(grabs []appevents.Claim) []identity.PlayerID {
	out := make([]identity.PlayerID, 0, len(grabs))
	for _, grab := range grabs {
		out = append(out, identity.PlayerID(grab.PlayerID))
	}
	return out
}

func offsetSeconds(sentAt, at time.Time) int64 {
	seconds := int64(at.Sub(sentAt).Seconds())
	if seconds < 1 {
		return 1
	}
	return seconds
}

func sumCounts(counts map[int64]int64) int64 {
	total := int64(0)
	for _, count := range counts {
		total += count
	}
	return total
}

func claimReceipt(occurrenceID, playerID int64, period string, tier int64) string {
	return fmt.Sprintf("events:e11g:%d:%d:%s:%d", occurrenceID, playerID, period, tier)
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

// Module is one packet activity's EA-17 registration. EXCHANGE is the
// archetype with no MID 231 tier claim; the stock windows never send 231.
func Module(child *Child) appevents.Module {
	return appevents.Module{ActivityID: child.ActivityID, Archetype: events.ArchetypeExchange, Catalogue: child}
}

// DailyPacketTier is the tier the 150-point daily activity chest credits.
const DailyPacketTier int64 = 1

// DailyEmitter credits the 150-point daily activity chest packet to every
// running packet activity of one server. It is the i5 activity claim's optional
// hook; the fact key pins one packet per activity and game day, so a replay or
// a second chest claim of the same day appends nothing.
type DailyEmitter struct {
	Red    *Child
	Sakura *Child
}

func (e DailyEmitter) DailyActivityPacketTx(ctx context.Context, t tx.Tx, actor identity.ActorContext, at time.Time) error {
	for _, child := range []*Child{e.Red, e.Sakura} {
		if child == nil {
			continue
		}
		if err := child.dailyActivityPacketTx(ctx, t, actor, at); err != nil {
			return err
		}
	}
	return nil
}

func (c *Child) dailyActivityPacketTx(ctx context.Context, t tx.Tx, actor identity.ActorContext, at time.Time) error {
	if c == nil || c.Facts == nil || c.Occurrences == nil || t == nil ||
		!actor.PlayerID.Valid() || !actor.LogicalServerID.Valid() || at.IsZero() {
		return nil
	}
	occurrence, err := c.Occurrences.ActiveOccurrenceTx(ctx, t, int64(actor.LogicalServerID), c.ActivityID, at)
	if err != nil {
		return err
	}
	if occurrence == nil || occurrence.EndsAt != nil && !at.Before(*occurrence.EndsAt) {
		return nil
	}
	day := modes.Day(at)
	_, err = c.Facts.InsertPlayerFactTx(ctx, t, appevents.PlayerFactRow{
		PlayerID: actor.PlayerID,
		FactKey:  fmt.Sprintf("events.wavee11g:%d:%d:daily:%d", occurrence.ID, int64(actor.PlayerID), day),
		Kind:     d.StockKind(c.ActivityID, DailyPacketTier), SourceDomain: "events",
		SourceBusinessKey: fmt.Sprintf("wavee11g-daily:%d:%d", occurrence.ID, day),
		Delta:             1, Value: 1, OccurredAt: at.UTC(),
	})
	return err
}

var _ appevents.CatalogueReadiness = (*Child)(nil)
var _ appi5.ActivityPacketEmitter = DailyEmitter{}
