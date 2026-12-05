package heroevolution

import (
	"context"
	"time"

	evo "gxb.local/backend/v2/internal/domain/heroevolution"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// HeroEvolutionInputsForRosterTx derives every roster Hero's evolution inputs
// from one population root, roster, facet, catalog and kind read. Timestamp,
// missing-facet and template validation match HeroEvolutionInputsTx.
func (s Service) HeroEvolutionInputsForRosterTx(ctx context.Context, q tx.Queryer, scope InputScope) (map[int64]HeroInputs, error) {
	if q == nil || s.Heroes == nil || s.Owner == nil || s.Content == nil || !scope.Player.Valid() || len(scope.ContentRevision) != 64 || scope.ObservedAt.IsZero() {
		return nil, evo.ErrUnqualified
	}
	pop, e := s.Heroes.ReadRootTx(ctx, q, scope.Player)
	if e != nil {
		return nil, e
	}
	roster, e := s.Heroes.ListHeroesTx(ctx, q, scope.Player)
	if e != nil {
		return nil, e
	}
	facets, e := s.Owner.ForPlayerTx(ctx, q, scope.Player)
	if e != nil {
		return nil, e
	}
	c, e := s.Content.EvolutionCatalogTx(ctx, q, scope.ContentRevision)
	if e != nil {
		return nil, e
	}
	tableIDs := make([]int64, 0, len(roster))
	for _, h := range roster {
		tableIDs = append(tableIDs, h.TableID)
	}
	kinds, e := s.Content.HeroKindsTx(ctx, q, scope.ContentRevision, distinctEvolutionTableIDs(tableIDs))
	if e != nil {
		return nil, e
	}
	out := make(map[int64]HeroInputs, len(roster))
	for _, h := range roster {
		if e = h.ValidatePersistent(); e != nil {
			return nil, e
		}
		if h.PlayerID != scope.Player || pop.PlayerID != scope.Player {
			return nil, evo.ErrUnqualified
		}
		f, ok := facets[h.PartnerID]
		if !ok {
			if f, e = s.Owner.ReadHeroTx(ctx, q, scope.Player, h.PartnerID); e != nil {
				return nil, e
			}
		}
		if e = f.Validate(c); e != nil {
			return nil, e
		}
		if f.Player != scope.Player || f.PartnerID != h.PartnerID {
			return nil, evo.ErrUnqualified
		}
		for _, at := range []time.Time{h.UpdatedAt, pop.UpdatedAt, f.UpdatedAt} {
			if scope.ObservedAt.Before(at) {
				return nil, ErrStale
			}
		}
		kind, ok := kinds[h.TableID]
		if !ok {
			if kind, e = s.Content.HeroKindTx(ctx, q, scope.ContentRevision, h.TableID); e != nil {
				return nil, e
			}
		}
		h.Kind = kind
		if e = h.Validate(); e != nil {
			return nil, e
		}
		template, ok := c.Hero(h.TableID)
		if !ok || template.Kind != string(h.Kind) {
			return nil, evo.ErrUnqualified
		}
		attrs, e := c.Evaluate(f.Facts)
		if e != nil {
			return nil, e
		}
		f.Facts = f.Facts.Clone()
		out[h.PartnerID] = HeroInputs{Hero: h, Facet: f, PopulationVersion: pop.StateVersion, ContentRevision: scope.ContentRevision, ObservedAt: scope.ObservedAt, Contributions: attrs}
	}
	return out, nil
}

func distinctEvolutionTableIDs(values []int64) []int64 {
	seen := map[int64]struct{}{}
	out := make([]int64, 0, len(values))
	for _, value := range values {
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out
}
