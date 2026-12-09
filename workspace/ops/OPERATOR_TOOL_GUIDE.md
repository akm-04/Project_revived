# Operator tool guide (installed 2026-11-28, lead-reviewed)

Owner item LQ-05 in `work/LEAD_QUEUE.md:20`. Practical guide for workers and the asset lane. It answers: what to type,
what each GUI page does, where the agent keeps its files, and which harness command to use. Every fact carries a source in the appendix. Anything I could not verify is
marked UNKNOWN.

Scope: the operator tool in the integration tree `work/backend_i11a`, plus the test harness in `test_harness/`.

## 1. Names: gxb-ops versus gxb-operator

- `gxb-ops` is a thin launcher, not a separate program. It sets `GXB_OPERATOR_ROOT` to its own folder unless already set,
  then execs the installed `gxb-operator` with the same arguments (A1).
- `gxb-ops.cmd` does the same on Windows with `gxb-operator.exe` (A2).
- The help text, the GUI banner and the audit log say `gxb-operator` (A3, A4).
- So when someone says "gxb-ops", read "gxb-operator"; the launcher only supplies the root folder.

Basic shape:

```sh
gxb-ops [--root DIR] <command> ...
```

`--root` may appear before or after the command. Without `--root`, `GXB_OPERATOR_ROOT` must be set; the launcher sets it
(A5). The root is one plain folder holding `agent.json`, logs, backups and sessions (A6).

## 2. CLI commands

Commands are dispatched in `run` (A7) and documented in one list shared by the CLI and the Terminal page (A3). Common
commands:

| Command | What it does |
|---|---|
| `help` | Print the command list (A3). |
| `agent` | Run the agent (the GUI and CLI HTTP server); usually a service, not typed by hand (A8). |
| `setup` | Set the root password of a new agent root; writes `root.passwd` (never read it) (A9). |
| `login` / `logout` | Log in, store the token in `cli.session`, or end the session (A9). |
| `reset-password` | Reset a forgotten password offline; every live session ends on its next request (A9). |
| `backend start [--closed]`, `restart [--closed]`, `stop`, `status` | Control the backend process; `--closed` skips the game listener (A10). |
| `backend -s <folder> [--reason <text>]` | Snapshot, stop, migrate/point `agent.json` at a release folder or source tree, start; a failed start returns to the previous folder (A10, A11). |
| `paths set <key> <abs path>` | Set one OTA build path in `agent.json` (A12). |
| `silent-patch -s <client tree> [--publish]` | Set `client_tree`, build the next silent code release with the lazy refresh, optionally publish it (A13). |
| `res -s <dir> [--lane recovered\|res\|apk]` | Point one OTA picture root at a folder; default lane `recovered` (A14). |
| `cmd <module.command> --reason <text> [--key <key>] [--revision <n>] [json]` | Run one module command; `--reason` is required (A15). `--revision` sends the envelope expected_revision (events end_now/cancel/extend refuse without it; read it from events.list); added i11a cfcc9662. |
| `read <module.read> [k=v ...]` | Run one module read (A15). |
| `ota build --lane <code\|assets\|catalog> --version <v> [--rollback] [--lazy-refresh] [--no-wait]` | Build a release offline; polls the operation unless `--no-wait` (A16). |
| `ota publish\|withdraw <version> --reason <text> [--key <key>]` | Run the maintenance action for a release (A17). |
| `backup snapshot\|list\|prune\|pin\|unpin\|delete\|path\|schedule\|keep\|restore\|recover` | Database snapshots (A18). |
| `op status <id>` | Show one long operation (A19). |
| `modules [--json]` | List the command/read registry the GUI builds its pages from (A20). |
| `log tail [-n N]` | Tail the agent tool log (A21). |
| `sdk-import <accounts.json>` | Import stand-in accounts (A22). |

### 2.1 The `-s` swaps (LQ-03)

| Swap | Command | What changes | Where to look |
|---|---|---|---|
| Backend | `backend -s <folder>` | `agent.json` backend binary/version after snapshot; release folder or source tree | A10, A11 |
| Pictures | `res -s <dir> --lane recovered\|res\|apk` | `ota_settings.recovered_res_path`, `res_path` or `apk_res_path` | A14 |
| Silent patch | `silent-patch -s <tree> [--publish]` | `agent.json client_tree`, then a code-lane lazy refresh build | A13 |
| Backup folder | `backup -s <dir>` | Same as `backup path <dir>`: validates and rescans the snapshot folder | A18 |

All stored folders must be absolute, exist, and contain no symlinks (A12, A23). `ota_root` and `media_path` are read when
the agent starts, so changing them needs an agent restart; the other OTA build paths are read again at the next build
(A12).

### 2.2 Paths set keys

`paths set` accepts exactly six keys: `client_tree`, `stock_baseline`, `stock_source`, `stock_catalog`, `ota_root`,
`media_path` (A12). An unknown key is refused, not stored. `client_tree` must contain `patches/` or `src/` (A12).

### 2.3 OTA build, in practice

`ota build` starts an operation and prints `operation_id`; the CLI then polls `/agent/v1/ops/<id>` until `DONE` or
`FAILED` (A16). `--no-wait` returns at once. `silent-patch` uses the same build path with the lazy refresh enabled
(A13, A16). Failed operations keep the step name and error, which the GUI shows in the log box (A16, A24).

## 3. GUI pages

The GUI is embedded in the agent and served at `/`; assets live under `/gui/` and are self-only (no CDN) (A25). Default
listen is `127.0.0.1:8090` (A6). Login uses the root password; first start sets it with `gxb-operator setup` (A26).

Left navigation groups (A27):

- Game: Dashboard, Events, Notices, Players, Mail, Rewards & Redeem, GM.
- Server: Server, OTA, Backups, Logs, Terminal, Settings.
- Tools: Advanced (raw generic command forms).

### 3.1 OTA page

Two lane cards: **Loud (assets)** and **Silent (code)** (A28).

- Each card shows active version, published time, staged build and staged size (A29).
- **Stage build** builds the version typed, or the lane's proposed next number; it stays BUILT until published, so
  clients are not affected (A29).
- **Publish staged** keeps the server running and logs every player out; players update on next login (A30).
- A lower number is a rollback. The page warns that installed clients do not step down by themselves: players must clear
  app data or reinstall. A checkbox ("I understand clients must clear app data") must be ticked before Stage is enabled
  (A31).
- A staged version not newer than the active one is shown as stale and publishing it is a rollback (A32).
- The page also shows release build settings (`res_path`, `apk_res_path`, `recovered_res_path`), release activity
  (staged builds, publish/withdraw actions, served and missed asset requests), and a "Check a release number" form (A33).
- Version rules: one shared numeric x.y.z line; another major.minor is refused; a used number is never reused except on
  a rollback of a SUPERSEDED or WITHDRAWN release (A34).

### 3.2 Backups page

- **Backup folder** card: type or browse, then Set folder. Setting it validates and rescans with no restart (A35).
- **Backups** overview: directory, keep count, snapshot count, damaged count, newest age (A36).
- **Schedule and retention**: automatic snapshot every 1d / 7d / 15d / 30d / off; keep 5 / 10 / 15 / 30 automatic
  snapshots. Lowering the keep count prunes now, after a warning; pinned, damaged and in-use snapshots stay (A37).
- **Snapshots** tables, automatic and manual. Columns: Restore, Select, Snapshot, Name, Time, Size, Backend, Migration,
  State, Keep, Delete (A38).
  - **Restore** is the radio column. Select one valid snapshot, then press **Restore selected snapshot**. It fetches a
    preview first, then confirms with a summary that says how many accounts the snapshot does not hold (A39).
  - **Select** is a checkbox for **Delete selected**, not for restore. It is disabled for pinned and damaged snapshots
    (A38, A40).
  - **Pin** names a snapshot and keeps it out of every prune; **Unpin** returns it to normal pruning (A41).
  - **Delete** removes one unpinned, undamaged snapshot; the agent refuses a pinned, damaged or in-use one (A42).
- **Back up now** takes a manual snapshot; a name is optional unless you tick Keep (pin) (A43).
- **Prune snapshots** deletes all but the newest kept automatic snapshots; a damaged or in-use snapshot stays (A44).

A restore stops the backend first, loses player connections, takes a safety snapshot, migrates an older snapshot
forward, then starts the backend (A39).

### 3.3 Logs page

Sources: Tool log, Backend log, Database log, Client journal (A45). Levels: any, info, warn, error (A45).

- **Tail**: choose source, level and limit; Run reads once, Start live polls, Stop stops (A46).
- **Search**: source, player (client journal only), from, to, level, limit (A47).
- **Timeline**: player, account uid, from, to, outcome, level, MID, limit, cursor; parses the request journal (A48).
- **Clear**: client journal rows through the backend, or the agent's dated backend log files. The tool log is the audit
  trail and is never cleared by the command (A49).

If a source is unavailable the page says why; it does not silently show an empty log (A46).

### 3.4 Mail page

- **Recipients** from the player picker, or one or more servers, or Global (A50).
- **Mail content**: optional sender (default GM), title, body (A51).
- **Attachments** from the shared resource picker (A52).
- **Expiry** in three forms: fixed time, days after opening, or as soon as opened (A53).
- **Send mail** sends `mail.send`; with several servers it sends one command per server and reports each result (A54).

### 3.5 Events page

- Scope is All servers (global) or one server (A55).
- **Schedule an event**: tick deployed definitions, choose a duration, then Schedule. Global scope means every current
  and future server (A56).
- **Change a single-server event**: pick an occurrence, then Extend, End now, or Make permanent. Extend needs a timed
  occurrence; End now applies to RUNNING or CLAIM_WINDOW; Make permanent makes it run until ended by hand (A57).
- Global groups have their own End now and Make permanent actions (A58).
- Occurrence edits send `expected_revision`, so a stale page cannot overwrite a newer change (A59).

### 3.6 Real-client screenshots: `asset_emulator_shot.py` (T0028, LQ-31)

The asset lane needs pictures of live activity tabs (what the client actually renders, including
lazy-loaded art). This command drives the emulator and the installed client so nobody does it by hand:

```sh
.toolchain/bin/python3 -B ops/asset_emulator_shot.py [--tab 1002 --tab 1021 ...] [--out DIR] [--no-update-wait] [--keep]
```

- Reuses `emulator-5554` when it is running and leaves it running. Otherwise it boots the `gxb30` AVD
  headless with the lead's SDK/AVD environment, waits for `sys.boot_completed`, and stops that
  emulator when the run ends unless `--keep`.
- Force-stops and starts `com.carolgames.gxb`, waits through extraction/OTA and the title screen
  (template match, not a sleep), taps the start area just above "Click the screen to start", taps
  Yes on the "Load game file" update dialog, and waits for the lobby. `--no-update-wait` taps No on
  that dialog instead.
- Uses the emulator's saved SDK login. If a login form is on screen it stops with `LOGIN_REQUIRED`
  and saves `login_required.png`; log in by hand on the emulator, then rerun. It never types,
  reads or logs a password.
- Opens Activity (lobby button), saves `activities.png`, then for each `--tab` id finds the row by
  matching the activity banner from the device res tree
  (`.../res/images/activities/<id>.png`; the copy in `ops/emulator_refs/` is a cache) against the
  scrolling left list, with tesseract on the title as fallback, taps it, waits for the page to be
  stable for 2 s with no "Loading" text, and saves `tab_<id>.png`.
- Detects a crash (process gone, new `/data/tombstones` file, Android "has stopped" text), saves
  `crash.png` plus `crash-<time>.json/.log`. The log is **only** the DEBUG, libc, AndroidRuntime and
  cocos2d-x tags, and every line containing xydSDK, password, pwd or token is dropped.

Output is `DIR/SHOTS.json` (release version from the title screen, screenshot paths, found or not,
per-tab loading and stability, timings, crash, login_required, error) plus the PNGs above. Default
DIR is `tmp/asset_shots/<timestamp>`. Exit codes: `0` every requested tab was photographed and
there was no crash; `1` timeout, crash, or a tab not found; `2` LOGIN_REQUIRED. A tab whose art
stayed at "Loading 0%" still gets its screenshot and is marked `loading_stuck: true`; that alone
does not fail the run.

Needs: the SDK/AVD under `tmp/android`, the installed client, `tesseract`, and root adb on the
emulator for the res icons and tombstones (a non-root device falls back to the cached refs and
skips the tombstone check). The test suite overrides `ASSET_SHOT_ADB` and `ASSET_SHOT_EMULATOR`;
operators do not need those.

Limits: one run per emulator at a time; the reference crops are cut at 2280x1080 and scale with
the captured width, so a very different display shape needs new crops; a client that keeps showing
the login-failed or unstable-network tip is retried six times and then reported with its
screenshot; the tool does not create or edit accounts and never touches the real phone.

## 4. The agent

### 4.1 What it is

`gxb-operator [--root DIR] agent` loads `<root>/agent.json`, creates the log/operation/backup folders, starts the backend
process it controls, and serves the GUI, CLI routes and the embedded GUI files (A8, A60). Default listen is
`127.0.0.1:8090`; the backend operator address defaults to `127.0.0.1:8091`. Both must be loopback (A6).

### 4.2 agent.json

`agent.json` is the agent root's configuration. Unknown fields are refused, so a typo never silently changes behaviour
(A61). Main fields:

| Field | Meaning |
|---|---|
| `listen` | Agent HTTP listen address (loopback only). |
| `ota_root` | OTA root the backend serves `/updates` and `/res` from. |
| `stock_baseline`, `stock_source`, `stock_catalog` | Stock client/catalogue inputs for builds. |
| `client_tree` | Client OTA tree the code lane builds from. |
| `origins`, `public_urls` | Client-facing origin and role URLs. |
| `backend` | `binary`, `env_file`, `operator_addr`, optional `migrations_dir`, ready timeout, stop grace. |
| `tool_log_days`, `database_log` | Log retention and the PostgreSQL log file the Logs page reads. |
| `backup_path`, `backup_keep`, `backup_every_hours` | Snapshot folder, automatic retention count, schedule. |
| `toolchain_path`, `app_repack_path`, `media_path` | Portable tools, APK build folder, notice picture folder. |

Edit it through the GUI/CLI or `paths set`, not by hand where a command exists (A12, A61).

### 4.3 Where logs and backups live

- Agent root contains `agent.json`, `root.passwd` and `cli.session`. Never read the last two (A6).
- Logs: `<root>/logs/`. The agent writes dated files `tool-<UTC date>.log` and `backend-<UTC date>.log`; the writer
  rolls at UTC midnight. Retention defaults to 30 days, never below 15 (A62).
- Operations: `<root>/ops/` (A6, A60).
- Backups: `agent.json backup_path`; if unset, `<root>/backups` is used only when that folder already exists. A fresh
  install has no snapshot folder until one is set (A63).
- Notice pictures: `GXB_NOTICE_MEDIA_ROOT` if set, else `agent.json media_path`, else `<root>/media` (A64).
- Harness layout: agent root `test_harness/runtime/agent`, operator password in
  `test_harness/runtime/state/operator_password`, agent listen `127.0.0.1:18960`, backend operator `127.0.0.1:18961`
  (A65). The harness starts it as `gxb-operator --root runtime/agent agent` (A66).

### 4.4 The tool log

The tool log is one JSON line per agent action, with level, operation, step, outcome and masked detail. Password/token/
secret/key-ish keys and DSN userinfo are masked before writing (A67). Read it through `log tail` or the Logs page. Do not
expect it to contain secrets, and do not add secrets to it.

## 5. Harness commands

Run with the bundled Python. Usage is `harness.py reset|upgrade|up|down|status|snapshot|logs` (A68).

| Command | What it does |
|---|---|
| `status` | One line per service, PostgreSQL state, backend commit/tree, LAN host (A69). |
| `logs <service> [-f]` | Last 50 lines of one service log; `-f` follows (A69, A70). |
| `up` | Starts PostgreSQL and the services, waits for `/health/live` (A68, A71). |
| `down` | Stops services by recorded pid after checking `/proc/<pid>/cmdline`, then PostgreSQL (A68). |
| `upgrade <tree>` | Stops, builds six binaries with `-tags postgres,river` into `bin.new`, swaps on success, starts the cluster, applies forward migrations to the existing database, runs the idempotent content steps, records commit/tree. Keeps rows, accounts, `runtime/ota_root`, `runtime/agent` (A71). |
| `reset <tree>` | Same build/swap, but drops and recreates `gxb_playtest` and clears SDK accounts. Still keeps `ota_root` and `agent` (A71). |
| `snapshot [reason]` | Unpinned pre-redeploy snapshot through the running agent; does nothing when the agent is not running (A72). |

Deploy: `bash ops/harness_deploy.sh [commit]` defaults to the registry integration tree. It snapshots, archives logs,
stops, copies the commit, runs `harness.py upgrade` and `up` (A73). A wipe needs **both** `--wipe` and
`HARNESS_DEPLOY_WIPE=1`; either alone keeps the database (A73). `ops/seal_passmap.sh` runs the deploy after a seal
(A74).

Ports and runtime paths are in the harness README; PostgreSQL uses a unix socket under `$PLAYTEST_HOME/pg` on 18957
(A75).

## 6. Everyday recipes

- Start the GUI: run the agent with its root, open `http://127.0.0.1:8090/`, log in with the root password (A6, A25,
  A26).
- Asset test publish: use only `ops/asset_test_publish.py <task-id>` (or `--restore` / `--status`) when the lead has
  released it, never a hand-built OTA command (A76; see the playbook and ops/PUBLISHING_GUIDE.md).
- Change which pictures are served: `res -s <dir> --lane recovered` (asset lane), then stage/publish a code release
  through OTA (A14, A28).
- Recover a broken update: Backups page, select the snapshot radio, Restore selected snapshot, read the preview and
  account-loss count, confirm (A39).
- Find why a client request failed: Logs page, Client journal, then Timeline for the player/MID/time (A45, A48).

## 7. UNKNOWN

- The exact production install path for `gxb-operator` and `gxb-ops` (which folder the launchers are copied to). The
  launcher assumes `gxb-operator` sits beside it (A1).
- Whether a Windows install ships `gxb-ops.cmd` beside `gxb-operator.exe` in every deployment; the launcher expects it
  (A2).
- The GUI's behaviour on a reverse proxy or a non-loopback bind. Validation refuses a non-loopback `listen`, so this is
  not a supported setup (A6).
- Whether the Logs page's Database source is present without `agent.json database_log`; the code treats an empty value
  as ABSENT (A61).

## Appendix: sources

Paths are relative to the workspace root. Line numbers are from the files read on 2026-11-28.

- A1 `work/backend_i11a/cmd/gxb-operator/gxb-ops:1-11`
- A2 `work/backend_i11a/cmd/gxb-operator/gxb-ops.cmd:1-6`
- A3 `work/backend_i11a/internal/application/operatoragent/cli.go:9,28-62,73-80`
- A4 `work/backend_i11a/cmd/gxb-operator/main.go:15`
- A5 `work/backend_i11a/cmd/gxb-operator/main.go:73-114`
- A6 `work/backend_i11a/internal/application/operatoragent/config.go:20-28,163-198,349-362`
- A7 `work/backend_i11a/cmd/gxb-operator/main.go:33-43`
- A8 `work/backend_i11a/cmd/gxb-operator/agent.go:23-176`
- A9 `work/backend_i11a/cmd/gxb-operator/commands.go:56-144`
- A10 `work/backend_i11a/cmd/gxb-operator/commands.go:146-204`
- A11 `work/backend_i11a/cmd/gxb-operator/paths_commands.go:34-61`
- A12 `work/backend_i11a/internal/application/operatoragent/paths.go:21-48,52-84,104-139`
- A13 `work/backend_i11a/cmd/gxb-operator/paths_commands.go:83-132`
- A14 `work/backend_i11a/cmd/gxb-operator/paths_commands.go:159-221`
- A15 `work/backend_i11a/cmd/gxb-operator/commands.go:206-242,494-519`
- A16 `work/backend_i11a/cmd/gxb-operator/commands.go:568-655`
- A17 `work/backend_i11a/cmd/gxb-operator/commands.go:521-564`
- A18 `work/backend_i11a/cmd/gxb-operator/commands.go:244-492`
- A19 `work/backend_i11a/cmd/gxb-operator/commands.go:657-670`
- A20 `work/backend_i11a/cmd/gxb-operator/commands.go:672-731`
- A21 `work/backend_i11a/cmd/gxb-operator/commands.go:733-751`
- A22 `work/backend_i11a/cmd/gxb-operator/main.go:38-39`
- A23 `work/backend_i11a/internal/application/operatoragent/paths.go:104-139`
- A24 `work/backend_i11a/internal/adapters/agentapi/guiassets/pages/ota.js:681-694`
- A25 `work/backend_i11a/internal/adapters/agentapi/gui.go:24-29,46-91`
- A26 `work/backend_i11a/internal/adapters/agentapi/guiassets/index.html:18-33`
- A27 `work/backend_i11a/internal/adapters/agentapi/guiassets/shell.js:21-35`
- A28 `work/backend_i11a/internal/adapters/agentapi/guiassets/pages/ota.js:19-22`
- A29 `work/backend_i11a/internal/adapters/agentapi/guiassets/pages/ota.js:63-149,572-631`
- A30 `work/backend_i11a/internal/adapters/agentapi/guiassets/pages/ota.js:17,142-145,645-679`
- A31 `work/backend_i11a/internal/adapters/agentapi/guiassets/pages/ota.js:15-16,116-130,183-199`
- A32 `work/backend_i11a/internal/adapters/agentapi/guiassets/pages/ota.js:869-873`
- A33 `work/backend_i11a/internal/adapters/agentapi/guiassets/pages/ota.js:371-479,696-746`
- A34 `work/backend_i11a/internal/adapters/agentapi/guiassets/pages/ota.js:748-767,803-853`
- A35 `work/backend_i11a/internal/adapters/agentapi/guiassets/pages/backups.js:358-394`
- A36 `work/backend_i11a/internal/adapters/agentapi/guiassets/pages/backups.js:396-446`
- A37 `work/backend_i11a/internal/adapters/agentapi/guiassets/pages/backups.js:448-506,238-278`
- A38 `work/backend_i11a/internal/adapters/agentapi/guiassets/pages/backups.js:8-24,610-660`
- A39 `work/backend_i11a/internal/adapters/agentapi/guiassets/pages/backups.js:144-169,773-794`
- A40 `work/backend_i11a/internal/adapters/agentapi/guiassets/pages/backups.js:50-64,634-642`
- A41 `work/backend_i11a/internal/adapters/agentapi/guiassets/pages/backups.js:662-695`
- A42 `work/backend_i11a/internal/adapters/agentapi/guiassets/pages/backups.js:697-711`
- A43 `work/backend_i11a/internal/adapters/agentapi/guiassets/pages/backups.js:119-142,576-603`
- A44 `work/backend_i11a/internal/adapters/agentapi/guiassets/pages/backups.js:171-190`
- A45 `work/backend_i11a/internal/adapters/agentapi/guiassets/pages/logs.js:10-22`
- A46 `work/backend_i11a/internal/adapters/agentapi/guiassets/pages/logs.js:34-42,67-147,381-399`
- A47 `work/backend_i11a/internal/adapters/agentapi/guiassets/pages/logs.js:149-177,401-426`
- A48 `work/backend_i11a/internal/adapters/agentapi/guiassets/pages/logs.js:179-209,428-462,639-658`
- A49 `work/backend_i11a/internal/adapters/agentapi/guiassets/pages/logs.js:211-267,464-493`
- A50 `work/backend_i11a/internal/adapters/agentapi/guiassets/pages/mail.js:35-50,287-315`
- A51 `work/backend_i11a/internal/adapters/agentapi/guiassets/pages/mail.js:52-58`
- A52 `work/backend_i11a/internal/adapters/agentapi/guiassets/pages/mail.js:60-64,150-158`
- A53 `work/backend_i11a/internal/adapters/agentapi/guiassets/pages/mail.js:66-86,170-186`
- A54 `work/backend_i11a/internal/adapters/agentapi/guiassets/pages/mail.js:88-92,214-285`
- A55 `work/backend_i11a/internal/adapters/agentapi/guiassets/pages/events.js:18-20,87-107`
- A56 `work/backend_i11a/internal/adapters/agentapi/guiassets/pages/events.js:50-61,451-522`
- A57 `work/backend_i11a/internal/adapters/agentapi/guiassets/pages/events.js:63-73,538-598`
- A58 `work/backend_i11a/internal/adapters/agentapi/guiassets/pages/events.js:620-658`
- A59 `work/backend_i11a/internal/adapters/agentapi/guiassets/pages/events.js:601-610`
- A60 `work/backend_i11a/internal/application/operatoragent/config.go:24-26` and `agent.go:31-45`
- A61 `work/backend_i11a/internal/application/operatoragent/config.go:163-198,279-295`
- A62 `work/backend_i11a/internal/application/operatoragent/logfiles.go:27-28,40-49` and `agent.go:31-45`
- A63 `work/backend_i11a/internal/application/operatoragent/config.go:184-212`
- A64 `work/backend_i11a/internal/application/operatormedia/media.go:85-92`
- A65 `test_harness/harness.py:61-63` and `test_harness/README.md:107-116`
- A66 `test_harness/README.md:107-116`
- A67 `work/backend_i11a/internal/application/operatoragent/toollog.go:11-56,71-113`
- A68 `test_harness/harness.py:849-875`
- A69 `test_harness/harness.py:794-835`
- A70 `test_harness/README.md:70-97`
- A71 `test_harness/README.md:84-97`
- A72 `test_harness/harness.py:836-846`
- A73 `ops/harness_deploy.sh:1-8,70-93`
- A74 `test_harness/README.md:7-10,26`
- A75 `test_harness/README.md:44-68`
- A76 `ops/asset_test_publish.py:1-8,239-320`
