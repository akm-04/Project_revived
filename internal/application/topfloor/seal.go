package topfloor

import (
	"context"
	"errors"

	gen "gxb.local/backend/v2/internal/application/generation"
	"gxb.local/backend/v2/internal/domain/character"
	"gxb.local/backend/v2/internal/domain/identity"
	d "gxb.local/backend/v2/internal/domain/topfloor"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// sealHero saves D515's seal for the player. The global switch must be on, the
// table id must be a catalogue hero and not a hero of the player's own defense.
// Saving the same id again succeeds without a new state version.
func (s Service) SealHero(c context.Context, a identity.ActorContext, tableID int64, op operation.Context) error {
	if tableID <= 0 {
		return d.ErrInvalid
	}
	if !s.ready() {
		return d.ErrUnavailable
	}
	_, _, err := s.Timed.Run(c, op, Profile(), tx.Options{Isolation: tx.RepeatableRead}, retry(), nil, func(c context.Context, sc gen.TimedScope) error {
		at := sc.Operation.DecisionAt()
		if err := s.Fence.FenceActorTx(c, sc.Tx, a, at); err != nil {
			return err
		}
		open, err := s.Store.SealHeroOpenTx(c, sc.Tx)
		if err != nil {
			return err
		}
		if !open {
			return d.ErrRefused
		}
		revision, err := s.Content.ActiveRevision(c, sc.Tx)
		if err != nil {
			return err
		}
		known, err := s.Content.HeroTemplateProgressionsTx(c, sc.Tx, revision, []int64{tableID})
		if err != nil {
			return err
		}
		if _, exists := known[tableID]; !exists {
			return d.ErrInvalid
		}
		p, found, err := s.Store.ReadPlayerTx(c, sc.Tx, a.PlayerID, true)
		if err != nil || !found {
			return errors.Join(err, d.ErrRefused)
		}
		if p.SealTableID == tableID {
			return nil
		}
		owned, err := s.OwnedHeroes.ListHeroesTx(c, sc.Tx, a.PlayerID)
		if err != nil {
			return err
		}
		if defenseHoldsSeal(p.Defense, owned, tableID) {
			return d.ErrInvalid
		}
		next := p
		next.SealTableID = tableID
		next.StateVersion, next.UpdatedAt = p.StateVersion+1, at
		return s.Store.SavePlayerTx(c, sc.Tx, next, p.StateVersion)
	})
	return err
}

// refuseChangedSeal is the D515 START guard: the attacker loaded before the
// defender changed the seal, so the chosen formation now holds the sealed hero.
func (s Service) refuseChangedSeal(c context.Context, q tx.Queryer, challenger identity.PlayerID, formation []int64, enemy d.Occupant) error {
	open, err := s.Store.SealHeroOpenTx(c, q)
	if err != nil || !open || enemy.IsRobot() {
		return err
	}
	defender, found, err := s.Store.ReadPlayerTx(c, q, enemy.Player, false)
	if err != nil || !found || defender.SealTableID <= 0 {
		return err
	}
	owned, err := s.OwnedHeroes.ListHeroesTx(c, q, challenger)
	if err != nil {
		return err
	}
	if formationHoldsSeal(formation, owned, defender.SealTableID) {
		return d.ErrSealHeroChanged
	}
	return nil
}

func heroByPartner(owned []character.Hero) map[int64]character.Hero {
	byPartner := make(map[int64]character.Hero, len(owned))
	for _, hero := range owned {
		byPartner[hero.PartnerID] = hero
	}
	return byPartner
}

func defenseHoldsSeal(defense []int64, owned []character.Hero, seal int64) bool {
	return partnersHoldSeal(defense, owned, seal)
}

func formationHoldsSeal(formation []int64, owned []character.Hero, seal int64) bool {
	return partnersHoldSeal(formation, owned, seal)
}

// partnersHoldSeal compares the client's getFirstTableID, the pre-awaken id.
func partnersHoldSeal(partners []int64, owned []character.Hero, seal int64) bool {
	byPartner := heroByPartner(owned)
	for _, partner := range partners {
		if hero, found := byPartner[partner]; found && hero.OriginTableID == seal {
			return true
		}
	}
	return false
}
