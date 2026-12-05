package spirit

import (
	"context"
	"sort"

	"gxb.local/backend/v2/internal/domain/character"
	d "gxb.local/backend/v2/internal/domain/spirit"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// HeroSpiritInputsForRosterTx derives every roster Hero's Spirit inputs from one
// root, catalog, facet, roster, population and kind read. Binding validation is
// shared; the per-Hero details match HeroSpiritInputsTx.
func (s Service) HeroSpiritInputsForRosterTx(ctx context.Context, q tx.Queryer, scope InputScope) (map[int64]HeroInputs, error) {
	if q == nil || !scope.Player.Valid() || len(scope.ContentRevision) != 64 || scope.ObservedAt.IsZero() {
		return nil, d.ErrUnqualified
	}
	r, facetMap, e := s.Owner.ForPlayerTx(ctx, q, scope.Player)
	if e != nil {
		return nil, e
	}
	c, e := s.Content.SpiritCatalogTx(ctx, q, scope.ContentRevision)
	if e != nil {
		return nil, e
	}
	if e = r.Facts.Validate(c); e != nil {
		return nil, e
	}
	fs := make([]d.HeroRoot, 0, len(facetMap))
	for _, f := range facetMap {
		fs = append(fs, f)
	}
	sort.Slice(fs, func(i, j int) bool { return fs[i].PartnerID < fs[j].PartnerID })
	owners, e := r.Facts.ValidateBindings(c, fs)
	if e != nil {
		return nil, e
	}
	pop, e := s.Heroes.ReadRootTx(ctx, q, scope.Player)
	if e != nil {
		return nil, e
	}
	roster, e := s.Heroes.ListHeroesTx(ctx, q, scope.Player)
	if e != nil {
		return nil, e
	}
	tableIDs := make([]int64, 0, len(roster))
	for _, h := range roster {
		tableIDs = append(tableIDs, h.TableID)
	}
	kinds, e := s.Content.HeroKindsTx(ctx, q, scope.ContentRevision, distinctSpiritTableIDs(tableIDs))
	if e != nil {
		return nil, e
	}
	out := make(map[int64]HeroInputs, len(roster))
	for _, h := range roster {
		if e = h.ValidatePersistent(); e != nil {
			return nil, e
		}
		kind, ok := kinds[h.TableID]
		if !ok {
			if kind, e = s.Content.HeroKindTx(ctx, q, scope.ContentRevision, h.TableID); e != nil {
				return nil, e
			}
		}
		if kind != character.NormalHero && kind != character.SuperHero {
			return nil, d.ErrUnqualified
		}
		h.Kind = kind
		if e = h.Validate(); e != nil {
			return nil, e
		}
		f, ok := facetMap[h.PartnerID]
		if !ok {
			return nil, ErrUnavailable
		}
		heroInputs := HeroInputs{Root: r, Hero: h, Facet: f, Catalog: c, PopulationVersion: pop.StateVersion, ObservedAt: scope.ObservedAt, ContentRevision: scope.ContentRevision}
		for i, id := range f.Facts.Slots {
			heroInputs.Items[i] = map[string]any{}
			if id > 0 {
				v, e := r.Facts.Instances[id].Wire(c, owners[id], r.Facts.ReferenceCount(id))
				if e != nil {
					return nil, e
				}
				heroInputs.Items[i] = v
			}
		}
		heroInputs.Contributions, e = c.Evaluate(r.Facts, f.Facts.Slots)
		if e != nil {
			return nil, e
		}
		out[h.PartnerID] = heroInputs
	}
	return out, nil
}

func distinctSpiritTableIDs(values []int64) []int64 {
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
