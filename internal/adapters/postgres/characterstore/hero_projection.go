package characterstore

import (
	"context"
	"errors"
	"strconv"
	"time"

	appboot "gxb.local/backend/v2/internal/application/bootstrap"
	apphero "gxb.local/backend/v2/internal/application/characterhero"
	"gxb.local/backend/v2/internal/domain/character"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/foundation/tx"
	heroproj "gxb.local/backend/v2/internal/projection/hero"
)

type HeroBootstrapContent interface {
	apphero.HeroRosterTxContent
	HeroCoreActiveTx(context.Context, tx.Queryer) (string, bool, error)
	HeroEquipmentRevisionTx(context.Context, tx.Queryer, string) (bool, error)
	HeroFumoRevisionTx(context.Context, tx.Queryer, string) (bool, error)
	AppearanceRevisionTx(context.Context, tx.Queryer, string) (bool, error)
}

// LibraryRosterOverlay applies one owner's roster keys inside the caller's transaction.
type LibraryRosterOverlay interface {
	OverlayRosterTx(context.Context, tx.Queryer, identity.ActorContext, string, time.Time, map[string]any) error
}

// SeasonPicksReader is Arena's ARENA_HERO_PICKS_V1 read: base table id -> the
// girl's ranked attack fights in the player's current season.
type SeasonPicksReader interface {
	SeasonPicksTx(context.Context, tx.Queryer, identity.PlayerID, time.Time) (map[int64]int64, error)
}

// HeroBootstrapProjection repairs MID1 key49 with canonical owner state while
// preserving the frozen inactive baseline when Hero projection capabilities are
// legitimately inactive. It is read-only and executes entirely through the
// caller-owned MID1 transaction/queryer.
type HeroBootstrapProjection struct {
	AwakeningPositions *apphero.AwakeningPositionResolver
	Awakening          LibraryRosterOverlay
	Evolution          LibraryRosterOverlay
	Course             LibraryRosterOverlay
	Element            LibraryRosterOverlay
	Spirit             LibraryRosterOverlay
	Inscription        LibraryRosterOverlay
	Book               LibraryRosterOverlay
	Dorm               LibraryRosterOverlay
	Library            LibraryRosterOverlay
	SeasonPicks        SeasonPicksReader
	Content            HeroBootstrapContent
}

// HeroOriginTableIDsTx exposes each owned hero's stored origin identity, which
// the stock MID1 roster wire does not carry.
func (HeroBootstrapProjection) HeroOriginTableIDsTx(ctx context.Context, q tx.Queryer, playerID identity.PlayerID) (map[int64]int64, error) {
	heroes, err := Store{}.ListHeroesTx(ctx, q, playerID)
	if err != nil {
		return nil, err
	}
	out := make(map[int64]int64, len(heroes))
	for _, hero := range heroes {
		out[hero.PartnerID] = hero.OriginTableID
	}
	return out, nil
}

func (HeroBootstrapProjection) Name() string     { return "ca6.hero-bootstrap" }
func (HeroBootstrapProjection) Claims() []string { return []string{"49"} }
func (p HeroBootstrapProjection) OverlayMID1(ctx context.Context, q tx.Queryer, actor identity.ActorContext, _ bool, observedAt time.Time, detail map[string]any) error {
	return p.OverlayMID1Heroes(ctx, q, actor, nil, observedAt, detail)
}

// OverlayMID1Heroes projects only the named partners of the player's roster: a
// mode that shows one saved team reads that team, not the whole collection.
// A nil partners list keeps OverlayMID1's whole-roster projection.
func (p HeroBootstrapProjection) OverlayMID1Heroes(ctx context.Context, q tx.Queryer, actor identity.ActorContext, partners []int64, observedAt time.Time, detail map[string]any) error {
	if q == nil || p.Content == nil || detail == nil || observedAt.IsZero() || !actor.PlayerID.Valid() {
		return errors.New("character hero bootstrap: invalid projection input")
	}
	revision, active, err := p.Content.HeroCoreActiveTx(ctx, q)
	if err != nil {
		return err
	}
	if !active {
		return nil
	}
	equipmentActive, err := p.Content.HeroEquipmentRevisionTx(ctx, q, revision)
	if err != nil {
		return err
	}
	if !equipmentActive {
		return nil
	}
	fumoActive, err := p.Content.HeroFumoRevisionTx(ctx, q, revision)
	if err != nil {
		return err
	}
	if !fumoActive {
		return nil
	}

	appearanceActive, err := p.Content.AppearanceRevisionTx(ctx, q, revision)
	if err != nil {
		return err
	}
	if !appearanceActive {
		return nil
	}

	store := Store{}
	root, err := store.ReadRootTx(ctx, q, actor.PlayerID)
	if err != nil {
		return err
	}
	heroes, err := store.ListHeroesTx(ctx, q, actor.PlayerID)
	if err != nil {
		return err
	}
	if partners != nil {
		heroes = heroesOfPartners(heroes, partners)
	}
	views, err := apphero.BuildRosterViewsTx(ctx, q, revision, heroes, observedAt, store, p.Content, p.AwakeningPositions)
	if err != nil {
		return err
	}
	stockViews := make([]heroproj.RosterHeroView, 0, len(views))
	for _, view := range views {
		stockViews = append(stockViews, heroproj.RosterHeroView{Hero: view.Hero, FumoLevels: view.FumoLevels, Appearance: heroproj.AppearanceView{OwnerStateVersion: view.Appearance.OwnerStateVersion, CurrentSkinID: view.Appearance.CurrentSkinID, IllusionSkinID: view.Appearance.IllusionSkinID, Skins: func() []heroproj.QualifiedSkinView {
			out := make([]heroproj.QualifiedSkinView, 0, len(view.Appearance.Skins))
			for _, x := range view.Appearance.Skins {
				out = append(out, heroproj.QualifiedSkinView{ModelID: x.ModelID, ExpiresAt: x.ExpiresAt})
			}
			return out
		}(), LIVE: func() []heroproj.QualifiedLIVEView {
			out := make([]heroproj.QualifiedLIVEView, 0, len(view.Appearance.LIVE))
			for _, x := range view.Appearance.LIVE {
				out = append(out, heroproj.QualifiedLIVEView{ModelID: x.ModelID, IsShow: x.IsShow})
			}
			return out
		}()}})
	}
	body, err := heroproj.StockRosterView(root.SortType, stockViews)
	if err != nil {
		return err
	}
	if p.Library != nil {
		if err = p.Library.OverlayRosterTx(ctx, q, actor, revision, observedAt, body); err != nil {
			return err
		}
	}
	if p.Dorm != nil {
		if err = p.Dorm.OverlayRosterTx(ctx, q, actor, revision, observedAt, body); err != nil {
			return err
		}
	}
	if p.Book != nil {
		if err = p.Book.OverlayRosterTx(ctx, q, actor, revision, observedAt, body); err != nil {
			return err
		}
	}
	if p.Inscription != nil {
		if err = p.Inscription.OverlayRosterTx(ctx, q, actor, revision, observedAt, body); err != nil {
			return err
		}
	}
	if p.Course != nil {
		if err = p.Course.OverlayRosterTx(ctx, q, actor, revision, observedAt, body); err != nil {
			return err
		}
	}

	if p.Spirit != nil {
		if err = p.Spirit.OverlayRosterTx(ctx, q, actor, revision, observedAt, body); err != nil {
			return err
		}
	}
	if p.Element != nil {
		if err = p.Element.OverlayRosterTx(ctx, q, actor, revision, observedAt, body); err != nil {
			return err
		}
	}
	if p.Evolution != nil {
		if err = p.Evolution.OverlayRosterTx(ctx, q, actor, revision, observedAt, body); err != nil {
			return err
		}
	}
	if p.Awakening != nil {
		if err = p.Awakening.OverlayRosterTx(ctx, q, actor, revision, observedAt, body); err != nil {
			return err
		}
	}
	if p.SeasonPicks != nil {
		picks, err := p.SeasonPicks.SeasonPicksTx(ctx, q, actor.PlayerID, observedAt)
		if err != nil {
			return err
		}
		rows, _ := body["heros"].(map[string]any)
		for _, view := range views {
			row, ok := rows[strconv.FormatInt(view.Hero.PartnerID, 10)].(map[string]any)
			if !ok {
				return errors.New("character hero bootstrap: roster row missing")
			}
			row["region_arena_times"] = picks[view.Hero.OriginTableID]
		}
	}
	detail["49"] = body
	return nil
}

// heroesOfPartners keeps the requested partners in roster order.
func heroesOfPartners(heroes []character.Hero, partners []int64) []character.Hero {
	wanted := make(map[int64]bool, len(partners))
	for _, partnerID := range partners {
		wanted[partnerID] = true
	}
	out := make([]character.Hero, 0, len(partners))
	for _, hero := range heroes {
		if wanted[hero.PartnerID] {
			out = append(out, hero)
		}
	}
	return out
}

var _ appboot.MID1DetailContributor = HeroBootstrapProjection{}
