package course

import (
	"context"

	"gxb.local/backend/v2/internal/domain/character"
	course "gxb.local/backend/v2/internal/domain/course"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// HeroCourseInputsForRosterTx derives every roster Hero's Course inputs from one
// root, roster, facet, kind and skill-catalog read. The per-Hero projection is
// the same one HeroCourseInputsTx applies.
func (s Service) HeroCourseInputsForRosterTx(ctx context.Context, q tx.Queryer, scope InputScope) (map[int64]HeroInputs, error) {
	out := map[int64]HeroInputs{}
	if q == nil || !scope.Player.Valid() || len(scope.ContentRevision) != 64 || scope.ObservedAt.IsZero() {
		return out, course.ErrUnqualified
	}
	root, byPartner, e := s.Owner.ForPlayerTx(ctx, q, scope.Player)
	if e != nil {
		return nil, e
	}
	catalog, e := s.Content.CourseCatalogTx(ctx, q, scope.ContentRevision)
	if e != nil {
		return nil, e
	}
	if e = root.Facts.Validate(catalog); e != nil {
		return nil, e
	}
	pop, e := s.Heroes.ReadRootTx(ctx, q, scope.Player)
	if e != nil {
		return nil, e
	}
	v := Inputs{Root: root, Catalog: catalog, PopulationVersion: pop.StateVersion, Alive: map[int64]bool{}, ObservedAt: scope.ObservedAt, ContentRevision: scope.ContentRevision}
	heroes, e := s.Heroes.ListHeroesTx(ctx, q, scope.Player)
	if e != nil {
		return nil, e
	}
	for _, h := range heroes {
		if e = h.ValidatePersistent(); e != nil {
			return nil, e
		}
		v.Alive[h.PartnerID] = true
	}
	for p := range v.Root.Facts.Attendance {
		if !v.Alive[p] {
			return nil, course.ErrUnqualified
		}
	}
	tableIDs := make([]int64, 0, len(heroes))
	for _, h := range heroes {
		tableIDs = append(tableIDs, h.TableID)
	}
	kinds, e := s.Content.HeroKindsTx(ctx, q, scope.ContentRevision, distinctCourseTableIDs(tableIDs))
	if e != nil {
		return nil, e
	}
	catalogs, e := s.Content.HeroSkillCatalogsTx(ctx, q, scope.ContentRevision, distinctCourseTableIDs(tableIDs))
	if e != nil {
		return nil, e
	}
	for _, h := range heroes {
		f, ok := byPartner[h.PartnerID]
		if !ok {
			return nil, course.ErrUnqualified
		}
		if e = f.Facts.Validate(v.Catalog); e != nil {
			return nil, e
		}
		kind, ok := kinds[h.TableID]
		if !ok {
			return nil, course.ErrUnqualified
		}
		h.Kind = kind
		if kind != character.NormalHero && kind != character.SuperHero {
			return nil, course.ErrUnqualified
		}
		cat, ok := catalogs[h.TableID]
		if !ok {
			if cat, e = s.Content.HeroSkillCatalogTx(ctx, q, scope.ContentRevision, h.TableID); e != nil {
				return nil, e
			}
		}
		ids, e := cat.ResolveRawIDs(h)
		if e != nil {
			return nil, e
		}
		var eligibility [6]bool
		for i, id := range ids {
			eligibility[i] = v.Catalog.Slots[i] && id > 0
		}
		heroInputs := HeroInputs{Inputs: v, Hero: h, FacetVersion: f.Version, Stored: f.Facts.Clone(), Applied: f.Facts.Clone(), Eligibility: eligibility, AppliedCourses: []course.Record{}}
		st := v.Root.Facts.Clone()
		heroInputs.MaterializationDue, e = st.Settle(v.Catalog, h.PartnerID, &heroInputs.Applied, scope.ObservedAt)
		if e != nil {
			return nil, e
		}
		n := 0
		for _, on := range eligibility {
			if on {
				n++
			}
		}
		if len(heroInputs.Applied.Courses) > n {
			return nil, course.ErrUnqualified
		}
		for _, r := range heroInputs.Applied.Courses {
			if r.Skill > 0 {
				if !eligibility[r.Skill-1] {
					return nil, course.ErrUnqualified
				}
				heroInputs.AppliedCourses = append(heroInputs.AppliedCourses, r)
			}
		}
		out[h.PartnerID] = heroInputs
	}
	return out, nil
}

func distinctCourseTableIDs(values []int64) []int64 {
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
