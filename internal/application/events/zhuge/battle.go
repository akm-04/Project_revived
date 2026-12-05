package zhuge

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	ca "gxb.local/backend/v2/internal/application/characterasset"
	combat "gxb.local/backend/v2/internal/application/combat"
	appevents "gxb.local/backend/v2/internal/application/events"
	gen "gxb.local/backend/v2/internal/application/generation"
	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/events"
	d "gxb.local/backend/v2/internal/domain/events/zhuge"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/receipt"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// zhugeTerminalKind is the 2198 type 7 terminal kind; the report stays with
// the attempt and the reply is stored in the MID receipt.
const zhugeTerminalKind = "ZHUGE_ENEMY_SETTLED"

// battleResultWindow is the attempt's result deadline; a type 7 request
// resolves inside its own call, so the window only bounds a crash.
const battleResultWindow = time.Hour

// endDialogBattle runs 2198 type 7 in the two-transaction arena shape: a
// serializable START (idempotent per stage), the resolver outside locks, then
// the receipt-bound terminal and the event transition. The state row is locked
// in both transactions; the second validation runs under that lock, so a
// concurrent settlement of the same point refuses before the terminal.
func (s Service) endDialogBattle(c context.Context, a identity.ActorContext, q EndDialogRequest, op operation.Context, revision string) (map[string]any, error) {
	if s.Combat == nil {
		return nil, fmt.Errorf("%w: combat is not composed", d.ErrUnavailable)
	}
	// CLIENT_BATTLE_ROUTE_V3 ruling 3: 2198 is the authenticated request that
	// starts and finishes the fight, so only it builds the client battle decision.
	requestBattle := appevents.NewRequestBattle(c, a, cd.ModeZhugeEnemy)
	id := receipt.Identity{OwnerKind: "player", OwnerKey: strconv.FormatInt(int64(a.PlayerID), 10), Domain: "events", Operation: "zhuge-2198", SemanticKey: op.ID.String()}
	fingerprint, err := receipt.FingerprintRequest(q)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	settled := false
	var stage d.BattleStage
	var started combat.Started
	_, _, err = s.Timed.Run(c, op, modeProfile(), tx.Options{Isolation: tx.Serializable}, retry(), nil, func(c context.Context, sc gen.TimedScope) error {
		state, catalog, occurrence, err := s.battleScope(c, sc, a)
		if err != nil {
			return err
		}
		stored, found, err := s.Receipts.FindTx(c, sc.Tx, id)
		if err != nil {
			return err
		}
		if found {
			if stored.RequestFingerprint != fingerprint {
				return &receipt.ConflictError{Identity: id}
			}
			settled = true
			return json.Unmarshal(stored.ResultPayload, &out)
		}
		selection, err := d.SelectBattleTeam(state, catalog, q.EventID, q.DialogID, q.Index, q.Params)
		if err != nil {
			return err
		}
		stars, err := s.battleStars(c, sc, a.PlayerID, state)
		if err != nil {
			return err
		}
		stage = d.BattleStage{OccurrenceID: occurrence.ID, PlayerID: int64(a.PlayerID), Index: q.Index, EventID: q.EventID, DialogID: q.DialogID, FightID: selection.FightID}
		request, err := s.battleStartRequest(sc, a, stage, selection, stars)
		if err != nil {
			return err
		}
		coherent, err := ca.NewCoherentReadScope(tx.Scope{Tx: sc.Tx, Operation: sc.Operation.Operation(), Attempt: sc.Attempt, Options: sc.Options}, revision, sc.Operation.DecisionAt())
		if err != nil {
			return err
		}
		started, err = s.Combat.StartTx(c, sc.Tx, coherent, request)
		return err
	})
	if err != nil {
		return nil, err
	}
	if settled {
		return out, nil
	}
	resolved, err := requestBattle.Resolve(c, s.Combat, op, started.Attempt.ID)
	if err != nil {
		return nil, err
	}
	battle, err := battleResult(resolved.Report, resolved.Resolution.Outcome.Star)
	if err != nil {
		return nil, err
	}
	_, result, err := s.Timed.Run(c, op, modeProfile(), tx.Options{Isolation: tx.Serializable}, retry(), timedReceipt{receipt.Resolver{Reader: s.ReceiptRead, Identity: id, Fingerprint: fingerprint}}, func(c context.Context, sc gen.TimedScope) error {
		state, catalog, occurrence, err := s.battleScope(c, sc, a)
		if err != nil {
			return err
		}
		stored, found, err := s.Receipts.FindTx(c, sc.Tx, id)
		if err != nil {
			return err
		}
		if found {
			if stored.RequestFingerprint != fingerprint {
				return &receipt.ConflictError{Identity: id}
			}
			return json.Unmarshal(stored.ResultPayload, &out)
		}
		selection, err := d.SelectBattleTeam(state, catalog, q.EventID, q.DialogID, q.Index, q.Params)
		if err != nil {
			return err
		}
		if _, err := s.Combat.TerminalTx(c, sc.Tx, combat.TerminalRequest{Locator: stage.Locator(), GenerationRef: stage.GenerationRef(),
			TerminalKind: zhugeTerminalKind, SemanticReceiptID: id.SemanticKey, At: sc.Operation.DecisionAt()}); err != nil {
			return err
		}
		stream := cd.NewStream(sc.Operation.Operation().Derive("events.zhuge/2198/v1/"+strconv.FormatInt(int64(a.PlayerID), 10), 0))
		transition, err := d.EndDialog(state, catalog, q.EventID, q.DialogID, q.Index, q.Params, battle, stream, sc.Operation.DecisionAt().Unix())
		if err != nil {
			return err
		}
		if err := s.settleTransition(c, sc, a, occurrence, "2198", revision, transition, fingerprint, id, &out); err != nil {
			return err
		}
		return s.observeBattle(c, sc, a.PlayerID, selection)
	})
	if err == nil && result.Reconciled {
		stored, ok := result.Evidence.(receipt.Receipt)
		if !ok {
			return nil, d.ErrUnavailable
		}
		err = json.Unmarshal(stored.ResultPayload, &out)
	}
	return out, err
}

// observeBattle feeds the Girls Log G2 counter with the owned heroes that
// fought. Rentals and pets are excluded (P-GL1); the counter row lock is last.
func (s Service) observeBattle(c context.Context, sc gen.TimedScope, player identity.PlayerID, selection d.BattleSelection) error {
	if s.BattleCounts == nil {
		return nil
	}
	owned := make([]int64, 0, len(selection.Heroes))
	for _, hero := range selection.Heroes {
		if hero.PartnerType == 0 {
			owned = append(owned, hero.InitID)
		}
	}
	if len(owned) == 0 {
		return nil
	}
	return s.BattleCounts.ObserveBattleTx(c, sc.Tx, player, owned, sc.Operation.DecisionAt())
}

// battleScope is the shared read side of both 2198 type 7 transactions: the
// actor fence, the player root, the occurrence lock, the catalogue and the
// 1109 state row.
func (s Service) battleScope(c context.Context, sc gen.TimedScope, a identity.ActorContext) (d.State, d.Catalog, *events.Occurrence, error) {
	at := sc.Operation.DecisionAt()
	if err := s.Fence.FenceActorTx(c, sc.Tx, a, at); err != nil {
		return d.State{}, d.Catalog{}, nil, err
	}
	level, foundLevel, err := s.Levels.PlayerLevelTx(c, sc.Tx, a.PlayerID)
	if err != nil {
		return d.State{}, d.Catalog{}, nil, err
	}
	if !foundLevel || level < d.LevelRequirement {
		return d.State{}, d.Catalog{}, nil, fmt.Errorf("%w: level %d", d.ErrRefused, level)
	}
	roots, err := s.Players.LockPlayerRootsTx(c, sc.Tx, a.LogicalServerID, []identity.PlayerID{a.PlayerID})
	if err != nil {
		return d.State{}, d.Catalog{}, nil, err
	}
	if len(roots) != 1 {
		return d.State{}, d.Catalog{}, nil, fmt.Errorf("%w: player root", d.ErrUnavailable)
	}
	occurrence, err := s.Events.ActiveOccurrenceTx(c, sc.Tx, int64(a.LogicalServerID), d.ActivityID, at)
	if err != nil {
		return d.State{}, d.Catalog{}, nil, err
	}
	if occurrence == nil {
		return d.State{}, d.Catalog{}, nil, fmt.Errorf("%w: the activity is not running", d.ErrRefused)
	}
	locked, err := s.Events.LockOccurrenceSharedTx(c, sc.Tx, occurrence.ID)
	if err != nil {
		return d.State{}, d.Catalog{}, nil, err
	}
	if locked == nil || locked.State(at) != events.PhaseRunning {
		return d.State{}, d.Catalog{}, nil, fmt.Errorf("%w: the activity is not running", d.ErrRefused)
	}
	definition, err := s.Events.DefinitionTx(c, sc.Tx, locked.ActivityID, locked.DefinitionRevision)
	if err != nil {
		return d.State{}, d.Catalog{}, nil, err
	}
	if definition == nil || definition.Body.Archetype != events.ArchetypeMinigame {
		return d.State{}, d.Catalog{}, nil, d.ErrUnavailable
	}
	revision, _ := sc.Operation.Operation().Policies.Get("content")
	catalog, err := s.Content.EventZhugeCatalogTx(c, sc.Tx, revision)
	if err != nil {
		return d.State{}, d.Catalog{}, nil, err
	}
	day := modes.Day(at)
	initial, err := d.Initial(catalog, day)
	if err != nil {
		return d.State{}, d.Catalog{}, nil, err
	}
	state, _, err := s.Store.LockZhugeStateTx(c, sc.Tx, a.PlayerID, locked.ID, initial, at)
	if err != nil {
		return d.State{}, d.Catalog{}, nil, err
	}
	state = d.ResetDaily(state, day)
	if err := state.Validate(); err != nil {
		return d.State{}, d.Catalog{}, nil, err
	}
	return state, catalog, locked, nil
}

// battleStars reads the selected members' stars. A rented member fights at
// five stars; an owned member uses the roster's current star.
func (s Service) battleStars(c context.Context, sc gen.TimedScope, player identity.PlayerID, state d.State) (map[int64]int64, error) {
	heroes, err := s.Roster.ListHeroesTx(c, sc.Tx, player)
	if err != nil {
		return nil, err
	}
	pets, err := s.Roster.ListPetsTx(c, sc.Tx, player)
	if err != nil {
		return nil, err
	}
	stars := make(map[int64]int64, len(state.Members))
	for _, hero := range heroes {
		stars[hero.PartnerID] = hero.Star
	}
	for _, pet := range pets {
		stars[pet.PetID] = pet.Star
	}
	for _, member := range state.Members {
		if member.PartnerType == 1 || member.PartnerType == 3 {
			stars[member.InitID] = 5
		}
	}
	return stars, nil
}

// battleStartRequest builds the frozen START the resolver runs. The stage
// fingerprint excludes the chosen team (START_REPLAY_GUARD_V1): an open stage
// replays its frozen fight whatever team arrives. Owned members are frozen by
// Combat from the owner state; rented members carry the client's uncollected
// template params and the zhuge transform equalizes the A side.
func (s Service) battleStartRequest(sc gen.TimedScope, a identity.ActorContext, stage d.BattleStage, selection d.BattleSelection, stars map[int64]int64) (request combat.StartRequest, err error) {
	waves, err := s.Combat.MonsterWaves(selection.FightID)
	if err != nil || len(waves) == 0 {
		return request, fmt.Errorf("%w: battle %d lineup", d.ErrUnavailable, selection.FightID)
	}
	team := make([]combat.Participant, 0, len(selection.Heroes))
	for _, hero := range selection.Heroes {
		star, present := stars[hero.InitID]
		if !present || star <= 0 {
			return request, fmt.Errorf("%w: member %d star", d.ErrUnavailable, hero.InitID)
		}
		if hero.PartnerType == 0 {
			team = append(team, combat.Participant{Origin: cd.OwnedSelf, Kind: cd.HeroActor, Player: a.PlayerID, Identity: hero.InitID})
			continue
		}
		team = append(team, combat.Participant{Origin: cd.Template, Kind: cd.HeroActor, Identity: hero.InitID, TemplateParams: d.BattleHeroTemplate(hero, star)})
	}
	pets := make([]combat.Participant, 0, 1)
	if selection.Pet != nil {
		star, present := stars[selection.Pet.InitID]
		if !present || star <= 0 {
			return request, fmt.Errorf("%w: pet %d star", d.ErrUnavailable, selection.Pet.InitID)
		}
		if selection.Pet.PartnerType == 2 {
			pets = append(pets, combat.Participant{Origin: cd.OwnedSelf, Kind: cd.PetActor, Player: a.PlayerID, Identity: selection.Pet.InitID})
		} else {
			pets = append(pets, combat.Participant{Origin: cd.Template, Kind: cd.PetActor, Identity: selection.Pet.InitID, TemplateParams: d.BattlePetTemplate(*selection.Pet, star)})
		}
	}
	fingerprint, err := stage.Fingerprint()
	if err != nil {
		return request, err
	}
	return combat.StartRequest{Mode: cd.ModeZhugeEnemy, Actor: a, Locator: stage.Locator(), GenerationRef: stage.GenerationRef(),
		StartFingerprint: fingerprint, ResultDeadline: sc.Operation.DecisionAt().Add(battleResultWindow),
		Battle: combat.BattleRequest{CampaignType: d.BattleCampaignType, BattleID: selection.FightID, TeamA: team, PetsA: pets, WavesB: waves,
			Context: &cd.BattleContext{Transform: d.BattleTransform}}}, nil
}

// battleResult reads the resolver's report: the star decides the pass, and the
// A-side non-summon fighters the report marked dead (die_count >= 0) are the
// members the transition sacrifices.
func battleResult(report []byte, star int64) (*d.BattleResult, error) {
	if len(report) == 0 {
		return nil, d.ErrUnavailable
	}
	var parsed struct {
		Fighter map[string]map[string]json.RawMessage
	}
	decoder := json.NewDecoder(bytes.NewReader(report))
	decoder.UseNumber()
	if err := decoder.Decode(&parsed); err != nil {
		return nil, d.ErrUnavailable
	}
	dead := []int64{}
	for key, fighter := range parsed.Fighter {
		if !strings.HasPrefix(key, "A|") {
			continue
		}
		summonType := int64(0)
		if raw, present := fighter["summon_type"]; present {
			summonType, _ = battleNumber(raw)
		}
		if summonType != 0 && summonType != 4 {
			continue
		}
		dieCount, present := fighter["die_count"]
		if !present {
			continue
		}
		value, err := battleNumber(dieCount)
		if err != nil || value < 0 {
			continue
		}
		hero := map[string]json.RawMessage{}
		if raw, present := fighter["hero"]; present {
			_ = json.Unmarshal(raw, &hero)
		}
		field := "partner_id"
		if summonType == 4 {
			field = "pet_id"
		}
		initID, present := hero[field]
		if !present {
			continue
		}
		member, err := battleNumber(initID)
		if err != nil || member <= 0 {
			continue
		}
		dead = append(dead, member)
	}
	return &d.BattleResult{Report: string(report), Star: star, Dead: dead}, nil
}

func battleNumber(raw json.RawMessage) (int64, error) {
	var number json.Number
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.UseNumber()
	if err := decoder.Decode(&number); err != nil {
		return 0, err
	}
	return number.Int64()
}
