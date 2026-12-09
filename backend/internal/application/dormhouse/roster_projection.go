package dormhouse

import (
	"context"

	"gxb.local/backend/v2/internal/domain/character"
	dorm "gxb.local/backend/v2/internal/domain/dormhouse"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// DormHouseInputsForRosterTx derives every roster Hero's Dorm inputs from one
// catalog, root, roster, facet and room read. Missing facets and rooms keep
// their single-key error through a fallback read.
func (s Service) DormHouseInputsForRosterTx(ctx context.Context, q tx.Queryer, scope InputScope) (map[int64]HeroInputs, error) {
	if q == nil || !scope.Player.Valid() || !dorm.ValidRevision(scope.ContentRevision) || scope.ObservedAt.IsZero() {
		return nil, dorm.ErrUnqualified
	}
	catalog, e := s.Content.DormCatalogTx(ctx, q, scope.ContentRevision)
	if e != nil {
		return nil, e
	}
	dr, facts, rooms, e := s.Owner.ForPlayerTx(ctx, q, scope.Player)
	if e != nil {
		return nil, e
	}
	hr, e := s.Heroes.ReadRootTx(ctx, q, scope.Player)
	if e != nil {
		return nil, e
	}
	roster, e := s.Heroes.ListHeroesTx(ctx, q, scope.Player)
	if e != nil {
		return nil, e
	}
	out := make(map[int64]HeroInputs, len(roster))
	for _, h := range roster {
		f, ok := facts[h.PartnerID]
		if !ok {
			if f, e = s.Owner.ReadHeroTx(ctx, q, character.HeroRef{PlayerID: scope.Player, PartnerID: h.PartnerID}); e != nil {
				return nil, e
			}
		}
		heroInputs := HeroInputs{Hero: h, Facts: f, PopulationVersion: hr.StateVersion, DormRootVersion: dr.StateVersion, ContentRevision: scope.ContentRevision, ObservedAt: scope.ObservedAt}
		if f.HouseID != 0 {
			r, ok := rooms[f.HouseID]
			if !ok {
				if r, e = s.Owner.ReadRoomTx(ctx, q, scope.Player, f.HouseID); e != nil {
					return nil, e
				}
			}
			heroInputs.Room = &r
			if r.MainType != dorm.LoungeType {
				if heroInputs.GrowthBP, e = catalog.GrowthBP(r.TableID, r.Comfort, r.ExpansionLevel); e != nil {
					return nil, e
				}
			}
		}
		out[h.PartnerID] = heroInputs
	}
	return out, nil
}
