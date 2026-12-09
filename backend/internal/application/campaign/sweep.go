package campaign

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"

	gen "gxb.local/backend/v2/internal/application/generation"
	"gxb.local/backend/v2/internal/application/i5"
	d "gxb.local/backend/v2/internal/domain/campaign"
	cd "gxb.local/backend/v2/internal/domain/combat"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/changes"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/receipt"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type Sweep struct {
	CampaignID int64
	Type       int64
	Count      int64
	Kind       int64
}

type Reset struct {
	CampaignID int64
	Type       int64
}

func (s Mode) Sweep(c context.Context, a identity.ActorContext, q Sweep, op operation.Context) (map[string]any, error) {
	return s.purchase(c, a, "sweep", q, op, func(c context.Context, sc gen.TimedScope, v view, r d.Record, level int64, privilege i5.PrivilegeSnapshot) (map[string]any, error) {
		group, trial := v.catalog.Group(q.Type)
		if !trial && q.Type != d.Normal && q.Type != d.Super {
			return nil, d.ErrInvalid
		}
		n, err := s.admit(c, sc.Tx, a.PlayerID, v, r, q.Type, q.CampaignID, level)
		if err != nil {
			return nil, err
		}
		var buys int64
		if trial {
			bought, e := s.trialBuys(c, sc.Tx, a.PlayerID, v.day)
			if e != nil {
				return nil, e
			}
			buys = bought[group.ConsumeID]
		}
		modifier := v.trialModifier(group)
		next, err := v.catalog.SweepWithModifier(r.Progress, n, q.Count, q.Kind, v.day, buys, privilege.VIPLevel, privilege.MonthlyPrivilegeActive, modifier)
		if err != nil {
			return nil, err
		}
		frozen, err := s.freezeAwakening(c, sc.Tx, a.PlayerID, n, r.Progress, v.day, nil, 0)
		if err != nil {
			return nil, err
		}
		multipliers, err := s.dropMultipliersTx(c, sc.Tx, a, n.Type, r.Progress.State(n.ID).Star == 0, sc.Operation.DecisionAt())
		if err != nil {
			return nil, err
		}
		kinds, err := s.dropItemKindsTx(c, sc.Tx, v.revision, v.catalog, n.RepeatBox, multipliers)
		if err != nil {
			return nil, err
		}
		current := sc.Operation.Operation()
		cost := i5.MaterialCost{}
		if q.Kind == 1 {
			cost.Stacks = []i5.StackMaterialCost{{ItemID: v.catalog.SweepCardItemID, Amount: q.Count}}
		} else {
			cost.Scalars = []i5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: q.Count * v.catalog.PrivatePolicy.SweepCrystalPerCard}}
		}
		progress, err := s.Progression.ReadProgressionTx(c, sc.Tx, a.PlayerID)
		if err != nil {
			return nil, err
		}
		rule, err := s.Content.ResolveProgressionPolicyTx(c, sc.Tx, v.revision)
		if err != nil {
			return nil, err
		}
		exp, err := v.catalog.SweepEXP(n, q.Count, progress, rule)
		if err != nil {
			return nil, err
		}
		items, economys := make([][]d.Item, 0, q.Count), make([]any, 0, q.Count)
		lines := []grant.Line{}
		if exp > 0 {
			lines = append(lines, grant.Line{Kind: grant.PlayerExp, Amount: exp})
		}
		if mana := n.ManaGain * q.Count; mana > 0 {
			lines = append(lines, grant.Line{Kind: grant.ScalarCurrency, ResourceKey: "mana", Amount: mana})
		}
		for i := int64(0); i < q.Count; i++ {
			row := []d.Item{}
			for _, award := range n.SweepReward {
				row = append(row, d.Item{ItemID: award[0], Num: award[1]})
			}
			stream := cd.NewStream(current.Derive("campaign.drop.sweep/v1", uint64(i)))
			drops := v.catalog.Drop(n.RepeatBox, stream)
			applyDropMultiplier(drops, multipliers, kinds)
			row = append(row, drops...)
			if frozen != nil {
				for _, drop := range frozen.Draw(stream).Drops {
					if drop.Count > 0 {
						row = append(row, d.Item{ItemID: drop.ItemID, Num: drop.Count})
					}
				}
			}
			items = append(items, row)
			economys = append(economys, map[string]any{"exp": n.EnergyCost, "mana": n.ManaGain})
			for _, item := range row {
				if item.Num > 0 {
					lines = append(lines, grant.Line{Kind: grant.StackItem, ItemID: item.ItemID, Amount: item.Num})
				}
			}
		}
		if s.StickDrops != nil {
			if boxID, known := stickCampaignBox(n.Type); known {
				itemID, amount, err := s.StickDrops.CampaignStickDropTx(c, sc.Tx, a, boxID, q.Count, current, sc.Operation.DecisionAt())
				if err != nil {
					return nil, err
				}
				if amount > 0 && len(items) > 0 {
					lines = append(lines, grant.Line{Kind: grant.StackItem, ItemID: itemID, Amount: amount})
					items[0] = append(items[0], d.Item{ItemID: itemID, Num: amount})
				}
			}
		}
		plan := grant.Plan{PlayerID: a.PlayerID, Source: grant.SourceIdentity{Domain: "campaign", Operation: "sweep", BusinessKey: "campaign:sweep:" + current.ID.String(), Occurrence: current.ID.String(), PolicyVersion: d.PolicyID}, Lines: lines}
		if err = s.sweepSpend(c, sc, a, n.EnergyCost*q.Count, cost, plan, current); err != nil {
			return nil, err
		}
		kind := "CAMPAIGN_TRIAL_WIN"
		if n.Type == d.Normal {
			kind = NormalWinKind
		}
		if n.Type == d.Super {
			kind = SuperWinKind
		}
		r.Progress = next
		if err = s.Store.SaveTx(c, sc.Tx, a.PlayerID, r, []int64{n.ID}, sc.Operation.DecisionAt()); err != nil {
			return nil, err
		}
		if err = s.recordSweepFactsTx(c, sc.Tx, current, a.PlayerID, q, kind, trial, group); err != nil {
			return nil, err
		}
		out := map[string]any{"items": items, "economys": economys, "additional": []any{}, "campaign": v.catalog.Row(next, n.ID, v.day)}
		if trial {
			key := "trial"
			if group.NextID != 0 {
				key = "challenge"
			}
			out[key] = v.catalog.TrialRowWithModifier(next, group, v.day, buys, v.groupOpen(group), modifier)
		}
		return out, nil
	})
}

// recordSweepFactsTx records every objective fact of one sweep action in one batch, so RecordTx locks the player's
// open objectives once instead of once per fact.
func (s Mode) recordSweepFactsTx(c context.Context, t tx.Tx, op operation.Context, player identity.PlayerID, q Sweep, kind string, trial bool, group d.TrialGroup) error {
	facts := []objective.Fact{{PlayerID: player, SourceDomain: "campaign", SourceBusinessKey: op.ID.String() + "/sweep", Kind: objective.CampaignSweepKind, Delta: q.Count}}
	// The raid count button equals pressing raid once per run, so a sweep of N counts N Voyage finishes.
	if trial && d.VoyageMission(group.ID) {
		facts = append(facts, objective.Fact{PlayerID: player, SourceDomain: "campaign", SourceBusinessKey: op.ID.String() + "/voyage", Kind: objective.VoyageFinishedKind, Delta: q.Count})
	}
	for i := int64(0); i < q.Count; i++ {
		key := fmt.Sprintf("%s/%d", op.ID, i)
		facts = append(facts, objective.Fact{PlayerID: player, SourceDomain: "campaign", SourceBusinessKey: key, Kind: kind, Delta: 1})
		if trial && group.NextID != 0 {
			facts = append(facts, objective.Fact{PlayerID: player, SourceDomain: "campaign", SourceBusinessKey: key, Kind: "INFINITY_BOSS_DEFEATED", Delta: 1})
		}
	}
	return s.Facts.RecordTx(c, t, op, facts...)
}

func (s Mode) Reset(c context.Context, a identity.ActorContext, q Reset, op operation.Context) (map[string]any, error) {
	if q.Type != d.Super {
		return nil, d.ErrInvalid
	}
	return s.purchase(c, a, "reset", q, op, func(c context.Context, sc gen.TimedScope, v view, r d.Record, level int64, privilege i5.PrivilegeSnapshot) (map[string]any, error) {
		next, price, err := v.catalog.Reset(r.Progress, q.CampaignID, level, v.day, privilege.VIPLevel, v.superOpen, privilege.MonthlyPrivilegeActive)
		if err != nil {
			return nil, err
		}
		if price > 0 {
			if _, err = s.Costs.DebitMaterialCostTx(c, sc.Tx, a.PlayerID, i5.MaterialCost{Scalars: []i5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: price}}}, sc.Operation.Operation()); err != nil {
				return nil, purchaseError(err)
			}
		}
		r.Progress = next
		if err = s.Store.SaveTx(c, sc.Tx, a.PlayerID, r, []int64{q.CampaignID}, sc.Operation.DecisionAt()); err != nil {
			return nil, err
		}
		return v.catalog.Row(next, q.CampaignID, v.day), nil
	})
}

// sweepSpend spends one sweep's energy and sweep cost and settles its reward
// under one canonical 610 -> 700+ union (D-07).
func (s Mode) sweepSpend(c context.Context, sc gen.TimedScope, a identity.ActorContext, energy int64, cost i5.MaterialCost, plan grant.Plan, current operation.Context) error {
	prepared, err := s.Exchange.PrepareTemporalGrantTx(c, sc.Tx, a, i5.TemporalGrantRequest{Cost: cost, TemporalKey: campaignEnergy, TemporalAmount: energy, Restoration: plan, Options: i5.GrantTxOptions{AllowOverflowMail: true}}, current)
	if err != nil {
		return purchaseError(err)
	}
	_, err = s.Exchange.ApplyTemporalGrantTx(c, sc.Tx, prepared)
	return err
}

// purchaseError keeps the typed D5 balance cause so the dispatcher answers the
// named code; an unknown resource stays a rule refusal.
func purchaseError(err error) error {
	if errors.Is(err, economy.ErrUnknownResource) {
		return fmt.Errorf("%w: cost unavailable", d.ErrRefused)
	}
	return err
}

// purchase binds admission, costs, state and final projection to one receipt;
// its fresh-writer resolver proves an unknown COMMIT without granting again.
func (s Mode) purchase(c context.Context, a identity.ActorContext, name string, request any, op operation.Context, apply func(context.Context, gen.TimedScope, view, d.Record, int64, i5.PrivilegeSnapshot) (map[string]any, error)) (map[string]any, error) {
	if s.Privileges == nil || s.Costs == nil || s.Progression == nil {
		return nil, d.ErrUnavailable
	}
	op, err := s.pin(c, op)
	if err != nil {
		return nil, err
	}
	id := receipt.Identity{OwnerKind: "player", OwnerKey: strconv.FormatInt(int64(a.PlayerID), 10), Domain: "campaign", Operation: name, SemanticKey: op.ID.String()}
	fingerprint, err := receipt.FingerprintRequest(request)
	if err != nil {
		return nil, err
	}
	var out map[string]any
	isolation := tx.RepeatableRead
	if name == "story-award" {
		isolation = tx.Serializable
	}
	_, result, err := s.Timed.Run(c, op, ModeProfile(), tx.Options{Isolation: isolation}, retry(), timedReceipt{receipt.Resolver{Reader: s.ReceiptRead, Identity: id, Fingerprint: fingerprint}}, func(c context.Context, sc gen.TimedScope) error {
		at := sc.Operation.DecisionAt()
		if err := s.Fence.FenceActorTx(c, sc.Tx, a, at); err != nil {
			return err
		}
		if name == "story-award" {
			if s.StoryHeroes == nil {
				return d.ErrUnavailable
			}
			if err := s.StoryHeroes.LockStoryRosterTx(c, sc.Tx, a.PlayerID); err != nil {
				return err
			}
		}
		record, err := s.Store.LockTx(c, sc.Tx, a.PlayerID, at)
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
		revision, _ := op.Policies.Get("content")
		v, err := s.read(c, sc.Tx, a.PlayerID, a.LogicalServerID, revision, at)
		if err != nil {
			return err
		}
		privilege, err := s.Privileges.SnapshotTx(c, sc.Tx, a.PlayerID, at)
		if err != nil {
			return err
		}
		progress, err := s.Progression.ReadProgressionTx(c, sc.Tx, a.PlayerID)
		if err != nil {
			return err
		}
		c, err = s.Facts.PrepareTx(c, sc.Tx, a.PlayerID, sc.Operation)
		if err != nil {
			return err
		}
		out, err = apply(c, sc, v, record, progress.Level, privilege)
		if err != nil {
			return err
		}
		balances, functions := changes.Recorded(c)
		for key, value := range changes.RecordedMissions(c) {
			out[key] = value
		}
		changes.WriteEconomy(out, balances)
		changes.WriteFunctions(out, functions)
		raw, err := json.Marshal(out)
		if err != nil {
			return err
		}
		r, err := receipt.New(sc.Operation.Operation(), id, "I9_3B_CAMPAIGN", "gxb.campaign.purchase.v1", raw, fingerprint)
		if err != nil {
			return err
		}
		r.PolicyVersion, r.ActorAccountUID, r.ContextID = d.PolicyID, string(a.AccountUID), a.ContextID.UUID()
		_, err = s.Receipts.PutTx(c, sc.Tx, r)
		return err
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
