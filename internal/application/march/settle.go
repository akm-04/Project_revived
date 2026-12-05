package march

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"strconv"

	appcombat "gxb.local/backend/v2/internal/application/combat"
	gen "gxb.local/backend/v2/internal/application/generation"
	"gxb.local/backend/v2/internal/application/i5"
	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	lib "gxb.local/backend/v2/internal/domain/librarylocal"
	d "gxb.local/backend/v2/internal/domain/march"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/operation"
)

func (s Mode) Result(c context.Context, a identity.ActorContext, q Result, op operation.Context) (map[string]any, error) {
	// A drained or rejected summary still closes its attempt: the refusal flag
	// commits that close, then ErrRefused answers the dispatcher after commit.
	var refused bool
	out, err := s.run(c, a, "result", q, q.Report.Formation, op, func(c context.Context, sc gen.TimedScope, v view, r *d.Run) (map[string]any, error) {
		if !q.Report.Finite() {
			return nil, d.ErrInvalid
		}
		if r.Pending == "" {
			if len(r.LastResult) == 0 {
				refused = true
				return map[string]any{"error_code": 1}, nil
			}
			out := map[string]any{}
			if err := json.Unmarshal(r.LastResult, &out); err != nil {
				return nil, err
			}
			out["error_code"] = cd.FightExistCode
			if err := s.fillStatuses(c, sc.Tx, a, sc.Operation.DecisionAt(), out); err != nil {
				return nil, err
			}
			return out, nil
		}
		if len(q.Report.Formation) == 0 {
			q.Report.Formation = append([]int64{}, r.Formation...)
		}
		if !sameFormation(q.Report.Formation, r.Formation) || q.CostDrink < 0 || q.CostDrink > r.Drinks {
			return nil, d.ErrRefused
		}
		attested, err := s.Combat.AttestReportTx(c, sc.Tx, appcombat.ReportRequest{Locator: locator(a), GenerationRef: r.Pending, TerminalKind: "MARCH_RESULT", At: sc.Operation.DecisionAt(), Policy: reportPolicy, Report: q.Report})
		if err != nil {
			return nil, err
		}
		if attested.Drained {
			r.Pending = ""
			refused = true
			return map[string]any{"error_code": 1}, nil
		}
		if attested.Attestation.Verdict == cd.VerdictRejected {
			r.Pending = ""
			refused = true
			return map[string]any{"error_code": 1}, nil
		}
		if err = r.ApplyReport(q.Report, q.CostDrink); err != nil {
			return nil, err
		}
		if q.Report.Win {
			if r.Rewards == nil {
				r.Rewards = map[string][]any{}
			}
			frozen, err := s.freezeReward(c, v, *r, sc, a.LogicalServerID, r.NextStage())
			if err != nil {
				return nil, err
			}
			r.Rewards[strconv.FormatInt(r.NextStage(), 10)] = frozen
		}
		c, err = s.Facts.PrepareTx(c, sc.Tx, a.PlayerID, sc.Operation)
		if err != nil {
			return nil, err
		}
		if err = s.Facts.RecordTx(c, sc.Tx, sc.Operation.Operation(), objective.Fact{PlayerID: a.PlayerID, SourceDomain: "march", SourceBusinessKey: attested.Attempt.ID.String(), Kind: "MARCH_FINISHED", Delta: 1}); err != nil {
			return nil, err
		}
		out := r.Projection()
		out["win"] = q.Report.Win
		out["enemy_status"] = r.Enemies[r.Passed].Rows()
		if q.Report.Win {
			out["reward"] = r.Rewards[strconv.FormatInt(r.NextStage(), 10)]
		}
		// LastResult replays this reply from the saved run, so it keeps only
		// carried state; the read-time fresh rows are added after the save.
		r.LastResult, err = json.Marshal(out)
		if err != nil {
			return nil, err
		}
		if err = s.fillStatuses(c, sc.Tx, a, sc.Operation.DecisionAt(), out); err != nil {
			return nil, err
		}
		if err = s.BattleCounts.ObserveBattleTx(c, sc.Tx, a.PlayerID, q.Report.Formation, sc.Operation.DecisionAt()); err != nil {
			return nil, err
		}
		// A-206 R7: each owned girl in a winning Champion formation advances
		// mission 1004. Rented girls never appear in the frozen formation.
		if q.Report.Win {
			for _, partnerID := range championMissionPartners(q.Report.Formation) {
				if err = s.PartnerMissions.ObservePartnerMissionTx(c, sc.Tx, a.PlayerID, partnerID, lib.ChampionMissionID, sc.Operation.DecisionAt()); err != nil {
					return nil, err
				}
			}
		}
		return out, nil
	})
	if err == nil && (refused || refusalReply(out)) {
		err = fmt.Errorf("%w: summary rejected or no open attempt", d.ErrRefused)
	}
	return out, err
}

// championMissionPartners lists the formation's owned girl ids in ascending
// order, skipping empty slots.
func championMissionPartners(formation []int64) []int64 {
	partners := make([]int64, 0, len(formation))
	for _, partnerID := range formation {
		if partnerID > 0 {
			partners = append(partners, partnerID)
		}
	}
	slices.Sort(partners)
	return partners
}

// refusalReply recognises a committed refusal replayed from its receipt; 30005
// (FightExistCode) stays a 200 success reply.
func refusalReply(out map[string]any) bool {
	switch code := out["error_code"].(type) {
	case int64:
		return code == 1
	case float64:
		return code == 1
	case json.Number:
		return code.String() == "1"
	default:
		return false
	}
}

func (s Mode) freezeReward(c context.Context, v view, r d.Run, sc gen.TimedScope, server identity.LogicalServerID, stage int64) ([]any, error) {
	manaMultiplier, marchCoinMultiplier, err := s.rewardMultipliers(c, sc.Tx, server, sc.Operation.DecisionAt())
	if err != nil {
		return nil, err
	}
	rng := cd.NewStream(sc.Operation.Operation().Derive("march.stage-reward/v1", uint64(stage)))
	rows := []any{}
	for _, item := range v.catalog.Draw(false, r.LifetimeChests+1, rng) {
		rows = append(rows, map[string]any{"table_id": item[0], "item_num": item[1]})
	}
	mana := float64(v.level*v.catalog.Policy.ManaPerLevel) * v.catalog.Factors("expedition_mana_param")[stage-1]
	mana *= float64(9500+rng.Uniform(1001)) / 10000
	manaAmount := int64(mana)
	if manaMultiplier > 1 && manaAmount > math.MaxInt64/manaMultiplier {
		return nil, d.ErrUnavailable
	}
	marchCoinAmount := v.catalog.Policy.MarchCoin
	if marchCoinMultiplier > 1 && marchCoinAmount > math.MaxInt64/marchCoinMultiplier {
		return nil, d.ErrUnavailable
	}
	rows = append(rows, map[string]any{"table_id": int64(-1), "mana": true, "item_num": manaAmount * manaMultiplier}, map[string]any{"table_id": int64(-1), "march_coin": true, "item_num": marchCoinAmount * marchCoinMultiplier})
	return rows, nil
}
func (s Mode) Chest(c context.Context, a identity.ActorContext, stage int64, op operation.Context) (map[string]any, error) {
	return s.run(c, a, "chest", stage, nil, op, func(c context.Context, sc gen.TimedScope, v view, r *d.Run) (map[string]any, error) {
		key := strconv.FormatInt(stage, 10)
		if granted, ok := r.ChestReplies[key]; ok && stage <= r.Passed {
			return map[string]any{"map_info": r.Projection()["map_info"], "hero_status": map[string]any{}, "rewards": granted}, nil
		}
		if !r.Won || stage != r.NextStage() {
			return nil, d.ErrRefused
		}
		rows, ok := r.Rewards[key]
		if !ok {
			return nil, d.ErrUnavailable
		}
		c, err := s.Facts.PrepareTx(c, sc.Tx, a.PlayerID, sc.Operation)
		if err != nil {
			return nil, err
		}
		awards, plan, err := s.awardPlan(c, sc, a, v, "stage/"+key, rows)
		if err != nil {
			return nil, err
		}
		if err = s.settleAwards(c, sc, a, plan); err != nil {
			return nil, err
		}
		if err = r.AdvanceChest(stage); err != nil {
			return nil, err
		}
		if r.ChestReplies == nil {
			r.ChestReplies = map[string][]any{}
		}
		r.ChestReplies[key] = awards
		// onUpdateMarch_ merges the actual item/hero rewards before the popup.
		out := map[string]any{"map_info": r.Projection()["map_info"], "hero_status": map[string]any{}, "rewards": awards}
		return out, nil
	})
}
func (s Mode) Extra(c context.Context, a identity.ActorContext, op operation.Context) (map[string]any, error) {
	return s.run(c, a, "extra", struct{}{}, nil, op, func(c context.Context, sc gen.TimedScope, v view, r *d.Run) (map[string]any, error) {
		if r.Cleared() < 9 || r.Extra {
			return nil, d.ErrRefused
		}
		c, err := s.Facts.PrepareTx(c, sc.Tx, a.PlayerID, sc.Operation)
		if err != nil {
			return nil, err
		}
		rng := cd.NewStream(sc.Operation.Operation().Derive("march.extra-reward/v1", 0))
		rows := []any{}
		for _, item := range v.catalog.Draw(true, 0, rng) {
			rows = append(rows, map[string]any{"table_id": item[0], "item_num": item[1]})
		}
		cost := i5.MaterialCost{Scalars: []i5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: 50}}}
		awards, plan, err := s.awardPlan(c, sc, a, v, "extra", rows)
		if err != nil {
			return nil, err
		}
		if len(plan.Lines) == 0 {
			// An empty content roll creates no grant lock to union, so the plain
			// debit stays.
			if _, err = s.Costs.DebitMaterialCostTx(c, sc.Tx, a.PlayerID, cost, sc.Operation.Operation()); err != nil {
				return nil, err
			}
		} else {
			if s.Exchange == nil {
				return nil, d.ErrUnavailable
			}
			prepared, e := s.Exchange.PrepareMaterialExchangeGrantTx(c, sc.Tx, a, i5.MaterialExchangeRequest{Cost: cost, Restoration: plan, AllowOverflowMail: true}, sc.Operation.Operation())
			if e != nil {
				return nil, e
			}
			if _, e = s.Exchange.ApplyMaterialExchangeTx(c, sc.Tx, prepared); e != nil {
				return nil, e
			}
		}
		r.Extra = true
		r.Version++
		return map[string]any{"map_info": r.Projection()["map_info"], "hero_status": map[string]any{}, "rewards": awards}, nil
	})
}

// awardPlan resolves one frozen reward row set into the client rows and the I5
// grant plan it settles. Hero awards mutate the character owner here, before any
// I5 value write, so a paid claim can close the whole lock union first (C8).
func (s Mode) awardPlan(c context.Context, sc gen.TimedScope, a identity.ActorContext, v view, name string, rows []any) ([]any, grant.Plan, error) {
	catalog, err := s.Content.SummonCatalogTx(c, sc.Tx, v.revision)
	if err != nil {
		return nil, grant.Plan{}, err
	}
	out, lines := []any{}, []grant.Line{}
	for _, raw := range rows {
		row, ok := raw.(map[string]any)
		if !ok {
			return nil, grant.Plan{}, d.ErrUnavailable
		}
		n := number(row["item_num"])
		if n <= 0 {
			continue
		}
		scalar := ""
		if row["mana"] == true {
			scalar = "mana"
		}
		if row["march_coin"] == true {
			scalar = "march_coin"
		}
		if scalar != "" {
			lines = append(lines, grant.Line{Kind: grant.ScalarCurrency, ResourceKey: scalar, Amount: n})
			out = append(out, row)
			continue
		}
		id := number(row["table_id"])
		if _, hero := catalog.Hero(id); hero {
			if n != 1 {
				return nil, grant.Plan{}, d.ErrInvalid
			}
			h, admission, err := s.Heroes.AwardStoryPartnerTx(c, sc.Tx, a.PlayerID, id, v.revision, sc.Operation.Operation())
			if err != nil {
				return nil, grant.Plan{}, err
			}
			if admission == nil {
				stone, err := catalog.Fragments(id)
				if err != nil {
					return nil, grant.Plan{}, err
				}
				id, n = stone[0], stone[1]
				out = append(out, map[string]any{"table_id": id, "item_num": n, "is_partner": false, "to_stone": true})
			} else {
				wire, err := s.HeroWire(h)
				if err != nil {
					return nil, grant.Plan{}, err
				}
				wire["is_partner"] = true
				out = append(out, wire)
				continue
			}
		} else {
			out = append(out, map[string]any{"table_id": id, "item_num": n, "is_partner": false})
		}
		lines = append(lines, grant.Line{Kind: grant.StackItem, ItemID: id, Amount: n})
	}
	if len(lines) == 0 {
		return out, grant.Plan{}, nil
	}
	op := sc.Operation.Operation()
	return out, grant.Plan{PlayerID: a.PlayerID, Source: grant.SourceIdentity{Domain: "march", Operation: name, BusinessKey: fmt.Sprintf("march:%s:%s", op.ID.String(), name), Occurrence: op.ID.String(), PolicyVersion: d.PolicyID}, Lines: lines}, nil
}

// settleAwards grants one plan built by awardPlan through the plain I5 seam.
func (s Mode) settleAwards(c context.Context, sc gen.TimedScope, a identity.ActorContext, plan grant.Plan) error {
	if len(plan.Lines) == 0 {
		return nil
	}
	_, err := s.Grants.SettleGrantTx(c, sc.Tx, a, plan, sc.Operation.Operation(), i5.GrantTxOptions{AllowOverflowMail: true})
	return err
}
