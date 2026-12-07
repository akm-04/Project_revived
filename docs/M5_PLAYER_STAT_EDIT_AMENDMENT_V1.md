Contract-Id: M5_PLAYER_STAT_EDIT_AMENDMENT_V1
Status: PROPOSED_FOR_REGISTRATION (lead design 2026-12-07; owner reopened the earlier default)
Amends: M5_PLAYER_INVENTORY_EDIT_V1 ruling 5; I9_PHASE_DECISIONS D80 (charge growth) and D88 (provisioning paths)
Owning modules: operator (command transport), i5 (progression), commerceprivilege (charge/VIP)

# M5 player stat edit amendment

The owner reopened the earlier "no free stat edit" default on 2026-12-07: the operator must be able to set
progression stats by hand to test progression. This contract replaces only the "not built" sentence of
M5_PLAYER_INVENTORY_EDIT_V1 ruling 5 for player level/exp and VIP level. Every other M5 ruling (typed per-owner
commands, never a free edit; read ports; remove-items; additions stay on grant.items) stands.

## Rulings

1. **player.set_level {target, level, exp?}.** One target player (no bulk form). level comes from the active
   ProgressionPolicy (`internal/domain/player/core.go`, currently 1..100). exp is cumulative; when omitted it is
   the level's threshold (the bottom of the level's band). A present exp must lie inside that level's band.
   An upward change settles through the canonical I5 PlayerExp grant path (PlanCreditExp effects: energy awards,
   function unlocks, I4 directory level projection). A downward change writes only player_progression and the I4
   directory level projection; awards and unlocks already granted stay.
2. **player.set_vip {target, vip_level}.** One target player (no bulk form). Sets the qualifying charge to the requested level's
   threshold from the privilege catalogue (`internal/content/builtin/generated/privilege_catalog.json`,
   C4A_SRC64_VIP_THRESHOLDS_V1) through commerceprivilege, then settles the skill-point cap transition and the I4
   directory VIP projection. Downward is allowed only through this command; the manual preservation import keeps
   refusing a lower charge. commerce_vip_awards claim state is not changed.
3. **Energy has no new command.** grant.items with temporal:energy already exists; the GUI card names it.
4. **Transport and idempotency.** Both commands are typed commands on the I11A operator bus, one player each, never
   bulk. The bus command row is the audit row and the replay key; each owner writes its semantic receipt in the same
   transaction. The change runs in the owner's transaction through a narrow owner port; the operator package writes
   no SQL.
5. **Reads and visibility.** player.summary carries the current cumulative exp (level and VIP already come from the
   directory projection and the privilege snapshot). The stock client sees operator edits after relog; the GUI card
   says so.
6. **Refusals.** Range refusals are permanent 409s with typed codes next to the existing operator command codes:
   OPERATOR_SET_LEVEL_RANGE, OPERATOR_SET_LEVEL_EXP, OPERATOR_SET_VIP_RANGE, OPERATOR_SET_VIP_CONFLICT.

## D80 and D88 amendment

D80's sentence "Charge grows live only through I10A recharge; until then manual preservation import sets it" gains
the explicit operator command above as a permitted, audited path. Charge still never grows from a player action other
than the tap, and manual import still only moves charge upward. D88's provisioning paths for level and VIP gain the
same operator commands, so tests may reach a gate through an audited owner command instead of raw SQL.

## Evidence

- work/lanes/main/runs/R-OP-w5/R-OP-w5.result.md Part B (owners, stores, ranges).
- internal/domain/player/core.go ProgressionPolicy and PlanCreditExp.
- internal/application/i5/service.go PlayerExp settlement; internal/application/commerceprivilege/manual.go.
- Client visibility: economy_ decoration in stockruntime/decorated.go and SelfPlayer.lua:929; relog stands in for a
  push because an operator edit is not decorated onto a later game reply.
