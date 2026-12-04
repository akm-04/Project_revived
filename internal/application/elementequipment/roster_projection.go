package elementequipment

import (
	"context"
	"sort"

	"gxb.local/backend/v2/internal/domain/character"
	elem "gxb.local/backend/v2/internal/domain/elementequipment"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// HeroElementInputsForRosterTx derives every roster Hero's Element inputs from
// one owner root, roster, facet, catalog and kind read. The per-Hero projection
// and its special-book stack read are shared across the roster.
func (s Service) HeroElementInputsForRosterTx(ctx context.Context, q tx.Queryer, scope InputScope) (map[int64]HeroInputs, error) {
	if s.Owner == nil || s.Heroes == nil || s.Content == nil || q == nil || !scope.Player.Valid() || len(scope.ContentRevision) != 64 || scope.ObservedAt.IsZero() {
		return nil, elem.ErrUnqualified
	}
	r, facts, e := s.Owner.ForPlayerTx(ctx, q, scope.Player)
	if e != nil {
		return nil, e
	}
	c, e := s.Content.ElementCatalogTx(ctx, q, scope.ContentRevision)
	if e != nil {
		return nil, e
	}
	if e = r.Facts.Validate(c); e != nil {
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
	kinds, e := s.Content.HeroKindsTx(ctx, q, scope.ContentRevision, distinctElementTableIDs(tableIDs))
	if e != nil {
		return nil, e
	}
	out := make(map[int64]HeroInputs, len(roster))
	needBooks := false
	for _, h := range roster {
		if e = h.ValidatePersistent(); e != nil {
			return nil, e
		}
		f, ok := facts[h.PartnerID]
		if !ok {
			if f, e = s.Owner.ReadHeroTx(ctx, q, scope.Player, h.PartnerID); e != nil {
				return nil, e
			}
		}
		if e = validateHeroFacts(f.Facts, c, h); e != nil {
			return nil, e
		}
		kind, ok := kinds[h.TableID]
		if !ok {
			if kind, e = s.Content.HeroKindTx(ctx, q, scope.ContentRevision, h.TableID); e != nil {
				return nil, e
			}
		}
		h.Kind = kind
		if kind != character.NormalHero && kind != character.SuperHero {
			return nil, elem.ErrUnqualified
		}
		heroInputs := HeroInputs{Root: r, Hero: h, Facet: f, Catalog: c, PopulationVersion: pop.StateVersion, ObservedAt: scope.ObservedAt, ContentRevision: scope.ContentRevision, Active: []elem.Item{}, Backup: []elem.Item{}}
		for _, id := range f.Facts.Slots {
			if id > 0 {
				item, _ := c.Item(id)
				heroInputs.Active = append(heroInputs.Active, item)
				if kind == character.NormalHero && item.ItemID == 20001453 && (h.TableID == 10001144 || h.TableID == 11001144) {
					needBooks = true
				}
			}
		}
		for id := range f.Facts.Backup {
			item, _ := c.Item(id)
			heroInputs.Backup = append(heroInputs.Backup, item)
		}
		sort.Slice(heroInputs.Backup, func(i, j int) bool { return heroInputs.Backup[i].ID < heroInputs.Backup[j].ID })
		out[h.PartnerID] = heroInputs
	}
	if !needBooks {
		for partner, heroInputs := range out {
			heroInputs.Contributions, e = c.Evaluate(heroInputs.Facet.Facts, heroInputs.Hero.Kind == character.NormalHero, heroInputs.Hero.TableID, 0)
			if e != nil {
				return nil, e
			}
			out[partner] = heroInputs
		}
		return out, nil
	}
	if s.Values == nil {
		return nil, ErrUnavailable
	}
	stacks, e := s.Values.ListStacksTx(ctx, q, scope.Player)
	if e != nil {
		return nil, e
	}
	exclusiveBooks := int64(0)
	for _, v := range stacks {
		if e = v.Validate(); e != nil {
			return nil, e
		}
		if v.ItemID >= 50000001 && v.ItemID <= 50000025 && v.Quantity > 0 {
			exclusiveBooks++
		}
	}
	for partner, heroInputs := range out {
		count := int64(0)
		if heroInputs.Hero.Kind == character.NormalHero {
			for _, item := range heroInputs.Active {
				if item.ItemID == 20001453 && (heroInputs.Hero.TableID == 10001144 || heroInputs.Hero.TableID == 11001144) {
					count = exclusiveBooks
					break
				}
			}
		}
		heroInputs.ExclusiveBookCount = count
		heroInputs.Contributions, e = c.Evaluate(heroInputs.Facet.Facts, heroInputs.Hero.Kind == character.NormalHero, heroInputs.Hero.TableID, count)
		if e != nil {
			return nil, e
		}
		out[partner] = heroInputs
	}
	return out, nil
}

func distinctElementTableIDs(values []int64) []int64 {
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
