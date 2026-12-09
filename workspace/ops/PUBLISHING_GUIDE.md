# Publishing guide (worker-facing; I11A Safety-S5)

Who may put files in front of a real client, and how. Written 2026-12-07 by the lead from
ops/asset_test_publish.py, ops/OPERATOR_TOOL_GUIDE.md and work/asset_experimental/START_HERE.md.
The operator manual is ops/OPERATOR_TOOL_GUIDE.md; this page only covers what a worker may publish.

## 1. The one command a worker may run

`.toolchain/bin/python3 -B ops/asset_test_publish.py <task-id>`, and `--restore` / `--status`, and only after the
lead has released the task to you (RULINGS 2026-11-23). Never build or publish an OTA release by hand, never log in
to gxb-operator, never change Settings paths.

What it does:
1. Stages the accepted tree (inputs/Recovered_assets/Recovered/res) with your task's res/ laid on top, as hardlinks
   under tmp/asset/test_res/<task>/res; every overridden path is printed. Paths listed in your task's REMOVE.txt are
   dropped from the stage only (refused when outside res/web, not staged, or also in your task tree).
2. Points recovered_res_path at that stage, builds a silent code release with the lazy refresh and publishes it.
   Publishing logs every player out (forced relog); the next login delivers the update.
3. `--event <activity_id> [--event ...] [--days 1|3|7]` also deploys an empty DISPLAY definition and schedules it
   globally, so the activity window opens. It refuses ids outside the client activity list, 1026, 1008, 1071,
   duplicates and ids with a live event it did not start. LIVE.json records what it started.
4. `--restore` ends exactly the events it started, points the setting back at the accepted tree and deletes the stage.
   `--status` prints the live tree, its file count and the recorded events, without a login.

## 2. Files that need a catalogue row

- A file the official version.json lists reaches the client only at its catalogue md5; changed bytes (a converted csb)
  are requested at their new md5 because the release ships src_32/src_64/version.json with your md5/size.
- A file the official catalogue does NOT list needs a row in res/_extra_catalogue.csv (header `path,md5,size`, path
  `res/web/...`, md5/size of the bytes in the tree). A row for a catalogued path, or a wrong md5/size, fails the
  build closed.
- Only lazy-listed paths reach the phone through a code release; anything else needs a loud asset release, which the
  lead decides.

## 3. Silent patches (client Lua)

- When the client must behave differently, that is a Lua patch under client/ota/patches/<name>/ (patch.json +
  overlay.lua) in the backend tree. Patches are backend code: write them on your own leaf branch, never on i11a; the
  lead reviews, merges and ships them in a code release (`ota build --lane code ... --lazy-refresh`, then publish).
- A code build without the lazy refresh leaves /res answering 404; the lead always passes it.

## 4. Never

- Never run gxb-operator, `ota build`, `ota publish`, `silent-patch -s`, `res -s` or `backend -s` yourself.
- Never read, list or touch test_harness/ (psk/, preserve/, runtime/, user_report/, player.json), the operator password
  file or any session file.
- Never write under inputs/ or execute anything there; never commit in inputs/Recovered_assets.
- Never schedule --event for an activity whose panel is not ready (an empty DISPLAY detail can crash the lobby; 1109 did
  on 2026-11-28), and never 1203 until it has a panel.
- Never leave a test published when you stop without saying so in REPORT.md; the lead or owner decides when to
  `--restore`.
- Phone tests are the owner's: end REPORT.md with `Waiting for: owner phone check of <windows>` and stop.

## 5. After a publish

- Check the output: the release number, the `remove:` count equals the REMOVE.txt line count, no build refusal.
- Write the release number and the overridden-path count in REPORT.md.
- Emulator proof (ops/asset_emulator_shot.py) only when the workshop cannot answer; see ops/OPERATOR_TOOL_GUIDE.md 3.6.
