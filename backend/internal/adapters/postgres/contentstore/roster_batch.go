package contentstore

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"gxb.local/backend/v2/internal/application/characterasset"
	"gxb.local/backend/v2/internal/content/builtin"
	"gxb.local/backend/v2/internal/domain/character"
	"gxb.local/backend/v2/internal/foundation/tx"
)

// The batch readers below serve one caller-owned snapshot of a whole roster.
// They read the same immutable content rows as their single-key counterparts
// and validate every row the same way; only the statement count changes.

// HeroKindsForRevisionsTx resolves Hero projection kinds for (revision, table)
// pairs that may span several immutable creation revisions in one read.
func (Store) HeroKindsForRevisionsTx(ctx context.Context, q tx.Queryer, revisions map[string][]int64) (map[string]map[int64]character.HeroKind, error) {
	out := map[string]map[int64]character.HeroKind{}
	if q == nil || len(revisions) == 0 {
		return out, errors.New("content store: invalid Hero kind batch lookup")
	}
	keys := []string{}
	tables := []int64{}
	for revision, tableIDs := range revisions {
		if len(revision) != 64 || len(tableIDs) == 0 {
			return nil, errors.New("content store: invalid Hero kind batch lookup")
		}
		for _, tableID := range tableIDs {
			if tableID <= 0 {
				return nil, errors.New("content store: invalid Hero kind batch lookup")
			}
			keys = append(keys, revision)
			tables = append(tables, tableID)
		}
	}
	var raw string
	if err := q.QueryRow(ctx, `SELECT COALESCE(jsonb_agg(jsonb_build_object('revision_id',revision_id,'table_id',table_id,'kind',kind) ORDER BY revision_id,table_id),'[]'::jsonb)::text FROM gxb_content_hero_templates WHERE (revision_id,table_id) IN (SELECT r,t FROM unnest($1::text[],$2::bigint[]) AS x(r,t))`, keys, tables).Scan(&raw); err != nil {
		return nil, err
	}
	var rows []struct {
		RevisionID string `json:"revision_id"`
		TableID    int64  `json:"table_id"`
		Kind       string `json:"kind"`
	}
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	for _, row := range rows {
		kind := character.HeroKind(row.Kind)
		if kind != character.NormalHero && kind != character.SuperHero {
			return nil, errors.New("content store: invalid Hero kind")
		}
		if out[row.RevisionID] == nil {
			out[row.RevisionID] = map[int64]character.HeroKind{}
		}
		out[row.RevisionID][row.TableID] = kind
	}
	return out, nil
}

// HeroEquipmentPositionsTx resolves every slot of the requested
// (hero table, color) mappings in one read.
func (Store) HeroEquipmentPositionsTx(ctx context.Context, q tx.Queryer, revision string, keys [][2]int64) (map[[2]int64][]character.HeroEquipmentPosition, error) {
	out := map[[2]int64][]character.HeroEquipmentPosition{}
	if q == nil || len(revision) != 64 {
		return out, errors.New("content store: invalid Hero equipment batch lookup")
	}
	if len(keys) == 0 {
		return out, nil
	}
	tables := make([]int64, 0, len(keys))
	colors := make([]int64, 0, len(keys))
	for _, key := range keys {
		if key[0] <= 0 || key[1] < 1 || key[1] > 16 {
			return nil, errors.New("content store: invalid Hero equipment batch lookup")
		}
		tables = append(tables, key[0])
		colors = append(colors, key[1])
	}
	var raw string
	if err := q.QueryRow(ctx, `SELECT COALESCE(jsonb_agg(jsonb_build_object('hero_table_id',hero_table_id,'color',color,'slot',slot,'item_id',item_id,'ordinary_eligible',ordinary_eligible) ORDER BY hero_table_id,color,slot),'[]'::jsonb)::text FROM gxb_content_hero_equipment WHERE revision_id=$1 AND (hero_table_id,color) IN (SELECT h,c FROM unnest($2::bigint[],$3::bigint[]) AS x(h,c))`, revision, tables, colors).Scan(&raw); err != nil {
		return nil, err
	}
	var rows []struct {
		HeroTableID      int64 `json:"hero_table_id"`
		Color            int64 `json:"color"`
		Slot             int64 `json:"slot"`
		ItemID           int64 `json:"item_id"`
		OrdinaryEligible bool  `json:"ordinary_eligible"`
	}
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	for _, row := range rows {
		position := character.HeroEquipmentPosition{HeroTableID: row.HeroTableID, Color: row.Color, Slot: row.Slot, ItemID: character.EquipmentTemplateID(row.ItemID), OrdinaryEligible: row.OrdinaryEligible}
		if err := position.Validate(); err != nil {
			return nil, err
		}
		key := [2]int64{row.HeroTableID, row.Color}
		out[key] = append(out[key], position)
	}
	return out, nil
}

// HeroFumoTargetsTx resolves the requested Fumo target rows in one read.
func (Store) HeroFumoTargetsTx(ctx context.Context, q tx.Queryer, revision string, itemIDs []int64) (map[int64]character.HeroFumoTarget, error) {
	out := map[int64]character.HeroFumoTarget{}
	if q == nil || len(revision) != 64 {
		return out, errors.New("content store: invalid Hero Fumo target batch lookup")
	}
	if len(itemIDs) == 0 {
		return out, nil
	}
	for _, itemID := range itemIDs {
		if itemID <= 0 {
			return nil, errors.New("content store: invalid Hero Fumo target batch lookup")
		}
	}
	var raw string
	if err := q.QueryRow(ctx, `SELECT COALESCE(jsonb_agg(jsonb_build_object('item_id',item_id,'threshold_increments',threshold_increments,'total_cap',total_cap,'mana_per_fumo',mana_per_fumo,'stage_delta_by_attr',stage_delta_by_attr) ORDER BY item_id),'[]'::jsonb)::text FROM gxb_content_hero_fumo_targets WHERE revision_id=$1 AND item_id=ANY($2::bigint[])`, revision, itemIDs).Scan(&raw); err != nil {
		return nil, err
	}
	var rows []struct {
		ItemID              int64               `json:"item_id"`
		ThresholdIncrements []int64             `json:"threshold_increments"`
		TotalCap            int64               `json:"total_cap"`
		ManaPerFumo         int64               `json:"mana_per_fumo"`
		StageDeltaByAttr    []map[string]string `json:"stage_delta_by_attr"`
	}
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	for _, row := range rows {
		target := character.HeroFumoTarget{ItemID: character.EquipmentTemplateID(row.ItemID), ThresholdIncrements: row.ThresholdIncrements, TotalCap: row.TotalCap, ManaPerFumo: row.ManaPerFumo}
		target.StageDeltaByAttr = make([]map[int64]string, len(row.StageDeltaByAttr))
		for i, attrs := range row.StageDeltaByAttr {
			target.StageDeltaByAttr[i] = make(map[int64]string, len(attrs))
			for rawID, value := range attrs {
				id, err := strconv.ParseInt(rawID, 10, 64)
				if err != nil || id <= 0 {
					return nil, errors.New("content store: invalid Hero Fumo attribute id")
				}
				target.StageDeltaByAttr[i][id] = value
			}
		}
		if err := target.Validate(); err != nil {
			return nil, err
		}
		out[row.ItemID] = target
	}
	return out, nil
}

func (Store) AppearanceSkinsTx(ctx context.Context, q tx.Queryer, revision string, modelIDs []int64) (map[int64]characterasset.AppearanceSkinDefinition, error) {
	out := map[int64]characterasset.AppearanceSkinDefinition{}
	if q == nil || len(revision) != 64 {
		return out, errors.New("content store: invalid appearance skin batch lookup")
	}
	if len(modelIDs) == 0 {
		return out, nil
	}
	var raw string
	if err := q.QueryRow(ctx, `SELECT COALESCE(jsonb_agg(jsonb_build_object('model_id',model_id,'hero_origin_table_id',hero_origin_table_id,'skin_skill_id',skin_skill_id) ORDER BY model_id),'[]'::jsonb)::text FROM gxb_content_appearance_skins WHERE revision_id=$1 AND model_id=ANY($2::bigint[])`, revision, modelIDs).Scan(&raw); err != nil {
		return nil, err
	}
	var rows []struct {
		ModelID           int64 `json:"model_id"`
		HeroOriginTableID int64 `json:"hero_origin_table_id"`
		SkinSkillID       int64 `json:"skin_skill_id"`
	}
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	for _, row := range rows {
		definition := characterasset.AppearanceSkinDefinition{ModelID: row.ModelID, HeroOriginTableID: row.HeroOriginTableID, SkinSkillID: row.SkinSkillID}
		if err := definition.Validate(); err != nil {
			return nil, err
		}
		out[row.ModelID] = definition
	}
	return out, nil
}

func (Store) AppearanceLIVEsTx(ctx context.Context, q tx.Queryer, revision string, modelIDs []int64) (map[int64]characterasset.AppearanceLIVEDefinition, error) {
	out := map[int64]characterasset.AppearanceLIVEDefinition{}
	if q == nil || len(revision) != 64 {
		return out, errors.New("content store: invalid appearance LIVE batch lookup")
	}
	if len(modelIDs) == 0 {
		return out, nil
	}
	var raw string
	if err := q.QueryRow(ctx, `SELECT COALESCE(jsonb_agg(jsonb_build_object('model_id',model_id,'hero_origin_table_id',hero_origin_table_id,'crystal_cost',crystal_cost,'activation_item_id',activation_item_id,'activation_item_count',activation_item_count) ORDER BY model_id),'[]'::jsonb)::text FROM gxb_content_appearance_live WHERE revision_id=$1 AND model_id=ANY($2::bigint[])`, revision, modelIDs).Scan(&raw); err != nil {
		return nil, err
	}
	var rows []struct {
		ModelID             int64 `json:"model_id"`
		HeroOriginTableID   int64 `json:"hero_origin_table_id"`
		CrystalCost         int64 `json:"crystal_cost"`
		ActivationItemID    int64 `json:"activation_item_id"`
		ActivationItemCount int64 `json:"activation_item_count"`
	}
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	for _, row := range rows {
		definition := characterasset.AppearanceLIVEDefinition{ModelID: row.ModelID, HeroOriginTableID: row.HeroOriginTableID, CrystalCost: row.CrystalCost, ActivationItemID: row.ActivationItemID, ActivationItemCount: row.ActivationItemCount}
		if err := definition.Validate(); err != nil {
			return nil, err
		}
		out[row.ModelID] = definition
	}
	return out, nil
}

// HeroSkillCatalogsTx resolves the requested Hero skill slot catalogues in one
// read so an eligibility projection does not query once per Hero.
func (Store) HeroSkillCatalogsTx(ctx context.Context, q tx.Queryer, revision string, tableIDs []int64) (map[int64]character.HeroSkillCatalog, error) {
	out := map[int64]character.HeroSkillCatalog{}
	if q == nil || len(revision) != 64 {
		return out, errors.New("content store: invalid Hero skill batch lookup")
	}
	if len(tableIDs) == 0 {
		return out, nil
	}
	var raw string
	if err := q.QueryRow(ctx, `SELECT COALESCE(jsonb_agg(jsonb_build_object('table_id',table_id,'skill_slots',skill_slots) ORDER BY table_id),'[]'::jsonb)::text FROM gxb_content_hero_templates WHERE revision_id=$1 AND table_id=ANY($2::bigint[]) AND skill_slots IS NOT NULL`, revision, tableIDs).Scan(&raw); err != nil {
		return nil, err
	}
	var rows []struct {
		TableID    int64           `json:"table_id"`
		SkillSlots json.RawMessage `json:"skill_slots"`
	}
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	for _, row := range rows {
		var slots []builtin.HeroSkillSlot
		if err := json.Unmarshal(row.SkillSlots, &slots); err != nil {
			return nil, err
		}
		catalog := character.HeroSkillCatalog{TableID: row.TableID, ContentRevision: revision}
		if len(slots) != 6 {
			return nil, errors.New("Hero skill incomplete content slots")
		}
		for i, slot := range slots {
			if len(slot.ChoiceIDs) == 0 || len(slot.ChoiceIDs) != len(slot.BookItemIDs) || slot.DefaultID != slot.ChoiceIDs[0] {
				return nil, errors.New("Hero skill inconsistent catalog")
			}
			for j, id := range slot.ChoiceIDs {
				catalog.Choices[i] = append(catalog.Choices[i], character.HeroSkillOption{ID: id, BookItemID: slot.BookItemIDs[j]})
			}
		}
		if err := catalog.Validate(); err != nil {
			return nil, err
		}
		out[row.TableID] = catalog
	}
	return out, nil
}

// HeroTemplateProgressionsTx resolves the requested Hero progression templates
// in one read with the same field validation as HeroTemplateProgressionTx.
func (Store) HeroTemplateProgressionsTx(ctx context.Context, q tx.Queryer, revision string, tableIDs []int64) (map[int64]character.HeroTemplateProgression, error) {
	out := map[int64]character.HeroTemplateProgression{}
	if q == nil || len(revision) != 64 {
		return out, errors.New("content store: invalid Hero template progression batch lookup")
	}
	if len(tableIDs) == 0 {
		return out, nil
	}
	var raw string
	if err := q.QueryRow(ctx, `SELECT COALESCE(jsonb_agg(jsonb_build_object('table_id',table_id,'kind',kind,'origin_table_id',origin_table_id,'fragment_item_id',fragment_item_id,'initial_star',initial_star) ORDER BY table_id),'[]'::jsonb)::text FROM gxb_content_hero_templates WHERE revision_id=$1 AND table_id=ANY($2::bigint[])`, revision, tableIDs).Scan(&raw); err != nil {
		return nil, err
	}
	var rows []struct {
		TableID        int64  `json:"table_id"`
		Kind           string `json:"kind"`
		OriginTableID  int64  `json:"origin_table_id"`
		FragmentItemID int64  `json:"fragment_item_id"`
		InitialStar    int64  `json:"initial_star"`
	}
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return nil, err
	}
	for _, row := range rows {
		progression := character.HeroTemplateProgression{Kind: character.HeroKind(row.Kind), OriginTableID: row.OriginTableID, FragmentItemID: row.FragmentItemID, InitialStar: row.InitialStar}
		if (progression.Kind != character.NormalHero && progression.Kind != character.SuperHero) || progression.OriginTableID <= 0 || progression.FragmentItemID < 0 || progression.InitialStar < 1 || progression.InitialStar > character.MaxHeroStar {
			return nil, errors.New("content store: invalid Hero template progression")
		}
		out[row.TableID] = progression
	}
	return out, nil
}
