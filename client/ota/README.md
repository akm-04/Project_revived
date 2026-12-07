# OTA client tree (I11A_OTA_RELEASE_V1 ruling 8)

- `src/<client path>`: whole replacement files, written under both `src_32/` and `src_64/` by `ota build`.
- `patches/<name>/`: a patch of one stock file. `patch.json` pins the sha256 of the **decompiled** stock Lua
  source, not of the APK's `src_32`/`src_64` LuaJIT bytecode (those differ by ABI). agent.json's `stock_source`
  names the decompiled source tree, with files at their client paths; the build reads and hashes that tree and
  refuses any other input. The directory holds the patch's overlay and its own tests.

Patch kinds:
- `insert_before_final_return` substitutes the overlay placeholders and inserts it before the stock file's single
  final `return` anchor line.
- `replace_exact` substitutes the overlay placeholders, normalizes both texts to LF (a leading BOM is kept), and
  replaces the `anchor` text; an empty overlay deletes it. The anchor, which may span lines, must occur exactly once.

Patch directories are applied in directory-name order. Several patches may target one file: each pins the same stock
sha256 and each later patch applies to the previous output, so `backend_http_poll` and the two `league_room_stop_*`
patches chain on `Backend.lua`. A poll, send or close answered HTTP 410 (the server no longer holds that poll
session: idle expiry while the app sat in the background, or a restart) fails the transport, so the stock reconnect
reopens the sockets on a new poll session; a dead account bearer is then refused at login. If that reset discards a
queued or in-flight chat send, it shows the stock `NET_WORK_ERROR_TEXT` toast once and never replays the message. A
poll, send or close answered HTTP 401 with error code 20003 (the account session was revoked) closes and detaches
the adapters, clears pending sends, and makes the transport terminal. It calls the stock alert that Backend.lua:440
uses for that code (with its restart callback) once; if the alert service is unavailable, it uses the stock restart
fallback. Later sends and reconnects stay inert. Every other non-200 still retries on the same session.
A target that also has a `src/` file is still refused as a duplicate.

The retired Python generator's output is pinned as
`internal/application/otabuild/testdata/backend_http_poll_golden.lua`; `TestOptInStockBaselineGolden` compares the
Go build against it when `GXB_STOCK_BASELINE` names the stock zip or extracted tree and `GXB_STOCK_SOURCE` names the
decompiled source tree.

The Lua test stays. Run it from the repository root with the stock file and the overlay:

```sh
GXB_STOCK_BACKEND=<stock source>/app/common/network/Backend.lua \
GXB_HTTP_POLL_OVERLAY=client/ota/patches/backend_http_poll/backend_http_poll_overlay.lua \
go run client/ota/patches/backend_http_poll/tests/cjson_runner.go \
  client/ota/patches/backend_http_poll/tests/test_backend_http_poll.lua
```

`lazy_marker_reconcile` patches `lazyFileManager.lua` (root): `init` clears each `__lazy__` marker whose
file exists with the marker's md5, at most once per applied asset version (`__version__`). It never deletes a file,
never adds a marker and leaves mismatched or missing files as lazy fetches. Test:

```sh
GXB_STOCK_LAZY_MANAGER=<stock source>/lazyFileManager.lua \
GXB_LAZY_RECONCILE_PATCH=client/ota/patches/lazy_marker_reconcile \
go run client/ota/patches/backend_http_poll/tests/cjson_runner.go \
  client/ota/patches/lazy_marker_reconcile/tests/test_lazy_marker_reconcile.lua
```

A code release built with `lazy_refresh` marks every force=0 stock-catalogue row the ACTIVE assets release did not deliver (never a force=1 or delivered row).
A file recovered under `recovered_res_path` carries that file's md5/size and code-lane `/res` rows resolve there while assets-lane rows resolve under `res_path`; no catalogue or an empty delivered set refuses the build (OA-8, OA-9).

The league room test reuses that runner with both `league_room_stop_*` patch directories:

```sh
GXB_STOCK_BACKEND=<stock source>/app/common/network/Backend.lua \
GXB_LEAGUE_CLOSE_PATCH=client/ota/patches/league_room_stop_close \
GXB_LEAGUE_RETRY_PATCH=client/ota/patches/league_room_stop_retry \
go run client/ota/patches/backend_http_poll/tests/cjson_runner.go \
  client/ota/patches/league_room_stop_close/tests/test_league_room_stop.lua
```

The client-battle hook (`backend_client_battle`) replaces the stock `webRequest_` with the
CLIENT_BATTLE_ROUTE_V3 ruling 8 hook and composes with every other Backend.lua patch in directory-name order:
`backend_client_battle` sorts before `backend_http_poll`, so the poll overlay is inserted after the hook, and the
two `league_room_stop_*` patches replace functions the hook does not touch. The hook reads the engine capability
from `app/gxb/battle/selftest.lua` (`capability == true`), the header value from `app/gxb/battle/manifest.lua`
(`engine_abi` and `corpus_id`), and runs each job through `app/gxb/battle/runner.lua`: the V6 hook calls
`start(job)` and steps its handle once per scheduler frame, so the UI keeps rendering and an upload refusal is
seen between slices, then re-sends the held request and calls `finishWave()` once per batch (a release without
`start` still runs `run(job)` blocking). Before the first job it warms the corpus through
`battle_device.warmStep(8)` one frame slice at a time, so the 45-table decode never blocks a frame, and it stops
warming as soon as the job deadline passes or the hold is abandoned. An absent or false capability leaves the
header off, and an absent runner declines `LOAD_ERROR`. The device facade
`app/gxb/battle_device.lua` installs `runner.run` and `selftest.capability`: the capability is true only when the
default engine, reading the decompiled corpus the OTA build ships under `app/gxb/battle_corpus/` (module sources
and canonical table payloads from `internal/content/combatcorpus`), passes the MRG32K3A self-test. A tree that serves
those corpus files as LuaJIT bytecode (the APK's `src_32`/`src_64` files) or misses one keeps it false; the facade
never reads a stock APK module or table. The test composes stock Backend.lua with all four patches, drives both 39901
response paths, checks the ruling 14 MID 9901 bodies for one and two jobs, the two-retry upload budget, the
duplicate hold's bounded deadline-aware wait and real-reply terminal, the 20003, background and token-retrieval
abandonment and the single terminal callback, and keeps the escaped upload body under the 1 MiB edge limit.

```sh
GXB_STOCK_BACKEND=<stock source>/app/common/network/Backend.lua \
GXB_BACKEND_PATCH_ROOT=client/ota/patches \
GXB_BACKEND_CLIENT_BATTLE_PATCH=client/ota/patches/backend_client_battle \
go run client/ota/patches/backend_http_poll/tests/cjson_runner.go \
  client/ota/patches/backend_client_battle/tests/test_backend_client_battle.lua
```

The awakening-claim test reuses that runner with the `awake_claim_skin_refresh` patch. It loads the stock
`TaskAwakeCell.lua` and the overlay, then drives the MID 161 success callback: a claim that moves the hero to her
awakened table must select the awakening card (illusion selector 1), while an explicit illusion card, a refused claim
and a stage-1 claim stay unchanged.

```sh
GXB_STOCK_TASK_AWAKE_CELL=<stock source>/app/windows/TaskAwakeCell.lua \
GXB_AWAKE_SKIN_PATCH=client/ota/patches/awake_claim_skin_refresh \
go run client/ota/patches/backend_http_poll/tests/cjson_runner.go \
  client/ota/patches/awake_claim_skin_refresh/tests/test_awake_claim_skin_refresh.lua
```

The girl-gallery test reuses that runner with the `tujian_skin_index_bounds` patch. It loads the stock
`TuJianHeroDetailWindow.lua`, proves the stock selector reads `skinDatas[0]` for illusion -1 and `skinDatas[2]`
for illusion 1, then proves the patch falls back to the base card when the awakening card is absent and keeps every
real card.

```sh
GXB_STOCK_TUJIAN_DETAIL=<stock source>/app/windows/TuJianHeroDetailWindow.lua \
GXB_TUJIAN_SKIN_PATCH=client/ota/patches/tujian_skin_index_bounds \
go run client/ota/patches/backend_http_poll/tests/cjson_runner.go \
  client/ota/patches/tujian_skin_index_bounds/tests/test_tujian_skin_index_bounds.lua
```

The generic activity-page test reuses that runner with the `activity_normal_missing_title` patch. It loads the stock
`ActivityNormal.lua` and proves a missing title picture no longer stops `normalActivitiesLayout` from building the
description, time rows and labels, while a present picture is still added.

```sh
GXB_STOCK_ACTIVITY_NORMAL=<stock source>/app/windows/activities/ActivityNormal.lua \
GXB_ACTIVITY_NORMAL_PATCH=client/ota/patches/activity_normal_missing_title \
go run client/ota/patches/backend_http_poll/tests/cjson_runner.go \
  client/ota/patches/activity_normal_missing_title/tests/test_activity_normal_missing_title.lua
```

The timing overlay (`zz_client_timing`, applied last) writes bounded `GXB_TIMING <event> <ms>` lines through
`app/gxb/timing.lua` and the client error-log upload (`client_log_rows`): each stock request start -> reply per MID,
the watched window open -> shown (server select `region`, lobby `main_scene_*`, PK `sub_arena`, Top Floor `arena`)
and the client-battle capability-header hook. It changes no request, window or battle, and it stops after 400 lines.
Its test drives the helper with an injected clock and loads the overlay body against a fake Backend and window manager:

```sh
GXB_TIMING_SRC=client/ota/src \
GXB_CLIENT_TIMING_PATCH=client/ota/patches/zz_client_timing \
go run client/ota/patches/backend_http_poll/tests/cjson_runner.go \
  client/ota/patches/zz_client_timing/tests/test_client_timing.lua
```

`task_mission_ontime_cache` (Task.lua) makes the UPDATE_MISSION_ONTIME listener drop the task load cache instead of
sending the event table as `mission_type` (`payload=nil`, 400/35028 on every app resume). Test:

```sh
GXB_STOCK_TASK=<stock source>/app/model/Task.lua \
GXB_TASK_ONTIME_PATCH=client/ota/patches/task_mission_ontime_cache \
go run client/ota/patches/backend_http_poll/tests/cjson_runner.go \
  client/ota/patches/task_mission_ontime_cache/tests/test_task_mission_ontime_cache.lua
```

The two `activity_square_turntable_slot*` table patches align the 1090 board slots 1 and 11 with the item ids
`dropbox.lua` pool 560002 drops (40001115, 40001093), so the wheel stops on the dropped item.

`d460_recharge_tap_bridge` (VipRechargeWindow.lua) replaces the single stock `xyd.androidPurchase` call in the
Android `purchase` branch with a private MID 32000 tap (`charge_id`, `intent_id`), holds a per-window pending guard,
and dispatches `xyd.event.RECHARGE` from `reply.recharge_event` on OK only; `economy_` stays Backend's job. iOS
and `purchaseGiftBag` keep the stock SDK. Test:

```sh
GXB_STOCK_VIP_RECHARGE=<stock source>/app/windows/VipRechargeWindow.lua \
GXB_D460_PATCH=client/ota/patches/d460_recharge_tap_bridge \
go run client/ota/patches/backend_http_poll/tests/cjson_runner.go \
  client/ota/patches/d460_recharge_tap_bridge/tests/test_d460_recharge_tap_bridge.lua
```

`vip_shop_giftbag_tap_bridge` (VipRechargeWindow.lua) applies after `d460_recharge_tap_bridge` and replaces the
remaining stock Android `xyd.androidPurchase` call in `purchaseGiftBag` (the VIP window's gift-bag and hero pages)
with the same private MID 32000 tap (`charge_id`, `intent_id`), holds a per-window pending guard, and dispatches
`xyd.event.RECHARGE` from `reply.recharge_event` on OK only. iOS keeps the stock SDK. The test also stacks both
patches in order (d460 then this one) and drives `purchase` and `purchaseGiftBag` in one window, so each tap keeps
its own pending guard and dispatches its own event. Test:

```sh
GXB_STOCK_VIP_RECHARGE=<stock source>/app/windows/VipRechargeWindow.lua \
GXB_D460_PATCH=client/ota/patches/d460_recharge_tap_bridge \
GXB_VIP_SHOP_PATCH=client/ota/patches/vip_shop_giftbag_tap_bridge \
go run client/ota/patches/backend_http_poll/tests/cjson_runner.go \
  client/ota/patches/vip_shop_giftbag_tap_bridge/tests/test_vip_shop_giftbag_tap_bridge.lua
```

No symlinks (Windows). `stock_baseline` still feeds the catalogue and the origin carriers; `stock_source` is the
decompiled Lua tree every patch is pinned to.
