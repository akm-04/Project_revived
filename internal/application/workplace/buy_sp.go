package workplace

import (
	"context"
	"errors"
	"fmt"

	appconsume "gxb.local/backend/v2/internal/application/dailyconsume"
	gen "gxb.local/backend/v2/internal/application/generation"
	"gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/economy"
	"gxb.local/backend/v2/internal/domain/grant"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/modes"
	d "gxb.local/backend/v2/internal/domain/workplace"
	"gxb.local/backend/v2/internal/foundation/changes"
	"gxb.local/backend/v2/internal/foundation/operation"
)

// BuySP answers MID 529: one crystal-funded treasure SP purchase, limited by
// the VIP daily allowance and priced by the day's purchase ordinal.
func (s Mode) BuySP(c context.Context, a identity.ActorContext, op operation.Context) (map[string]any, error) {
	return s.run(c, a, "buy_sp", map[string]any{}, nil, op, func(c context.Context, sc gen.TimedScope, v view, r *d.State) (map[string]any, error) {
		limit, err := v.catalog.SPBuyLimit(v.vip)
		if err != nil {
			return nil, d.ErrUnavailable
		}
		at := sc.Operation.DecisionAt()
		locked, counters, err := s.Counters.LockBuyTx(c, sc.Tx, a.PlayerID, modes.Day(at), at)
		if err != nil {
			return nil, err
		}
		if counters.WorkplaceSP >= limit {
			return nil, fmt.Errorf("%w: daily workplace SP purchases reached %d", d.ErrRefused, limit)
		}
		cost, err := v.catalog.SPBuyCost(counters.WorkplaceSP + 1)
		if err != nil {
			return nil, d.ErrUnavailable
		}
		// The grant preflight needs the temporal row, so the lazy owner
		// initializes it before the exchange closes its lock union.
		if _, err = s.Values.WorkplaceSPTx(c, sc.Tx, a.PlayerID, ownerOp(sc)); err != nil {
			return nil, err
		}
		plan := i5.MaterialExchangeRequest{
			Cost: i5.MaterialCost{Scalars: []i5.ScalarMaterialCost{{ResourceKey: "crystal", Amount: cost}}},
			Restoration: grant.Plan{
				PlayerID: a.PlayerID,
				Source: grant.SourceIdentity{
					Domain:        "workplace",
					Operation:     "buy_sp",
					BusinessKey:   sc.Operation.Operation().ID.String(),
					Occurrence:    sc.Operation.Operation().ID.String(),
					PolicyVersion: policyID,
				},
				Lines: []grant.Line{{Kind: grant.Temporal, ResourceKey: i5.WorkplaceSPKey, Amount: v.catalog.SPPurchase.Amount}},
			},
		}
		prepared, err := s.Values.PrepareMaterialExchangeGrantTx(c, sc.Tx, a, plan, sc.Operation.Operation())
		if err != nil {
			return nil, err
		}
		if _, err = s.Counters.AdvanceBuyTx(c, sc.Tx, a.PlayerID, locked, appconsume.CounterBuyWorkplaceSP, limit); err != nil {
			if errors.Is(err, appconsume.ErrRefused) {
				return nil, d.ErrRefused
			}
			return nil, err
		}
		applied, err := s.Values.ApplyMaterialExchangeTx(c, sc.Tx, prepared)
		if err != nil {
			return nil, err
		}
		for _, balance := range applied.Debit.Scalars {
			changes.Balance(c, balance.ResourceKey, balance.Amount)
		}
		sp, err := s.Values.WorkplaceSPTx(c, sc.Tx, a.PlayerID, ownerOp(sc))
		if err != nil {
			return nil, err
		}
		return spWire(sp, counters.WorkplaceSP+1), nil
	})
}

// spWire is the stock SP reply both MID 528 and MID 529 read.
func spWire(sp economy.MaterializedTemporal, refreshTimes int64) map[string]any {
	anchor := int64(0)
	if sp.State.RegenAnchorAt != nil {
		anchor = sp.State.RegenAnchorAt.Unix()
	}
	return map[string]any{"sp": sp.Amount, "sp_last_refresh_time": anchor, "refresh_sp_times": refreshTimes}
}
