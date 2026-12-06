// Package wavee10f applies Wave E10F's two stock activities on the shared
// event foundation: 1196 Combat Power Ranking serves the stock MID 229/234
// rank board and mails its activity_attr_range_reward rows at occurrence end;
// 1155 New Server Push Pack serves details.lev_time/buy_times and resolves its
// six IAP charge ids on the commerce tap. The ranking board is read through the
// existing events RankSource bridge, and every purchase is an occurrence-scoped
// player_event_claims row, so the wave adds no migration, MID or state table.
package wavee10f

import (
	"context"
	"errors"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/application/playerdirectory"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/wavee10f"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/mail"
	dp "gxb.local/backend/v2/internal/domain/privilege"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// The stock client's mail texts are server data; no client translation key is
// referenced by the rank settlement.
const (
	rankMailTitle  = "Combat Power Ranking"
	rankMailSender = "Event"
	rankMailBody   = "Your combat power ranking reward is attached."
)

// Rankings is the events owner's read-only ranking port (RankSource).
type Rankings interface {
	TopRanksTx(context.Context, tx.Queryer, string, identity.LogicalServerID, int64) ([]appevents.RankEntry, error)
	RankPageTx(context.Context, tx.Queryer, string, identity.LogicalServerID, int64, int64) ([]appevents.RankEntry, error)
	MyRankTx(context.Context, tx.Queryer, string, identity.LogicalServerID, identity.PlayerID) (appevents.RankEntry, bool, error)
}

// Profiles reads the canonical player directory cards of the board rows.
type Profiles interface {
	ProfilesTx(context.Context, tx.Queryer, []identity.PlayerID) (map[identity.PlayerID]playerdirectory.Profile, error)
}

// Claims reads the shared claim ledger and records one occurrence-scoped pack
// purchase there.
type Claims interface {
	ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error)
	InsertClaimTx(context.Context, tx.Tx, appevents.Claim) (appevents.Claim, bool, error)
}

// Gifts expands one gift row of the caller-pinned content revision.
type Gifts interface {
	GiftTxAtRevision(context.Context, tx.Queryer, string, int64) ([]events.RewardLine, bool, error)
}

// Rewards validates the rank reward item against the caller-pinned revision.
type Rewards interface {
	CheckRewardsTxAtRevision(context.Context, tx.Queryer, string, []events.RewardLine) error
}

// Definitions is the events owner's exact definition read: the occurrence's
// pinned revision answers the content revision its gifts expand from.
type Definitions interface {
	DefinitionTx(context.Context, tx.Queryer, int64, int64) (*appevents.DefinitionRecord, error)
}

// Occurrences is the events owner's active-occurrence read.
type Occurrences interface {
	ActiveOccurrenceTx(context.Context, tx.Queryer, int64, int64, time.Time) (*events.Occurrence, error)
}

// SettlementMailer is the I5 settlement mail seam the ranked settlement uses.
type SettlementMailer interface {
	DeliverTx(context.Context, tx.Tx, appi5.SettlementMailRequest) (mail.Record, bool, error)
}

// Child is one Wave E10F activity. The same value serves MID 229/234 details,
// the pinned catalogue gate and, for 1196, the ranked settlement arm.
type Child struct {
	ActivityID  int64
	BoardPolicy string
	Rankings    Rankings
	Profiles    Profiles
	Claims      Claims
	Gifts       Gifts
	Rewards     Rewards
	Definitions Definitions
	Occurrences Occurrences
	Mail        SettlementMailer
}

func (c *Child) detailsReady() bool {
	if c == nil {
		return false
	}
	switch c.ActivityID {
	case d.CombatPowerRankingActivityID:
		return c.BoardPolicy != "" && c.Rankings != nil && c.Profiles != nil
	case d.NewServerPushActivityID:
		return c.Claims != nil
	default:
		return false
	}
}

func (c *Child) packReady() bool {
	return c != nil && c.ActivityID == d.NewServerPushActivityID && c.Claims != nil &&
		c.Gifts != nil && c.Definitions != nil && c.Occurrences != nil
}

// DetailsTx builds the stock MID 229/234 object from indexed reads only. It
// never writes and never advances shared state.
func (c *Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.detailsReady() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() ||
		occurrence.ActivityID != c.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	switch c.ActivityID {
	case d.CombatPowerRankingActivityID:
		return c.combatPowerDetails(ctx, q, playerID, occurrence)
	case d.NewServerPushActivityID:
		return c.newServerPushDetails(ctx, q, playerID, occurrence)
	default:
		return nil, appevents.ErrUnavailable
	}
}

// combatPowerDetails is CommonRankWindow's key="force" board: the top 50 stored
// force rows of the event's server plus the viewer's own rank and force.
func (c *Child) combatPowerDetails(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence) (map[string]any, error) {
	server := identity.LogicalServerID(occurrence.LogicalServerID)
	entries, err := c.Rankings.TopRanksTx(ctx, q, c.BoardPolicy, server, d.CombatPowerRankLimit)
	if err != nil {
		return nil, err
	}
	players := make([]identity.PlayerID, 0, len(entries))
	for _, entry := range entries {
		players = append(players, entry.PlayerID)
	}
	profiles, err := c.Profiles.ProfilesTx(ctx, q, players)
	if err != nil {
		return nil, err
	}
	rankList := make([]any, 0, len(entries))
	for _, entry := range entries {
		profile, found := profiles[entry.PlayerID]
		if !found || profile.Validate() != nil {
			continue
		}
		rankList = append(rankList, rankCard(entry, profile, occurrence.LogicalServerID))
	}
	myRank := map[string]any{}
	mine, found, err := c.Rankings.MyRankTx(ctx, q, c.BoardPolicy, server, playerID)
	if err != nil {
		return nil, err
	}
	if found {
		myRank = map[string]any{"rank": mine.Rank, "force": mine.Score}
	}
	return map[string]any{"my_rank": myRank, "rank_list": rankList}, nil
}

// rankCard is the player card CommonRankWindow's setPlayerInfoContainer and
// math.ceil(row[key]) read, with the board's force as the ranked value.
func rankCard(entry appevents.RankEntry, profile playerdirectory.Profile, server int64) map[string]any {
	return map[string]any{
		"player_id": int64(profile.PlayerID), "player_name": profile.Name,
		"lev": profile.Level, "level": profile.Level,
		"avatar_id": profile.AvatarID, "avatar_frame_id": profile.AvatarFrameID,
		"conquer_lev": profile.ConquerLevel, "conquer_loop_id": profile.ConquerLoopID,
		"region": server, "rank": entry.Rank, "force": entry.Score,
	}
}

// newServerPushDetails is the stock details object: lev_time is the occurrence
// start, the moment the 259200-second push window opens, and buy_times is the
// occurrence-scoped purchase count in client row order.
func (c *Child) newServerPushDetails(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence) (map[string]any, error) {
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, q, int64(playerID), occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	return d.NewServerPushDetails(occurrence.StartsAt.Unix(), purchaseCounts(claims)), nil
}

// purchaseCounts counts one period per pack purchase; a claim row of another
// activity or period is ignored.
func purchaseCounts(claims []appevents.Claim) map[int64]int64 {
	counts := make(map[int64]int64, len(d.NewServerPushPacks()))
	for _, claim := range claims {
		for _, pack := range d.NewServerPushPacks() {
			if claim.Period == d.NewServerPushBuyPeriod(pack.ChargeID) {
				counts[pack.ChargeID]++
			}
		}
	}
	return counts
}

func purchaseCount(claims []appevents.Claim, chargeID int64) int64 {
	period := d.NewServerPushBuyPeriod(chargeID)
	count := int64(0)
	for _, claim := range claims {
		if claim.Period == period {
			count++
		}
	}
	return count
}

// CheckCatalogueTx is the pinned-readiness gate. 1196 validates the one reward
// item the settlement mails; 1155 validates every pack gift the tap expands.
func (c *Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c == nil || q == nil || activityID != c.ActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	switch c.ActivityID {
	case d.CombatPowerRankingActivityID:
		if c.Rewards == nil {
			return appevents.ErrCatalogueMissing
		}
		lines := []events.RewardLine{{Kind: events.RewardKindItem, ItemID: d.AttrRangeRewards()[0].ItemID, Amount: 1}}
		err := c.Rewards.CheckRewardsTxAtRevision(ctx, q, revision, lines)
		if errors.Is(err, economy.ErrUnknownResource) || errors.Is(err, appevents.ErrCatalogueMissing) {
			return appevents.ErrCatalogueMissing
		}
		return err
	case d.NewServerPushActivityID:
		if c.Gifts == nil {
			return appevents.ErrCatalogueMissing
		}
		for _, pack := range d.NewServerPushPacks() {
			lines, found, err := c.Gifts.GiftTxAtRevision(ctx, q, revision, pack.GiftID)
			if err != nil {
				return err
			}
			if !found || len(lines) == 0 {
				return appevents.ErrCatalogueMissing
			}
		}
		return nil
	default:
		return appevents.ErrCatalogueMissing
	}
}

// SettleMinigameTx settles nothing of its own: 1196's awards are rank mails and
// 1155's packs are granted by the tap.
func (*Child) SettleMinigameTx(context.Context, tx.Tx, events.Occurrence, time.Time) error {
	return nil
}

// RankedPageTx reads one bounded page of the eligible ranked recipients,
// starting after afterRank and stopping at CombatPowerSettlementMaxRank.
// activity_attr_range_reward.lua rewards every rank through 10000, so the
// settlement must not stop at the stock board's top 100.
func (c *Child) RankedPageTx(ctx context.Context, q tx.Queryer, occurrence events.Occurrence, afterRank, limit int64) ([]appevents.RankEntry, error) {
	if c == nil || c.ActivityID != d.CombatPowerRankingActivityID || c.Rankings == nil ||
		q == nil || occurrence.ID <= 0 || c.BoardPolicy == "" || afterRank < 0 || limit < 1 {
		return nil, appevents.ErrUnavailable
	}
	if afterRank >= d.CombatPowerSettlementMaxRank {
		return []appevents.RankEntry{}, nil
	}
	if remaining := d.CombatPowerSettlementMaxRank - afterRank; limit > remaining {
		limit = remaining
	}
	server := identity.LogicalServerID(occurrence.LogicalServerID)
	return c.Rankings.RankPageTx(ctx, q, c.BoardPolicy, server, afterRank, limit)
}

// SettleRankedRecipientTx mails one ranked player's activity_attr_range_reward
// row. The i5 source key makes a rerun send nothing a second time; the caller
// runs it in the recipient's own transaction (EVENTS_SETTLEMENT_OVERFLOW_V1
// ruling 2).
func (c *Child) SettleRankedRecipientTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, entry appevents.RankEntry, at time.Time) error {
	if c == nil || c.ActivityID != d.CombatPowerRankingActivityID || c.Mail == nil ||
		t == nil || at.IsZero() || occurrence.ID <= 0 || !entry.PlayerID.Valid() || entry.Rank < 1 {
		return appevents.ErrUnavailable
	}
	reward, found := d.AttrRangeRewardOf(entry.Rank)
	if !found {
		return nil
	}
	lines := rankRewardLines(reward)
	if len(lines) == 0 {
		return nil
	}
	request := appi5.SettlementMailRequest{
		Recipient: entry.PlayerID, SourceKind: appevents.RankedSettlementMailSourceKind,
		SourceKey: appevents.RankedSettlementMailKey(occurrence.ID, entry.PlayerID),
		Title:     rankMailTitle, Sender: rankMailSender, Body: rankMailBody,
		PolicyVersion: appevents.SettlementPolicyVersion, Lines: lines, At: at.UTC(),
	}
	_, _, err := c.Mail.DeliverTx(ctx, t, request)
	return err
}

func rankRewardLines(reward d.AttrRangeReward) []grant.Line {
	lines := make([]grant.Line, 0, 2)
	if reward.Crystal > 0 {
		lines = append(lines, grant.Line{Kind: grant.ScalarCurrency, ResourceKey: "crystal", Amount: reward.Crystal})
	}
	if reward.ItemID > 0 && reward.ItemNum > 0 {
		lines = append(lines, grant.Line{Kind: grant.StackItem, ItemID: reward.ItemID, Amount: reward.ItemNum})
	}
	return lines
}

// PurgeMinigameTx deletes nothing: the wave keeps no state of its own.
func (*Child) PurgeMinigameTx(context.Context, tx.Tx, time.Time, int) (int64, error) {
	return 0, nil
}

// Module is one activity's EA-17 registration. The Catalogue pin makes the
// deploy store the exact content revision the settlement and the tap read.
func Module(child *Child) appevents.Module {
	return appevents.Module{
		ActivityID: child.ActivityID,
		Archetype:  events.ArchetypeMinigame,
		Details:    child,
		Minigame:   child,
		Catalogue:  child,
	}
}

// PackResolver answers the commerce tap for 1155's six charge ids. It enforces
// the client's buy_limit on the occurrence's claim rows, records the purchase
// there, and expands the gift at the occurrence's pinned revision.
type PackResolver struct {
	Occurrences Occurrences
	Claims      Claims
	Gifts       Gifts
	Definitions Definitions
}

// OwnsCharge reports whether 1155 owns the charge id.
func (PackResolver) OwnsCharge(chargeID int64) bool {
	_, found := d.NewServerPushPackOfCharge(chargeID)
	return found
}

func (r PackResolver) ResolveEventPackTx(ctx context.Context, t tx.Tx, a identity.ActorContext, chargeID int64, revision string, at time.Time, op operation.Context) (dp.ChargeProduct, []grant.Line, error) {
	pack, known := d.NewServerPushPackOfCharge(chargeID)
	if !known || r.Occurrences == nil || r.Claims == nil || r.Gifts == nil || r.Definitions == nil ||
		t == nil || revision == "" || at.IsZero() || !a.PlayerID.Valid() || !a.LogicalServerID.Valid() {
		return dp.ChargeProduct{}, nil, dp.ErrChargeRefused
	}
	occurrence, err := r.Occurrences.ActiveOccurrenceTx(ctx, t, int64(a.LogicalServerID), d.NewServerPushActivityID, at)
	if err != nil {
		return dp.ChargeProduct{}, nil, err
	}
	if occurrence == nil || occurrence.State(at) != events.PhaseRunning {
		return dp.ChargeProduct{}, nil, dp.ErrChargeRefused
	}
	pinned, err := r.pinnedRevision(ctx, t, occurrence)
	if err != nil {
		return dp.ChargeProduct{}, nil, err
	}
	claims, err := r.Claims.ClaimsForPlayerTx(ctx, t, int64(a.PlayerID), occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return dp.ChargeProduct{}, nil, err
	}
	count := purchaseCount(claims, chargeID)
	if count >= pack.BuyLimit {
		return dp.ChargeProduct{}, nil, dp.ErrChargeRefused
	}
	lines, found, err := r.Gifts.GiftTxAtRevision(ctx, t, pinned, pack.GiftID)
	if err != nil {
		return dp.ChargeProduct{}, nil, err
	}
	if !found || len(lines) == 0 {
		return dp.ChargeProduct{}, nil, appevents.ErrCatalogueMissing
	}
	items, err := packItemLines(lines)
	if err != nil || len(items) == 0 {
		return dp.ChargeProduct{}, nil, appevents.ErrUnavailable
	}
	receipt := d.NewServerPushBuyReceipt(occurrence.ID, int64(a.PlayerID), chargeID, count+1)
	_, inserted, err := r.Claims.InsertClaimTx(ctx, t, appevents.Claim{
		PlayerID: int64(a.PlayerID), OccurrenceID: occurrence.ID, Tier: count + 1,
		Period: d.NewServerPushBuyPeriod(chargeID), Choice: 1, ClaimedAt: at.UTC(), GrantReceipt: receipt,
	})
	if err != nil {
		return dp.ChargeProduct{}, nil, err
	}
	if !inserted {
		return dp.ChargeProduct{}, nil, dp.ErrChargeRefused
	}
	return dp.ChargeProduct{ID: chargeID, Diamond: pack.Diamond}, items, nil
}

func (r PackResolver) pinnedRevision(ctx context.Context, q tx.Queryer, occurrence *events.Occurrence) (string, error) {
	if occurrence.DefinitionRevision <= 0 {
		return "", dp.ErrChargeRefused
	}
	definition, err := r.Definitions.DefinitionTx(ctx, q, occurrence.ActivityID, occurrence.DefinitionRevision)
	if err != nil {
		return "", err
	}
	if definition == nil || definition.ContentRevision == "" {
		return "", dp.ErrChargeRefused
	}
	return definition.ContentRevision, nil
}

// packItemLines turns the gift's item vector into grant lines. The gift row's
// crystal is replaced, never doubled: activity_new_server_push.lua's diamond is
// the product amount the stock window displays, and five of its six gifts carry
// the same crystal (90009701 carries 60 against the row's 300).
func packItemLines(rewards []events.RewardLine) ([]grant.Line, error) {
	lines := make([]grant.Line, 0, len(rewards))
	for _, line := range rewards {
		switch line.Kind {
		case events.RewardKindItem:
			lines = append(lines, grant.Line{Kind: grant.StackItem, ItemID: line.ItemID, Amount: line.Amount})
		case events.RewardKindCurrency:
			if line.ResourceKey == "crystal" {
				continue
			}
			lines = append(lines, grant.Line{Kind: grant.ScalarCurrency, ResourceKey: line.ResourceKey, Amount: line.Amount})
		default:
			return nil, appevents.ErrUnavailable
		}
	}
	return lines, nil
}

// EventPackResolver is the consumer-side shape commerceprivilege declares.
type EventPackResolver interface {
	ResolveEventPackTx(context.Context, tx.Tx, identity.ActorContext, int64, string, time.Time, operation.Context) (dp.ChargeProduct, []grant.Line, error)
}

var (
	_ appevents.ActivityDetailBuilder = (*Child)(nil)
	_ appevents.MinigameChild         = (*Child)(nil)
	_ appevents.CatalogueReadiness    = (*Child)(nil)
	_ appevents.RankedSettler         = (*Child)(nil)
	_ EventPackResolver               = PackResolver{}
)
