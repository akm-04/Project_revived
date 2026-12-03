-- owner: content-registry
-- R4C: deterministic immutable content installation and explicit activation.

-- Transaction-scoped synthetic registry fence. 0x47584231='GXB1', 0x434E5400='CNT\0'.
-- name: LockContentRegistry :exec
SELECT pg_advisory_xact_lock(1196966449, 1129206784);

-- name: TryInsertContentRevision :one
WITH ins AS (
  INSERT INTO gxb_content_revisions(
    revision_id, content_sha256, schema_version, compiler_version, parser_version, manifest
  ) VALUES ($1, decode($1,'hex'), $2, $3, $4, $5::jsonb)
  ON CONFLICT (revision_id) DO NOTHING
  RETURNING revision_id
)
SELECT EXISTS(SELECT 1 FROM ins) AS inserted;

-- name: InsertContentResources :one
WITH expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'resources') AS x(
    definition_key text, class text, catalog_status text, settlement_activation text,
    resource_key text, item_id bigint, source_asset_id bigint, item_type bigint, partner_id bigint,
    stack_cap bigint, overflow_to_mail boolean, regen_seconds bigint, regen_amount bigint,
    cap_rule text, static_cap bigint, specialized_owner text, reason text
  )
), ins AS (
  INSERT INTO gxb_content_resource_definitions(
    revision_id, definition_key, class, catalog_status, settlement_activation, resource_key, item_id,
    source_asset_id, item_type, partner_id, stack_cap, overflow_to_mail, regen_seconds, regen_amount,
    cap_rule, static_cap, specialized_owner, reason
  )
  SELECT $1, definition_key, class, catalog_status, settlement_activation, resource_key, item_id,
    source_asset_id, item_type, partner_id, stack_cap, overflow_to_mail, regen_seconds, regen_amount,
    cap_rule, static_cap, specialized_owner, reason
  FROM expected
  RETURNING 1
)
SELECT count(*)::bigint FROM ins;

-- name: InsertContentPlayerProgression :one
WITH expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'rows') AS x(
    award_energy bigint, energy bigint, exp bigint, expedition_mana bigint,
    hero_lev bigint, lev bigint, power bigint, total_exp bigint
  )
), ins AS (
  INSERT INTO gxb_content_player_progression(
    revision_id, level, max_energy, exp_delta, award_energy, total_exp, hero_max_level, power, expedition_mana
  )
  SELECT $1, lev, energy, exp, award_energy, total_exp, hero_lev, power, expedition_mana
  FROM expected
  RETURNING 1
)
SELECT count(*)::bigint FROM ins;


-- name: InsertContentFunctionGates :one
WITH expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'gates') AS x(
    function_id bigint, gate_kind text, required_level bigint, raw_open_value text,
    source_fact_key text, announcement_capability text
  )
), ins AS (
  INSERT INTO gxb_content_function_gates(
    revision_id,function_id,gate_kind,required_level,raw_open_value,source_fact_key,announcement_capability
  )
  SELECT $1,function_id,gate_kind,required_level,raw_open_value,source_fact_key,announcement_capability
  FROM expected
  RETURNING 1
)
SELECT count(*)::bigint FROM ins;

-- name: InsertContentObjectives :one
WITH expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'definitions') AS x(
    program_id text, stock_family bigint, objective_id bigint, definition_revision text,
    strategy text, accepted_fact_kind text, target bigint, generation_kind text,
    prerequisite_policy jsonb, reward_plan jsonb, huoyue bigint, presentation jsonb
  )
), ins AS (
  INSERT INTO gxb_content_objective_definitions(
    revision_id, program_id, stock_family, objective_id, definition_revision, strategy, accepted_fact_kind,
    target, generation_kind, prerequisite_policy, reward_plan, huoyue, presentation
  )
  SELECT $1, program_id, stock_family, objective_id, definition_revision, strategy, accepted_fact_kind,
    target, generation_kind, prerequisite_policy, reward_plan, huoyue, presentation
  FROM expected
  RETURNING 1
)
SELECT count(*)::bigint FROM ins;

-- name: InsertContentHeroCore :one
WITH template_expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'templates') AS x(
    table_id bigint, origin_table_id bigint, hero_kind text, initial_star smallint,
    stone_item_id bigint, awaken_table_id bigint, first_table_id bigint, skill_slots jsonb
  )
), template_ins AS (
  INSERT INTO gxb_content_hero_templates(
    revision_id,table_id,origin_table_id,kind,is_awakened,initial_star,fragment_item_id,skill_slots
  )
  SELECT $1,table_id,origin_table_id,hero_kind,
         (hero_kind='NORMAL' AND table_id<>origin_table_id),initial_star,stone_item_id,skill_slots
  FROM template_expected
  RETURNING 1
), exp_item_expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'exp_items') AS x(
    item_id bigint, exp_value bigint
  )
), exp_item_ins AS (
  INSERT INTO gxb_content_hero_exp_items(revision_id,item_id,exp_value)
  SELECT $1,item_id,exp_value FROM exp_item_expected
  RETURNING 1
), exp_expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'exp_rows') AS x(
    level smallint, exp_delta bigint, total_exp bigint
  )
), exp_ins AS (
  INSERT INTO gxb_content_hero_exp(revision_id,level,exp_delta,total_exp)
  SELECT $1,level,exp_delta,total_exp FROM exp_expected
  RETURNING 1
), normal_expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'normal_star_rows') AS x(
    star smallint, evolve_num bigint, evolve_mana bigint, summon_num bigint, summon_mana bigint
  )
), normal_ins AS (
  INSERT INTO gxb_content_hero_normal_star(
    revision_id,target_star,evolve_fragment_count,evolve_mana,summon_fragment_count,summon_mana
  )
  SELECT $1,star,evolve_num,evolve_mana,summon_num,summon_mana FROM normal_expected
  RETURNING 1
), super_expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'super_star_rows') AS x(
    star smallint, mana_cost bigint, stone_cost bigint, need_hero_num smallint,
    effective_client_reachable boolean
  )
), super_ins AS (
  INSERT INTO gxb_content_hero_super_star(
    revision_id,target_star,fragment_count,mana,need_hero_num,effective_client_reachable
  )
  SELECT $1,star,stone_cost,mana_cost,need_hero_num,effective_client_reachable FROM super_expected
  RETURNING 1
), prereq_expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'super_prerequisites') AS x(
    super_table_id bigint, ordinal smallint, origin_table_id bigint
  )
), prereq_ins AS (
  INSERT INTO gxb_content_super_hero_prerequisites(
    revision_id,super_table_id,ordinal,prerequisite_origin_table_id
  )
  SELECT $1,super_table_id,ordinal,origin_table_id FROM prereq_expected
  RETURNING 1
), counts AS (
  SELECT
    (SELECT count(*)::bigint FROM template_ins) AS template_count,
    (SELECT count(*)::bigint FROM exp_item_ins) AS exp_item_count,
    (SELECT count(*)::bigint FROM exp_ins) AS exp_count,
    (SELECT count(*)::bigint FROM normal_ins) AS normal_count,
    (SELECT count(*)::bigint FROM super_ins) AS super_count,
    (SELECT count(*)::bigint FROM prereq_ins) AS prereq_count
)
SELECT template_count
FROM counts
WHERE exp_item_count >= 0 AND exp_count >= 0 AND normal_count >= 0 AND super_count >= 0 AND prereq_count >= 0;

-- name: InsertContentPetCore :one
WITH expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'templates') AS x(
    table_id bigint, origin_table_id bigint, is_awakened boolean, awaken_table_id bigint, initial_star smallint
  )
), ins AS (
  INSERT INTO gxb_content_pet_templates(
    revision_id,table_id,origin_table_id,is_awakened,awaken_table_id,initial_star
  )
  SELECT $1,table_id,origin_table_id,is_awakened,awaken_table_id,initial_star
  FROM expected
  RETURNING 1
)
SELECT count(*)::bigint FROM ins;

-- name: InsertContentPetAcquisition :one
WITH template_expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'templates') AS x(
    table_id bigint, origin_table_id bigint, initial_star smallint,
    egg_item_id bigint, essence_item_id bigint, fragment_count bigint,
    hatch_seconds bigint, summon_type bigint
  )
), template_ins AS (
  INSERT INTO gxb_content_pet_acquisition(
    revision_id,table_id,origin_table_id,initial_star,egg_item_id,essence_item_id,
    fragment_count,hatch_seconds,summon_type
  )
  SELECT $1,table_id,origin_table_id,initial_star,egg_item_id,essence_item_id,
         fragment_count,hatch_seconds,summon_type
  FROM template_expected
  RETURNING 1
), policy_ins AS (
  INSERT INTO gxb_content_pet_acquisition_policy(revision_id,starter_egg_item_id,hatch_cost_param)
  SELECT $1,
         (($2::jsonb)->'policy'->>'starter_egg_item_id')::bigint,
         (($2::jsonb)->'policy'->>'hatch_cost_param')::bigint
  RETURNING 1
)
SELECT (SELECT count(*)::bigint FROM template_ins)
WHERE (SELECT count(*) FROM policy_ins)=1;

-- name: InsertContentPetProgression :one
WITH template_expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'templates') AS x(table_id bigint, stone_item_id bigint)
), template_ins AS (
  INSERT INTO gxb_content_pet_progression(revision_id,table_id,stone_item_id)
  SELECT $1,table_id,stone_item_id FROM template_expected RETURNING 1
), slot_expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'skill_slots') AS x(table_id bigint, slot smallint, source_skill_id bigint, star_bonus bigint)
), slot_ins AS (
  INSERT INTO gxb_content_pet_skill_slots(revision_id,table_id,slot,source_skill_id,star_bonus)
  SELECT $1,table_id,slot,source_skill_id,star_bonus FROM slot_expected RETURNING 1
), exp_expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'exp_rows') AS x(level bigint, exp_delta bigint, total_exp bigint)
), exp_ins AS (
  INSERT INTO gxb_content_pet_exp(revision_id,level,exp_delta,total_exp)
  SELECT $1,level,exp_delta,total_exp FROM exp_expected RETURNING 1
), item_expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'exp_items') AS x(item_id bigint, exp_value bigint)
), item_ins AS (
  INSERT INTO gxb_content_pet_exp_items(revision_id,item_id,exp_value)
  SELECT $1,item_id,exp_value FROM item_expected RETURNING 1
), book_expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'skill_books') AS x(effective_level bigint, book_count bigint)
), book_ins AS (
  INSERT INTO gxb_content_pet_skill_books(revision_id,effective_level,book_count)
  SELECT $1,effective_level,book_count FROM book_expected RETURNING 1
), policy_expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'slot_policy') AS x(slot smallint, effective_offset bigint, min_color bigint, requires_awakened boolean)
), policy_ins AS (
  INSERT INTO gxb_content_pet_skill_slot_policy(revision_id,slot,effective_offset,min_color,requires_awakened)
  SELECT $1,slot,effective_offset,min_color,requires_awakened FROM policy_expected RETURNING 1
), evolution_expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'evolution_rows') AS x(target_star smallint, stone_count bigint)
), evolution_ins AS (
  INSERT INTO gxb_content_pet_evolution(revision_id,target_star,stone_count)
  SELECT $1,target_star,stone_count FROM evolution_expected RETURNING 1
), progression_policy_ins AS (
  INSERT INTO gxb_content_pet_progression_policy(revision_id,skill_book_item_id)
  SELECT $1,(($2::jsonb)->'policy'->>'skill_book_item_id')::bigint RETURNING 1
)
SELECT (SELECT count(*)::bigint FROM template_ins)
WHERE (SELECT count(*) FROM slot_ins)=270
  AND (SELECT count(*) FROM exp_ins)=100
  AND (SELECT count(*) FROM item_ins)=3
  AND (SELECT count(*) FROM book_ins)=130
  AND (SELECT count(*) FROM policy_ins)=5
  AND (SELECT count(*) FROM evolution_ins)=4
  AND (SELECT count(*) FROM progression_policy_ins)=1;

-- name: InsertContentEquipmentPrimitives :one
WITH item_expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'items') AS x(
    item_id bigint, source_item_type bigint, required_level bigint, compose_mana bigint
  )
), item_ins AS (
  INSERT INTO gxb_content_equipment_primitives(
    revision_id,item_id,resource_definition_key,source_item_type,required_level,compose_mana
  )
  SELECT $1,item_id,'stack_item:' || item_id::text,source_item_type,required_level,compose_mana
  FROM item_expected RETURNING 1
), edge_expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'recipe_edges') AS x(
    parent_item_id bigint, ordinal bigint, component_item_id bigint, component_count bigint
  )
), edge_ins AS (
  INSERT INTO gxb_content_equipment_recipe_edges(
    revision_id,parent_item_id,ordinal,component_item_id,component_count
  )
  SELECT $1,parent_item_id,ordinal,component_item_id,component_count
  FROM edge_expected RETURNING 1
)
SELECT (SELECT count(*)::bigint FROM item_ins)
WHERE (SELECT count(*) FROM edge_ins)=jsonb_array_length(($2::jsonb)->'recipe_edges');

-- name: InsertContentHeroEquipment :one
WITH expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'positions') AS x(
    hero_table_id bigint, color smallint, slot smallint, item_id bigint, ordinary_eligible boolean
  )
), ins AS (
  INSERT INTO gxb_content_hero_equipment(
    revision_id,hero_table_id,color,slot,item_id,ordinary_eligible
  )
  SELECT $1,hero_table_id,color,slot,item_id,ordinary_eligible FROM expected
  RETURNING 1
)
SELECT count(*)::bigint FROM ins;

-- name: InsertContentSuperEquipment :one
WITH position_expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'positions') AS x(
    hero_table_id bigint, slot smallint, item_id bigint
  )
), position_ins AS (
  INSERT INTO gxb_content_super_equipment_positions(revision_id,hero_table_id,slot,item_id)
  SELECT $1,hero_table_id,slot,item_id FROM position_expected RETURNING 1
), cap_expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'enhancement_caps') AS x(
    star smallint, max_enhancement smallint, effective_client_reachable boolean
  )
), cap_ins AS (
  INSERT INTO gxb_content_super_equipment_caps(revision_id,star,max_enhancement,effective_client_reachable)
  SELECT $1,star,max_enhancement,effective_client_reachable FROM cap_expected RETURNING 1
), tier_expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'enhancement_tiers') AS x(
    tier smallint, min_star smallint, duplicate_count smallint, effective_client_reachable boolean
  )
), tier_ins AS (
  INSERT INTO gxb_content_super_equipment_tiers(revision_id,tier,min_star,duplicate_count,effective_client_reachable)
  SELECT $1,tier,min_star,duplicate_count,effective_client_reachable FROM tier_expected RETURNING 1
)
SELECT (SELECT count(*)::bigint FROM position_ins)
WHERE (SELECT count(*) FROM cap_ins)=10 AND (SELECT count(*) FROM tier_ins)=6;

-- name: InsertContentPetEquipment :one
WITH expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'positions') AS x(
    pet_table_id bigint, color smallint, slot smallint, item_id bigint, classification text
  )
), ins AS (
  INSERT INTO gxb_content_pet_equipment(
    revision_id,pet_table_id,color,slot,item_id,classification
  )
  SELECT $1,pet_table_id,color,slot,item_id,classification FROM expected
  RETURNING 1
)
SELECT count(*)::bigint FROM ins;

-- name: InsertContentPetPromotionRestoration :one
WITH expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'eligible_equipment') AS x(
    equipment_item_id bigint, source_quality smallint
  )
), ins AS (
  INSERT INTO gxb_content_pet_promotion_restoration_equipment(revision_id,equipment_item_id,source_quality)
  SELECT $1,equipment_item_id,source_quality FROM expected RETURNING 1
)
SELECT count(*)::bigint FROM ins;

-- name: InsertContentHeroFumo :one
WITH target_expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'targets') AS x(
    item_id bigint, threshold_increments jsonb, total_cap bigint, mana_per_fumo bigint, attr_ids jsonb, stage_delta_by_attr jsonb
  )
), target_ins AS (
  INSERT INTO gxb_content_hero_fumo_targets(
    revision_id,item_id,threshold_increments,total_cap,mana_per_fumo,attr_ids,stage_delta_by_attr
  )
  SELECT $1,item_id,threshold_increments,total_cap,mana_per_fumo,attr_ids,stage_delta_by_attr FROM target_expected
  RETURNING 1
), material_expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'materials') AS x(item_id bigint,item_type bigint,moneng bigint)
), material_ins AS (
  INSERT INTO gxb_content_hero_fumo_materials(revision_id,item_id,item_type,moneng,resource_definition_key)
  SELECT $1,item_id,item_type,moneng,'stack_item:' || item_id::text FROM material_expected
  RETURNING 1
)
SELECT (SELECT count(*)::bigint FROM target_ins) AS target_count,
       (SELECT count(*)::bigint FROM material_ins) AS material_count;

-- name: InsertContentHeroPromotionRestoration :one
WITH equipment_expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'eligible_equipment') AS x(
    equipment_item_id bigint, source_quality smallint
  )
), equipment_ins AS (
  INSERT INTO gxb_content_hero_promotion_restoration_equipment(revision_id,equipment_item_id,source_quality)
  SELECT $1,equipment_item_id,source_quality FROM equipment_expected RETURNING 1
), fraction_expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'quality_fractions') AS x(
    quality smallint, numerator bigint, denominator bigint
  )
), fraction_ins AS (
  INSERT INTO gxb_content_hero_promotion_restoration_fractions(revision_id,quality,numerator,denominator)
  SELECT $1,quality,numerator,denominator FROM fraction_expected RETURNING 1
), denomination_expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'denominations') AS x(
    item_id bigint, ordinal smallint, value bigint
  )
), denomination_ins AS (
  INSERT INTO gxb_content_hero_promotion_restoration_denominations(revision_id,ordinal,item_id,value)
  SELECT $1,ordinal,item_id,value FROM denomination_expected RETURNING 1
)
SELECT (SELECT count(*)::bigint FROM equipment_ins) AS equipment_count,
       (SELECT count(*)::bigint FROM fraction_ins) AS fraction_count,
       (SELECT count(*)::bigint FROM denomination_ins) AS denomination_count;


-- name: InsertContentPractice :one
WITH method_expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'methods') AS x(
    method_id smallint,currency_type smallint,base_cost bigint,vip_min bigint
  )
), method_ins AS (
  INSERT INTO gxb_content_practice_methods(revision_id,method_id,currency_type,base_cost,vip_min)
  SELECT $1,method_id,currency_type,base_cost,vip_min FROM method_expected RETURNING 1
), lock_expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'locks') AS x(
    lock_count smallint,mana_step bigint,crystal_step bigint,bless_cost bigint,source_up_limit bigint
  )
), lock_ins AS (
  INSERT INTO gxb_content_practice_locks(revision_id,lock_count,mana_step,crystal_step,bless_cost,source_up_limit)
  SELECT $1,lock_count,mana_step,crystal_step,bless_cost,source_up_limit FROM lock_expected RETURNING 1
), vip_expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'vip_bless') AS x(vip_level smallint,bless_value bigint)
), vip_ins AS (
  INSERT INTO gxb_content_practice_vip_bless(revision_id,vip_level,bless_value)
  SELECT $1,vip_level,bless_value FROM vip_expected RETURNING 1
), hero_expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'hero_thresholds') AS x(
    hero_table_id bigint,ordinal smallint,need_value bigint,target_attr_type bigint,bonus_value bigint
  )
), hero_ins AS (
  INSERT INTO gxb_content_hero_practice_thresholds(revision_id,hero_table_id,ordinal,need_value,target_attr_type,bonus_value)
  SELECT $1,hero_table_id,ordinal,need_value,target_attr_type,bonus_value FROM hero_expected RETURNING 1
), pet_expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'pet_thresholds') AS x(
    pet_table_id bigint,ordinal smallint,need_value bigint,target_attr_type bigint,bonus_value bigint
  )
), pet_ins AS (
  INSERT INTO gxb_content_pet_practice_thresholds(revision_id,pet_table_id,ordinal,need_value,target_attr_type,bonus_value)
  SELECT $1,pet_table_id,ordinal,need_value,target_attr_type,bonus_value FROM pet_expected RETURNING 1
), policy_ins AS (
  INSERT INTO gxb_content_practice_policy_facts(
    revision_id,unlock_level,attr_cap,free_interval_seconds,legendary_vip_min,
    ticket_item_id,ticket_add_str,ticket_add_int,ticket_add_agi
  ) SELECT $1,
    (($2::jsonb)->'policy_facts'->>'unlock_level')::bigint,
    (($2::jsonb)->'policy_facts'->>'attr_cap')::bigint,
    (($2::jsonb)->'policy_facts'->>'free_interval_seconds')::bigint,
    (($2::jsonb)->'policy_facts'->>'legendary_vip_min')::bigint,
    (($2::jsonb)->'policy_facts'->>'ticket_item_id')::bigint,
    (($2::jsonb)->'policy_facts'->>'ticket_add_str')::smallint,
    (($2::jsonb)->'policy_facts'->>'ticket_add_int')::smallint,
    (($2::jsonb)->'policy_facts'->>'ticket_add_agi')::smallint
  RETURNING 1
)
SELECT ((SELECT count(*) FROM method_ins)+(SELECT count(*) FROM lock_ins)+(SELECT count(*) FROM vip_ins)+
        (SELECT count(*) FROM hero_ins)+(SELECT count(*) FROM pet_ins)+(SELECT count(*) FROM policy_ins))::bigint
WHERE (SELECT count(*) FROM method_ins)=3
  AND (SELECT count(*) FROM lock_ins)=3
  AND (SELECT count(*) FROM vip_ins)=16
  AND (SELECT count(*) FROM hero_ins)=1704
  AND (SELECT count(*) FROM pet_ins)=162
  AND (SELECT count(*) FROM policy_ins)=1;

-- name: InsertContentAppearance :one
WITH skin_expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'qualified_skin_definitions') AS x(
    hero_origin_table_id bigint, model_id bigint, skin_skill_id bigint, source_skin_id bigint
  )
), skin_ins AS (
  INSERT INTO gxb_content_appearance_skins(revision_id,model_id,hero_origin_table_id,skin_skill_id)
  SELECT $1,model_id,hero_origin_table_id,skin_skill_id FROM skin_expected RETURNING 1
), item_expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'qualified_skin_acquisition_items') AS x(
    duration_seconds bigint, hero_origin_table_id bigint, item_id bigint, model_id bigint
  )
), item_ins AS (
  INSERT INTO gxb_content_appearance_skin_items(revision_id,item_id,model_id,hero_origin_table_id,duration_seconds)
  SELECT $1,item_id,model_id,hero_origin_table_id,duration_seconds FROM item_expected RETURNING 1
), live_expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'paid_live_definitions') AS x(
    activation_item_count bigint, activation_item_id bigint, crystal_cost bigint,
    hero_origin_table_id bigint, model_id bigint
  )
), live_ins AS (
  INSERT INTO gxb_content_appearance_live(
    revision_id,model_id,hero_origin_table_id,crystal_cost,activation_item_id,activation_item_count
  )
  SELECT $1,model_id,hero_origin_table_id,crystal_cost,activation_item_id,activation_item_count
  FROM live_expected RETURNING 1
), style_expected AS (
  SELECT * FROM jsonb_to_recordset(($2::jsonb)->'pet_home_style_definitions') AS x(
    pet_origin_table_id bigint, style_item_id bigint
  )
), style_ins AS (
  INSERT INTO gxb_content_appearance_pet_styles(revision_id,style_item_id,pet_origin_table_id)
  SELECT $1,style_item_id,pet_origin_table_id FROM style_expected RETURNING 1
)
SELECT ((SELECT count(*) FROM skin_ins)+(SELECT count(*) FROM item_ins)+
        (SELECT count(*) FROM live_ins)+(SELECT count(*) FROM style_ins))::bigint
WHERE (SELECT count(*) FROM skin_ins)=262
  AND (SELECT count(*) FROM item_ins)=264
  AND (SELECT count(*) FROM live_ins)=12
  AND (SELECT count(*) FROM style_ins)=4;

-- name: VerifyContentRevision :one
WITH
expected_revision AS (
  SELECT $1::text AS revision_id, decode($1,'hex') AS content_sha256, $2::integer AS schema_version,
         $3::text AS compiler_version, $4::text AS parser_version, $5::jsonb AS manifest
), stored_revision AS (
  SELECT revision_id, content_sha256, schema_version, compiler_version, parser_version, manifest
  FROM gxb_content_revisions WHERE revision_id=$1
), revision_missing AS (SELECT * FROM expected_revision EXCEPT SELECT * FROM stored_revision),
revision_extra AS (SELECT * FROM stored_revision EXCEPT SELECT * FROM expected_revision),
expected_resources AS (
  SELECT * FROM jsonb_to_recordset(($6::jsonb)->'resources') AS x(
    definition_key text, class text, catalog_status text, settlement_activation text,
    resource_key text, item_id bigint, source_asset_id bigint, item_type bigint, partner_id bigint,
    stack_cap bigint, overflow_to_mail boolean, regen_seconds bigint, regen_amount bigint,
    cap_rule text, static_cap bigint, specialized_owner text, reason text
  )
), stored_resources AS (
  SELECT definition_key, class, catalog_status, settlement_activation, resource_key, item_id,
         source_asset_id, item_type, partner_id, stack_cap, overflow_to_mail, regen_seconds, regen_amount,
         cap_rule, static_cap, specialized_owner, reason
  FROM gxb_content_resource_definitions WHERE revision_id=$1
), resource_missing AS (SELECT * FROM expected_resources EXCEPT SELECT * FROM stored_resources),
resource_extra AS (SELECT * FROM stored_resources EXCEPT SELECT * FROM expected_resources),
expected_progression AS (
  SELECT (j.value->>'lev')::bigint AS level,
         (j.value->>'energy')::bigint AS max_energy,
         (j.value->>'exp')::bigint AS exp_delta,
         (j.value->>'award_energy')::bigint AS award_energy,
         (j.value->>'total_exp')::bigint AS total_exp,
         (j.value->>'hero_lev')::bigint AS hero_max_level,
         (j.value->>'power')::bigint AS power,
         (j.value->>'expedition_mana')::bigint AS expedition_mana
  FROM jsonb_array_elements(($7::jsonb)->'rows') AS j(value)
), stored_progression AS (
  SELECT level, max_energy, exp_delta, award_energy, total_exp, hero_max_level, power, expedition_mana
  FROM gxb_content_player_progression WHERE revision_id=$1
), progression_missing AS (SELECT * FROM expected_progression EXCEPT SELECT * FROM stored_progression),
progression_extra AS (SELECT * FROM stored_progression EXCEPT SELECT * FROM expected_progression),
expected_functions AS (
  SELECT * FROM jsonb_to_recordset(($8::jsonb)->'gates') AS x(
    function_id bigint, gate_kind text, required_level bigint, raw_open_value text,
    source_fact_key text, announcement_capability text
  )
), stored_functions AS (
  SELECT function_id,gate_kind,required_level,raw_open_value,source_fact_key,announcement_capability
  FROM gxb_content_function_gates WHERE revision_id=$1
), function_missing AS (SELECT * FROM expected_functions EXCEPT SELECT * FROM stored_functions),
function_extra AS (SELECT * FROM stored_functions EXCEPT SELECT * FROM expected_functions),
expected_objectives AS (
  SELECT * FROM jsonb_to_recordset(($9::jsonb)->'definitions') AS x(
    program_id text, stock_family bigint, objective_id bigint, definition_revision text,
    strategy text, accepted_fact_kind text, target bigint, generation_kind text,
    prerequisite_policy jsonb, reward_plan jsonb, huoyue bigint, presentation jsonb
  )
), stored_objectives AS (
  SELECT program_id, stock_family, objective_id, definition_revision, strategy, accepted_fact_kind,
         target, generation_kind, prerequisite_policy, reward_plan, huoyue, presentation
  FROM gxb_content_objective_definitions WHERE revision_id=$1
), objective_missing AS (SELECT * FROM expected_objectives EXCEPT SELECT * FROM stored_objectives),
objective_extra AS (SELECT * FROM stored_objectives EXCEPT SELECT * FROM expected_objectives),
expected_hero_templates AS (
  SELECT (j.value->>'table_id')::bigint AS table_id,(j.value->>'origin_table_id')::bigint AS origin_table_id,
         j.value->>'hero_kind' AS kind,
         ((j.value->>'hero_kind')='NORMAL' AND (j.value->>'table_id')::bigint<>(j.value->>'origin_table_id')::bigint) AS is_awakened,
         (j.value->>'initial_star')::smallint AS initial_star,(j.value->>'stone_item_id')::bigint AS fragment_item_id,j.value->'skill_slots' AS skill_slots
  FROM jsonb_array_elements(($10::jsonb)->'templates') AS j(value)
), stored_hero_templates AS (
  SELECT table_id,origin_table_id,kind,is_awakened,initial_star,fragment_item_id,skill_slots
  FROM gxb_content_hero_templates WHERE revision_id=$1
), hero_template_missing AS (SELECT * FROM expected_hero_templates EXCEPT SELECT * FROM stored_hero_templates),
hero_template_extra AS (SELECT * FROM stored_hero_templates EXCEPT SELECT * FROM expected_hero_templates),
expected_hero_exp_items AS (
  SELECT (j.value->>'item_id')::bigint AS item_id,(j.value->>'exp_value')::bigint AS exp_value
  FROM jsonb_array_elements(($10::jsonb)->'exp_items') AS j(value)
), stored_hero_exp_items AS (
  SELECT item_id,exp_value FROM gxb_content_hero_exp_items WHERE revision_id=$1
), hero_exp_item_missing AS (SELECT * FROM expected_hero_exp_items EXCEPT SELECT * FROM stored_hero_exp_items),
hero_exp_item_extra AS (SELECT * FROM stored_hero_exp_items EXCEPT SELECT * FROM expected_hero_exp_items),
expected_hero_exp AS (
  SELECT (j.value->>'level')::smallint AS level,(j.value->>'exp_delta')::bigint AS exp_delta,(j.value->>'total_exp')::bigint AS total_exp
  FROM jsonb_array_elements(($10::jsonb)->'exp_rows') AS j(value)
), stored_hero_exp AS (
  SELECT level,exp_delta,total_exp FROM gxb_content_hero_exp WHERE revision_id=$1
), hero_exp_missing AS (SELECT * FROM expected_hero_exp EXCEPT SELECT * FROM stored_hero_exp),
hero_exp_extra AS (SELECT * FROM stored_hero_exp EXCEPT SELECT * FROM expected_hero_exp),
expected_hero_normal_star AS (
  SELECT (j.value->>'star')::smallint AS target_star,(j.value->>'evolve_num')::bigint AS evolve_fragment_count,(j.value->>'evolve_mana')::bigint AS evolve_mana,
         (j.value->>'summon_num')::bigint AS summon_fragment_count,(j.value->>'summon_mana')::bigint AS summon_mana
  FROM jsonb_array_elements(($10::jsonb)->'normal_star_rows') AS j(value)
), stored_hero_normal_star AS (
  SELECT target_star,evolve_fragment_count,evolve_mana,summon_fragment_count,summon_mana
  FROM gxb_content_hero_normal_star WHERE revision_id=$1
), hero_normal_missing AS (SELECT * FROM expected_hero_normal_star EXCEPT SELECT * FROM stored_hero_normal_star),
hero_normal_extra AS (SELECT * FROM stored_hero_normal_star EXCEPT SELECT * FROM expected_hero_normal_star),
expected_hero_super_star AS (
  SELECT (j.value->>'star')::smallint AS target_star,(j.value->>'stone_cost')::bigint AS fragment_count,(j.value->>'mana_cost')::bigint AS mana,(j.value->>'need_hero_num')::smallint AS need_hero_num,(j.value->>'effective_client_reachable')::boolean AS effective_client_reachable
  FROM jsonb_array_elements(($10::jsonb)->'super_star_rows') AS j(value)
), stored_hero_super_star AS (
  SELECT target_star,fragment_count,mana,need_hero_num,effective_client_reachable
  FROM gxb_content_hero_super_star WHERE revision_id=$1
), hero_super_missing AS (SELECT * FROM expected_hero_super_star EXCEPT SELECT * FROM stored_hero_super_star),
hero_super_extra AS (SELECT * FROM stored_hero_super_star EXCEPT SELECT * FROM expected_hero_super_star),
expected_hero_prereq AS (
  SELECT (j.value->>'super_table_id')::bigint AS super_table_id,(j.value->>'ordinal')::smallint AS ordinal,(j.value->>'origin_table_id')::bigint AS prerequisite_origin_table_id
  FROM jsonb_array_elements(($10::jsonb)->'super_prerequisites') AS j(value)
), stored_hero_prereq AS (
  SELECT super_table_id,ordinal,prerequisite_origin_table_id
  FROM gxb_content_super_hero_prerequisites WHERE revision_id=$1
), hero_prereq_missing AS (SELECT * FROM expected_hero_prereq EXCEPT SELECT * FROM stored_hero_prereq),
hero_prereq_extra AS (SELECT * FROM stored_hero_prereq EXCEPT SELECT * FROM expected_hero_prereq),
expected_hero_acquisition AS (
  SELECT (j.value->>'item_id')::bigint AS item_id,(j.value->>'origin_table_id')::bigint AS origin_table_id
  FROM jsonb_array_elements(($10::jsonb)->'acquisition_items') AS j(value)
), stored_hero_acquisition AS (
  SELECT item_id,partner_id AS origin_table_id
  FROM gxb_content_resource_definitions
  WHERE revision_id=$1 AND partner_id IS NOT NULL
), hero_acquisition_missing AS (SELECT * FROM expected_hero_acquisition EXCEPT SELECT * FROM stored_hero_acquisition),
hero_acquisition_extra AS (SELECT * FROM stored_hero_acquisition EXCEPT SELECT * FROM expected_hero_acquisition),
expected_pet_templates AS (
  SELECT (j.value->>'table_id')::bigint AS table_id,
         (j.value->>'origin_table_id')::bigint AS origin_table_id,
         (j.value->>'is_awakened')::boolean AS is_awakened,
         (j.value->>'awaken_table_id')::bigint AS awaken_table_id,
         (j.value->>'initial_star')::smallint AS initial_star
  FROM jsonb_array_elements(($11::jsonb)->'templates') AS j(value)
), stored_pet_templates AS (
  SELECT table_id,origin_table_id,is_awakened,awaken_table_id,initial_star
  FROM gxb_content_pet_templates WHERE revision_id=$1
), pet_template_missing AS (SELECT * FROM expected_pet_templates EXCEPT SELECT * FROM stored_pet_templates),
pet_template_extra AS (SELECT * FROM stored_pet_templates EXCEPT SELECT * FROM expected_pet_templates),
expected_pet_acquisition AS (
  SELECT (j.value->>'table_id')::bigint AS table_id,
         (j.value->>'origin_table_id')::bigint AS origin_table_id,
         (j.value->>'initial_star')::smallint AS initial_star,
         (j.value->>'egg_item_id')::bigint AS egg_item_id,
         (j.value->>'essence_item_id')::bigint AS essence_item_id,
         (j.value->>'fragment_count')::bigint AS fragment_count,
         (j.value->>'hatch_seconds')::bigint AS hatch_seconds,
         (j.value->>'summon_type')::bigint AS summon_type
  FROM jsonb_array_elements(($12::jsonb)->'templates') AS j(value)
), stored_pet_acquisition AS (
  SELECT table_id,origin_table_id,initial_star,egg_item_id,essence_item_id,fragment_count,hatch_seconds,summon_type
  FROM gxb_content_pet_acquisition WHERE revision_id=$1
), pet_acquisition_missing AS (SELECT * FROM expected_pet_acquisition EXCEPT SELECT * FROM stored_pet_acquisition),
pet_acquisition_extra AS (SELECT * FROM stored_pet_acquisition EXCEPT SELECT * FROM expected_pet_acquisition),
expected_pet_acquisition_policy AS (
  SELECT (($12::jsonb)->'policy'->>'starter_egg_item_id')::bigint AS starter_egg_item_id,
         (($12::jsonb)->'policy'->>'hatch_cost_param')::bigint AS hatch_cost_param
), stored_pet_acquisition_policy AS (
  SELECT starter_egg_item_id,hatch_cost_param
  FROM gxb_content_pet_acquisition_policy WHERE revision_id=$1
), pet_acquisition_policy_missing AS (SELECT * FROM expected_pet_acquisition_policy EXCEPT SELECT * FROM stored_pet_acquisition_policy),
pet_acquisition_policy_extra AS (SELECT * FROM stored_pet_acquisition_policy EXCEPT SELECT * FROM expected_pet_acquisition_policy),
expected_pet_progression AS (
  SELECT * FROM jsonb_to_recordset(($13::jsonb)->'templates') AS x(table_id bigint,stone_item_id bigint)
), stored_pet_progression AS (
  SELECT table_id,stone_item_id FROM gxb_content_pet_progression WHERE revision_id=$1
), pet_progression_missing AS (SELECT * FROM expected_pet_progression EXCEPT SELECT * FROM stored_pet_progression),
pet_progression_extra AS (SELECT * FROM stored_pet_progression EXCEPT SELECT * FROM expected_pet_progression),
expected_pet_skill_slots AS (
  SELECT * FROM jsonb_to_recordset(($13::jsonb)->'skill_slots') AS x(table_id bigint,slot smallint,source_skill_id bigint,star_bonus bigint)
), stored_pet_skill_slots AS (
  SELECT table_id,slot,source_skill_id,star_bonus FROM gxb_content_pet_skill_slots WHERE revision_id=$1
), pet_skill_slot_missing AS (SELECT * FROM expected_pet_skill_slots EXCEPT SELECT * FROM stored_pet_skill_slots),
pet_skill_slot_extra AS (SELECT * FROM stored_pet_skill_slots EXCEPT SELECT * FROM expected_pet_skill_slots),
expected_pet_exp AS (
  SELECT * FROM jsonb_to_recordset(($13::jsonb)->'exp_rows') AS x(level bigint,exp_delta bigint,total_exp bigint)
), stored_pet_exp AS (
  SELECT level,exp_delta,total_exp FROM gxb_content_pet_exp WHERE revision_id=$1
), pet_exp_missing AS (SELECT * FROM expected_pet_exp EXCEPT SELECT * FROM stored_pet_exp),
pet_exp_extra AS (SELECT * FROM stored_pet_exp EXCEPT SELECT * FROM expected_pet_exp),
expected_pet_exp_items AS (
  SELECT * FROM jsonb_to_recordset(($13::jsonb)->'exp_items') AS x(item_id bigint,exp_value bigint)
), stored_pet_exp_items AS (
  SELECT item_id,exp_value FROM gxb_content_pet_exp_items WHERE revision_id=$1
), pet_exp_item_missing AS (SELECT * FROM expected_pet_exp_items EXCEPT SELECT * FROM stored_pet_exp_items),
pet_exp_item_extra AS (SELECT * FROM stored_pet_exp_items EXCEPT SELECT * FROM expected_pet_exp_items),
expected_pet_skill_books AS (
  SELECT * FROM jsonb_to_recordset(($13::jsonb)->'skill_books') AS x(effective_level bigint,book_count bigint)
), stored_pet_skill_books AS (
  SELECT effective_level,book_count FROM gxb_content_pet_skill_books WHERE revision_id=$1
), pet_skill_book_missing AS (SELECT * FROM expected_pet_skill_books EXCEPT SELECT * FROM stored_pet_skill_books),
pet_skill_book_extra AS (SELECT * FROM stored_pet_skill_books EXCEPT SELECT * FROM expected_pet_skill_books),
expected_pet_slot_policy AS (
  SELECT * FROM jsonb_to_recordset(($13::jsonb)->'slot_policy') AS x(slot smallint,effective_offset bigint,min_color bigint,requires_awakened boolean)
), stored_pet_slot_policy AS (
  SELECT slot,effective_offset,min_color,requires_awakened FROM gxb_content_pet_skill_slot_policy WHERE revision_id=$1
), pet_slot_policy_missing AS (SELECT * FROM expected_pet_slot_policy EXCEPT SELECT * FROM stored_pet_slot_policy),
pet_slot_policy_extra AS (SELECT * FROM stored_pet_slot_policy EXCEPT SELECT * FROM expected_pet_slot_policy),
expected_pet_evolution AS (
  SELECT * FROM jsonb_to_recordset(($13::jsonb)->'evolution_rows') AS x(target_star smallint,stone_count bigint)
), stored_pet_evolution AS (
  SELECT target_star,stone_count FROM gxb_content_pet_evolution WHERE revision_id=$1
), pet_evolution_missing AS (SELECT * FROM expected_pet_evolution EXCEPT SELECT * FROM stored_pet_evolution),
pet_evolution_extra AS (SELECT * FROM stored_pet_evolution EXCEPT SELECT * FROM expected_pet_evolution),
expected_pet_progression_policy AS (
  SELECT (($13::jsonb)->'policy'->>'skill_book_item_id')::bigint AS skill_book_item_id
), stored_pet_progression_policy AS (
  SELECT skill_book_item_id FROM gxb_content_pet_progression_policy WHERE revision_id=$1
), pet_progression_policy_missing AS (SELECT * FROM expected_pet_progression_policy EXCEPT SELECT * FROM stored_pet_progression_policy),
pet_progression_policy_extra AS (SELECT * FROM stored_pet_progression_policy EXCEPT SELECT * FROM expected_pet_progression_policy),
expected_equipment_primitives AS (
  SELECT (j.value->>'item_id')::bigint AS item_id,
         (j.value->>'source_item_type')::bigint AS source_item_type,
         (j.value->>'required_level')::bigint AS required_level,
         (j.value->>'compose_mana')::bigint AS compose_mana,
         'stack_item:' || ((j.value->>'item_id')::bigint)::text AS resource_definition_key
  FROM jsonb_array_elements(($14::jsonb)->'items') AS j(value)
), stored_equipment_primitives AS (
  SELECT item_id,source_item_type,required_level,compose_mana,resource_definition_key
  FROM gxb_content_equipment_primitives WHERE revision_id=$1
), equipment_primitive_missing AS (SELECT * FROM expected_equipment_primitives EXCEPT SELECT * FROM stored_equipment_primitives),
equipment_primitive_extra AS (SELECT * FROM stored_equipment_primitives EXCEPT SELECT * FROM expected_equipment_primitives),
expected_equipment_edges AS (
  SELECT *
  FROM jsonb_to_recordset(($14::jsonb)->'recipe_edges') AS x(parent_item_id bigint, ordinal bigint, component_item_id bigint, component_count bigint)
), stored_equipment_edges AS (
  SELECT parent_item_id,ordinal,component_item_id,component_count
  FROM gxb_content_equipment_recipe_edges WHERE revision_id=$1
), equipment_edge_missing AS (SELECT * FROM expected_equipment_edges EXCEPT SELECT * FROM stored_equipment_edges),
equipment_edge_extra AS (SELECT * FROM stored_equipment_edges EXCEPT SELECT * FROM expected_equipment_edges),
expected_hero_equipment AS (
  SELECT *
  FROM jsonb_to_recordset(($15::jsonb)->'positions') AS x(
    hero_table_id bigint, color smallint, slot smallint, item_id bigint, ordinary_eligible boolean
  )
), stored_hero_equipment AS (
  SELECT hero_table_id,color,slot,item_id,ordinary_eligible
  FROM gxb_content_hero_equipment WHERE revision_id=$1
), hero_equipment_missing AS (SELECT * FROM expected_hero_equipment EXCEPT SELECT * FROM stored_hero_equipment),
hero_equipment_extra AS (SELECT * FROM stored_hero_equipment EXCEPT SELECT * FROM expected_hero_equipment),
expected_hero_fumo_targets AS (
  SELECT *
  FROM jsonb_to_recordset(($16::jsonb)->'targets') AS x(
    item_id bigint, threshold_increments jsonb, total_cap bigint, mana_per_fumo bigint, attr_ids jsonb, stage_delta_by_attr jsonb
  )
), stored_hero_fumo_targets AS (
  SELECT item_id,threshold_increments,total_cap,mana_per_fumo,attr_ids,stage_delta_by_attr
  FROM gxb_content_hero_fumo_targets WHERE revision_id=$1
), hero_fumo_target_missing AS (SELECT * FROM expected_hero_fumo_targets EXCEPT SELECT * FROM stored_hero_fumo_targets),
hero_fumo_target_extra AS (SELECT * FROM stored_hero_fumo_targets EXCEPT SELECT * FROM expected_hero_fumo_targets),
expected_hero_fumo_materials AS (
  SELECT (j.value->>'item_id')::bigint AS item_id,
         (j.value->>'item_type')::bigint AS item_type,
         (j.value->>'moneng')::bigint AS moneng,
         'stack_item:' || ((j.value->>'item_id')::bigint)::text AS resource_definition_key
  FROM jsonb_array_elements(($16::jsonb)->'materials') AS j(value)
), stored_hero_fumo_materials AS (
  SELECT item_id,item_type,moneng,resource_definition_key
  FROM gxb_content_hero_fumo_materials WHERE revision_id=$1
), hero_fumo_material_missing AS (SELECT * FROM expected_hero_fumo_materials EXCEPT SELECT * FROM stored_hero_fumo_materials),
hero_fumo_material_extra AS (SELECT * FROM stored_hero_fumo_materials EXCEPT SELECT * FROM expected_hero_fumo_materials),
expected_hero_promotion_restoration_equipment AS (
  SELECT *
  FROM jsonb_to_recordset(($17::jsonb)->'eligible_equipment') AS x(equipment_item_id bigint,source_quality smallint)
), stored_hero_promotion_restoration_equipment AS (
  SELECT equipment_item_id,source_quality FROM gxb_content_hero_promotion_restoration_equipment WHERE revision_id=$1
), hero_promotion_restoration_equipment_missing AS (SELECT * FROM expected_hero_promotion_restoration_equipment EXCEPT SELECT * FROM stored_hero_promotion_restoration_equipment),
hero_promotion_restoration_equipment_extra AS (SELECT * FROM stored_hero_promotion_restoration_equipment EXCEPT SELECT * FROM expected_hero_promotion_restoration_equipment),
expected_hero_promotion_restoration_fractions AS (
  SELECT *
  FROM jsonb_to_recordset(($17::jsonb)->'quality_fractions') AS x(quality smallint,numerator bigint,denominator bigint)
), stored_hero_promotion_restoration_fractions AS (
  SELECT quality,numerator,denominator FROM gxb_content_hero_promotion_restoration_fractions WHERE revision_id=$1
), hero_promotion_restoration_fraction_missing AS (SELECT * FROM expected_hero_promotion_restoration_fractions EXCEPT SELECT * FROM stored_hero_promotion_restoration_fractions),
hero_promotion_restoration_fraction_extra AS (SELECT * FROM stored_hero_promotion_restoration_fractions EXCEPT SELECT * FROM expected_hero_promotion_restoration_fractions),
expected_hero_promotion_restoration_denominations AS (
  SELECT *
  FROM jsonb_to_recordset(($17::jsonb)->'denominations') AS x(item_id bigint,ordinal smallint,value bigint)
), stored_hero_promotion_restoration_denominations AS (
  SELECT item_id,ordinal,value FROM gxb_content_hero_promotion_restoration_denominations WHERE revision_id=$1
), hero_promotion_restoration_denomination_missing AS (SELECT * FROM expected_hero_promotion_restoration_denominations EXCEPT SELECT * FROM stored_hero_promotion_restoration_denominations),
hero_promotion_restoration_denomination_extra AS (SELECT * FROM stored_hero_promotion_restoration_denominations EXCEPT SELECT * FROM expected_hero_promotion_restoration_denominations),
expected_pet_equipment AS (
  SELECT *
  FROM jsonb_to_recordset(($18::jsonb)->'positions') AS x(
    pet_table_id bigint, color smallint, slot smallint, item_id bigint, classification text
  )
), stored_pet_equipment AS (
  SELECT pet_table_id,color,slot,item_id,classification
  FROM gxb_content_pet_equipment WHERE revision_id=$1
), pet_equipment_missing AS (SELECT * FROM expected_pet_equipment EXCEPT SELECT * FROM stored_pet_equipment),
pet_equipment_extra AS (SELECT * FROM stored_pet_equipment EXCEPT SELECT * FROM expected_pet_equipment),
expected_pet_promotion_restoration_equipment AS (
  SELECT *
  FROM jsonb_to_recordset(($19::jsonb)->'eligible_equipment') AS x(equipment_item_id bigint,source_quality smallint)
), stored_pet_promotion_restoration_equipment AS (
  SELECT equipment_item_id,source_quality FROM gxb_content_pet_promotion_restoration_equipment WHERE revision_id=$1
), pet_promotion_restoration_equipment_missing AS (SELECT * FROM expected_pet_promotion_restoration_equipment EXCEPT SELECT * FROM stored_pet_promotion_restoration_equipment),
pet_promotion_restoration_equipment_extra AS (SELECT * FROM stored_pet_promotion_restoration_equipment EXCEPT SELECT * FROM expected_pet_promotion_restoration_equipment),
expected_super_equipment_positions AS (
  SELECT * FROM jsonb_to_recordset(($20::jsonb)->'positions') AS x(hero_table_id bigint,slot smallint,item_id bigint)
), stored_super_equipment_positions AS (
  SELECT hero_table_id,slot,item_id FROM gxb_content_super_equipment_positions WHERE revision_id=$1
), super_equipment_position_missing AS (SELECT * FROM expected_super_equipment_positions EXCEPT SELECT * FROM stored_super_equipment_positions),
super_equipment_position_extra AS (SELECT * FROM stored_super_equipment_positions EXCEPT SELECT * FROM expected_super_equipment_positions),
expected_super_equipment_caps AS (
  SELECT * FROM jsonb_to_recordset(($20::jsonb)->'enhancement_caps') AS x(star smallint,max_enhancement smallint,effective_client_reachable boolean)
), stored_super_equipment_caps AS (
  SELECT star,max_enhancement,effective_client_reachable FROM gxb_content_super_equipment_caps WHERE revision_id=$1
), super_equipment_cap_missing AS (SELECT * FROM expected_super_equipment_caps EXCEPT SELECT * FROM stored_super_equipment_caps),
super_equipment_cap_extra AS (SELECT * FROM stored_super_equipment_caps EXCEPT SELECT * FROM expected_super_equipment_caps),
expected_super_equipment_tiers AS (
  SELECT * FROM jsonb_to_recordset(($20::jsonb)->'enhancement_tiers') AS x(tier smallint,min_star smallint,duplicate_count smallint,effective_client_reachable boolean)
), stored_super_equipment_tiers AS (
  SELECT tier,min_star,duplicate_count,effective_client_reachable FROM gxb_content_super_equipment_tiers WHERE revision_id=$1
), super_equipment_tier_missing AS (SELECT * FROM expected_super_equipment_tiers EXCEPT SELECT * FROM stored_super_equipment_tiers),
super_equipment_tier_extra AS (SELECT * FROM stored_super_equipment_tiers EXCEPT SELECT * FROM expected_super_equipment_tiers),
expected_practice_methods AS (
  SELECT * FROM jsonb_to_recordset(($21::jsonb)->'methods') AS x(method_id smallint,currency_type smallint,base_cost bigint,vip_min bigint)
), stored_practice_methods AS (
  SELECT method_id,currency_type,base_cost,vip_min FROM gxb_content_practice_methods WHERE revision_id=$1
), practice_method_missing AS (SELECT * FROM expected_practice_methods EXCEPT SELECT * FROM stored_practice_methods),
practice_method_extra AS (SELECT * FROM stored_practice_methods EXCEPT SELECT * FROM expected_practice_methods),
expected_practice_locks AS (
  SELECT * FROM jsonb_to_recordset(($21::jsonb)->'locks') AS x(lock_count smallint,mana_step bigint,crystal_step bigint,bless_cost bigint,source_up_limit bigint)
), stored_practice_locks AS (
  SELECT lock_count,mana_step,crystal_step,bless_cost,source_up_limit FROM gxb_content_practice_locks WHERE revision_id=$1
), practice_lock_missing AS (SELECT * FROM expected_practice_locks EXCEPT SELECT * FROM stored_practice_locks),
practice_lock_extra AS (SELECT * FROM stored_practice_locks EXCEPT SELECT * FROM expected_practice_locks),
expected_practice_vip AS (
  SELECT * FROM jsonb_to_recordset(($21::jsonb)->'vip_bless') AS x(vip_level smallint,bless_value bigint)
), stored_practice_vip AS (
  SELECT vip_level,bless_value FROM gxb_content_practice_vip_bless WHERE revision_id=$1
), practice_vip_missing AS (SELECT * FROM expected_practice_vip EXCEPT SELECT * FROM stored_practice_vip),
practice_vip_extra AS (SELECT * FROM stored_practice_vip EXCEPT SELECT * FROM expected_practice_vip),
expected_hero_practice AS (
  SELECT * FROM jsonb_to_recordset(($21::jsonb)->'hero_thresholds') AS x(hero_table_id bigint,ordinal smallint,need_value bigint,target_attr_type bigint,bonus_value bigint)
), stored_hero_practice AS (
  SELECT hero_table_id,ordinal,need_value,target_attr_type,bonus_value FROM gxb_content_hero_practice_thresholds WHERE revision_id=$1
), hero_practice_missing AS (SELECT * FROM expected_hero_practice EXCEPT SELECT * FROM stored_hero_practice),
hero_practice_extra AS (SELECT * FROM stored_hero_practice EXCEPT SELECT * FROM expected_hero_practice),
expected_pet_practice AS (
  SELECT * FROM jsonb_to_recordset(($21::jsonb)->'pet_thresholds') AS x(pet_table_id bigint,ordinal smallint,need_value bigint,target_attr_type bigint,bonus_value bigint)
), stored_pet_practice AS (
  SELECT pet_table_id,ordinal,need_value,target_attr_type,bonus_value FROM gxb_content_pet_practice_thresholds WHERE revision_id=$1
), pet_practice_missing AS (SELECT * FROM expected_pet_practice EXCEPT SELECT * FROM stored_pet_practice),
pet_practice_extra AS (SELECT * FROM stored_pet_practice EXCEPT SELECT * FROM expected_pet_practice),
expected_practice_policy AS (
  SELECT (($21::jsonb)->'policy_facts'->>'unlock_level')::bigint AS unlock_level,
         (($21::jsonb)->'policy_facts'->>'attr_cap')::bigint AS attr_cap,
         (($21::jsonb)->'policy_facts'->>'free_interval_seconds')::bigint AS free_interval_seconds,
         (($21::jsonb)->'policy_facts'->>'legendary_vip_min')::bigint AS legendary_vip_min,
         (($21::jsonb)->'policy_facts'->>'ticket_item_id')::bigint AS ticket_item_id,
         (($21::jsonb)->'policy_facts'->>'ticket_add_str')::smallint AS ticket_add_str,
         (($21::jsonb)->'policy_facts'->>'ticket_add_int')::smallint AS ticket_add_int,
         (($21::jsonb)->'policy_facts'->>'ticket_add_agi')::smallint AS ticket_add_agi
), stored_practice_policy AS (
  SELECT unlock_level,attr_cap,free_interval_seconds,legendary_vip_min,ticket_item_id,ticket_add_str,ticket_add_int,ticket_add_agi
  FROM gxb_content_practice_policy_facts WHERE revision_id=$1
), practice_policy_missing AS (SELECT * FROM expected_practice_policy EXCEPT SELECT * FROM stored_practice_policy),
practice_policy_extra AS (SELECT * FROM stored_practice_policy EXCEPT SELECT * FROM expected_practice_policy),
expected_appearance_skins AS (
  SELECT (j.value->>'model_id')::bigint AS model_id,
         (j.value->>'hero_origin_table_id')::bigint AS hero_origin_table_id,
         (j.value->>'skin_skill_id')::bigint AS skin_skill_id
  FROM jsonb_array_elements(($22::jsonb)->'qualified_skin_definitions') AS j(value)
), stored_appearance_skins AS (
  SELECT model_id,hero_origin_table_id,skin_skill_id
  FROM gxb_content_appearance_skins WHERE revision_id=$1
), appearance_skin_missing AS (SELECT * FROM expected_appearance_skins EXCEPT SELECT * FROM stored_appearance_skins),
appearance_skin_extra AS (SELECT * FROM stored_appearance_skins EXCEPT SELECT * FROM expected_appearance_skins),
expected_appearance_items AS (
  SELECT (j.value->>'item_id')::bigint AS item_id,
         (j.value->>'model_id')::bigint AS model_id,
         (j.value->>'hero_origin_table_id')::bigint AS hero_origin_table_id,
         NULLIF(j.value->>'duration_seconds','')::bigint AS duration_seconds
  FROM jsonb_array_elements(($22::jsonb)->'qualified_skin_acquisition_items') AS j(value)
), stored_appearance_items AS (
  SELECT item_id,model_id,hero_origin_table_id,duration_seconds
  FROM gxb_content_appearance_skin_items WHERE revision_id=$1
), appearance_item_missing AS (SELECT * FROM expected_appearance_items EXCEPT SELECT * FROM stored_appearance_items),
appearance_item_extra AS (SELECT * FROM stored_appearance_items EXCEPT SELECT * FROM expected_appearance_items),
expected_appearance_live AS (
  SELECT (j.value->>'model_id')::bigint AS model_id,
         (j.value->>'hero_origin_table_id')::bigint AS hero_origin_table_id,
         (j.value->>'crystal_cost')::bigint AS crystal_cost,
         (j.value->>'activation_item_id')::bigint AS activation_item_id,
         (j.value->>'activation_item_count')::bigint AS activation_item_count
  FROM jsonb_array_elements(($22::jsonb)->'paid_live_definitions') AS j(value)
), stored_appearance_live AS (
  SELECT model_id,hero_origin_table_id,crystal_cost,activation_item_id,activation_item_count
  FROM gxb_content_appearance_live WHERE revision_id=$1
), appearance_live_missing AS (SELECT * FROM expected_appearance_live EXCEPT SELECT * FROM stored_appearance_live),
appearance_live_extra AS (SELECT * FROM stored_appearance_live EXCEPT SELECT * FROM expected_appearance_live),
expected_appearance_styles AS (
  SELECT (j.value->>'style_item_id')::bigint AS style_item_id,
         (j.value->>'pet_origin_table_id')::bigint AS pet_origin_table_id
  FROM jsonb_array_elements(($22::jsonb)->'pet_home_style_definitions') AS j(value)
), stored_appearance_styles AS (
  SELECT style_item_id,pet_origin_table_id
  FROM gxb_content_appearance_pet_styles WHERE revision_id=$1
), appearance_style_missing AS (SELECT * FROM expected_appearance_styles EXCEPT SELECT * FROM stored_appearance_styles),
appearance_style_extra AS (SELECT * FROM stored_appearance_styles EXCEPT SELECT * FROM expected_appearance_styles)
SELECT
  NOT EXISTS(SELECT 1 FROM revision_missing) AND NOT EXISTS(SELECT 1 FROM revision_extra)
  AND NOT EXISTS(SELECT 1 FROM resource_missing) AND NOT EXISTS(SELECT 1 FROM resource_extra)
  AND NOT EXISTS(SELECT 1 FROM progression_missing) AND NOT EXISTS(SELECT 1 FROM progression_extra)
  AND NOT EXISTS(SELECT 1 FROM function_missing) AND NOT EXISTS(SELECT 1 FROM function_extra)
  AND NOT EXISTS(SELECT 1 FROM objective_missing) AND NOT EXISTS(SELECT 1 FROM objective_extra)
  AND NOT EXISTS(SELECT 1 FROM hero_template_missing) AND NOT EXISTS(SELECT 1 FROM hero_template_extra)
  AND NOT EXISTS(SELECT 1 FROM hero_exp_item_missing) AND NOT EXISTS(SELECT 1 FROM hero_exp_item_extra)
  AND NOT EXISTS(SELECT 1 FROM hero_exp_missing) AND NOT EXISTS(SELECT 1 FROM hero_exp_extra)
  AND NOT EXISTS(SELECT 1 FROM hero_normal_missing) AND NOT EXISTS(SELECT 1 FROM hero_normal_extra)
  AND NOT EXISTS(SELECT 1 FROM hero_super_missing) AND NOT EXISTS(SELECT 1 FROM hero_super_extra)
  AND NOT EXISTS(SELECT 1 FROM hero_prereq_missing) AND NOT EXISTS(SELECT 1 FROM hero_prereq_extra)
  AND NOT EXISTS(SELECT 1 FROM hero_acquisition_missing) AND NOT EXISTS(SELECT 1 FROM hero_acquisition_extra)
  AND NOT EXISTS(SELECT 1 FROM pet_template_missing) AND NOT EXISTS(SELECT 1 FROM pet_template_extra)
  AND NOT EXISTS(SELECT 1 FROM pet_acquisition_missing) AND NOT EXISTS(SELECT 1 FROM pet_acquisition_extra)
  AND NOT EXISTS(SELECT 1 FROM pet_acquisition_policy_missing) AND NOT EXISTS(SELECT 1 FROM pet_acquisition_policy_extra)
  AND NOT EXISTS(SELECT 1 FROM pet_progression_missing) AND NOT EXISTS(SELECT 1 FROM pet_progression_extra)
  AND NOT EXISTS(SELECT 1 FROM pet_skill_slot_missing) AND NOT EXISTS(SELECT 1 FROM pet_skill_slot_extra)
  AND NOT EXISTS(SELECT 1 FROM pet_exp_missing) AND NOT EXISTS(SELECT 1 FROM pet_exp_extra)
  AND NOT EXISTS(SELECT 1 FROM pet_exp_item_missing) AND NOT EXISTS(SELECT 1 FROM pet_exp_item_extra)
  AND NOT EXISTS(SELECT 1 FROM pet_skill_book_missing) AND NOT EXISTS(SELECT 1 FROM pet_skill_book_extra)
  AND NOT EXISTS(SELECT 1 FROM pet_slot_policy_missing) AND NOT EXISTS(SELECT 1 FROM pet_slot_policy_extra)
  AND NOT EXISTS(SELECT 1 FROM pet_evolution_missing) AND NOT EXISTS(SELECT 1 FROM pet_evolution_extra)
  AND NOT EXISTS(SELECT 1 FROM pet_progression_policy_missing) AND NOT EXISTS(SELECT 1 FROM pet_progression_policy_extra)
  AND NOT EXISTS(SELECT 1 FROM equipment_primitive_missing) AND NOT EXISTS(SELECT 1 FROM equipment_primitive_extra)
  AND NOT EXISTS(SELECT 1 FROM equipment_edge_missing) AND NOT EXISTS(SELECT 1 FROM equipment_edge_extra)
  AND NOT EXISTS(SELECT 1 FROM hero_equipment_missing) AND NOT EXISTS(SELECT 1 FROM hero_equipment_extra)
  AND NOT EXISTS(SELECT 1 FROM hero_fumo_target_missing) AND NOT EXISTS(SELECT 1 FROM hero_fumo_target_extra)
  AND NOT EXISTS(SELECT 1 FROM hero_fumo_material_missing) AND NOT EXISTS(SELECT 1 FROM hero_fumo_material_extra)
  AND NOT EXISTS(SELECT 1 FROM hero_promotion_restoration_equipment_missing) AND NOT EXISTS(SELECT 1 FROM hero_promotion_restoration_equipment_extra)
  AND NOT EXISTS(SELECT 1 FROM hero_promotion_restoration_fraction_missing) AND NOT EXISTS(SELECT 1 FROM hero_promotion_restoration_fraction_extra)
  AND NOT EXISTS(SELECT 1 FROM hero_promotion_restoration_denomination_missing) AND NOT EXISTS(SELECT 1 FROM hero_promotion_restoration_denomination_extra)
  AND NOT EXISTS(SELECT 1 FROM pet_equipment_missing) AND NOT EXISTS(SELECT 1 FROM pet_equipment_extra)
  AND NOT EXISTS(SELECT 1 FROM pet_promotion_restoration_equipment_missing) AND NOT EXISTS(SELECT 1 FROM pet_promotion_restoration_equipment_extra)
  AND NOT EXISTS(SELECT 1 FROM super_equipment_position_missing) AND NOT EXISTS(SELECT 1 FROM super_equipment_position_extra)
  AND NOT EXISTS(SELECT 1 FROM super_equipment_cap_missing) AND NOT EXISTS(SELECT 1 FROM super_equipment_cap_extra)
  AND NOT EXISTS(SELECT 1 FROM super_equipment_tier_missing) AND NOT EXISTS(SELECT 1 FROM super_equipment_tier_extra)
  AND NOT EXISTS(SELECT 1 FROM practice_method_missing) AND NOT EXISTS(SELECT 1 FROM practice_method_extra)
  AND NOT EXISTS(SELECT 1 FROM practice_lock_missing) AND NOT EXISTS(SELECT 1 FROM practice_lock_extra)
  AND NOT EXISTS(SELECT 1 FROM practice_vip_missing) AND NOT EXISTS(SELECT 1 FROM practice_vip_extra)
  AND NOT EXISTS(SELECT 1 FROM hero_practice_missing) AND NOT EXISTS(SELECT 1 FROM hero_practice_extra)
  AND NOT EXISTS(SELECT 1 FROM pet_practice_missing) AND NOT EXISTS(SELECT 1 FROM pet_practice_extra)
  AND NOT EXISTS(SELECT 1 FROM practice_policy_missing) AND NOT EXISTS(SELECT 1 FROM practice_policy_extra)
  AND NOT EXISTS(SELECT 1 FROM appearance_skin_missing) AND NOT EXISTS(SELECT 1 FROM appearance_skin_extra)
  AND NOT EXISTS(SELECT 1 FROM appearance_item_missing) AND NOT EXISTS(SELECT 1 FROM appearance_item_extra)
  AND NOT EXISTS(SELECT 1 FROM appearance_live_missing) AND NOT EXISTS(SELECT 1 FROM appearance_live_extra)
  AND NOT EXISTS(SELECT 1 FROM appearance_style_missing) AND NOT EXISTS(SELECT 1 FROM appearance_style_extra)
  AND (NOT ($9::jsonb ? 'monthly_signin') OR EXISTS(SELECT 1 FROM content_monthly_signin_catalogs WHERE content_monthly_signin_catalogs.revision_id=$1 AND payload=$9::jsonb->'monthly_signin'))
  AND (NOT ($9::jsonb ? 'awakening') OR EXISTS(SELECT 1 FROM content_awakening_catalogs WHERE revision_id=$1 AND payload=$9::jsonb->'awakening'))
  AS exact_match,
  (SELECT count(*)::bigint FROM stored_resources) AS resource_count,
  (SELECT count(*)::bigint FROM stored_progression) AS progression_count,
  (SELECT count(*)::bigint FROM stored_functions) AS function_gate_count,
  (SELECT count(*)::bigint FROM stored_objectives) AS objective_count,
  (SELECT count(*)::bigint FROM stored_hero_templates) AS hero_count,
  (SELECT count(*)::bigint FROM stored_pet_templates) AS pet_count,
  (SELECT count(*)::bigint FROM stored_pet_acquisition) AS pet_acquisition_count,
  (SELECT count(*)::bigint FROM stored_pet_progression) AS pet_progression_count,
  (SELECT count(*)::bigint FROM stored_equipment_primitives) AS equipment_primitive_count,
  (SELECT count(*)::bigint FROM stored_hero_equipment) AS hero_equipment_count,
  (SELECT count(*)::bigint FROM stored_super_equipment_positions) AS super_equipment_count,
  (SELECT count(*)::bigint FROM stored_hero_fumo_targets) AS hero_fumo_target_count,
  (SELECT count(*)::bigint FROM stored_hero_fumo_materials) AS hero_fumo_material_count,
  (SELECT count(*)::bigint FROM stored_hero_promotion_restoration_equipment) AS hero_promotion_restoration_equipment_count,
  (SELECT count(*)::bigint FROM stored_hero_promotion_restoration_fractions) AS hero_promotion_restoration_fraction_count,
  (SELECT count(*)::bigint FROM stored_hero_promotion_restoration_denominations) AS hero_promotion_restoration_denomination_count,
  (SELECT count(*)::bigint FROM stored_pet_equipment) AS pet_equipment_count,
  (SELECT count(*)::bigint FROM stored_pet_promotion_restoration_equipment) AS pet_promotion_restoration_equipment_count,
  ((SELECT count(*) FROM stored_practice_methods)+(SELECT count(*) FROM stored_practice_locks)+(SELECT count(*) FROM stored_practice_vip)+(SELECT count(*) FROM stored_hero_practice)+(SELECT count(*) FROM stored_pet_practice)+(SELECT count(*) FROM stored_practice_policy))::bigint AS practice_count,
  ((SELECT count(*) FROM stored_appearance_skins)+(SELECT count(*) FROM stored_appearance_items)+(SELECT count(*) FROM stored_appearance_live)+(SELECT count(*) FROM stored_appearance_styles))::bigint AS appearance_count;

-- name: ReadAppearanceSkinDefinition :one
SELECT hero_origin_table_id,skin_skill_id
FROM gxb_content_appearance_skins
WHERE revision_id=$1 AND model_id=$2;

-- name: ReadAppearanceSkinItem :one
SELECT model_id,hero_origin_table_id,duration_seconds
FROM gxb_content_appearance_skin_items
WHERE revision_id=$1 AND item_id=$2;

-- name: ReadAppearanceLIVE :one
SELECT hero_origin_table_id,crystal_cost,activation_item_id,activation_item_count
FROM gxb_content_appearance_live
WHERE revision_id=$1 AND model_id=$2;

-- name: ReadAppearancePetStyle :one
SELECT pet_origin_table_id
FROM gxb_content_appearance_pet_styles
WHERE revision_id=$1 AND style_item_id=$2;

-- name: ReadEquipmentPrimitive :one
SELECT source_item_type,required_level,compose_mana
FROM gxb_content_equipment_primitives
WHERE revision_id=$1 AND item_id=$2;

-- name: ReadEquipmentRecipeEdges :one
SELECT COALESCE(jsonb_agg(jsonb_build_object(
  'ordinal',ordinal,'component_item_id',component_item_id,'component_count',component_count
) ORDER BY ordinal),'[]'::jsonb)::text
FROM gxb_content_equipment_recipe_edges
WHERE revision_id=$1 AND parent_item_id=$2;

-- name: ReadHeroEquipmentPosition :one
SELECT item_id,ordinary_eligible
FROM gxb_content_hero_equipment
WHERE revision_id=$1 AND hero_table_id=$2 AND color=$3 AND slot=$4;

-- name: ReadHeroColorRequiredLevels :one
SELECT COALESCE(jsonb_agg(jsonb_build_array(hero_table_id,color,required_level) ORDER BY hero_table_id,color),'[]'::jsonb)::text
FROM (
  SELECT he.hero_table_id,he.color,MAX(ep.required_level)::bigint AS required_level
  FROM gxb_content_hero_equipment he
  JOIN gxb_content_equipment_primitives ep
    ON ep.revision_id=he.revision_id AND ep.item_id=he.item_id
  WHERE he.revision_id=$1 AND he.ordinary_eligible
  GROUP BY he.hero_table_id,he.color
) rows;

-- name: ReadSuperEquipmentPosition :one
SELECT item_id
FROM gxb_content_super_equipment_positions
WHERE revision_id=$1 AND hero_table_id=$2 AND slot=$3;

-- name: ReadSuperEquipmentCap :one
SELECT max_enhancement,effective_client_reachable
FROM gxb_content_super_equipment_caps
WHERE revision_id=$1 AND star=$2;

-- name: ReadSuperEquipmentTier :one
SELECT min_star,duplicate_count,effective_client_reachable
FROM gxb_content_super_equipment_tiers
WHERE revision_id=$1 AND tier=$2;

-- name: ReadPetEquipmentPosition :one
SELECT item_id,classification
FROM gxb_content_pet_equipment
WHERE revision_id=$1 AND pet_table_id=$2 AND color=$3 AND slot=$4;

-- name: ReadHeroFumoTarget :one
SELECT threshold_increments::text,total_cap,mana_per_fumo,stage_delta_by_attr::text
FROM gxb_content_hero_fumo_targets
WHERE revision_id=$1 AND item_id=$2;

-- name: ReadHeroFumoMaterial :one
SELECT item_type,moneng
FROM gxb_content_hero_fumo_materials
WHERE revision_id=$1 AND item_id=$2;

-- name: ReadPetAcquisition :one
SELECT origin_table_id,initial_star,egg_item_id,essence_item_id,fragment_count,hatch_seconds,summon_type
FROM gxb_content_pet_acquisition
WHERE revision_id=$1 AND table_id=$2;

-- name: ReadPetAcquisitionPolicy :one
SELECT starter_egg_item_id,hatch_cost_param
FROM gxb_content_pet_acquisition_policy
WHERE revision_id=$1;


-- name: ReadPracticeMethod :one
SELECT currency_type,base_cost,vip_min FROM gxb_content_practice_methods
WHERE revision_id=$1 AND method_id=$2;

-- name: ReadPracticeLock :one
SELECT mana_step,crystal_step,bless_cost,source_up_limit FROM gxb_content_practice_locks
WHERE revision_id=$1 AND lock_count=$2;

-- name: ReadPracticeVIPBless :one
SELECT bless_value FROM gxb_content_practice_vip_bless
WHERE revision_id=$1 AND vip_level=$2;

-- name: ReadPracticePolicyFacts :one
SELECT unlock_level,attr_cap,free_interval_seconds,legendary_vip_min,ticket_item_id,ticket_add_str,ticket_add_int,ticket_add_agi
FROM gxb_content_practice_policy_facts WHERE revision_id=$1;

-- name: ReadHeroPracticeThresholds :one
SELECT COALESCE(jsonb_agg(jsonb_build_object('ordinal',ordinal,'need_value',need_value,'target_attr_type',target_attr_type,'bonus_value',bonus_value) ORDER BY ordinal),'[]'::jsonb)::text
FROM gxb_content_hero_practice_thresholds WHERE revision_id=$1 AND hero_table_id=$2;

-- name: ReadPetPracticeThresholds :one
SELECT COALESCE(jsonb_agg(jsonb_build_object('ordinal',ordinal,'need_value',need_value,'target_attr_type',target_attr_type,'bonus_value',bonus_value) ORDER BY ordinal),'[]'::jsonb)::text
FROM gxb_content_pet_practice_thresholds WHERE revision_id=$1 AND pet_table_id=$2;

-- name: ReadHeroTemplateAwakened :one
SELECT is_awakened FROM gxb_content_hero_templates
WHERE revision_id=$1 AND table_id=$2;

-- name: ReadPetTemplateAwakened :one
SELECT is_awakened FROM gxb_content_pet_templates
WHERE revision_id=$1 AND table_id=$2;

-- name: ReadPetProgressionTemplate :one
SELECT stone_item_id FROM gxb_content_pet_progression
WHERE revision_id=$1 AND table_id=$2;

-- name: ReadPetSkillSlots :one
SELECT COALESCE(jsonb_agg(jsonb_build_object('slot',slot,'source_skill_id',source_skill_id,'star_bonus',star_bonus) ORDER BY slot),'[]'::jsonb)::text
FROM gxb_content_pet_skill_slots WHERE revision_id=$1 AND table_id=$2;

-- name: ReadPetExpItem :one
SELECT exp_value FROM gxb_content_pet_exp_items WHERE revision_id=$1 AND item_id=$2;

-- name: ReadPetExpPolicy :one
SELECT COALESCE(jsonb_agg(jsonb_build_object('level',level,'total_exp',total_exp) ORDER BY level),'[]'::jsonb)::text
FROM gxb_content_pet_exp WHERE revision_id=$1 AND level <= $2;

-- name: ReadPetSkillBookCost :one
SELECT book_count FROM gxb_content_pet_skill_books WHERE revision_id=$1 AND effective_level=$2;

-- name: ReadPetSkillSlotPolicy :one
SELECT effective_offset,min_color,requires_awakened FROM gxb_content_pet_skill_slot_policy
WHERE revision_id=$1 AND slot=$2;

-- name: ReadPetEvolutionCost :one
SELECT stone_count FROM gxb_content_pet_evolution WHERE revision_id=$1 AND target_star=$2;

-- name: ReadPetProgressionPolicy :one
SELECT skill_book_item_id FROM gxb_content_pet_progression_policy WHERE revision_id=$1;

-- name: ReadHeroTemplateKind :one
SELECT kind
FROM gxb_content_hero_templates
WHERE revision_id=$1 AND table_id=$2;

-- name: ReadHeroExpItem :one
SELECT exp_value
FROM gxb_content_hero_exp_items
WHERE revision_id=$1 AND item_id=$2;

-- name: ReadHeroMaxLevelForPlayerLevel :one
SELECT hero_max_level
FROM gxb_content_player_progression
WHERE revision_id=$1 AND level=$2;

-- name: ReadHeroExpPolicy :one
SELECT COALESCE(jsonb_agg(jsonb_build_object('level',level,'total_exp',total_exp) ORDER BY level),'[]'::jsonb)::text
FROM gxb_content_hero_exp
WHERE revision_id=$1 AND level <= $2;

-- name: ReadEquipmentCompatibilityExpPolicy :one
SELECT COALESCE(jsonb_agg(jsonb_build_object('level',level,'total_exp',total_exp) ORDER BY level),'[]'::jsonb)::text
FROM gxb_content_hero_exp
WHERE revision_id=$1 AND level <= $2;

-- name: ReadHeroTemplateProgression :one
SELECT kind,origin_table_id,fragment_item_id,initial_star
FROM gxb_content_hero_templates
WHERE revision_id=$1 AND table_id=$2;

-- name: ReadHeroAcquisitionByItem :one
SELECT h.table_id,h.origin_table_id,h.kind,h.initial_star,h.fragment_item_id
FROM gxb_content_resource_definitions r
JOIN gxb_content_hero_templates h
  ON h.revision_id=r.revision_id AND h.table_id=r.partner_id
WHERE r.revision_id=$1 AND r.item_id=$2 AND r.partner_id IS NOT NULL
  AND h.table_id=h.origin_table_id;

-- name: ReadHeroNormalSummon :one
SELECT h.table_id,h.origin_table_id,h.initial_star,h.fragment_item_id,
       s.summon_fragment_count,s.summon_mana
FROM gxb_content_hero_templates h
JOIN gxb_content_hero_normal_star s
  ON s.revision_id=h.revision_id AND s.target_star=h.initial_star
WHERE h.revision_id=$1 AND h.table_id=$2 AND h.origin_table_id=h.table_id
  AND h.kind='NORMAL';

-- name: ReadHeroVowsRequiredLevel :one
SELECT required_level
FROM gxb_content_function_gates
WHERE revision_id=$1 AND function_id=88 AND gate_kind='PURE_LEVEL' AND required_level IS NOT NULL;

-- name: ReadHeroNormalEvolution :one
SELECT evolve_fragment_count,evolve_mana
FROM gxb_content_hero_normal_star
WHERE revision_id=$1 AND target_star=$2;

-- name: ReadHeroSuperEvolution :one
SELECT fragment_count,mana,need_hero_num,effective_client_reachable
FROM gxb_content_hero_super_star
WHERE revision_id=$1 AND target_star=$2;

-- name: ReadHeroSuperPrerequisites :one
SELECT COALESCE(jsonb_agg(prerequisite_origin_table_id ORDER BY ordinal),'[]'::jsonb)::text
FROM gxb_content_super_hero_prerequisites
WHERE revision_id=$1 AND super_table_id=$2;

-- name: ReadHeroPieceMappings :one
SELECT COALESCE(jsonb_agg(jsonb_build_object('item_id',r.item_id,'origin_table_id',r.partner_id) ORDER BY r.item_id),'[]'::jsonb)::text
FROM gxb_content_resource_definitions r
WHERE r.revision_id=$1 AND r.partner_id IS NOT NULL;

-- name: ReadPetPromotionRestorationEquipment :one
SELECT source_quality FROM gxb_content_pet_promotion_restoration_equipment
WHERE revision_id=$1 AND equipment_item_id=$2;

-- name: ReadHeroPromotionRestorationEquipment :one
SELECT source_quality FROM gxb_content_hero_promotion_restoration_equipment
WHERE revision_id=$1 AND equipment_item_id=$2;

-- name: ReadHeroPromotionRestorationFractions :one
SELECT COALESCE(jsonb_agg(jsonb_build_object('quality',quality,'numerator',numerator,'denominator',denominator) ORDER BY quality),'[]'::jsonb)::text
FROM gxb_content_hero_promotion_restoration_fractions WHERE revision_id=$1;

-- name: ReadHeroPromotionRestorationDenominations :one
SELECT COALESCE(jsonb_agg(jsonb_build_object('item_id',item_id,'ordinal',ordinal,'value',value) ORDER BY ordinal),'[]'::jsonb)::text
FROM gxb_content_hero_promotion_restoration_denominations WHERE revision_id=$1;

-- name: ReadContentActivation :one
WITH a AS (
  SELECT revision_id, activation_version, activated_at, activated_by
  FROM gxb_content_activation WHERE slot='content'
)
SELECT EXISTS(SELECT 1 FROM a) AS exists,
       COALESCE((SELECT revision_id FROM a),'') AS revision_id,
       COALESCE((SELECT activation_version FROM a),0)::bigint AS activation_version,
       COALESCE((SELECT activated_at FROM a),'epoch'::timestamptz) AS activated_at,
       COALESCE((SELECT activated_by FROM a),'') AS activated_by;

-- name: ReadActiveContentSummary :one
WITH a AS (
  SELECT a.revision_id, a.activation_version, a.activated_at, a.activated_by,
         r.schema_version, r.manifest
  FROM gxb_content_activation a
  JOIN gxb_content_revisions r ON r.revision_id=a.revision_id
  WHERE a.slot='content'
)
SELECT EXISTS(SELECT 1 FROM a) AS exists,
       COALESCE((SELECT revision_id FROM a),'') AS revision_id,
       COALESCE((SELECT activation_version FROM a),0)::bigint AS activation_version,
       COALESCE((SELECT activated_at FROM a),'epoch'::timestamptz) AS activated_at,
       COALESCE((SELECT activated_by FROM a),'') AS activated_by,
       COALESCE((SELECT schema_version FROM a),0)::integer AS schema_version,
       COALESCE((SELECT manifest::text FROM a),'{}') AS manifest_json;

-- name: BootstrapContentActivation :execrows
INSERT INTO gxb_content_activation(slot, revision_id, activation_version, activated_at, activated_by)
VALUES ('content', $1, 1, $2, $3)
ON CONFLICT (slot) DO NOTHING;

-- name: ActivateContentCAS :execrows
UPDATE gxb_content_activation
SET revision_id=$1, activation_version=activation_version+1, activated_at=$2, activated_by=$3
WHERE slot='content' AND revision_id=$4 AND activation_version=$5;

-- name: ReadContentResourceByResourceKey :one
-- R4D runtime reads are always revision-qualified. Active/current selection is
-- performed once at owning-command admission and never hidden in these queries.
SELECT class,catalog_status,settlement_activation,COALESCE(resource_key,''),COALESCE(item_id,0),
       COALESCE(stack_cap,0),COALESCE(overflow_to_mail,false),COALESCE(regen_seconds,0),
       COALESCE(regen_amount,0),COALESCE(cap_rule,''),COALESCE(static_cap,0),COALESCE(specialized_owner,''),COALESCE(reason,'')
FROM gxb_content_resource_definitions
WHERE revision_id=$1 AND class=$2 AND resource_key=$3;

-- name: ReadContentResourceByItemID :one
SELECT class,catalog_status,settlement_activation,COALESCE(resource_key,''),COALESCE(item_id,0),
       COALESCE(stack_cap,0),COALESCE(overflow_to_mail,false),COALESCE(regen_seconds,0),
       COALESCE(regen_amount,0),COALESCE(cap_rule,''),COALESCE(static_cap,0),COALESCE(specialized_owner,''),COALESCE(reason,'')
FROM gxb_content_resource_definitions
WHERE revision_id=$1 AND item_id=$2;

-- name: ReadContentItemKinds :one
SELECT COALESCE(jsonb_object_agg(item_id,item_type),'{}'::jsonb)::text
FROM gxb_content_resource_definitions
WHERE revision_id=$1 AND item_id = ANY($2::bigint[]) AND item_type IS NOT NULL;


-- name: ReadContentPlayerProgressionPolicy :one
SELECT COALESCE(jsonb_agg(jsonb_build_object(
  'level',level,'max_energy',max_energy,'award_energy',award_energy,'total_exp',total_exp
) ORDER BY level),'[]'::jsonb)::text
FROM gxb_content_player_progression
WHERE revision_id=$1;

-- name: ReadContentFunctionGatePolicy :one
SELECT COALESCE(jsonb_agg(jsonb_build_object(
  'function_id',function_id,'gate_kind',gate_kind,'required_level',required_level,
  'raw_open_value',raw_open_value,'source_fact_key',source_fact_key,
  'announcement_capability',announcement_capability
) ORDER BY function_id),'[]'::jsonb)::text
FROM gxb_content_function_gates
WHERE revision_id=$1;

-- name: ReadContentObjectiveDefinition :one
SELECT stock_family,strategy,accepted_fact_kind,target,reward_plan::text,huoyue
FROM gxb_content_objective_definitions
WHERE revision_id=$1 AND program_id=$2 AND objective_id=$3 AND definition_revision=$4;

-- name: ReadContentRevisionManifest :one
SELECT manifest::text FROM gxb_content_revisions WHERE revision_id=$1;

-- name: InsertContentEmoticons :one
WITH inserted AS (INSERT INTO content_emoticon_catalogs(revision_id,artifact)VALUES($1,$2::jsonb)RETURNING artifact)
SELECT jsonb_array_length(artifact->'definitions')::bigint FROM inserted;
-- name: VerifyContentEmoticons :one
SELECT artifact=$2::jsonb AS exact,jsonb_array_length(artifact->'definitions')::bigint AS count FROM content_emoticon_catalogs WHERE revision_id=$1;
-- name: ReadContentEmoticon :one
SELECT (jsonb_path_query_first(artifact, '$.definitions[*] ? (@.id == $id)'::jsonpath, jsonb_build_object('id', $2::bigint))->>'item_id')::bigint AS item_id
FROM content_emoticon_catalogs
WHERE revision_id=$1 AND jsonb_path_exists(artifact, '$.definitions[*] ? (@.id == $id)'::jsonpath, jsonb_build_object('id', $2::bigint));

-- name: ReadHeroSkillSlots :one
SELECT skill_slots::text FROM gxb_content_hero_templates WHERE revision_id=$1 AND table_id=$2 AND skill_slots IS NOT NULL;

-- name: ReadHeroOriginCatalog :one
SELECT COALESCE(jsonb_agg(table_id ORDER BY table_id),'[]'::jsonb)::text
FROM gxb_content_hero_templates
WHERE revision_id=$1 AND table_id=origin_table_id;
