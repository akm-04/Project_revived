package characterhero

import (
	"context"
	"errors"
	"time"

	"gxb.local/backend/v2/internal/application/characterasset"
	"gxb.local/backend/v2/internal/domain/character"
	"gxb.local/backend/v2/internal/domain/identity"
	"gxb.local/backend/v2/internal/domain/objective"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// HeroRosterTxContent is the exact-revision, caller-queryer content surface
// needed to reconstruct stock Hero roster views inside another owner's
// transaction (notably MID1 bootstrap projection).
type HeroRosterTxContent interface {
	HeroKindTx(context.Context, tx.Queryer, string, int64) (character.HeroKind, error)
	HeroExpPolicyTx(context.Context, tx.Queryer, string, int64) ([]character.HeroExpThreshold, error)
	heroFumoPositionTxReader
	heroFumoTargetTxReader
	characterasset.AppearanceTxContent
}

// heroRosterBatchTxContent is the one-read form of the same immutable content
// rows. A caller that supplies it pays one statement per content family instead
// of one per Hero (and per equipped slot).
type heroRosterBatchTxContent interface {
	HeroKindsForRevisionsTx(context.Context, tx.Queryer, map[string][]int64) (map[string]map[int64]character.HeroKind, error)
	HeroEquipmentPositionsTx(context.Context, tx.Queryer, string, [][2]int64) (map[[2]int64][]character.HeroEquipmentPosition, error)
	HeroFumoTargetsTx(context.Context, tx.Queryer, string, []int64) (map[int64]character.HeroFumoTarget, error)
	AppearanceSkinsTx(context.Context, tx.Queryer, string, []int64) (map[int64]characterasset.AppearanceSkinDefinition, error)
	AppearanceLIVEsTx(context.Context, tx.Queryer, string, []int64) (map[int64]characterasset.AppearanceLIVEDefinition, error)
}

// HeroRosterTxAppearanceStore is the owner-scoped durable appearance surface
// borrowed by read-only projection. It does not grant mutation ownership.
type HeroRosterTxAppearanceStore interface {
	ListHeroSkinEntitlementsTx(context.Context, tx.Queryer, identity.PlayerID, int64) ([]character.HeroSkinEntitlement, error)
	ListHeroLIVEEntitlementsTx(context.Context, tx.Queryer, identity.PlayerID, int64) ([]character.HeroLIVEEntitlement, error)
}

// heroRosterEntitlementBatch is the player-wide form of the entitlement reads.
type heroRosterEntitlementBatch interface {
	ListHeroSkinEntitlementsForPlayerTx(context.Context, tx.Queryer, identity.PlayerID) (map[int64][]character.HeroSkinEntitlement, error)
	ListHeroLIVEEntitlementsForPlayerTx(context.Context, tx.Queryer, identity.PlayerID) (map[int64][]character.HeroLIVEEntitlement, error)
}

// rawAwakeningPlayerReader is the player-scoped raw facet read used by the
// awakening equipment-position substitution during one roster projection.
type rawAwakeningPlayerReader interface {
	ForPlayerTx(context.Context, tx.Queryer, identity.PlayerID) (map[int64]character.RawAwakeningBirth, error)
}

// BuildRosterViewsTx enriches already-owned Hero rows for stock projection
// without opening a second transaction or changing durable state. Hero kind is
// resolved from each row's immutable creation revision, while current Fumo and
// appearance projection use the caller-pinned active roster revision. Timed
// appearance is qualified once at observedAt for the whole caller operation.
func BuildRosterViewsTx(ctx context.Context, q tx.Queryer, rosterRevision string, heroes []character.Hero, observedAt time.Time, store HeroRosterTxAppearanceStore, content HeroRosterTxContent, awakening *AwakeningPositionResolver) ([]HeroRosterView, error) {
	if q == nil || store == nil || content == nil || len(rosterRevision) != 64 || observedAt.IsZero() {
		return nil, errors.New("character hero: invalid roster projection input")
	}
	thresholds, err := content.HeroExpPolicyTx(ctx, q, rosterRevision, character.MaxHeroLevel)
	if err != nil {
		return nil, err
	}
	batch, _ := content.(heroRosterBatchTxContent)
	kinds, err := rosterKindsTx(ctx, q, content, batch, heroes)
	if err != nil {
		return nil, err
	}
	resolvedKinds := make([]character.HeroKind, len(heroes))
	for i := range heroes {
		if resolvedKinds[i], err = kinds(heroes[i]); err != nil {
			return nil, err
		}
	}
	skinsByPartner, livesByPartner, err := rosterEntitlementsTx(ctx, q, store, heroes)
	if err != nil {
		return nil, err
	}
	skinDefinitions, liveDefinitions, err := rosterAppearanceDefinitionsTx(ctx, q, batch, rosterRevision, skinsByPartner, livesByPartner)
	if err != nil {
		return nil, err
	}
	fumoLevels, err := rosterFumoInputsTx(ctx, q, content, batch, awakening, rosterRevision, heroes, resolvedKinds)
	if err != nil {
		return nil, err
	}
	out := make([]HeroRosterView, 0, len(heroes))
	for i := range heroes {
		h := heroes[i]
		kind := resolvedKinds[i]
		h.Kind = kind
		if err := h.Validate(); err != nil {
			return nil, err
		}
		// Stock windows print exp - totalExp(level-1); legacy rows below their
		// level floor project the source cumulative floor without rewriting state.
		if h.Exp, err = h.SourceCumulativeEXP(thresholds); err != nil {
			return nil, err
		}
		view := HeroRosterView{Hero: h}
		if kind == character.NormalHero {
			if view.FumoLevels, err = fumoLevels(h); err != nil {
				return nil, err
			}
		}
		appearance, err := characterasset.BuildEffectiveHeroAppearanceFromLookups(h, skinsByPartner[h.PartnerID], livesByPartner[h.PartnerID], observedAt,
			func(modelID int64) (characterasset.AppearanceSkinDefinition, bool, error) {
				if definition, ok := skinDefinitions[modelID]; ok {
					return definition, true, nil
				}
				if batch == nil {
					return content.AppearanceSkinTx(ctx, q, rosterRevision, modelID)
				}
				return characterasset.AppearanceSkinDefinition{}, false, nil
			},
			func(modelID int64) (characterasset.AppearanceLIVEDefinition, bool, error) {
				if definition, ok := liveDefinitions[modelID]; ok {
					return definition, true, nil
				}
				if batch == nil {
					return content.AppearanceLIVETx(ctx, q, rosterRevision, modelID)
				}
				return characterasset.AppearanceLIVEDefinition{}, false, nil
			})
		if err != nil {
			return nil, err
		}
		view.Appearance = appearance
		out = append(out, view)
	}
	return out, nil
}

// rosterKindsTx resolves every Hero kind before the projection loop. The
// immutable creation revision of each row selects its content revision.
func rosterKindsTx(ctx context.Context, q tx.Queryer, content HeroRosterTxContent, batch heroRosterBatchTxContent, heroes []character.Hero) (func(character.Hero) (character.HeroKind, error), error) {
	if batch == nil || len(heroes) == 0 {
		return func(h character.Hero) (character.HeroKind, error) {
			return content.HeroKindTx(ctx, q, h.CreationContentRevision, h.TableID)
		}, nil
	}
	revisions := map[string][]int64{}
	for _, h := range heroes {
		revisions[h.CreationContentRevision] = append(revisions[h.CreationContentRevision], h.TableID)
	}
	for revision := range revisions {
		revisions[revision] = distinctInt64s(revisions[revision])
	}
	resolved, err := batch.HeroKindsForRevisionsTx(ctx, q, revisions)
	if err != nil {
		return nil, err
	}
	return func(h character.Hero) (character.HeroKind, error) {
		if kind, ok := resolved[h.CreationContentRevision][h.TableID]; ok {
			return kind, nil
		}
		return content.HeroKindTx(ctx, q, h.CreationContentRevision, h.TableID)
	}, nil
}

// rosterEntitlementsTx reads every Hero's durable skin and LIVE rows. A store
// without the player-wide form is read per Hero, which keeps unit fixtures
// working without changing production behaviour.
func rosterEntitlementsTx(ctx context.Context, q tx.Queryer, store HeroRosterTxAppearanceStore, heroes []character.Hero) (map[int64][]character.HeroSkinEntitlement, map[int64][]character.HeroLIVEEntitlement, error) {
	skins := map[int64][]character.HeroSkinEntitlement{}
	lives := map[int64][]character.HeroLIVEEntitlement{}
	if len(heroes) == 0 {
		return skins, lives, nil
	}
	if batch, ok := store.(heroRosterEntitlementBatch); ok {
		player := heroes[0].PlayerID
		var err error
		skins, err = batch.ListHeroSkinEntitlementsForPlayerTx(ctx, q, player)
		if err != nil {
			return nil, nil, err
		}
		lives, err = batch.ListHeroLIVEEntitlementsForPlayerTx(ctx, q, player)
		if err != nil {
			return nil, nil, err
		}
		return skins, lives, nil
	}
	for _, h := range heroes {
		rows, err := store.ListHeroSkinEntitlementsTx(ctx, q, h.PlayerID, h.PartnerID)
		if err != nil {
			return nil, nil, err
		}
		skins[h.PartnerID] = rows
		liveRows, err := store.ListHeroLIVEEntitlementsTx(ctx, q, h.PlayerID, h.PartnerID)
		if err != nil {
			return nil, nil, err
		}
		lives[h.PartnerID] = liveRows
	}
	return skins, lives, nil
}

// rosterAppearanceDefinitionsTx loads the skin and LIVE definitions of every
// distinct entitled model in one read each.
func rosterAppearanceDefinitionsTx(ctx context.Context, q tx.Queryer, batch heroRosterBatchTxContent, revision string, skins map[int64][]character.HeroSkinEntitlement, lives map[int64][]character.HeroLIVEEntitlement) (map[int64]characterasset.AppearanceSkinDefinition, map[int64]characterasset.AppearanceLIVEDefinition, error) {
	skinDefinitions := map[int64]characterasset.AppearanceSkinDefinition{}
	liveDefinitions := map[int64]characterasset.AppearanceLIVEDefinition{}
	if batch == nil {
		return skinDefinitions, liveDefinitions, nil
	}
	skinModels := []int64{}
	liveModels := []int64{}
	for _, rows := range skins {
		for _, row := range rows {
			skinModels = append(skinModels, row.ModelID)
		}
	}
	for _, rows := range lives {
		for _, row := range rows {
			liveModels = append(liveModels, row.ModelID)
		}
	}
	var err error
	if skinDefinitions, err = batch.AppearanceSkinsTx(ctx, q, revision, distinctInt64s(skinModels)); err != nil {
		return nil, nil, err
	}
	if liveDefinitions, err = batch.AppearanceLIVEsTx(ctx, q, revision, distinctInt64s(liveModels)); err != nil {
		return nil, nil, err
	}
	return skinDefinitions, liveDefinitions, nil
}

// rosterFumoInputsTx pre-resolves every equipped slot's content position and
// Fumo target once, including the raw-awakening substitution, and returns the
// per-Hero level derivation.
func rosterFumoInputsTx(ctx context.Context, q tx.Queryer, content HeroRosterTxContent, batch heroRosterBatchTxContent, awakening *AwakeningPositionResolver, revision string, heroes []character.Hero, kinds []character.HeroKind) (func(character.Hero) (character.HeroFumoSlots, error), error) {
	normal := normalHeroes(heroes, kinds)
	if batch == nil || len(normal) == 0 {
		return func(h character.Hero) (character.HeroFumoSlots, error) {
			return deriveFumoLevelsTxWith(ctx, q, revision, h, content, content, awakening)
		}, nil
	}
	keys := [][2]int64{}
	for _, h := range normal {
		keys = append(keys, [2]int64{h.TableID, h.Color})
	}
	positions, err := batch.HeroEquipmentPositionsTx(ctx, q, revision, distinctPositionKeys(keys))
	if err != nil {
		return nil, err
	}
	var raw map[int64]character.RawAwakeningBirth
	rawBulk := false
	if awakening != nil {
		if reader, ok := awakening.Raw.(rawAwakeningPlayerReader); ok {
			if raw, err = reader.ForPlayerTx(ctx, q, normal[0].PlayerID); err != nil {
				return nil, err
			}
			rawBulk = true
		}
	}
	resolved := map[[2]int64]character.HeroEquipmentPosition{}
	neededTargets := []int64{}
	var catalog objective.AwakeCatalog
	catalogLoaded := false
	for _, h := range normal {
		for slot := int64(1); slot <= character.HeroEquipmentSlotCount; slot++ {
			if h.Fumo[slot-1] == 0 && h.Equipment[slot-1] == 0 {
				continue
			}
			pos, err := rosterPositionTx(ctx, q, content, revision, h, slot, positions)
			if err != nil {
				return nil, err
			}
			if rawBulk {
				pos, err = resolveRosterAwakeningPosition(ctx, q, awakening, raw, revision, h, pos, &catalog, &catalogLoaded)
			} else if awakening != nil {
				pos, err = awakening.ResolveTx(ctx, q, h, revision, pos)
			}
			if err != nil {
				return nil, err
			}
			resolved[[2]int64{h.PartnerID, slot}] = pos
			if h.Fumo[slot-1] != 0 && pos.ItemID.Valid() {
				neededTargets = append(neededTargets, int64(pos.ItemID))
			}
		}
	}
	targets, err := batch.HeroFumoTargetsTx(ctx, q, revision, distinctInt64s(neededTargets))
	if err != nil {
		return nil, err
	}
	return func(h character.Hero) (character.HeroFumoSlots, error) {
		var out character.HeroFumoSlots
		for slot := int64(1); slot <= character.HeroEquipmentSlotCount; slot++ {
			pos, ok := resolved[[2]int64{h.PartnerID, slot}]
			if !ok {
				continue
			}
			if !pos.ItemID.Valid() {
				if h.Fumo[slot-1] != 0 {
					return out, errors.New("character hero: raw Fumo without mapped item")
				}
				continue
			}
			if h.Fumo[slot-1] == 0 {
				continue
			}
			target, ok := targets[int64(pos.ItemID)]
			if !ok {
				if target, err = content.HeroFumoTargetTx(ctx, q, revision, pos.ItemID); err != nil {
					return out, err
				}
			}
			level, err := deriveFumoLevel(h.Fumo[slot-1], target)
			if err != nil {
				return out, err
			}
			out[slot-1] = level
		}
		return out, nil
	}, nil
}

func rosterPositionTx(ctx context.Context, q tx.Queryer, content HeroRosterTxContent, revision string, h character.Hero, slot int64, positions map[[2]int64][]character.HeroEquipmentPosition) (character.HeroEquipmentPosition, error) {
	if rows, ok := positions[[2]int64{h.TableID, h.Color}]; ok && slot <= int64(len(rows)) {
		if pos := rows[slot-1]; pos.Slot == slot {
			return pos, nil
		}
	}
	return content.HeroEquipmentPositionTx(ctx, q, revision, h.TableID, h.Color, slot)
}

// resolveRosterAwakeningPosition mirrors AwakeningPositionResolver.ResolveTx
// with the roster's one-read raw facets and at most one awakening catalogue.
func resolveRosterAwakeningPosition(ctx context.Context, q tx.Queryer, awakening *AwakeningPositionResolver, raw map[int64]character.RawAwakeningBirth, revision string, h character.Hero, pos character.HeroEquipmentPosition, catalog *objective.AwakeCatalog, catalogLoaded *bool) (character.HeroEquipmentPosition, error) {
	if pos.OrdinaryEligible || !pos.ItemID.Valid() {
		return pos, nil
	}
	f, found := raw[h.PartnerID]
	if !found {
		return pos, nil
	}
	if f.Validate() != nil || f.CreationContentRevision != h.CreationContentRevision || !f.BirthAt.Equal(h.CreatedAt) {
		return pos, character.ErrRawAwakeningUnavailable
	}
	if f.RawStage <= 1 {
		return pos, nil
	}
	if !*catalogLoaded {
		if awakening.Content == nil {
			return pos, character.ErrRawAwakeningUnavailable
		}
		c, err := awakening.Content.AwakeningCatalogTx(ctx, q, revision)
		if err != nil {
			return pos, err
		}
		*catalog, *catalogLoaded = c, true
	}
	for _, definition := range catalog.Definitions {
		if definition.Type == 2 && definition.Stage == 1 && definition.Before == h.TableID {
			pos.ItemID = character.EquipmentTemplateID(definition.Item)
			return pos, nil
		}
	}
	return pos, character.ErrRawAwakeningUnavailable
}

func normalHeroes(heroes []character.Hero, kinds []character.HeroKind) []character.Hero {
	out := make([]character.Hero, 0, len(heroes))
	for i, h := range heroes {
		if kinds[i] == character.NormalHero {
			out = append(out, h)
		}
	}
	return out
}

func distinctInt64s(values []int64) []int64 {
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

func distinctPositionKeys(values [][2]int64) [][2]int64 {
	seen := map[[2]int64]struct{}{}
	out := make([][2]int64, 0, len(values))
	for _, value := range values {
		if _, ok := seen[value]; ok {
			continue
		}
		seen[value] = struct{}{}
		out = append(out, value)
	}
	return out
}
