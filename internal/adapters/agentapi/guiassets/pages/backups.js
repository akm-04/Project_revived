"use strict";

import { confirmAction } from "../components/confirm_action.js";
import { mountExpandableList, openListPopup } from "../components/expandable_list.js";
import { formatTime, formatTimeText, pageHeader, setStatus } from "../components/format.js";
import { actionButton, createModal, errorParagraph } from "../components/modal.js";
import { openPathPicker } from "../components/path_picker.js";
import { openPlayerPicker } from "../components/player_picker.js";
import { collapsibleSection } from "../components/section.js";
import { describeReply, request } from "../transport.js";

const operationPollMilliseconds = 1000;
const listPageSize = 50;
const noBackupFolderMessage = "No backup folder set. Choose a folder to enable snapshots.";

// renderPage is the Backups screen (G44): one summary card, the schedule and
// retention section, and the collapsed automatic snapshot list. Manual
// snapshots live in the shared list popup, pinned first then newest first.
export function renderPage(container, context) {
  container.replaceChildren();
  container.append(pageHeader(context.page.label));

  const pageIdentifier = context.page.id;
  let loadedBackups = [];
  let loadedKeepPrune = {};
  let loadedSettings = null;
  let currentKeep = null;
  let currentSchedule = "1d";
  let backendMigration = null;

  const summary = buildSummaryCard();
  const settingsSection = collapsibleSection("Schedule and retention", {
    id: "backup-schedule",
    page: pageIdentifier,
  });
  const settings = buildSettingsCard();
  settingsSection.body.append(settings.element);
  const automaticSection = collapsibleSection("Automatic snapshots", {
    id: "backup-automatic",
    page: pageIdentifier,
  });
  const automaticList = mountExpandableList(automaticSection.body, {
    selection: "single",
    search: false,
    emptyText: "No automatic snapshots yet.",
    load: ({ after }) => pagedRows(automaticSnapshots(), after),
    summary: snapshotSummary,
    detail: snapshotDetail,
    actions: [
      { label: "Restore", tone: "primary", selection: "single", selectable: notDamaged, run: restoreSnapshots },
      { label: "Restore one player", tone: "secondary", selection: "single", selectable: notDamaged, run: restorePlayerSnapshots },
    ],
  });
  container.append(summary.card, settingsSection.element, automaticSection.element);

  const snapshotBox = { card: summary.card, status: summary.snapshotStatus, result: summary.snapshotResult };

  async function loadList() {
    setStatus(summary.status, "", "");
    const reply = await request("/agent/v1/backup/list");
    if (reply.unauthorized) {
      return;
    }
    if (!reply.ok) {
      loadedBackups = [];
      fillSummary(summary, null, []);
      await automaticList.reload();
      setStatus(summary.status, describeReply(reply), "error");
      return;
    }
    const body = reply.body && typeof reply.body === "object" ? reply.body : {};
    const backups = Array.isArray(body.backups) ? body.backups : [];
    loadedBackups = backups;
    loadedKeepPrune = body.keep_prune && typeof body.keep_prune === "object" ? body.keep_prune : {};
    backendMigration =
      typeof body.backend_migration === "number" && Number.isFinite(body.backend_migration)
        ? body.backend_migration
        : null;
    currentKeep = typeof body.keep === "number" ? body.keep : null;
    currentSchedule = typeof body.schedule === "string" && body.schedule !== "" ? body.schedule : "1d";
    loadedSettings = { schedule: currentSchedule, keep: currentKeep };
    fillSummary(summary, body, backups);
    fillSettings(settings, loadedSettings);
    await automaticList.reload();
    setStatus(summary.status, "Loaded " + backups.length + " snapshot" + (backups.length === 1 ? "." : "s."), "success");
  }

  function chosenSchedule() {
    const checked = settings.schedule.querySelector("input[type=radio]:checked");
    return checked === null ? currentSchedule : checked.value;
  }

  function chosenKeep() {
    const checked = settings.keep.querySelector("input[type=radio]:checked");
    return checked === null ? currentKeep : Number(checked.value);
  }

  function refillSettings() {
    if (loadedSettings !== null) {
      fillSettings(settings, loadedSettings);
    }
  }

  function storedSettingsText() {
    return "scheduled snapshots " + scheduleLabel(currentSchedule) +
      ", keeping the newest " + presentNumber(currentKeep, "not recorded") + " automatic snapshots";
  }

  async function refuseSave(reply) {
    const reason = describeReply(reply);
    await loadList();
    setStatus(settings.status, reason, "error");
  }

  async function applySettings() {
    const schedule = chosenSchedule();
    const keep = chosenKeep();
    const scheduleChanged = schedule !== currentSchedule;
    const keepChanged = currentKeep !== null && keep !== currentKeep;
    settings.apply.disabled = true;
    try {
      if (keepChanged && keep < currentKeep) {
        const count = presentNumber(loadedKeepPrune[String(keep)], 0);
        const snapshots = count === 1 ? "snapshot" : "snapshots";
        const confirmation = await confirmAction({
          title: "Lower automatic retention",
          summary:
            "Keep the newest " + keep + " automatic snapshots. " +
            count + " automatic " + snapshots + " beyond that limit will be deleted now; " +
            "pinned, damaged and in-use snapshots stay. This cannot be undone.",
          confirmLabel: "Lower and prune",
        });
        if (confirmation === null) {
          refillSettings();
          return;
        }
      }
      if (!scheduleChanged && !keepChanged) {
        setStatus(settings.status, "No change; the stored settings are still " + storedSettingsText() + ".", "success");
        return;
      }
      let pruned = 0;
      if (scheduleChanged) {
        const reply = await request("/agent/v1/backup/schedule", { method: "POST", body: { schedule } });
        if (reply.unauthorized) {
          return;
        }
        if (!reply.ok) {
          await refuseSave(reply);
          return;
        }
      }
      if (keepChanged) {
        const reply = await request("/agent/v1/backup/keep", { method: "POST", body: { keep } });
        if (reply.unauthorized) {
          return;
        }
        if (!reply.ok) {
          await refuseSave(reply);
          return;
        }
        pruned = reply.body && Array.isArray(reply.body.removed) ? reply.body.removed.length : 0;
      }
      await loadList();
      setStatus(
        settings.status,
        "Saved: " + storedSettingsText() + (pruned > 0 ? "; " + pruned + " pruned." : "."),
        "success",
      );
    } finally {
      settings.apply.disabled = false;
    }
  }

  async function takeSnapshot() {
    const name = summary.snapshotName.value.trim();
    const pin = summary.snapshotPin.checked;
    if (pin && name === "") {
      setStatus(summary.snapshotStatus, "A name is required to keep (pin) a snapshot.", "error");
      return;
    }
    const confirmation = await confirmAction({
      title: "Snapshot now",
      summary: "Take a database snapshot of the running backend now.",
      confirmLabel: "Snapshot",
    });
    if (confirmation === null) {
      return;
    }
    const reply = await request("/agent/v1/backup/snapshot", {
      method: "POST",
      body: { kind: "manual", name, pin, reason: confirmation.reason },
    });
    await showOperation(snapshotBox, reply, confirmation);
    if (reply.ok) {
      await loadList();
    }
  }

  async function openManualSnapshots() {
    await openListPopup({
      title: "Manual snapshots",
      modalId: "backup-manual-list",
      search: "Search manual snapshots",
      selection: "single",
      emptyText: "No manual snapshots yet.",
      load: ({ search, after }) => pagedRows(manualSnapshots(search), after),
      summary: snapshotSummary,
      detail: snapshotDetail,
      actions: [
        { label: "Restore", tone: "primary", selection: "single", selectable: notDamaged, run: restoreSnapshots },
        { label: "Restore one player", tone: "secondary", selection: "single", selectable: notDamaged, run: restorePlayerSnapshots },
        { label: "Prune", tone: "danger", selection: "multiple", selectable: prunable, run: pruneSnapshots },
        { label: "Pin / Unpin", tone: "secondary", selection: "single", selectable: notDamaged, run: pinSnapshots },
      ],
    });
    await loadList();
  }

  async function restoreSnapshots(chosen) {
    const entry = chosen[0];
    if (entry === undefined) {
      return;
    }
    const name = snapshotLabel(entry);
    const previewReply = await request("/agent/v1/backup/restore-preview?name=" + encodeURIComponent(entry.id));
    const confirmation = await confirmAction({
      title: "Restore snapshot",
      summary: restoreSummary(entry, name, backendMigration, previewReply.ok ? previewReply.body : null),
      confirmLabel: "Restore snapshot",
    });
    if (confirmation === null) {
      return;
    }
    const reply = await request("/agent/v1/backup/restore", {
      method: "POST",
      body: { id: entry.id, reason: confirmation.reason, stream: true },
    });
    if (!reply.ok) {
      throw new Error(describeReply(reply));
    }
    await waitForOperation(reply.body);
    await loadList();
  }

  async function restorePlayerSnapshots(chosen) {
    const entry = chosen[0];
    if (entry === undefined) {
      return;
    }
    const players = await openPlayerPicker({ title: "Restore one player", single: true });
    if (players === null || players.length !== 1) {
      return;
    }
    const player = players[0];
    const confirmation = await confirmAction({
      title: "Restore one player",
      summary: restorePlayerSummary(entry, player),
      confirmLabel: "Restore player",
    });
    if (confirmation === null) {
      return;
    }
    const reply = await request("/agent/v1/backup/restore-player", {
      method: "POST",
      body: { id: entry.id, player_id: player.player_id, reason: confirmation.reason, stream: true },
    });
    if (!reply.ok) {
      throw new Error(describeReply(reply));
    }
    await waitForOperation(reply.body);
    await loadList();
  }

  async function pruneSnapshots(chosen) {
    if (chosen.length === 0) {
      return;
    }
    const labels = chosen.map(snapshotLabel);
    const many = chosen.length > 1;
    const confirmation = await confirmAction({
      title: many ? "Prune snapshots" : "Prune snapshot",
      summary:
        "Delete " + chosen.length + " " + (many ? "snapshots" : "snapshot") + ": " +
        labels.join("; ") + ". This removes each dump and its manifest; it cannot be undone.",
      confirmLabel: many ? "Prune selected" : "Prune snapshot",
    });
    if (confirmation === null) {
      return;
    }
    const reply = await request("/agent/v1/backup/delete", {
      method: "POST",
      body: { ids: chosen.map((entry) => entry.id), reason: confirmation.reason },
    });
    if (!reply.ok) {
      throw new Error(deleteFailureText(reply));
    }
    await loadList();
  }

  async function pinSnapshots(chosen) {
    const entry = chosen[0];
    if (entry === undefined) {
      return;
    }
    if (entry.pinned === true) {
      const confirmation = await confirmAction({
        title: "Unpin snapshot",
        summary: "Unpin \"" + snapshotLabel(entry) + "\". It returns to normal pruning and automatic steps.",
        confirmLabel: "Unpin",
      });
      if (confirmation === null) {
        return;
      }
      const reply = await request("/agent/v1/backup/unpin", { method: "POST", body: { id: entry.id } });
      if (!reply.ok) {
        throw new Error(describeReply(reply));
      }
      await loadList();
      return;
    }
    const name = await askSnapshotName(entry);
    if (name === null) {
      return;
    }
    const reply = await request("/agent/v1/backup/pin", { method: "POST", body: { id: entry.id, name } });
    if (!reply.ok) {
      throw new Error(describeReply(reply));
    }
    await loadList();
  }

  function automaticSnapshots() {
    return loadedBackups.filter((entry) => entry && entry.kind !== "manual").sort(newestOrder);
  }

  function manualSnapshots(searchText) {
    const needle = typeof searchText === "string" ? searchText.trim().toLowerCase() : "";
    return loadedBackups
      .filter((entry) => entry && entry.kind === "manual")
      .filter((entry) => needle === "" || snapshotSearchText(entry).includes(needle))
      .sort(manualOrder);
  }

  summary.snapshotButton.addEventListener("click", () => void takeSnapshot());
  summary.manualButton.addEventListener("click", () => void openManualSnapshots());
  settings.apply.addEventListener("click", () => void applySettings());
  summary.browse.addEventListener("click", async () => {
    const chosen = await openPathPicker({
      title: "Backup folder",
      start: summary.input.value.trim(),
      mode: "folder",
    });
    if (chosen !== null) {
      summary.input.value = chosen;
    }
  });
  summary.save.addEventListener("click", async () => {
    const path = summary.input.value.trim();
    if (path === "") {
      setStatus(summary.folderStatus, "Choose a backup folder first.", "error");
      return;
    }
    const reply = await request("/agent/v1/backup/path", { method: "POST", body: { path } });
    if (reply.unauthorized) {
      return;
    }
    if (!reply.ok) {
      setStatus(summary.folderStatus, describeReply(reply), "error");
      return;
    }
    setStatus(summary.folderStatus, "Backup folder set. Snapshots in it are listed.", "success");
    await loadList();
  });

  void loadList();
}

function buildSummaryCard() {
  const card = document.createElement("div");
  card.className = "card card-body";
  card.id = "backup-summary";
  const heading = document.createElement("h2");
  heading.className = "card-title";
  heading.textContent = "Backups";
  const hint = document.createElement("p");
  hint.className = "hint";
  hint.textContent = "Database snapshots owned by the operator agent; they stay readable while the backend is down.";

  const group = document.createElement("div");
  group.className = "input-group mb-2";
  const input = document.createElement("input");
  input.type = "text";
  input.className = "form-control";
  input.id = "backup-path";
  input.autocomplete = "off";
  input.spellcheck = false;
  input.setAttribute("aria-label", "Backup folder");
  input.placeholder = "absolute folder, for example /srv/gxb/backups";
  const browse = actionButton("Browse...", false, "backup-path-browse");
  const save = actionButton("Set folder", true, "backup-path-save");
  group.append(input, browse, save);
  const folderStatus = document.createElement("p");
  folderStatus.className = "status mt-2";
  folderStatus.id = "backup-path-status";
  folderStatus.setAttribute("role", "status");

  const rows = document.createElement("dl");
  rows.className = "row";
  const directory = overviewRow(rows, "Snapshot directory", "backup-directory");
  const keep = overviewRow(rows, "Keep", "backup-keep");
  const count = overviewRow(rows, "Snapshots", "backup-count");
  const damaged = overviewRow(rows, "Damaged", "backup-damaged");
  const newest = overviewRow(rows, "Newest", "backup-newest-age");

  const manualRow = document.createElement("div");
  manualRow.className = "action-row";
  const manualButton = actionButton("Manual snapshots (0)", true, "backup-manual-open");
  manualRow.append(manualButton);

  const create = document.createElement("div");
  create.className = "backup-create";
  const nameLabel = document.createElement("label");
  nameLabel.className = "form-label";
  nameLabel.htmlFor = "backup-snapshot-name";
  nameLabel.textContent = "Name (optional, 1-80 characters; required to keep)";
  const snapshotName = document.createElement("input");
  snapshotName.type = "text";
  snapshotName.className = "form-control";
  snapshotName.id = "backup-snapshot-name";
  snapshotName.maxLength = 80;
  snapshotName.autocomplete = "off";
  const keepLabel = document.createElement("label");
  keepLabel.className = "form-check";
  const snapshotPin = document.createElement("input");
  snapshotPin.type = "checkbox";
  snapshotPin.className = "form-check-input";
  snapshotPin.id = "backup-snapshot-pin";
  const keepText = document.createElement("span");
  keepText.className = "form-check-label";
  keepText.textContent = "Keep (pin): never pruned";
  keepLabel.append(snapshotPin, keepText);
  const capNote = document.createElement("p");
  capNote.className = "hint mb-2";
  capNote.id = "backup-cap-note";
  const snapshotButton = actionButton("Back up now", true, "backup-snapshot-now");
  const snapshotStatus = document.createElement("p");
  snapshotStatus.className = "status mt-2";
  snapshotStatus.setAttribute("role", "status");
  const snapshotResult = document.createElement("pre");
  snapshotResult.className = "component-output";
  create.append(nameLabel, snapshotName, keepLabel, capNote, snapshotButton, snapshotStatus, snapshotResult);

  const status = document.createElement("p");
  status.className = "status mt-2";
  status.id = "backup-summary-status";
  status.setAttribute("role", "status");

  card.append(heading, hint, group, folderStatus, rows, manualRow, create, status);
  return {
    card,
    input,
    browse,
    save,
    folderStatus,
    directory,
    keep,
    count,
    damaged,
    newest,
    manualButton,
    capNote,
    snapshotName,
    snapshotPin,
    snapshotButton,
    snapshotStatus,
    snapshotResult,
    status,
  };
}

function buildSettingsCard() {
  const element = document.createElement("div");
  element.className = "backup-settings";
  const hint = document.createElement("p");
  hint.className = "hint";
  hint.textContent =
    "The scheduled automatic snapshot runs while the backend is up. The automatic pool keeps the newest limit; pinned snapshots are never pruned.";
  const schedule = buildRadioGroup("backup-schedule", "Automatic snapshot every", [
    ["1d", "1 day"],
    ["7d", "7 days"],
    ["15d", "15 days"],
    ["30d", "30 days"],
    ["off", "Off"],
  ]);
  const keep = buildRadioGroup("backup-keep", "Keep automatic snapshots", [
    ["5", "5"],
    ["10", "10"],
    ["15", "15"],
    ["30", "30"],
  ]);
  const stored = document.createElement("p");
  stored.className = "hint mb-2";
  stored.id = "backup-settings-stored";
  const apply = actionButton("Apply", true);
  apply.id = "backup-settings-apply";
  const status = document.createElement("p");
  status.className = "status mt-2";
  status.id = "backup-settings-status";
  status.setAttribute("role", "status");
  element.append(hint, schedule.group, keep.group, stored, apply, status);
  return { element, schedule: schedule.group, keep: keep.group, stored, apply, status };
}

function buildRadioGroup(name, legendText, options) {
  const group = document.createElement("fieldset");
  group.className = "form-fieldset mb-2";
  const legend = document.createElement("legend");
  legend.className = "form-label";
  legend.textContent = legendText;
  group.append(legend);
  for (const [value, label] of options) {
    const wrapper = document.createElement("label");
    wrapper.className = "form-check form-check-inline";
    const input = document.createElement("input");
    input.type = "radio";
    input.className = "form-check-input";
    input.name = name;
    input.value = value;
    const text = document.createElement("span");
    text.className = "form-check-label";
    text.textContent = label;
    wrapper.append(input, text);
    group.append(wrapper);
  }
  return { group };
}

function pagedRows(rows, after) {
  const parsed = typeof after === "string" && after !== "" ? Number(after) : 0;
  const start = Number.isInteger(parsed) && parsed >= 0 ? parsed : 0;
  const page = rows.slice(start, start + listPageSize);
  const next = start + listPageSize < rows.length ? String(start + listPageSize) : "";
  return { rows: page, next };
}

function snapshotSummary(entry) {
  const badges = [];
  if (entry.pinned === true) {
    badges.push({ text: "Pinned", tone: "blue" });
  }
  if (entry.damaged === true) {
    badges.push({ text: "Damaged", tone: "red" });
  }
  return {
    title: snapshotTitle(entry),
    subtitle:
      presentText(entry.id, "no id") + " · " + formatSize(entry.size) + " · backend " +
      versionText(entry.backend_version) + " · migration " + migrationText(entry.migration),
    badges,
  };
}

function snapshotDetail(entry) {
  const list = document.createElement("dl");
  list.className = "row mb-0";
  detailRow(list, "Snapshot id", presentText(entry.id, "not recorded"));
  detailRow(list, "Created", formatTime(entry.created_at));
  detailRow(list, "Size", formatSize(entry.size));
  detailRow(list, "Backend version", versionText(entry.backend_version));
  detailRow(list, "Migration", migrationText(entry.migration));
  detailRow(list, "Digest state", digestState(entry));
  detailRow(list, "Created by", presentText(entry.operator, "not recorded"));
  detailRow(list, "Reason", presentText(entry.reason, "not recorded"));
  detailRow(list, "Database", presentText(entry.database, "not recorded"));
  return list;
}

function detailRow(list, label, value) {
  const term = document.createElement("dt");
  term.className = "col-5";
  term.textContent = label;
  const detail = document.createElement("dd");
  detail.className = "col-7";
  if (value instanceof Node) {
    detail.append(value);
  } else {
    detail.textContent = value;
  }
  list.append(term, detail);
}

function digestState(entry) {
  if (entry.damaged === true) {
    return "Does not match its manifest: " + presentText(entry.damaged_reason, "damaged");
  }
  return "Matches its manifest";
}

function overviewRow(list, label, valueID) {
  const term = document.createElement("dt");
  term.className = "col-5";
  term.textContent = label;
  const value = document.createElement("dd");
  value.className = "col-7";
  value.id = valueID;
  value.textContent = "not recorded";
  list.append(term, value);
  return value;
}

function fillSummary(summary, body, backups) {
  const manualCount = backups.filter((entry) => entry && entry.kind === "manual").length;
  summary.manualButton.textContent = "Manual snapshots (" + manualCount + ")";
  if (body === null) {
    summary.directory.textContent = "not recorded";
    summary.keep.textContent = "not recorded";
    summary.count.textContent = "not recorded";
    summary.damaged.textContent = "not recorded";
    summary.newest.textContent = "not recorded";
    summary.snapshotButton.disabled = true;
    return;
  }
  const hasFolder = typeof body.directory === "string" && body.directory !== "";
  summary.input.value = hasFolder ? body.directory : "";
  summary.snapshotButton.disabled = !hasFolder;
  if (hasFolder) {
    if (summary.folderStatus.textContent === noBackupFolderMessage) {
      summary.folderStatus.textContent = "";
      summary.folderStatus.classList.remove("text-danger");
    }
  } else {
    setStatus(summary.folderStatus, noBackupFolderMessage, "error");
  }
  const damaged = backups.filter((backup) => backup && backup.damaged === true).length;
  summary.directory.textContent = presentText(body.directory, "No backup folder set");
  summary.keep.textContent = presentNumber(body.keep, "not recorded");
  const capText = presentNumber(body.max, "");
  summary.capNote.textContent =
    capText === ""
      ? "At the snapshot cap the oldest unpinned one is deleted to make room."
      : "At " + capText + " snapshots the oldest unpinned one is deleted to make room.";
  summary.count.textContent = String(backups.length);
  summary.damaged.textContent = String(damaged);
  summary.newest.textContent = backups.length === 0 ? "No snapshots yet" : formatAge(body.newest_age_seconds);
}

function fillSettings(settings, body) {
  selectRadio(settings.schedule, presentText(body.schedule, "1d"));
  selectRadio(settings.keep, presentNumber(body.keep, "5"));
  settings.stored.textContent = "Stored: " + scheduleLabel(presentText(body.schedule, "1d")) +
    ", keeping the newest " + presentNumber(body.keep, "not recorded") + " automatic snapshots.";
}

function selectRadio(group, value) {
  for (const input of group.querySelectorAll("input[type=radio]")) {
    input.checked = input.value === String(value);
  }
}

function snapshotTitle(entry) {
  const name = presentText(entry.name, "");
  if (name !== "") {
    return name;
  }
  const created = formatTimeText(entry.created_at);
  return created === "" || created === "unknown" ? "Unnamed snapshot" : created;
}

function snapshotLabel(entry) {
  const name = presentText(entry.name, "");
  const identifier = presentText(entry.id, "snapshot");
  return name === "" ? identifier : name + " (" + identifier + ")";
}

function snapshotSearchText(entry) {
  return [
    presentText(entry.name, ""),
    presentText(entry.id, ""),
    versionText(entry.backend_version),
  ].join(" ").toLowerCase();
}

function manualOrder(left, right) {
  const pinned = (right.pinned === true ? 1 : 0) - (left.pinned === true ? 1 : 0);
  if (pinned !== 0) {
    return pinned;
  }
  return newestOrder(left, right);
}

function newestOrder(left, right) {
  return createdValue(right) - createdValue(left);
}

function createdValue(entry) {
  const parsed = Date.parse(entry && typeof entry.created_at === "string" ? entry.created_at : "");
  return Number.isNaN(parsed) ? 0 : parsed;
}

function notDamaged(entry) {
  return entry.damaged !== true;
}

function prunable(entry) {
  return entry.damaged !== true && entry.pinned !== true;
}

function askSnapshotName(entry) {
  return new Promise((resolve) => {
    let settled = false;
    function settle(value) {
      if (settled) {
        return;
      }
      settled = true;
      resolve(value);
    }
    const dialog = createModal({
      title: "Pin snapshot",
      modalId: "backup-pin-name",
      onClose: () => settle(null),
    });
    const summary = document.createElement("p");
    summary.className = "confirm-summary";
    summary.textContent = "Keep \"" + snapshotLabel(entry) + "\" out of every prune and automatic step.";
    const label = document.createElement("label");
    label.className = "form-label";
    label.htmlFor = "backup-pin-name";
    label.textContent = "Name";
    const input = document.createElement("input");
    input.type = "text";
    input.className = "form-control";
    input.id = "backup-pin-name";
    input.maxLength = 80;
    input.autocomplete = "off";
    input.value = presentText(entry.name, "");
    const failure = errorParagraph();
    const cancel = actionButton("Cancel", false, "backup-pin-cancel");
    const confirm = actionButton("Pin", true, "backup-pin-confirm");
    input.addEventListener("keydown", (event) => {
      if (event.key === "Enter") {
        event.preventDefault();
        confirm.click();
      }
    });
    cancel.addEventListener("click", () => dialog.close());
    confirm.addEventListener("click", () => {
      const name = input.value.trim();
      if (name === "") {
        failure.textContent = "A name is required to pin a snapshot.";
        return;
      }
      settle(name);
      dialog.close();
    });
    dialog.body.append(summary, label, input, failure);
    dialog.footer.append(cancel, confirm);
    input.focus();
  });
}

// restoreSummary is the restore confirmation text; the preview names the
// accounts the snapshot does not hold (S2.2).
function restoreSummary(entry, name, backendMigration, preview) {
  const base =
    "Restore snapshot \"" + name + "\" (" + presentText(entry.id, "not recorded") + "). " +
    "Snapshot migration " + migrationText(entry.migration) +
    "; backend migration " + migrationText(backendMigration) + ". " +
    "Restore replaces the current database with the selected snapshot. " +
    "The backend is stopped first and every player connection is lost; " +
    "an older snapshot is migrated forward to the backend schema, then the backend starts. " +
    "A safety snapshot is taken before the swap.";
  if (preview === null || typeof preview !== "object") {
    return base + " The restore preview is unavailable; accounts created after this snapshot will be lost.";
  }
  const lost = typeof preview.lost_accounts === "number" ? preview.lost_accounts : 0;
  const accounts = Array.isArray(preview.new_accounts) ? preview.new_accounts : [];
  const shown = accounts.slice(0, 5);
  const total = typeof preview.new_account_count === "number" ? preview.new_account_count : accounts.length;
  const more = total > shown.length ? " (+" + (total - shown.length) + " more)" : "";
  const sample = shown.length === 0 ? "" : ": " + shown.join(", ") + more;
  return base + " " + lost + " accounts will be lost" + sample + ".";
}

// restorePlayerSummary names the player, the snapshot time and the safety file
// before the operator restores one player while the backend keeps running.
function restorePlayerSummary(entry, player) {
  const playerName = presentText(player.name, "player") + " (#" + presentText(String(player.player_id), "unknown") + ")";
  return "Restore " + playerName + " from snapshot \"" + snapshotLabel(entry) + "\" taken " +
    formatTimeText(entry.created_at) + ". " +
    "The player's current data is saved to player_exports first. " +
    "The backend keeps running; only this player's sessions end.";
}

async function showOperation(box, reply, confirmation) {
  box.status.textContent = "";
  box.result.textContent = "";
  if (reply.unauthorized) {
    return;
  }
  if (!reply.ok) {
    setStatus(box.status, describeReply(reply), "error");
    return;
  }
  const operation = reply.body && typeof reply.body === "object" ? reply.body : {};
  const header = "reason: " + confirmation.reason + "\nsemantic_key: " + confirmation.semantic_key;
  box.result.textContent = header + "\n" + describeOperation(operation);
  await followOperation(box, operation, header);
}

async function followOperation(box, operation, header) {
  let current = operation;
  while (current && typeof current.id === "string" && current.id !== "" && current.state !== "DONE" && current.state !== "FAILED") {
    await delay(operationPollMilliseconds);
    if (!box.card.isConnected) {
      return;
    }
    const reply = await request("/agent/v1/ops/" + encodeURIComponent(current.id));
    if (reply.unauthorized) {
      return;
    }
    if (!reply.ok) {
      setStatus(box.status, describeReply(reply), "error");
      return;
    }
    current = reply.body && typeof reply.body === "object" ? reply.body : {};
    box.result.textContent = header + "\n" + describeOperation(current);
  }
  if (current && current.state === "FAILED") {
    setStatus(box.status, "The operation failed at step " + presentText(current.failed_step, "not recorded") + ".", "error");
  }
}

async function waitForOperation(operation) {
  let current = operation && typeof operation === "object" ? operation : {};
  while (typeof current.id === "string" && current.id !== "" && current.state !== "DONE" && current.state !== "FAILED") {
    await delay(operationPollMilliseconds);
    const reply = await request("/agent/v1/ops/" + encodeURIComponent(current.id));
    if (!reply.ok) {
      throw new Error(describeReply(reply));
    }
    current = reply.body && typeof reply.body === "object" ? reply.body : {};
  }
  if (current.state === "FAILED") {
    throw new Error("The operation failed at step " + presentText(current.failed_step, "not recorded") + ".");
  }
}

function describeOperation(operation) {
  const lines = ["state: " + presentText(operation.state, "not recorded")];
  if (typeof operation.failed_step === "string" && operation.failed_step !== "") {
    lines.push("failed step: " + operation.failed_step);
  }
  if (typeof operation.error === "string" && operation.error !== "") {
    lines.push("error: " + operation.error);
  }
  const steps = Array.isArray(operation.steps) ? operation.steps : [];
  for (const step of steps) {
    const detail = typeof step.detail === "string" && step.detail !== "" ? " — " + step.detail : "";
    lines.push("- " + presentText(step.name, "step") + ": " + presentText(step.state, "not recorded") + detail);
  }
  return lines.join("\n");
}

function deleteFailureText(reply) {
  const body = reply.body && typeof reply.body === "object" ? reply.body : {};
  const failed = Array.isArray(body.failed) ? body.failed : [];
  if (failed.length === 0) {
    return describeReply(reply);
  }
  return failed
    .map((failure) => presentText(failure.id, "snapshot") + " (" + presentText(failure.message, "refused") + ")")
    .join("; ");
}

function presentText(value, fallback) {
  return typeof value === "string" && value !== "" ? value : fallback;
}

function presentNumber(value, fallback) {
  return typeof value === "number" && Number.isFinite(value) ? String(value) : fallback;
}

function versionText(value) {
  return presentText(value, "not recorded");
}

function migrationText(value) {
  if (typeof value !== "number" || !Number.isFinite(value) || value <= 0) {
    return "not recorded";
  }
  return String(value);
}

function scheduleLabel(value) {
  return value === "off" ? "off" : "every " + value;
}

function formatSize(value) {
  if (typeof value !== "number" || !Number.isFinite(value) || value < 0) {
    return "not recorded";
  }
  const units = ["B", "KiB", "MiB", "GiB", "TiB"];
  let size = value;
  let unit = 0;
  while (size >= 1024 && unit < units.length - 1) {
    size /= 1024;
    unit += 1;
  }
  const rounded = unit === 0 ? String(size) : size.toFixed(1);
  return rounded + " " + units[unit];
}

function formatAge(seconds) {
  if (typeof seconds !== "number" || !Number.isFinite(seconds) || seconds < 0) {
    return "not recorded";
  }
  if (seconds < 60) {
    return Math.floor(seconds) + " s";
  }
  if (seconds < 3600) {
    return Math.floor(seconds / 60) + " min";
  }
  if (seconds < 86400) {
    return Math.floor(seconds / 3600) + " h";
  }
  return Math.floor(seconds / 86400) + " d";
}

function delay(milliseconds) {
  return new Promise((resolve) => setTimeout(resolve, milliseconds));
}
