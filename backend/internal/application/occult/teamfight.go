package occult

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	ca "gxb.local/backend/v2/internal/application/characterasset"
	cb "gxb.local/backend/v2/internal/application/combat"
	gen "gxb.local/backend/v2/internal/application/generation"
	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/identity"
	d "gxb.local/backend/v2/internal/domain/occult"
	"gxb.local/backend/v2/internal/foundation/ids"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

const (
	// TeamCombatCampaignType is the stock CampaignType.OCCULT_COOPERATION frozen by startTeamAttempt.
	TeamCombatCampaignType = 56
	teamTerminalKind       = "OCCULT_TEAM_RESULT"
	teamClosedKind         = "OCCULT_TEAM_CLOSED"
)

// FormationRequest is a 2383 pick: one hero at a position, or the member's pet.
type FormationRequest struct {
	CampaignID int64
	SubID      int64
	PartnerID  int64
	Position   int64
	PetID      int64
}

func (r FormationRequest) valid() bool {
	hero := r.PartnerID > 0 && r.Position >= 1 && r.Position <= d.TeamHeroSlots && r.PetID == 0
	pet := r.PetID > 0 && r.PartnerID == 0 && r.Position == 0
	return hero || pet
}

// teamStage resolves the team fight a command talks about: the room must be a
// started co-op room and the stage the live fight's. A window that ran out has
// already been released by the lookup, which a refusal then rolls back; the next
// invite releases it for good.
func teamStage(view *roomView, campaignID, subID int64) (*d.TeamFight, error) {
	if view.state.CampaignType != d.MultiCampaignType || !view.state.Started() {
		return nil, fmt.Errorf("%w: not a started team room", d.ErrRefused)
	}
	team := view.state.LiveTeam(campaignID, subID, view.at.Unix())
	if team == nil {
		return nil, fmt.Errorf("%w: no team fight on this stage", d.ErrRefused)
	}
	return team, nil
}

func memberIDs(view *roomView) []int64 {
	members := view.room.Members()
	out := make([]int64, 0, len(members))
	for _, member := range members {
		out = append(out, int64(member))
	}
	return out
}

// teamCampaignHeroes is every fielded girl of one accepted team fight, the
// frozen final team a clear-result event is applied to.
func teamCampaignHeroes(view *roomView, team *d.TeamFight) []d.CampaignHero {
	var heroes []d.CampaignHero
	for _, member := range teamRoster(view, team.StartPlayer) {
		for _, heroID := range team.Pick(int64(member)).Fielded() {
			heroes = append(heroes, d.CampaignHero{PlayerID: int64(member), HeroID: heroID})
		}
	}
	return heroes
}

// TeamInvite answers 2374. The stage's prepare event fires once and may pass it; else the
// caller becomes start_player, holds the stage and the other members are asked.
func (s Mode) TeamInvite(c context.Context, a identity.ActorContext, campaignID, subID int64, op operation.Context) (map[string]any, error) {
	return s.update(c, a, op, func(c context.Context, sc gen.TimedScope, view *roomView) (map[string]any, error) {
		if view.state.CampaignType != d.MultiCampaignType {
			return nil, fmt.Errorf("%w: not a team room", d.ErrRefused)
		}
		campaign, err := reachableCampaign(view, campaignID)
		if err != nil {
			return nil, err
		}
		index, err := stageOf(campaign, subID)
		if err != nil {
			return nil, err
		}
		autoPass, err := s.fireCampaignEvent(c, sc, a, view, campaign)
		if err != nil {
			return nil, err
		}
		body := map[string]any{"is_auto_pass": autoPass}
		if autoPass {
			view.state.AddNotice(d.NoticeRecord{Function: d.NoticeFightStatus, Actor: int64(a.PlayerID), CampaignID: campaign.ID})
			return body, s.settleIfCleared(c, sc, a, view, body)
		}
		opened, err := view.state.OpenTeamFight(campaign.ID, index, int64(a.PlayerID), view.at.Unix())
		if err != nil {
			return nil, err
		}
		team := view.state.Team
		if opened {
			team.Accept(int64(a.PlayerID), len(view.room.Members()), view.at.Unix())
			view.state.AddNotice(d.NoticeRecord{Function: d.NoticeTeamInvite, Actor: int64(a.PlayerID), CampaignID: campaign.ID, SubID: subID})
			view.state.AddNotice(d.NoticeRecord{Function: d.NoticeFightStatus, Actor: int64(a.PlayerID), CampaignID: campaign.ID})
		}
		info, err := s.subCampaignInfo(c, sc.Tx, view.state)
		if err != nil {
			return nil, err
		}
		body["sub_campaign_info"] = info
		return body, nil
	})
}

// TeamAccept answers 2375. A refusal ends the invite for everyone; the last
// acceptance opens the selection window.
func (s Mode) TeamAccept(c context.Context, a identity.ActorContext, campaignID, subID int64, accept bool, op operation.Context) (map[string]any, error) {
	return s.update(c, a, op, func(c context.Context, sc gen.TimedScope, view *roomView) (map[string]any, error) {
		team, err := teamStage(view, campaignID, subID)
		if err != nil {
			return nil, err
		}
		if team.Selecting() {
			return s.teamReply(c, sc, view)
		}
		if !accept {
			view.state.AbandonTeam()
			view.state.AddNotice(d.NoticeRecord{Function: d.NoticeTeamQuit, Actor: int64(a.PlayerID), CampaignID: campaignID, SubID: subID})
			view.state.AddNotice(d.NoticeRecord{Function: d.NoticeFightStatus, Actor: int64(a.PlayerID), CampaignID: campaignID})
			return map[string]any{}, nil
		}
		team.Accept(int64(a.PlayerID), len(view.room.Members()), view.at.Unix())
		view.state.AddNotice(d.NoticeRecord{Function: d.NoticeTeamAccept, Actor: int64(a.PlayerID), CampaignID: campaignID, SubID: subID})
		return s.teamReply(c, sc, view)
	})
}

func (s Mode) teamReply(c context.Context, sc gen.TimedScope, view *roomView) (map[string]any, error) {
	info, err := s.subCampaignInfo(c, sc.Tx, view.state)
	if err != nil {
		return nil, err
	}
	return map[string]any{"sub_campaign_info": info}, nil
}

// TeamQuit answers 2376. Quitting a fight that is gone or settled is not an error.
func (s Mode) TeamQuit(c context.Context, a identity.ActorContext, campaignID, subID int64, op operation.Context) (map[string]any, error) {
	return s.update(c, a, op, func(_ context.Context, _ gen.TimedScope, view *roomView) (map[string]any, error) {
		if view.state.LiveTeam(campaignID, subID, view.at.Unix()) == nil {
			return map[string]any{}, nil
		}
		view.state.AbandonTeam()
		view.state.AddNotice(d.NoticeRecord{Function: d.NoticeTeamQuit, Actor: int64(a.PlayerID), CampaignID: campaignID, SubID: subID})
		view.state.AddNotice(d.NoticeRecord{Function: d.NoticeFightStatus, Actor: int64(a.PlayerID), CampaignID: campaignID})
		return map[string]any{}, nil
	})
}

// TeamSelect answers 2383 with the ownership and duplicate refusals; the picked
// roster row is frozen into the room so every member draws the same formation.
func (s Mode) TeamSelect(c context.Context, a identity.ActorContext, request FormationRequest, op operation.Context) (map[string]any, error) {
	if !request.valid() {
		return nil, d.ErrInvalid
	}
	return s.update(c, a, op, func(c context.Context, sc gen.TimedScope, view *roomView) (map[string]any, error) {
		team, err := teamStage(view, request.CampaignID, request.SubID)
		if err != nil {
			return nil, err
		}
		if !team.Selecting() || team.Fighting() {
			return nil, fmt.Errorf("%w: formation is not open", d.ErrRefused)
		}
		if request.PetID > 0 {
			err = s.pickPet(c, sc.Tx, view, team, a.PlayerID, request.PetID)
		} else {
			err = s.pickHero(c, sc.Tx, view, team, a.PlayerID, request)
		}
		if err != nil {
			return nil, err
		}
		if err = view.room.SetReady(a.PlayerID, false, view.at); err != nil {
			return nil, err
		}
		view.state.AddNotice(d.NoticeRecord{Function: d.NoticeTeamSelect, Actor: int64(a.PlayerID), CampaignID: request.CampaignID, SubID: request.SubID})
		return map[string]any{}, nil
	})
}

func (s Mode) pickHero(c context.Context, q tx.Queryer, view *roomView, team *d.TeamFight, player identity.PlayerID, request FormationRequest) error {
	roster, err := s.rosterRows(c, q, s.Heroes, player, view.at, "49", "heros")
	if err != nil {
		return err
	}
	row, owned := roster[strconv.FormatInt(request.PartnerID, 10)]
	if !owned {
		return fmt.Errorf("%w: hero %d not owned", d.ErrRefused, request.PartnerID)
	}
	used, err := fieldedTableIDs(view, team, player, int(request.Position))
	if err != nil {
		return err
	}
	if used[tableIDOf(row, request.PartnerID)] {
		return fmt.Errorf("%w: duplicate hero", d.ErrDuplicateGirl)
	}
	if err = view.state.CanField(int64(player), request.PartnerID, int(request.Position), team.Pick(int64(player)).Heroes); err != nil {
		return err
	}
	raw, err := json.Marshal(row)
	if err != nil {
		return err
	}
	team.SetHero(int64(player), int(request.Position), request.PartnerID, raw)
	return nil
}

// fieldedTableIDs are the hero table ids already in the team, leaving out the
// position being replaced.
func fieldedTableIDs(view *roomView, team *d.TeamFight, player identity.PlayerID, replacing int) (map[int64]bool, error) {
	used := map[int64]bool{}
	for _, member := range view.room.Members() {
		pick := team.Pick(int64(member))
		for index, row := range pick.Rows {
			if member == player && index+1 == replacing || pick.Heroes[index] == 0 {
				continue
			}
			var fielded map[string]any
			if err := json.Unmarshal(row, &fielded); err != nil {
				return nil, err
			}
			used[tableIDOf(fielded, pick.Heroes[index])] = true
		}
	}
	return used, nil
}

func (s Mode) pickPet(c context.Context, q tx.Queryer, view *roomView, team *d.TeamFight, player identity.PlayerID, petID int64) error {
	if s.Pets == nil {
		return d.ErrUnavailable
	}
	pets, err := s.rosterRows(c, q, s.Pets, player, view.at, "780", "pets")
	if err != nil {
		return err
	}
	row, owned := pets[strconv.FormatInt(petID, 10)]
	if !owned {
		return fmt.Errorf("%w: pet %d not owned", d.ErrRefused, petID)
	}
	raw, err := json.Marshal(row)
	if err != nil {
		return err
	}
	team.SetPet(int64(player), petID, raw)
	return nil
}

// rosterRows reads one stock roster key as rows by partner or pet id; heroes
// arrive as a map and pets as a list.
func (s Mode) rosterRows(c context.Context, q tx.Queryer, source Heroes, player identity.PlayerID, at time.Time, key, field string) (map[string]map[string]any, error) {
	detail := map[string]any{}
	if err := source.OverlayMID1(c, q, identity.ActorContext{PlayerID: player}, false, at, detail); err != nil {
		return nil, err
	}
	body, _ := detail[key].(map[string]any)
	rows := map[string]map[string]any{}
	switch listed := body[field].(type) {
	case map[string]any:
		for id, raw := range listed {
			if row, ok := raw.(map[string]any); ok {
				rows[id] = row
			}
		}
	case []any:
		for _, raw := range listed {
			if row, ok := raw.(map[string]any); ok {
				rows[fmt.Sprint(row["pet_id"])] = row
			}
		}
	}
	return rows, nil
}

func tableIDOf(row map[string]any, fallback int64) int64 {
	switch id := row["table_id"].(type) {
	case int64:
		return id
	case float64:
		return int64(id)
	}
	return fallback
}

// TeamPrepare answers 2378: it toggles the caller's readiness, which the room
// core keeps as the seat's ready flag the Combat admission checks.
func (s Mode) TeamPrepare(c context.Context, a identity.ActorContext, campaignID, subID int64, op operation.Context) (map[string]any, error) {
	return s.update(c, a, op, func(_ context.Context, _ gen.TimedScope, view *roomView) (map[string]any, error) {
		team, err := teamStage(view, campaignID, subID)
		if err != nil {
			return nil, err
		}
		if !team.Selecting() || team.Fighting() {
			return nil, fmt.Errorf("%w: formation is not open", d.ErrRefused)
		}
		if len(team.Pick(int64(a.PlayerID)).Fielded()) < 1 {
			return nil, fmt.Errorf("%w: no hero picked", d.ErrRefused)
		}
		ready := team.Toggle(int64(a.PlayerID))
		if err = view.room.SetReady(a.PlayerID, ready, view.at); err != nil {
			return nil, err
		}
		view.state.AddNotice(d.NoticeRecord{Function: d.NoticeTeamPrepare, Actor: int64(a.PlayerID), CampaignID: campaignID, SubID: subID})
		return map[string]any{}, nil
	})
}

// StartTeamFight answers 2377: the start player starts one Combat attempt with
// every member fielded, convener first, resolves it outside the locks and
// settles every member once. A repeat returns the stored report and never
// admits again.
func (s Mode) StartTeamFight(c context.Context, a identity.ActorContext, campaignID, subID int64, op operation.Context) (map[string]any, error) {
	op, err := s.pin(c, op)
	if err != nil {
		return nil, err
	}
	var attemptID string
	var replay map[string]any
	_, err = s.update(c, a, op, func(c context.Context, sc gen.TimedScope, view *roomView) (map[string]any, error) {
		stored, err := s.storedFight(c, sc.Tx, a, view, campaignID, subID)
		if err != nil || stored != nil {
			replay = stored
			return nil, err
		}
		attemptID, err = s.startAttempt(c, sc, a, view, campaignID, subID)
		return nil, err
	})
	if err != nil || replay != nil {
		return replay, err
	}
	attempt, err := ids.ParseUUID(attemptID)
	if err != nil {
		return nil, d.ErrInvalid
	}
	// startAttempt admits only the team's frozen start player, so this request
	// is the initiator's and builds the client battle decision
	// (CLIENT_BATTLE_ROUTE_V3 ruling 3).
	decision := cb.RequestClientBattle(c, a, cd.ModeOccultTeam)
	if _, err = s.Combat.ResolveForClientBattle(c, op, attempt, decision); err != nil {
		if cb.IsClientBattleRequired(err) {
			return nil, err
		}
		if !errors.Is(err, cd.ErrResolverPermanent) {
			return nil, err
		}
		return nil, errors.Join(err, s.closeUnresolvedTeam(c, a, op, attempt))
	}
	return s.update(c, a, op, func(c context.Context, sc gen.TimedScope, view *roomView) (map[string]any, error) {
		stored, err := s.storedFight(c, sc.Tx, a, view, campaignID, subID)
		if err != nil || stored != nil {
			return stored, err
		}
		return s.settleAttempt(c, sc, a, view, attempt)
	})
}

// closeUnresolvedTeam ends a team fight the resolver can never finish and
// returns the stage to selection, so the next start freezes a new attempt.
func (s Mode) closeUnresolvedTeam(c context.Context, a identity.ActorContext, op operation.Context, attempt ids.UUID) error {
	_, err := s.update(c, a, op, func(c context.Context, sc gen.TimedScope, view *roomView) (map[string]any, error) {
		team := view.state.Team
		if team == nil || team.AttemptID != attempt.String() {
			return nil, fmt.Errorf("%w: the team fight is gone", d.ErrRefused)
		}
		if _, err := s.Combat.CloseTx(c, sc.Tx, cb.TerminalRequest{Locator: teamLocator(view.room.ID, view.room.LogicalServerID),
			GenerationRef: teamGeneration(view.room.ID, *team), TerminalKind: teamClosedKind,
			SemanticReceiptID: teamClosedReceipt(attempt.String()), At: view.at}); err != nil {
			return nil, err
		}
		team.AttemptID, team.FightStartedAt = "", 0
		return map[string]any{}, nil
	})
	return err
}

// storedFight answers a repeated 2377 of a settled stage from its stored report.
func (s Mode) storedFight(c context.Context, q tx.Queryer, a identity.ActorContext, view *roomView, campaignID, subID int64) (map[string]any, error) {
	team := view.state.Team
	if team == nil || !team.Settled() || team.CampaignID != campaignID || team.SubID != subID {
		return nil, nil
	}
	if team.StartPlayer != int64(a.PlayerID) {
		return nil, fmt.Errorf("%w: only the start player replays", d.ErrRefused)
	}
	return s.storedReport(c, q, a, team.ReportKey, view.at)
}

func (s Mode) startAttempt(c context.Context, sc gen.TimedScope, a identity.ActorContext, view *roomView, campaignID, subID int64) (string, error) {
	team, err := teamStage(view, campaignID, subID)
	if err != nil {
		return "", err
	}
	if team.StartPlayer != int64(a.PlayerID) {
		return "", fmt.Errorf("%w: only the start player starts", d.ErrRefused)
	}
	if team.AttemptID != "" {
		return team.AttemptID, nil
	}
	members := memberIDs(view)
	if !team.Selecting() || len(team.Accepted) != len(members) || !team.AllPrepared(members) {
		return "", fmt.Errorf("%w: team is not ready", d.ErrRefused)
	}
	campaign, ok := view.catalog.Campaign(team.CampaignID)
	if !ok {
		return "", d.ErrUnavailable
	}
	started, err := s.startTeamAttempt(c, sc, a, view, *team, campaign)
	if err != nil {
		return "", err
	}
	team.AttemptID = started.Attempt.ID.String()
	team.FightStartedAt = view.at.Unix()
	return team.AttemptID, nil
}

// teamRoster is the start player first, then the others in seat order.
func teamRoster(view *roomView, startPlayer int64) []identity.PlayerID {
	roster := []identity.PlayerID{identity.PlayerID(startPlayer)}
	for _, member := range view.room.Members() {
		if int64(member) != startPlayer {
			roster = append(roster, member)
		}
	}
	return roster
}

func (s Mode) startTeamAttempt(c context.Context, sc gen.TimedScope, a identity.ActorContext, view *roomView, team d.TeamFight, campaign d.Campaign) (cb.Started, error) {
	index, err := stageOf(campaign, team.SubID)
	if err != nil {
		return cb.Started{}, err
	}
	waves, err := s.Combat.MonsterWaves(campaign.FightIDs[index])
	if err != nil {
		return cb.Started{}, err
	}
	carried := view.state.StagesOf(team.CampaignID)[index].Enemies
	if carried == nil {
		carried = map[string]d.EnemyStatus{}
	}
	roster := teamRoster(view, team.StartPlayer)
	parameters, err := cd.CanonicalJSON(map[string]any{"enemy_status": carried, "member_status": memberStatuses(view.state, team, roster)})
	if err != nil {
		return cb.Started{}, err
	}
	battle := cb.BattleRequest{CampaignType: TeamCombatCampaignType, BattleID: campaign.FightIDs[index], WavesB: waves,
		Context: &cd.BattleContext{Transform: "MEMOIR_CARRY_V1", Parameters: parameters}}
	for position, member := range roster {
		origin := cd.OwnedSelf
		if position > 0 {
			origin = cd.OwnedMember
		}
		pick := team.Pick(int64(member))
		for _, heroID := range pick.Fielded() {
			battle.TeamA = append(battle.TeamA, cb.Participant{Origin: origin, Kind: cd.HeroActor, Player: member, Identity: heroID})
		}
		if pick.PetID > 0 {
			battle.PetsA = append(battle.PetsA, cb.Participant{Origin: cd.OwnedSelf, Kind: cd.PetActor, Player: member, Identity: pick.PetID})
		}
	}
	op := sc.Operation.Operation()
	revision, _ := op.Policies.Get("content")
	scope, err := ca.NewCoherentReadScope(tx.Scope{Tx: sc.Tx, Operation: op, Attempt: sc.Attempt, Options: sc.Options}, revision, view.at)
	if err != nil {
		return cb.Started{}, err
	}
	return s.Combat.StartTx(c, sc.Tx, scope, cb.StartRequest{Mode: cd.ModeOccultTeam, Actor: a, Locator: teamLocator(view.room.ID, view.room.LogicalServerID), GenerationRef: teamGeneration(view.room.ID, team),
		StartFingerprint: teamFingerprint(view.room.ID, team), ResultDeadline: view.at.Add(d.FightSeconds * time.Second), Battle: battle,
		TrustProfile: cd.MustMode(cd.ModeOccultTeam).NewAttemptTrust(), Members: roster})
}

func (s Mode) settleAttempt(c context.Context, sc gen.TimedScope, a identity.ActorContext, view *roomView, attempt ids.UUID) (map[string]any, error) {
	team := view.state.Team
	if team == nil || team.AttemptID != attempt.String() {
		return nil, fmt.Errorf("%w: the team fight is gone", d.ErrRefused)
	}
	locator := teamLocator(view.room.ID, view.room.LogicalServerID)
	terminal, err := s.Combat.TerminalTx(c, sc.Tx, cb.TerminalRequest{Locator: locator, GenerationRef: teamGeneration(view.room.ID, *team), TerminalKind: teamTerminalKind,
		SemanticReceiptID: teamReceipt(attempt.String()), At: view.at})
	if err != nil {
		return nil, err
	}
	if terminal.Replayed {
		return nil, nil
	}
	for _, member := range view.roster() {
		if _, err = s.Combat.SettleMemberTx(c, sc.Tx, cb.MemberSettleRequest{Locator: locator, AttemptID: attempt, Member: member,
			SemanticReceiptID: teamMemberReceipt(attempt.String(), member), At: view.at}); err != nil {
			return nil, err
		}
	}
	snapshot, err := s.Combat.SnapshotTx(c, sc.Tx, attempt)
	if err != nil {
		return nil, err
	}
	enemies, members, err := teamEndStates(terminal.Report, snapshot)
	if err != nil {
		return nil, err
	}
	view.state.RecordTeamHeroes(members)
	finalTeam := teamCampaignHeroes(view, team)
	view.state.RecordCampaignHeroes(team.CampaignID, finalTeam)
	result, err := view.state.ApplyTeamResult(terminal.Resolution.Outcome.Star, enemies)
	if err != nil {
		return nil, err
	}
	if campaign, known := view.catalog.Campaign(team.CampaignID); known {
		if err = s.applyClearEvents(c, sc, a, view, campaign, finalTeam); err != nil {
			return nil, err
		}
	}
	awards := map[identity.PlayerID][]d.Reward{}
	if result.Won {
		if awards, err = s.settleCleared(c, sc, a, view); err != nil {
			return nil, err
		}
	}
	report, err := withStar(terminal.Report, terminal.Resolution.Outcome.Star)
	if err != nil {
		return nil, err
	}
	reportKey := attempt.String()
	if err = s.storeReport(c, sc.Tx, view, reportKey, report, awards, awardDetailOf(view, result.Score)); err != nil {
		return nil, err
	}
	entry := logEntry(view.at, battleLogType, team.CampaignID, view.roster()...)
	if err = s.Store.InsertLogTx(c, sc.Tx, int64(view.room.LogicalServerID), view.room.ID, battleLogType, a.PlayerID, mustJSON(entry), view.at); err != nil {
		return nil, err
	}
	campaignID, subID := team.CampaignID, team.SubID
	view.state.Conclude(reportKey)
	view.state.AddNotice(d.NoticeRecord{Function: d.NoticeTeamFight, Actor: int64(a.PlayerID), CampaignID: campaignID, SubID: subID, ReportKey: reportKey})
	view.state.AddNotice(d.NoticeRecord{Function: d.NoticeFightStatus, Actor: int64(a.PlayerID), CampaignID: campaignID})
	if err = s.unreadyAll(view); err != nil {
		return nil, err
	}
	// Each frozen member's own heroes; the counter lock is last.
	for _, member := range view.roster() {
		if err = s.BattleObserver.ObserveBattleTx(c, sc.Tx, member, frozenPartners(snapshot, member), view.at); err != nil {
			return nil, err
		}
	}
	body := map[string]any{"battle_report": string(report), "award_info": map[string]any{"awards": rewardRows(awards[a.PlayerID])}}
	return body, s.fillState(c, sc, a, view, body, result.Score)
}

// frozenPartners is the owned hero roster the attempt froze for one player:
// borrowed, template and foreign actors never count.
func frozenPartners(snapshot cd.Snapshot, player identity.PlayerID) []int64 {
	partners := make([]int64, 0, len(snapshot.Battle.TeamA))
	for _, actor := range snapshot.Battle.TeamA {
		if actor.Kind != cd.HeroActor || identity.PlayerID(actor.Player) != player {
			continue
		}
		if actor.Origin != cd.OwnedSelf && actor.Origin != cd.OwnedMember {
			continue
		}
		partners = append(partners, actor.Identity)
	}
	return partners
}

func (s Mode) unreadyAll(view *roomView) error {
	for _, member := range view.room.Members() {
		if err := view.room.SetReady(member, false, view.at); err != nil {
			return err
		}
	}
	return nil
}

// memberStatuses is each fielded girl's saved status, keyed as MEMOIR_CARRY_V1
// looks it up. A girl with no saved status starts full.
func memberStatuses(state d.RunState, team d.TeamFight, roster []identity.PlayerID) map[string]any {
	statuses := map[string]any{}
	for _, member := range roster {
		for _, heroID := range team.Pick(int64(member)).Fielded() {
			status, recorded := state.Status(int64(member), heroID)
			if !recorded {
				continue
			}
			statuses[memberStatusKey(int64(member), heroID)] = map[string]any{"hp": status.HP, "mp": status.MP, "is_reborn": 0}
		}
	}
	return statuses
}

func memberStatusKey(playerID, heroID int64) string {
	return strconv.FormatInt(playerID, 10) + ":" + strconv.FormatInt(heroID, 10)
}

// teamEndStates reads MEMOIR_CARRY_V1's end state of each fighter. Monsters are
// keyed by table id (Occult fights list no monster twice); the girls get their
// HP limit from the frozen battle.
func teamEndStates(report []byte, snapshot cd.Snapshot) (map[string]d.EnemyStatus, []d.TeamHeroStatus, error) {
	var parsed struct {
		Fighter map[string]struct {
			Summon int `json:"summon_type"`
			Hero   struct {
				TableID   int64 `json:"table_id"`
				PartnerID int64 `json:"partner_id"`
				PlayerID  int64 `json:"player_id"`
			} `json:"hero"`
			Final *d.EnemyStatus `json:"memoir_final_status"`
		} `json:"fighter"`
	}
	if err := json.Unmarshal(report, &parsed); err != nil {
		return nil, nil, fmt.Errorf("%w: team report", d.ErrUnavailable)
	}
	limits := map[string]int64{}
	for _, actor := range snapshot.Battle.TeamA {
		limit, known := cd.FrozenHP(actor.BattleTotals)
		if actor.Kind == cd.HeroActor && known {
			limits[memberStatusKey(actor.Player, actor.Identity)] = int64(math.Ceil(limit))
		}
	}
	enemies := map[string]d.EnemyStatus{}
	members := []d.TeamHeroStatus{}
	for key, fighter := range parsed.Fighter {
		if fighter.Summon != 0 || fighter.Final == nil {
			continue
		}
		if strings.HasPrefix(key, "B|") && fighter.Hero.TableID > 0 {
			enemies[strconv.FormatInt(fighter.Hero.TableID, 10)] = *fighter.Final
		}
		if strings.HasPrefix(key, "A|") && fighter.Hero.PartnerID > 0 {
			members = append(members, d.TeamHeroStatus{PlayerID: fighter.Hero.PlayerID, HeroID: fighter.Hero.PartnerID, HP: fighter.Final.HP, MP: fighter.Final.MP,
				LimitHP: limits[memberStatusKey(fighter.Hero.PlayerID, fighter.Hero.PartnerID)]})
		}
	}
	return enemies, members, nil
}

// withStar makes sure the report carries the star the replay window reads.
func withStar(report []byte, star int64) ([]byte, error) {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(report, &fields); err != nil {
		return nil, fmt.Errorf("%w: team report", d.ErrUnavailable)
	}
	if _, present := fields["star"]; !present {
		fields["star"] = json.RawMessage(strconv.FormatInt(star, 10))
	}
	return json.Marshal(fields)
}

type storedContent struct {
	BattleReport string                      `json:"battle_report"`
	Awards       map[string][]map[string]any `json:"awards"`
	AwardDetail  *awardDetail                `json:"award_detail,omitempty"`
}

func (s Mode) storeReport(c context.Context, t tx.Tx, view *roomView, reportKey string, report []byte, awards map[identity.PlayerID][]d.Reward, detail awardDetail) error {
	content := storedContent{BattleReport: string(report), Awards: map[string][]map[string]any{}, AwardDetail: &detail}
	for member, rewards := range awards {
		content.Awards[numberKey(int64(member))] = rewardRows(rewards)
	}
	raw, err := json.Marshal(content)
	if err != nil {
		return err
	}
	return s.Store.InsertReportTx(c, t, reportKey, int64(view.room.LogicalServerID), view.room.ID, memberIDs(view), string(raw), view.at)
}

// storedReport reads a report for a member only; anyone else gets the refusal.
func (s Mode) storedReport(c context.Context, q tx.Queryer, a identity.ActorContext, reportKey string, at time.Time) (map[string]any, error) {
	raw, found, err := s.Store.ReadReportTx(c, q, reportKey, int64(a.LogicalServerID), a.PlayerID, at)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, fmt.Errorf("%w: no such report", d.ErrRefused)
	}
	var content storedContent
	if err = json.Unmarshal([]byte(raw), &content); err != nil {
		return nil, d.ErrUnavailable
	}
	awards := content.Awards[numberKey(int64(a.PlayerID))]
	if awards == nil {
		awards = []map[string]any{}
	}
	info := map[string]any{"awards": awards}
	if content.AwardDetail != nil {
		info["award_detail"] = content.AwardDetail.fields()
	}
	return map[string]any{"battle_report": content.BattleReport, "award_info": info}, nil
}

// TeamReport answers 2382: the stored report of a fight the caller was in, in the
// shape the replay window reads (battle_report[1].report).
func (s Mode) TeamReport(c context.Context, a identity.ActorContext, reportKey string, op operation.Context) (map[string]any, error) {
	if reportKey == "" {
		return nil, d.ErrInvalid
	}
	var out map[string]any
	_, _, err := s.Timed.Run(c, op, profile(), tx.Options{Isolation: tx.RepeatableRead, ReadOnly: true}, readRetry(), nil, func(c context.Context, sc gen.TimedScope) error {
		loaded, err := s.readTx(c, sc.Tx, a, sc.Operation.Operation(), sc.Operation.DecisionAt())
		if err != nil {
			return err
		}
		stored, err := s.storedReport(c, sc.Tx, a, reportKey, loaded.at)
		if err != nil {
			return err
		}
		body, err := s.stateBody(c, sc.Tx, a, loaded.catalog, loaded.scores, loaded.tickets, loaded.view)
		if err != nil {
			return err
		}
		body["battle_report"] = []map[string]any{{"report": stored["battle_report"]}}
		body["award_info"] = stored["award_info"]
		out = body
		return nil
	})
	return out, err
}

func teamLocator(roomID int64, server identity.LogicalServerID) cd.Locator {
	return cd.Locator{DomainKind: "OCCULT", AuthorityScope: fmt.Sprintf("server:%d", server), DomainLocator: fmt.Sprintf("room:%d", roomID)}
}

func teamGeneration(roomID int64, team d.TeamFight) string {
	return fmt.Sprintf("OCCULT_TEAM/%d/%d/%d/%d", roomID, team.CampaignID, team.SubID, team.Round)
}

func teamReceipt(attemptID string) string { return "occult-team:" + attemptID }

func teamClosedReceipt(attemptID string) string { return "occult-team-closed:" + attemptID }

func teamMemberReceipt(attemptID string, member identity.PlayerID) string {
	return fmt.Sprintf("occult-team:%s:%d", attemptID, member)
}

// teamFingerprint is deterministic so a replayed start is a Combat replay, not a
// new attempt: the stage is the room and the generation, while the roster and its
// picks are not (START_REPLAY_IDENTITY_V1 ruling 1; replayStartTx keeps the roster).
func teamFingerprint(roomID int64, team d.TeamFight) string {
	raw, _ := json.Marshal(struct {
		Room int64
		Team string
	}{roomID, teamGeneration(roomID, team)})
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}
