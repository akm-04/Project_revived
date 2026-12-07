// Package pointexchange applies event 1018's Point Exchange rules
// (I11A_EVENTS_WAVE_E5_V1 section 1.1) on the shared event claim ledger, fact
// and gain reads and the MID 231 claim grant: the seven activity_integral.lua
// offers, the five daily missions and the atomic gift grant. It keeps no state
// table, so it adds no migration.
package pointexchange

import (
	"context"
	"fmt"
	"math"
	"strconv"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/pointexchange"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// permanentEndTime is the far-future end the client's countdown check needs
// when the occurrence has no end (I11A_EVENTS_V1 permanent-end rule).
const permanentEndTime int64 = math.MaxInt32

// campaignClearKinds are the per-run win facts campaign/mode.go and
// campaign/sweep.go record for one cleared stage or trial. A sweep also records
// CAMPAIGN_SWEEP once for the whole action, so counting it here would count one
// swept run twice.
var campaignClearKinds = []string{
	"CAMPAIGN_NORMAL_WIN",
	"CAMPAIGN_SUPER_WIN",
	"CAMPAIGN_TRIAL_WIN",
	"CAMPAIGN_CHALLENGE_WIN",
}

// arenaWinDomains is the ranked Arena fact source ("Dominate in Arena").
var arenaWinDomains = []string{"arena"}

// Claims reads and reserves the shared claim ledger rows of one occurrence.
type Claims interface {
	ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error)
	InsertClaimTx(context.Context, tx.Tx, appevents.Claim) (appevents.Claim, bool, error)
}

// Gifts expands one gift row of the caller-pinned content revision.
type Gifts interface {
	GiftTxAtRevision(context.Context, tx.Queryer, string, int64) ([]events.RewardLine, bool, error)
}

// Child is event 1018's module: MID 229 details and the transactional MID 231
// exchange.
type Child struct {
	Claims Claims
	Gifts  Gifts
	Facts  appevents.FactReads
	Gains  appevents.GainReads
	Grant  appevents.ChoiceGrant
}

func (c Child) ready() bool {
	return c.Claims != nil && c.Gifts != nil && c.Facts != nil && c.Gains != nil && c.Grant.Grants != nil
}

// DetailsTx builds the MID 229 object from indexed reads only; it never
// inserts a claim or writes inventory.
func (c Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.ready() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != d.ActivityID {
		return nil, d.ErrInvalid
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, q, int64(playerID), occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	records := recordsOf(claims)
	progress, err := c.todayProgress(ctx, q, playerID, occurrence, at)
	if err != nil {
		return nil, err
	}
	earned, err := c.earnedPoints(ctx, q, playerID, occurrence, at)
	if err != nil {
		return nil, err
	}
	integral := earned - d.SpentPoints(records)
	if integral < 0 {
		integral = 0
	}
	return d.Details(d.DayCount(occurrence.StartsAt, at), d.DailyPoints(d.CompletedMissions(progress)),
		integral, endTime(occurrence), d.ExchangeCounts(records), progress)
}

// ClaimRewardTx answers MID 231 with award_id 10001..10007. One row costs its
// activity_integral.lua points, must be open on the current game day, must stay
// inside its exchange limit and settles its gift inside the runner transaction.
func (c Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !c.ready() || request.ActivityID != d.ActivityID || scope.Tx == nil || !scope.Actor.PlayerID.Valid() {
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
	if !request.HasAward || request.AwardID <= 0 || request.Choice != 0 || len(request.ChoiceIDs) > 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	at := scope.TimedOperation.DecisionAt()
	if at.IsZero() || scope.Occurrence.ID <= 0 || scope.Occurrence.ActivityID != d.ActivityID ||
		scope.Occurrence.State(at) != events.PhaseRunning || scope.Definition.Body.Archetype != events.ArchetypeMinigame {
		return appevents.ClaimResult{}, refused("the activity is not running")
	}
	row, found := d.RowOf(request.AwardID)
	if !found {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	records := recordsOf(claims)
	counts := d.ExchangeCounts(records)
	earned, err := c.earnedPoints(ctx, scope.Tx, scope.Actor.PlayerID, scope.Occurrence, at)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	integral := earned - d.SpentPoints(records)
	if integral < 0 {
		integral = 0
	}
	if err := d.CheckExchange(row, d.DayCount(scope.Occurrence.StartsAt, at), counts[indexOf(row.ID)], integral); err != nil {
		return appevents.ClaimResult{}, refused(err.Error())
	}
	period := d.ExchangePeriod(counts[indexOf(row.ID)] + 1)
	businessKey := claimReceipt(scope.Occurrence.ID, int64(scope.Actor.PlayerID), row.ID, period)
	_, inserted, err := c.Claims.InsertClaimTx(ctx, scope.Tx, appevents.Claim{
		PlayerID: int64(scope.Actor.PlayerID), OccurrenceID: scope.Occurrence.ID, Tier: row.ID, Period: period,
		Choice: 1, ClaimedAt: at.UTC(), GrantReceipt: businessKey,
	})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if !inserted {
		return appevents.ClaimResult{}, refused("that exchange was already settled")
	}
	lines, found, err := c.Gifts.GiftTxAtRevision(ctx, scope.Tx, scope.ContentRevision, row.GiftID)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if !found || len(lines) == 0 {
		return appevents.ClaimResult{}, appevents.ErrCatalogueMissing
	}
	awards, err := c.Grant.GrantLines(ctx, scope.Tx, scope.Actor, scope.GrantOperation, &scope.Occurrence, lines,
		scope.ContentRevision, businessKey)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: awards}, nil
}

// CheckCatalogueTx is the pinned-catalogue gate: every offered gift must
// expand from the definition's exact content revision.
func (c Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if c.Claims == nil || c.Gifts == nil || q == nil || activityID != d.ActivityID || revision == "" {
		return appevents.ErrCatalogueMissing
	}
	for _, giftID := range d.GiftIDs() {
		lines, found, err := c.Gifts.GiftTxAtRevision(ctx, q, revision, giftID)
		if err != nil {
			return err
		}
		if !found || len(lines) == 0 {
			return appevents.ErrCatalogueMissing
		}
	}
	return nil
}

// SettleMinigameTx settles nothing: every exchange grants at once and the claim
// ledger keeps its rows forever (EA-16 ruling 13).
func (c Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if !c.ready() || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != d.ActivityID {
		return d.ErrInvalid
	}
	return nil
}

// PurgeMinigameTx deletes nothing: the activity owns no state table to purge.
func (c Child) PurgeMinigameTx(ctx context.Context, t tx.Tx, settledBefore time.Time, limit int) (int64, error) {
	if !c.ready() || t == nil || settledBefore.IsZero() || limit <= 0 {
		return 0, d.ErrInvalid
	}
	return 0, nil
}

// todayProgress fills the five mission counters of the current game day.
func (c Child) todayProgress(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) ([]int64, error) {
	from, to := d.DayWindow(occurrence.StartsAt, d.DayCount(occurrence.StartsAt, at))
	return c.missionProgress(ctx, q, playerID, from, to)
}

// missionProgress reads one half-open window into the five mission counters
// from the canonical fact and gain ledgers.
func (c Child) missionProgress(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, from, to time.Time) ([]int64, error) {
	progress := make([]int64, d.MissionRowCount)
	if !to.After(from) {
		return progress, nil
	}
	signIns, err := c.Facts.SumFactDeltaTx(ctx, q, playerID, objective.DailySignInKind, from, to)
	if err != nil {
		return nil, err
	}
	progress[0] = signIns
	var clears int64
	for _, kind := range campaignClearKinds {
		value, err := c.Facts.SumFactDeltaTx(ctx, q, playerID, kind, from, to)
		if err != nil {
			return nil, err
		}
		clears += value
	}
	progress[1] = clears
	wins, err := c.Facts.SumFactDeltaByDomainsTx(ctx, q, playerID, objective.PVPWinKind, arenaWinDomains, from, to)
	if err != nil {
		return nil, err
	}
	progress[2] = wins
	stages, err := c.Facts.SumFactDeltaTx(ctx, q, playerID, objective.ChampionStageClearKind, from, to)
	if err != nil {
		return nil, err
	}
	progress[3] = stages
	energy, err := c.Gains.GainWindowTx(ctx, q, playerID, appevents.TemporalGainResource("energy"), from, to)
	if err != nil {
		return nil, err
	}
	progress[4] = energy
	return progress, nil
}

// earnedPoints sums the completed missions of each earning day. The earning
// window is the occurrence's first seven game days (Activity1018.lua:73).
func (c Child) earnedPoints(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (int64, error) {
	days := d.DayCount(occurrence.StartsAt, at)
	if days > d.EarnDays {
		days = d.EarnDays
	}
	perDay := make([][]int64, 0, days)
	for day := int64(1); day <= days; day++ {
		from, to := d.DayWindow(occurrence.StartsAt, day)
		progress, err := c.missionProgress(ctx, q, playerID, from, to)
		if err != nil {
			return 0, err
		}
		perDay = append(perDay, progress)
	}
	return d.EarnedPoints(perDay), nil
}

func recordsOf(claims []appevents.Claim) []d.Record {
	out := make([]d.Record, 0, len(claims))
	for _, claim := range claims {
		out = append(out, d.Record{Tier: claim.Tier, Period: claim.Period})
	}
	return out
}

func indexOf(id int64) int {
	for index, row := range d.Rows() {
		if row.ID == id {
			return index
		}
	}
	return 0
}

func endTime(occurrence events.Occurrence) int64 {
	if occurrence.EndsAt != nil {
		return occurrence.EndsAt.Unix()
	}
	return permanentEndTime
}

func claimReceipt(occurrenceID, playerID, rowID int64, period string) string {
	return "events:pointexchange:" + strconv.FormatInt(occurrenceID, 10) + ":" + strconv.FormatInt(playerID, 10) +
		":" + strconv.FormatInt(rowID, 10) + ":" + period
}

func refused(reason string) error {
	return fmt.Errorf("%w: %s", appevents.ErrClaimRejected, reason)
}

var (
	_ appevents.ActivityDetailBuilder = Child{}
	_ appevents.TransactionalClaims   = Child{}
	_ appevents.MinigameChild         = Child{}
	_ appevents.CatalogueReadiness    = Child{}
)
