package characterhero

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	gen "gxb.local/backend/v2/internal/application/generation"
	appi5 "gxb.local/backend/v2/internal/application/i5"
	"gxb.local/backend/v2/internal/domain/character"
	"gxb.local/backend/v2/internal/domain/identity"
	lib "gxb.local/backend/v2/internal/domain/librarylocal"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/operation"
	"gxb.local/backend/v2/internal/foundation/tx"
)

type AwakeningMutationStore interface {
	FindRawAwakeningTx(context.Context, tx.Queryer, character.HeroRef) (character.RawAwakeningBirth, bool, error)
	SaveRawAwakeningTx(context.Context, tx.Tx, character.RawAwakeningBirth, int64) error
	SaveHeroAwakeningTx(context.Context, tx.Tx, character.Hero, int64) error
}

// heroTemplateProgressionBatch is the one-read form of
// HeroTemplateProgressionTx; fixtures without it keep the per-Hero read.
type heroTemplateProgressionBatch interface {
	HeroTemplateProgressionsTx(context.Context, tx.Queryer, string, []int64) (map[int64]character.HeroTemplateProgression, error)
}

// AwakeningHeroesTx does not seed legacy missing facets or infer raw stage from a template.
func (s Service) AwakeningHeroesTx(c context.Context, q tx.Queryer, p identity.PlayerID, revision string) ([]appi5.AwakeningHero, error) {
	if q == nil || s.AcquisitionStore == nil || s.Acquisition == nil || s.Awakening == nil {
		return nil, character.ErrRawAwakeningUnavailable
	}
	heroes, e := s.AcquisitionStore.ListHeroesTx(c, q, p)
	if e != nil {
		return nil, e
	}
	templates := map[int64]character.HeroTemplateProgression{}
	if batch, ok := s.Acquisition.(heroTemplateProgressionBatch); ok && len(heroes) != 0 {
		tableIDs := make([]int64, 0, len(heroes))
		for _, h := range heroes {
			tableIDs = append(tableIDs, h.TableID)
		}
		if templates, e = batch.HeroTemplateProgressionsTx(c, q, revision, distinctInt64s(tableIDs)); e != nil {
			return nil, e
		}
	}
	raws := map[int64]character.RawAwakeningBirth{}
	rawBulk := false
	if reader, ok := s.Awakening.(rawAwakeningPlayerReader); ok && len(heroes) != 0 {
		if raws, e = reader.ForPlayerTx(c, q, p); e != nil {
			return nil, e
		}
		rawBulk = true
	}
	out := make([]appi5.AwakeningHero, 0, len(heroes))
	for _, h := range heroes {
		template, ok := templates[h.TableID]
		if !ok {
			if template, e = s.Acquisition.HeroTemplateProgressionTx(c, q, revision, h.TableID); e != nil {
				return nil, e
			}
		}
		h.Kind = template.Kind
		var raw character.RawAwakeningBirth
		var found bool
		if rawBulk {
			raw, found = raws[h.PartnerID]
		} else if raw, found, e = s.Awakening.FindRawAwakeningTx(c, q, h.Ref()); e != nil {
			return nil, e
		}
		if !found {
			out = append(out, appi5.AwakeningHero{Hero: h})
			continue
		}
		if raw.CreationContentRevision != h.CreationContentRevision || !raw.BirthAt.Equal(h.CreatedAt) {
			return nil, character.ErrRawAwakeningUnavailable
		}
		out = append(out, appi5.AwakeningHero{Hero: h, Raw: &raw})
	}
	return out, nil
}

func (s Service) LockAwakeningHeroesTx(c context.Context, t tx.Tx, p identity.PlayerID, revision string) ([]appi5.AwakeningHero, error) {
	if s.AcquisitionStore == nil {
		return nil, character.ErrRawAwakeningUnavailable
	}
	if _, e := s.AcquisitionStore.LockRootTx(c, t, p); e != nil {
		return nil, e
	}
	heroes, e := s.AcquisitionStore.ListHeroesTx(c, t, p)
	if e != nil {
		return nil, e
	}
	slices.SortFunc(heroes, func(a, b character.Hero) int {
		if a.PartnerID < b.PartnerID {
			return -1
		}
		if a.PartnerID > b.PartnerID {
			return 1
		}
		return 0
	})
	for _, h := range heroes {
		if _, e = s.AcquisitionStore.LockHeroByPartnerIDTx(c, t, p, h.PartnerID); e != nil {
			return nil, e
		}
	}
	return s.AwakeningHeroesTx(c, t, p, revision)
}

// ApplyAwakeningHeroLockedTx composes in the mission transaction after its Character locks.
func (s Service) ApplyAwakeningHeroLockedTx(c context.Context, t tx.Tx, h appi5.AwakeningHero, d objective.AwakeDefinition, a objective.AwakeInstance, action string, op operation.Context, at time.Time) (appi5.AwakeningHero, error) {
	if s.Awakening == nil || t == nil || h.Hero.Validate() != nil || d.ID != a.Mission || d.Type != a.Type || a.OwnerID != h.Hero.PartnerID || d.Before != h.Hero.TableID || a.Validate() != nil || op.ID.IsZero() || at.IsZero() {
		return h, objective.ErrAwakeningRefused
	}
	next := h.Hero
	if d.Type == 1 {
		if action != "claim" || d.Stage != 2 {
			return h, objective.ErrAwakeningRefused
		}
		template, e := s.Acquisition.HeroTemplateProgressionTx(c, t, a.Revision, d.After)
		if e != nil {
			return h, e
		}
		if template.Kind != character.NormalHero || template.OriginTableID != h.Hero.OriginTableID {
			return h, objective.ErrAwakeningRefused
		}
		next.TableID = d.After
		if next.TableID != h.Hero.TableID && awakeningEquipsAwakeningSkin(next) {
			next.IllusionSkinID = character.AwakenedIllusionSkinID
		}
	} else if d.Type == 2 {
		if h.Raw == nil || h.Raw.Validate() != nil {
			return h, character.ErrRawAwakeningUnavailable
		}
		raw := *h.Raw
		stage := int64(-1)
		switch action {
		case "open":
			if d.Stage == 1 && raw.RawStage == 0 {
				stage = 1
			}
		case "cancel":
			if raw.RawStage == d.Stage {
				stage = 0
			}
		case "claim":
			if raw.RawStage == d.Stage {
				stage = d.Stage + 1
			}
		}
		if stage < 0 || stage > 3 {
			return h, objective.ErrAwakeningRefused
		}
		raw.RawStage = stage
		raw.Version++
		raw.UpdatedAt = gen.EffectiveObservation(at, raw.UpdatedAt, raw.CreatedAt).UTC()
		raw.ProducerReference = fmt.Sprintf("%s/%d/%d/%s", objective.AwakeningContract, a.Mission, a.Generation, op.ID.String())
		if e := s.Awakening.SaveRawAwakeningTx(c, t, raw, h.Raw.Version); e != nil {
			return h, e
		}
		h.Raw = &raw
	} else {
		return h, objective.ErrAwakeningRefused
	}
	next.StateVersion++
	next.UpdatedAt = gen.EffectiveObservation(at, next.UpdatedAt, next.CreatedAt).UTC()
	if e := s.Awakening.SaveHeroAwakeningTx(c, t, next, h.Hero.StateVersion); e != nil {
		return h, e
	}
	if next.TableID != h.Hero.TableID {
		if e := s.recordHeroJournalTx(c, t, next.PlayerID, next.PartnerID, lib.LogAwakened, at); e != nil {
			return h, e
		}
	}
	h.Hero = next
	return h, nil
}

// awakeningEquipsAwakeningSkin decides the stock presentation follow rule at the
// awakening completion. The awakening card is modelID(awaken_table_id); the base
// card is modelID(first_table_id); every other model is an event skin card
// (skin_skill.lua rows compiled into the qualified appearance catalogue).
// A selected event skin keeps the equipped appearance; the default (-1 with no
// ordinary skin card) and base (0) selectors switch to the awakening card.
func awakeningEquipsAwakeningSkin(h character.Hero) bool {
	if h.IllusionSkinID > character.AwakenedIllusionSkinID {
		return false
	}
	keepsOrdinarySkin := h.IllusionSkinID == character.DefaultIllusionSkinID && h.CurrentSkinID != 0
	return !keepsOrdinarySkin
}

// OverlayRosterTx projects the intrinsic facet without manufacturing a stage for legacy missing rows.
func (s Service) OverlayRosterTx(c context.Context, q tx.Queryer, actor identity.ActorContext, revision string, at time.Time, body map[string]any) error {
	heroes, e := s.AwakeningHeroesTx(c, q, actor.PlayerID, revision)
	if e != nil {
		return e
	}
	rows, ok := body["heros"].(map[string]any)
	if !ok {
		return errors.New("awakening roster shape mismatch")
	}
	for _, h := range heroes {
		if h.Raw == nil {
			continue
		}
		// A mode's team display projects only its saved partners (T0093); a
		// hero outside the body is simply not shown, as in every other overlay.
		row, ok := rows[fmt.Sprint(h.Hero.PartnerID)].(map[string]any)
		if !ok {
			continue
		}
		row["twice_awake_stage"] = h.Raw.RawStage
	}
	return nil
}

// HasAwakeningBloodEquipmentTx observes the equipped Blood gear through the shared
// equipment-state reader; Blood definitions carry material 0, so the mission item is
// the only gear identity.
func (s Service) HasAwakeningBloodEquipmentTx(c context.Context, q tx.Queryer, h character.Hero, d objective.AwakeDefinition, revision string) (bool, error) {
	if d.Type != 2 || d.Stage != 1 || h.TableID != d.Before {
		return false, objective.ErrAwakeningRefused
	}
	if s.EquipmentState == nil {
		return false, ErrHeroEquipmentUnavailable
	}
	state, e := s.EquipmentState.RawEquipmentStateTx(c, q, h.PlayerID, h.PartnerID, revision)
	if e != nil {
		return false, e
	}
	for _, slot := range state.Slots {
		if int64(slot.TemplateID) == d.Item {
			return true, nil
		}
	}
	return false, nil
}

// HasAwakeningHeroEquipmentTx observes the exact source item, never a previous mission's progress.
func (s Service) HasAwakeningHeroEquipmentTx(c context.Context, q tx.Queryer, h character.Hero, d objective.AwakeDefinition, revision string) (bool, error) {
	if d.Type != 1 || d.Stage != 1 || h.TableID != d.Before {
		return false, objective.ErrAwakeningRefused
	}
	if s.Equipment == nil {
		return false, ErrHeroEquipmentUnavailable
	}
	for i, collected := range h.Equipment {
		if collected == 0 {
			continue
		}
		pos, err := s.Equipment.HeroEquipmentPositionTx(c, q, revision, h.TableID, h.Color, int64(i+1))
		if err != nil {
			return false, err
		}
		if int64(pos.ItemID) == d.Item {
			return true, nil
		}
	}
	return false, nil
}
