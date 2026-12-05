package newopenservice

import (
	"context"
	"fmt"
	"sync"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/application/events/openservice"
	"gxb.local/backend/v2/internal/domain/character"
	"gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Claims reads the player's claimed rows of the shared ledger.
type Claims interface {
	ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error)
}

// Gifts expands one gift row of the caller-pinned content revision.
type Gifts interface {
	GiftTxAtRevision(context.Context, tx.Queryer, string, int64) ([]events.RewardLine, bool, error)
}

// Campaigns reads a committed normal or elite campaign first clear.
type Campaigns interface {
	CampaignFirstClearCommittedTx(context.Context, tx.Queryer, identity.PlayerID, int64) (bool, error)
}

// Heroes reads the owned hero rows the count and force missions sum.
type Heroes interface {
	ListHeroesTx(context.Context, tx.Queryer, identity.PlayerID) ([]character.Hero, error)
}

// HeroForce evaluates the canonical public force of the strongest owned hero.
type HeroForce interface {
	MaxHeroForceTx(context.Context, tx.Queryer, identity.PlayerID, string, time.Time, []int64) (int64, error)
}

// Tower reads the highest Sky Tower floor the player reached.
type Tower interface {
	MaxFloorTx(context.Context, tx.Queryer, identity.PlayerID) (int64, error)
}

// Logins reads one occurrence's authoritative distinct login-day count.
type Logins interface {
	LoginDaysTx(context.Context, tx.Queryer, identity.PlayerID, int64) (int64, error)
}

// Content resolves the hero scroll item set the gain mission sums.
type Content interface {
	ActiveRevision(context.Context, tx.Queryer) (string, error)
	HeroPieceMappingsTx(context.Context, tx.Queryer, string) ([]character.HeroPieceMapping, error)
}

// Child is the event 1167 module: exact MID 229/234 details, the MID 231 task
// and milestone claims, and the MINIGAME settlement/purge arms.
type Child struct {
	Claims       Claims
	Gifts        Gifts
	Entitlements appevents.Entitlements
	Facts        appevents.FactReads
	Spends       appevents.SpendReads
	Gains        appevents.GainReads
	Levels       appevents.LevelReader
	Campaigns    Campaigns
	Heroes       Heroes
	Force        HeroForce
	Tower        Tower
	Logins       Logins
	Content      Content
}

func (c Child) ready() bool {
	return c.Claims != nil && c.Gifts != nil && c.Entitlements.Claims != nil &&
		c.Facts != nil && c.Spends != nil && c.Gains != nil && c.Levels != nil && c.Campaigns != nil &&
		c.Heroes != nil && c.Force != nil && c.Tower != nil && c.Logins != nil && c.Content != nil
}

func (c Child) claimReady() bool {
	return c.ready() && c.Entitlements.Grant.Grants != nil
}

// CheckCatalogueTx validates that every mission and milestone gift of the
// pinned revision expands. An absent row is the typed absence the schedule
// gate reports as BACKEND_CONTENT_MISSING.
func (c Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if q == nil || activityID != ActivityID || revision == "" || c.Gifts == nil {
		return appevents.ErrCatalogueMissing
	}
	for _, row := range missions {
		if _, found, err := c.Gifts.GiftTxAtRevision(ctx, q, revision, row.GiftID); err != nil {
			return err
		} else if !found {
			return appevents.ErrCatalogueMissing
		}
	}
	for _, gift := range milestones {
		if _, found, err := c.Gifts.GiftTxAtRevision(ctx, q, revision, gift.GiftID); err != nil {
			return err
		} else if !found {
			return appevents.ErrCatalogueMissing
		}
	}
	return nil
}

// DetailsTx builds the exact MID 229/234 details object from indexed reads.
func (c Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	return c.ExactDetailsTx(ctx, q, playerID, occurrence, appevents.DefinitionRecord{}, at)
}

// ExactDetailsTx is the transactional details builder the MID 229/234
// projection selects. It never writes and never advances shared state.
func (c Child) ExactDetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, definition appevents.DefinitionRecord, at time.Time) (map[string]any, error) {
	if !c.ready() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != ActivityID {
		return nil, appevents.ErrUnavailable
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, q, int64(playerID), occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	claimed := claimedRows(claims)
	scope := readScope{ctx: ctx, q: q, player: playerID, occurrence: occurrence, at: at, revision: definition.ContentRevision}
	progress, err := c.typeProgress(scope)
	if err != nil {
		return nil, err
	}
	missionList := make([]map[string]any, 0, len(missions))
	finishCount := int64(0)
	for _, row := range missions {
		claimedMission := claimed[row.ID]
		if claimedMission {
			finishCount++
		}
		count, err := c.missionCount(scope, row, progress)
		if err != nil {
			return nil, err
		}
		missionList = append(missionList, map[string]any{
			"mission_id": row.ID,
			"count":      count,
			"is_award":   boolFlag(claimedMission),
		})
	}
	giftAwards := make([]int64, len(milestones))
	for _, gift := range milestones {
		if claimed[gift.Index] {
			giftAwards[gift.Index-1] = 1
		}
	}
	return map[string]any{
		"mission_list": missionList,
		"base_info": map[string]any{
			"finish_count": finishCount,
			"gift_awards":  giftAwards,
		},
		"day_count":  openservice.DayCount(occurrence.StartsAt, at),
		"now_time":   at.Unix(),
		"start_time": occurrence.StartsAt.Unix(),
	}, nil
}

// ClaimRewardTx grants one mission (award_id 1) or one milestone gift
// (award_id 2) inside the shared MutationRunner transaction.
func (c Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !c.claimReady() || request.ActivityID != ActivityID || scope.Occurrence.ID <= 0 {
		return appevents.ClaimResult{}, appevents.ErrUnavailable
	}
	if !request.HasAward || request.AwardID <= 0 || request.Choice <= 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimMalformed
	}
	at := scope.TimedOperation.DecisionAt()
	if scope.Occurrence.State(at) != events.PhaseRunning {
		return appevents.ClaimResult{}, appevents.ErrClaimRejected
	}
	switch request.AwardID {
	case 1:
		return c.claimMission(ctx, scope, int64(request.Choice), at)
	case 2:
		return c.claimMilestone(ctx, scope, int64(request.Choice), at)
	default:
		return appevents.ClaimResult{}, appevents.ErrClaimRejected
	}
}

func (c Child) claimMission(ctx context.Context, scope appevents.MutationScope, missionID int64, at time.Time) (appevents.ClaimResult, error) {
	mission, found := MissionOf(missionID)
	if !found {
		return appevents.ClaimResult{}, refused("the mission does not exist")
	}
	if mission.Day > openservice.DayCount(scope.Occurrence.StartsAt, at) {
		return appevents.ClaimResult{}, refused("the mission day has not opened")
	}
	period := appevents.PermanentPeriod()
	stored, err := c.Entitlements.Claims.ClaimTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, mission.ID, period)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if stored != nil {
		return appevents.ClaimResult{}, refused("the mission is already claimed")
	}
	read := readScope{ctx: ctx, q: scope.Tx, player: scope.Actor.PlayerID, occurrence: scope.Occurrence, at: at, revision: scope.ContentRevision}
	progress, err := c.typeProgress(read)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	count, err := c.missionCount(read, mission, progress)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if count < mission.Requirement {
		return appevents.ClaimResult{}, refused("the mission is not complete")
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope, appevents.Entitlement{RowID: mission.ID, Period: period, Choice: 1},
		func(ctx context.Context, reward appevents.RewardReadScope) ([]events.RewardLine, error) {
			return c.giftLines(ctx, reward, mission.GiftID)
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards}, nil
}

func (c Child) claimMilestone(ctx context.Context, scope appevents.MutationScope, giftIndex int64, at time.Time) (appevents.ClaimResult, error) {
	gift, found := MilestoneOf(giftIndex)
	if !found {
		return appevents.ClaimResult{}, refused("the milestone does not exist")
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if claimedMissionCount(claims) < gift.Requirement {
		return appevents.ClaimResult{}, refused("the milestone is not reached")
	}
	period := appevents.PermanentPeriod()
	stored, err := c.Entitlements.Claims.ClaimTx(ctx, scope.Tx, int64(scope.Actor.PlayerID), scope.Occurrence.ID, gift.Index, period)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if stored != nil {
		return appevents.ClaimResult{}, refused("the milestone is already claimed")
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope, appevents.Entitlement{RowID: gift.Index, Period: period, Choice: 1},
		func(ctx context.Context, reward appevents.RewardReadScope) ([]events.RewardLine, error) {
			return c.giftLines(ctx, reward, gift.GiftID)
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards}, nil
}

func (c Child) giftLines(ctx context.Context, reward appevents.RewardReadScope, giftID int64) ([]events.RewardLine, error) {
	lines, found, err := c.Gifts.GiftTxAtRevision(ctx, reward.Query, reward.ContentRevision, giftID)
	if err != nil {
		return nil, err
	}
	if !found || len(lines) == 0 {
		return nil, appevents.ErrUnavailable
	}
	return lines, nil
}

// SettleMinigameTx settles nothing: every earned row is already in the claim
// ledger and an unclaimed one simply expires with the occurrence.
func (c Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if !c.ready() || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != ActivityID {
		return appevents.ErrUnavailable
	}
	return nil
}

// PurgeMinigameTx deletes nothing: this event owns no per-event state table.
func (c Child) PurgeMinigameTx(ctx context.Context, t tx.Tx, settledBefore time.Time, limit int) (int64, error) {
	if !c.ready() || t == nil || settledBefore.IsZero() || limit <= 0 {
		return 0, appevents.ErrUnavailable
	}
	return 0, nil
}

type readScope struct {
	ctx        context.Context
	q          tx.Queryer
	player     identity.PlayerID
	occurrence events.Occurrence
	at         time.Time
	revision   string
}

func (s readScope) window() (time.Time, time.Time) {
	end := s.at
	if s.occurrence.EndsAt != nil && s.occurrence.EndsAt.Before(end) {
		end = *s.occurrence.EndsAt
	}
	return s.occurrence.StartsAt, end
}

// typeProgress fills one counter per mission type. The hero counters share one
// roster read and the force counter its canonical evaluation.
func (c Child) typeProgress(s readScope) (map[int64]int64, error) {
	out := make(map[int64]int64, 17)
	heroes, err := c.Heroes.ListHeroesTx(s.ctx, s.q, s.player)
	if err != nil {
		return nil, err
	}
	partners := make([]int64, 0, len(heroes))
	for _, hero := range heroes {
		partners = append(partners, hero.PartnerID)
	}
	out[3] = countColorAtLeast(heroes, blueHeroColor)
	out[7] = countStarAtLeast(heroes, fiveStar)
	out[20] = countStarAtLeast(heroes, threeStar)
	out[21] = int64(len(heroes))
	out[8], err = c.Force.MaxHeroForceTx(s.ctx, s.q, s.player, s.revision, s.at, partners)
	if err != nil {
		return nil, err
	}
	for _, kind := range []int64{1, 2, 5, 6, 9, 10, 14, 15, 16, 17, 18, 19} {
		value, err := c.singleTypeProgress(s, kind)
		if err != nil {
			return nil, err
		}
		out[kind] = value
	}
	return out, nil
}

func (c Child) singleTypeProgress(s readScope, kind int64) (int64, error) {
	switch kind {
	case 1:
		level, found, err := c.Levels.PlayerLevelTx(s.ctx, s.q, s.player)
		if err != nil || !found {
			return 0, err
		}
		return level, nil
	case 2:
		return c.factSum(s, objectiveKindStaminaPurchased)
	case 5:
		return c.factSum(s, objectiveKindHeroSkillUpgraded)
	case 6:
		return c.scrollGains(s)
	case 9:
		return c.Tower.MaxFloorTx(s.ctx, s.q, s.player)
	case 10:
		days, err := c.Logins.LoginDaysTx(s.ctx, s.q, s.player, s.occurrence.ID)
		if err != nil {
			return 0, err
		}
		if days > DayCount {
			return DayCount, nil
		}
		return days, nil
	case 14:
		return c.factSum(s, objectiveKindVendingSmall)
	case 15:
		return c.factSum(s, objectiveKindVendingMedium)
	case 16:
		return c.factSumByDomains(s, objective.PVPFightKind, topFloorDomains)
	case 17:
		return c.factSum(s, objective.ChampionStageClearKind)
	case 18:
		return c.factSum(s, objectiveKindEquipmentEnchanted)
	case 19:
		from, to := s.window()
		if !to.After(from) {
			return 0, nil
		}
		return c.Spends.SpendWindowTx(s.ctx, s.q, s.player, appevents.ScalarSpendResource("crystal"), from, to)
	default:
		return 0, nil
	}
}

func (c Child) factSum(s readScope, kind string) (int64, error) {
	from, to := s.window()
	if !to.After(from) {
		return 0, nil
	}
	return c.Facts.SumFactDeltaTx(s.ctx, s.q, s.player, kind, from, to)
}

func (c Child) factSumByDomains(s readScope, kind string, domains []string) (int64, error) {
	from, to := s.window()
	if !to.After(from) {
		return 0, nil
	}
	return c.Facts.SumFactDeltaByDomainsTx(s.ctx, s.q, s.player, kind, domains, from, to)
}

// scrollGains sums every hero scroll the pinned content maps to a partner.
func (c Child) scrollGains(s readScope) (int64, error) {
	from, to := s.window()
	if !to.After(from) {
		return 0, nil
	}
	resources, err := c.scrollResources(s)
	if err != nil {
		return 0, err
	}
	if len(resources) == 0 {
		return 0, nil
	}
	return c.Gains.GainResourcesWindowTx(s.ctx, s.q, s.player, resources, from, to)
}

func (c Child) scrollResources(s readScope) ([]string, error) {
	revision := s.revision
	if revision == "" {
		var err error
		revision, err = c.Content.ActiveRevision(s.ctx, s.q)
		if err != nil {
			return nil, err
		}
	}
	if cached, ok := scrollResourcesCache.Load(revision); ok {
		return cached.([]string), nil
	}
	pieces, err := c.Content.HeroPieceMappingsTx(s.ctx, s.q, revision)
	if err != nil {
		return nil, err
	}
	resources := make([]string, 0, len(pieces))
	for _, piece := range pieces {
		if piece.ItemID > 0 {
			resources = append(resources, appevents.ItemGainResource(piece.ItemID))
		}
	}
	scrollResourcesCache.Store(revision, resources)
	return resources, nil
}

var scrollResourcesCache sync.Map

func countColorAtLeast(heroes []character.Hero, floor int64) int64 {
	count := int64(0)
	for _, hero := range heroes {
		if hero.Color >= floor {
			count++
		}
	}
	return count
}

func countStarAtLeast(heroes []character.Hero, floor int64) int64 {
	count := int64(0)
	for _, hero := range heroes {
		if hero.Star >= floor {
			count++
		}
	}
	return count
}

// missionCount is the displayed progress of one task. Campaign tasks carry a
// node id in Requirement: the client compares count against that id and shows
// one step, so a committed clear answers the node id and a missing one zero.
func (c Child) missionCount(s readScope, mission Mission, progress map[int64]int64) (int64, error) {
	if mission.Type != 12 && mission.Type != 13 {
		return progress[mission.Type], nil
	}
	cleared, err := c.Campaigns.CampaignFirstClearCommittedTx(s.ctx, s.q, s.player, mission.Requirement)
	if err != nil {
		return 0, err
	}
	if cleared {
		return mission.Requirement, nil
	}
	return 0, nil
}

func claimedRows(claims []appevents.Claim) map[int64]bool {
	out := make(map[int64]bool, len(claims))
	for _, claim := range claims {
		if claim.Period != appevents.ClaimPeriodPermanent {
			continue
		}
		out[claim.Tier] = true
	}
	return out
}

func claimedMissionCount(claims []appevents.Claim) int64 {
	claimed := claimedRows(claims)
	count := int64(0)
	for _, mission := range missions {
		if claimed[mission.ID] {
			count++
		}
	}
	return count
}

func refused(reason string) error {
	return fmt.Errorf("%w: %s", appevents.ErrClaimRejected, reason)
}

func boolFlag(value bool) int64 {
	if value {
		return 1
	}
	return 0
}

const (
	objectiveKindStaminaPurchased   = "STAMINA_PURCHASED"
	objectiveKindVendingSmall       = "VENDING_SMALL_PURCHASED"
	objectiveKindVendingMedium      = "VENDING_MEDIUM_PURCHASED"
	objectiveKindHeroSkillUpgraded  = "HERO_SKILL_UPGRADED"
	objectiveKindEquipmentEnchanted = "EQUIPMENT_ENCHANTED"
)

// blueHeroColor is COLOR_TABLE2's Blue row; every higher colour is Blue or better.
const (
	blueHeroColor = 4
	threeStar     = 3
	fiveStar      = 5
)

// topFloorDomains are the two Top Floor settlement modes; arena, 1on1 and
// champion league emit the same PVP_FIGHT fact under their own domains.
var topFloorDomains = []string{"top-floor", "top-floor-task"}

var (
	_ appevents.ActivityDetailBuilder      = Child{}
	_ appevents.ExactActivityDetailBuilder = Child{}
	_ appevents.TransactionalClaims        = Child{}
	_ appevents.MinigameChild              = Child{}
	_ appevents.CatalogueReadiness         = Child{}
)
