Contract-Id: T0131_HERO_STAT_EDIT_V1

# T0131_HERO_STAT_EDIT_V1 (operator Hero level, star and color edit)

Owner authorization 2026-12-07: M5 "View and edit a player's stats and inventory" reopens the earlier
"no free stat edit" default for progression stats, because the operator must be able to test progression by hand.
This contract fills that reopening for Hero level, star and color only, and amends
`M5_PLAYER_INVENTORY_EDIT_V1` ruling 5 by superseding it for these three Hero fields. Player level, VIP level,
pet stats and Hero skills stay not built.

## Rulings

1. **Command `player.hero.set`.** Payload `{target, hero, level?, star?, color?}`. `target` is the shared operator
   target shape but must name exactly one player through `player_ids`; server and global targets are refused
   (`OPERATOR_HERO_TARGET`), so one command edits one player. `hero` is the player's `partner_id`, the identity the
   stock roster and every Hero command use. At least one of level, star and color is required.
2. **Ranges.** Level 1 to the player-level-qualified Hero cap from the content `hero_lev` table
   (`contentstore.HeroMaxLevelTx`), the same cap the game enforces. Star 1 to 8. Color 1 to the player's current
   max-color policy (`MaxHeroColorPolicy.MaxHeroColorTx`, 7 today). The operator layer refuses the static bounds and
   the Hero owner refuses the dynamic level and color caps; both answer `OPERATOR_HERO_RANGE` with the field, the
   requested value and the bounds.
3. **Level and EXP.** A changed level sets cumulative EXP to the floor of the target level
   (`totalExp(level-1)`, zero at level 1), i.e. zero progress inside that level, so the client's cumulative-EXP
   projection reads consistently. A star- or color-only edit leaves level and EXP unchanged.
4. **Recomputation through the owner.** The write reuses the existing Hero owner effects the stock level, evolution
   and promotion commands produce: one Girls Log star row per crossed star (`lib.StarLogID`), one Girls Log color row
   per crossed color (`lib.ColorLogID`), and the `HERO_PROMOTED` objective facts for a color increase
   (`objective.PromotedPartnerKind` when crossing the orange threshold). No power or score cache exists in the Hero
   owner and no rank board reads Hero stats, so no other recomputation applies. Awakening (`player_hero_raw_awakening`)
   is out of scope: it follows objective state.
5. **Identity and replay.** The edit runs in the operator bus transaction through the `characterhero` owner port; the
   owner never accepts SQL from the operator package. The owner writes a semantic receipt keyed by
   `principal:command_key:player_id` with a fingerprint over the player, hero and edited fields. The operator bus
   still answers a replayed semantic key with the stored result and refuses a reused key with another payload.
   The bus audit row keeps the old and new values in its result.
6. **Read `player.heroes`.** For one player, lists each owned Hero with `partner_id`, `table_id`, `level`, `star`,
   `color`, `exp` and `state_version`, through the CharacterHero owner. The players page uses it for the picker and
   reloads it after a write so the edited values show.
7. **GUI.** The players page gains a Heroes card for the selected player: a hero picker, current level/star/color,
   three inputs and Apply behind the shared confirmation. The card states that awakening is not editable and that the
   player sees the change after relog. The CLI needs no new code: the generic `gxb-operator cmd player.hero.set`
   reaches the registered command.

## Not in this contract

Player level or EXP, VIP level, pet stats, Hero skills, awakening, and any bulk form. `player.remove_items` and
`player.reset_counters` are unchanged.