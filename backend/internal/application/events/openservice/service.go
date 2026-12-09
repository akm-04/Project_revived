package openservice

import (
	"context"
	"errors"
	"strconv"
	"time"

	appevents "gxb.local/backend/v2/internal/application/events"
	"gxb.local/backend/v2/internal/domain/events"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/eventopenservice"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// Claims reads the player's claimed task rows of the shared ledger.
type Claims interface {
	ClaimsForPlayerTx(context.Context, tx.Queryer, int64, int64, int) ([]appevents.Claim, error)
}

// Content reads the pinned immutable task catalogue.
type Content interface {
	EventOpenServiceCatalogTx(context.Context, tx.Queryer, string) (eventopenservice.Catalog, error)
	ActiveRevision(context.Context, tx.Queryer) (string, error)
}

// Campaigns reads a committed normal/elite campaign first clear.
type Campaigns interface {
	CampaignFirstClearCommittedTx(context.Context, tx.Queryer, identity.PlayerID, int64) (bool, error)
}

// Stars reads the player's main-chain campaign star total.
type Stars interface {
	MainChainStarsTx(context.Context, tx.Queryer, identity.PlayerID, string) (int64, error)
}

// Trophies reads achievement metric 1004 (C4F_TROPHY_COUNT_V1).
type Trophies interface {
	TrophyCountForEventTx(context.Context, tx.Queryer, identity.PlayerID, string) (int64, error)
}

// Child is the event 1042 module: exact MID 229 details, the MID 231 task
// claim and the MINIGAME settlement/purge arms.
type Child struct {
	Claims       Claims
	Content      Content
	Entitlements appevents.Entitlements
	Charges      appevents.ChargeReads
	Facts        appevents.FactReads
	Levels       appevents.LevelReader
	Campaigns    Campaigns
	Stars        Stars
	Trophies     Trophies
}

func (c Child) ready() bool {
	return c.Claims != nil && c.Content != nil && c.Entitlements.Claims != nil &&
		c.Charges != nil && c.Facts != nil && c.Levels != nil &&
		c.Campaigns != nil && c.Stars != nil && c.Trophies != nil
}

func (c Child) claimReady() bool {
	return c.ready() && c.Entitlements.Grant.Grants != nil
}

// CheckCatalogueTx validates the pinned revision's 105-row catalogue. An
// absent or invalid catalogue is the typed absence the schedule gate reports
// as BACKEND_CONTENT_MISSING; any other failure propagates.
func (c Child) CheckCatalogueTx(ctx context.Context, q tx.Queryer, activityID int64, revision string) error {
	if q == nil || activityID != eventopenservice.ActivityID || c.Content == nil {
		return appevents.ErrCatalogueMissing
	}
	catalog, err := c.Content.EventOpenServiceCatalogTx(ctx, q, revision)
	if errors.Is(err, eventopenservice.ErrUnavailable) {
		return appevents.ErrCatalogueMissing
	}
	if err != nil {
		return err
	}
	if err := catalog.Validate(); err != nil {
		return appevents.ErrCatalogueMissing
	}
	return nil
}

// DetailsTx builds the MID 229 object from the active revision. The exact
// builder is the production path; this fallback keeps the interface honest for
// a caller that has no pinned definition record yet.
func (c Child) DetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, at time.Time) (map[string]any, error) {
	if !c.ready() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != eventopenservice.ActivityID {
		return nil, appevents.ErrUnavailable
	}
	revision, err := c.Content.ActiveRevision(ctx, q)
	if err != nil {
		return nil, err
	}
	return c.ExactDetailsTx(ctx, q, playerID, occurrence, appevents.DefinitionRecord{ActivityID: occurrence.ActivityID, ContentRevision: revision}, at)
}

// ExactDetailsTx is the shared exact-revision details builder the MID 229
// projection calls for a transactional module.
func (c Child) ExactDetailsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID, occurrence events.Occurrence, definition appevents.DefinitionRecord, at time.Time) (map[string]any, error) {
	if !c.ready() || q == nil || !playerID.Valid() || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != eventopenservice.ActivityID || definition.ContentRevision == "" {
		return nil, appevents.ErrUnavailable
	}
	catalog, err := c.Content.EventOpenServiceCatalogTx(ctx, q, definition.ContentRevision)
	if err != nil {
		return nil, err
	}
	claims, err := c.Claims.ClaimsForPlayerTx(ctx, q, int64(playerID), occurrence.ID, appevents.MaxClaimsLimit)
	if err != nil {
		return nil, err
	}
	claimed := claimedTasks(claims)
	scope := readScope{ctx: ctx, q: q, player: playerID, occurrence: occurrence, revision: definition.ContentRevision, at: at}
	progress, err := c.typeProgress(scope)
	if err != nil {
		return nil, err
	}
	dayCount := DayCount(occurrence.StartsAt, at)
	// OpenServiceWindow.lua:44-68,857-867 indexes undoIDs/doneIDs/gotIDs by
	// concatenated string IDs ("1101") while undo_details[].id is indexed by
	// tonumber(...) (int64). Lua auto-coerces string IDs in math.floor(id/1000).
	undoIDs := make([]string, 0, len(catalog.Rows))
	doneIDs := make([]string, 0, len(catalog.Rows))
	gotIDs := make([]string, 0, len(catalog.Rows))
	undoDetails := make([]map[string]any, 0, len(catalog.Rows))
	for _, row := range catalog.Rows {
		idStr := strconv.FormatInt(row.ID, 10)
		if claimed[row.ID] {
			gotIDs = append(gotIDs, idStr)
			continue
		}
		value, reached, err := c.rowProgress(scope, row, progress)
		if err != nil {
			return nil, err
		}
		if row.Day <= dayCount && reached {
			doneIDs = append(doneIDs, idStr)
			continue
		}
		undoIDs = append(undoIDs, idStr)
		undoDetails = append(undoDetails, map[string]any{"id": row.ID, "count": value})
	}
	return map[string]any{
		"undo_details": undoDetails,
		"undo_ids":     undoIDs,
		"done_ids":     doneIDs,
		"got_ids":      gotIDs,
		"day_count":    dayCount,
		"server_time":  at.Unix(),
	}, nil
}

// ClaimRewardTx grants one unclaimed, unlocked, completed task inside the
// MutationRunner transaction. The exact operation receipt answers before this
// body runs.
func (c Child) ClaimRewardTx(ctx context.Context, scope appevents.MutationScope, request appevents.RewardRequest) (appevents.ClaimResult, error) {
	if !c.claimReady() || request.ActivityID != eventopenservice.ActivityID || !request.HasAward || request.AwardID <= 0 {
		return appevents.ClaimResult{}, appevents.ErrClaimRejected
	}
	at := scope.TimedOperation.DecisionAt()
	if scope.Occurrence.State(at) != events.PhaseRunning {
		return appevents.ClaimResult{}, appevents.ErrClaimRejected
	}
	catalog, err := c.Content.EventOpenServiceCatalogTx(ctx, scope.Tx, scope.ContentRevision)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	row, present := catalog.RowOf(request.AwardID)
	if !present {
		return appevents.ClaimResult{}, appevents.ErrClaimRejected
	}
	if row.Day > DayCount(scope.Occurrence.StartsAt, at) {
		return appevents.ClaimResult{}, appevents.ErrClaimRejected
	}
	playerID := scope.Actor.PlayerID
	period := appevents.PermanentPeriod()
	stored, err := c.Entitlements.Claims.ClaimTx(ctx, scope.Tx, int64(playerID), scope.Occurrence.ID, row.ID, period)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if stored != nil {
		return appevents.ClaimResult{}, appevents.ErrClaimRejected
	}
	read := readScope{ctx: ctx, q: scope.Tx, player: playerID, occurrence: scope.Occurrence, revision: scope.ContentRevision, at: at}
	progress, err := c.typeProgress(read)
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	if _, reached, err := c.rowProgress(read, row, progress); err != nil {
		return appevents.ClaimResult{}, err
	} else if !reached {
		return appevents.ClaimResult{}, appevents.ErrClaimRejected
	}
	result, err := c.Entitlements.ClaimTx(ctx, scope, appevents.Entitlement{RowID: row.ID, Period: period, Choice: 1},
		func(context.Context, appevents.RewardReadScope) ([]events.RewardLine, error) {
			return rewardLines(row), nil
		})
	if err != nil {
		return appevents.ClaimResult{}, err
	}
	return appevents.ClaimResult{Awards: result.Awards}, nil
}

// SettleMinigameTx settles nothing: the claim ledger holds every earned task
// and an unclaimed one simply expires with the occurrence.
func (c Child) SettleMinigameTx(ctx context.Context, t tx.Tx, occurrence events.Occurrence, at time.Time) error {
	if !c.ready() || t == nil || occurrence.ID <= 0 || at.IsZero() || occurrence.ActivityID != eventopenservice.ActivityID {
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

// DayCount is the current game day of the occurrence clamped to 1..7.
func DayCount(startsAt, at time.Time) int64 {
	if startsAt.IsZero() || at.IsZero() {
		return 1
	}
	day := modes.Day(at.UTC()) - modes.Day(startsAt.UTC()) + 1
	if day < 1 {
		return 1
	}
	if day > eventopenservice.DayCount {
		return eventopenservice.DayCount
	}
	return day
}

type readScope struct {
	ctx        context.Context
	q          tx.Queryer
	player     identity.PlayerID
	occurrence events.Occurrence
	revision   string
	at         time.Time
}

func (s readScope) window() (time.Time, time.Time) {
	end := s.at
	if s.occurrence.EndsAt != nil && s.occurrence.EndsAt.Before(end) {
		end = *s.occurrence.EndsAt
	}
	return s.occurrence.StartsAt, end
}

// typeProgress computes the shared value of every mission type once per read.
// Types 2 and 15 depend on the task's node id, and types 5, 6, 8 and 14 have
// no producer yet, so they stay at the honest current count zero here.
func (c Child) typeProgress(s readScope) (map[int64]int64, error) {
	out := make(map[int64]int64, eventopenservice.TypeCount)
	for kind := int64(1); kind <= eventopenservice.TypeCount; kind++ {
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
		from, to := s.window()
		if !to.After(from) {
			return 0, nil
		}
		return c.Charges.PlayerChargeTx(s.ctx, s.q, s.player, from, to)
	case 2, 15:
		return 0, nil
	case 3:
		return c.factSum(s, objectiveKindVendingJuice)
	case 4:
		return c.factSum(s, objectiveKindHeroSkillUpgraded)
	case 7:
		return c.factSum(s, objectiveKindEquipmentEnchanted)
	case 9:
		return c.factSum(s, objectiveKindHeroPromoted)
	case 10:
		return c.Trophies.TrophyCountForEventTx(s.ctx, s.q, s.player, s.revision)
	case 11:
		return c.Stars.MainChainStarsTx(s.ctx, s.q, s.player, s.revision)
	case 12:
		wins, err := c.factSum(s, objectiveKindCampaignNormalWin)
		if err != nil {
			return 0, err
		}
		sweeps, err := c.factSum(s, objective.CampaignSweepKind)
		if err != nil {
			return 0, err
		}
		return wins + sweeps, nil
	case 13:
		level, found, err := c.Levels.PlayerLevelTx(s.ctx, s.q, s.player)
		if err != nil || !found {
			return 0, err
		}
		return level, nil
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

// rowProgress returns the task's display count and whether its condition is
// met. A campaign task's condition is a node id, not a threshold, so its
// completion is the committed first clear.
func (c Child) rowProgress(s readScope, row eventopenservice.Row, progress map[int64]int64) (int64, bool, error) {
	if row.Type == 2 || row.Type == 15 {
		cleared, err := c.Campaigns.CampaignFirstClearCommittedTx(s.ctx, s.q, s.player, row.Condition)
		if err != nil {
			return 0, false, err
		}
		if cleared {
			return 1, true, nil
		}
		return 0, false, nil
	}
	value := progress[row.Type]
	return value, value >= row.Condition, nil
}

func claimedTasks(claims []appevents.Claim) map[int64]bool {
	out := make(map[int64]bool, len(claims))
	for _, claim := range claims {
		if claim.Period != appevents.ClaimPeriodPermanent {
			continue
		}
		out[claim.Tier] = true
	}
	return out
}

func rewardLines(row eventopenservice.Row) []events.RewardLine {
	lines := make([]events.RewardLine, 0, len(row.Lines))
	for _, line := range row.Lines {
		lines = append(lines, events.RewardLine{Kind: line.Kind, ItemID: line.ItemID, ResourceKey: line.ResourceKey, Amount: line.Amount})
	}
	return lines
}

const (
	objectiveKindVendingJuice       = "VENDING_JUICE_PURCHASED"
	objectiveKindHeroSkillUpgraded  = "HERO_SKILL_UPGRADED"
	objectiveKindEquipmentEnchanted = "EQUIPMENT_ENCHANTED"
	objectiveKindHeroPromoted       = "HERO_PROMOTED"
	objectiveKindCampaignNormalWin  = "CAMPAIGN_NORMAL_WIN"
)

var (
	_ appevents.ActivityDetailBuilder      = Child{}
	_ appevents.ExactActivityDetailBuilder = Child{}
	_ appevents.TransactionalClaims        = Child{}
	_ appevents.MinigameChild              = Child{}
	_ appevents.CatalogueReadiness         = Child{}
)
