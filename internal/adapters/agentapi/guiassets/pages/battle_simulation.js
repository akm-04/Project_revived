"use strict";

import { renderClientBenchSection } from "../components/client_bench_section.js";
import { confirmAction } from "../components/confirm_action.js";
import { collapsibleSection } from "../components/section.js";
import { formatTime, formatTimeText, pageHeader, setStatus } from "../components/format.js";
import { stateText } from "../state_text.js";
import { describeReply, request } from "../transport.js";
import {
  battleRouteClient,
  battleRouteCustom,
  battleRouteGroup,
  battleRouteServer,
} from "./battle_route_group.js";

const routeStatusRead = "/agent/v1/reads/tuning.combat_route.status";
const routeRevisionsRead = "/agent/v1/reads/tuning.combat_route.revisions";
const routeSetCommand = "/agent/v1/commands/tuning.combat_route.set";
const routeRestoreCommand = "/agent/v1/commands/tuning.combat_route.restore";
const routeResetCommand = "/agent/v1/commands/tuning.combat_route.reset";
const staleRevisionCode = "OPERATOR_REVISION_STALE";
const serverSimulation = "SERVER";
const autoRoute = "AUTO";
const fallbackNone = "NONE";
const fallbackServer = "SERVER";
const revisionLimit = 20;
const routeWords = {
  SERVER: "server",
  CLIENT: "player's phone",
  AUTO: "automatic",
};
const fallbackWords = {
  NONE: "fail the fight visibly",
  SERVER: "re-run the battle on the server",
};
const jobWords = {
  ISSUED: "waiting for the phone",
  UPLOADED: "simulated on the phone",
  DECLINED: "declined by the phone",
  EXPIRED: "expired before an answer",
  FALLBACK: "fell back to the server",
};
const jobMeanings = {
  ISSUED: "Waiting for the phone",
  UPLOADED: "Simulated on the phone",
  DECLINED: "Declined by the phone",
  EXPIRED: "Expired before an answer",
  FALLBACK: "Fell back to the server",
};
const revisionActionWords = {
  factory: "Shipped defaults",
  "tuning.combat_route.set": "Routes changed",
  "tuning.combat_route.restore": "Earlier revision restored",
  "tuning.combat_route.reset": "Shipped defaults restored",
};

// renderPage is the Battle simulation engine page (CLIENT_BATTLE_ROUTE_V3
// ruling 4, CPO-41): per bench-qualified mode the operator picks whether the
// server, the player's phone or AUTO runs the battle. The page renders the
// shared route status read and the append-only revision list, and stages every
// route click until one Apply writes the document against the revision it was
// read at. The client bench is the page's bottom section.
export function renderPage(container, context) {
  container.replaceChildren();
  const heading = pageHeader(context.page.label);
  const help = document.createElement("p");
  help.className = "module-help";
  help.textContent = "Choose, for each bench-qualified mode, whether the server, the player's phone or automatic switching decides the battle. A failed phone battle either fails the fight visibly or is re-run on the server, as the fallback switch says. Changes affect new battles only.";
  const status = document.createElement("p");
  status.className = "status";
  status.id = "battle-simulation-status";
  status.setAttribute("role", "status");

  const summary = document.createElement("p");
  summary.className = "mb-2";
  summary.id = "battle-simulation-summary";

  const routeCard = document.createElement("div");
  routeCard.className = "card card-body mb-3";
  const routeTitle = document.createElement("h2");
  routeTitle.className = "card-title";
  routeTitle.textContent = "Battles resolve on";
  const routeGroup = document.createElement("fieldset");
  routeGroup.className = "mb-0";
  routeGroup.id = "battle-route-group";
  const routeLegend = document.createElement("legend");
  routeLegend.className = "visually-hidden";
  routeLegend.textContent = "Battles resolve on";
  const routeOptions = document.createElement("div");
  routeOptions.className = "d-flex flex-wrap gap-3";
  const routeInputs = {};
  for (const [value, labelText] of [
    [battleRouteServer, "All on server"],
    [battleRouteClient, "All on the player's phone"],
    [battleRouteCustom, "Custom per mode"],
  ]) {
    const label = document.createElement("label");
    label.className = "form-check form-check-inline mb-0";
    const input = document.createElement("input");
    input.type = "radio";
    input.className = "form-check-input";
    input.name = "battle-route-all";
    input.value = value;
    input.id = "battle-route-all-" + value;
    const text = document.createElement("span");
    text.className = "form-check-label";
    text.textContent = labelText;
    label.append(input, text);
    routeOptions.append(label);
    routeInputs[value] = input;
  }
  const routeStatus = document.createElement("p");
  routeStatus.className = "status mt-2 mb-0";
  routeStatus.id = "battle-route-status";
  routeStatus.setAttribute("role", "status");
  routeGroup.append(routeLegend, routeOptions, routeStatus);
  const fallbackGroup = document.createElement("fieldset");
  fallbackGroup.className = "mb-0 mt-3";
  fallbackGroup.id = "battle-fallback-group";
  const fallbackLegend = document.createElement("legend");
  fallbackLegend.className = "form-label";
  fallbackLegend.textContent = "When the phone's battle fails";
  const fallbackOptions = document.createElement("div");
  fallbackOptions.className = "d-flex flex-wrap gap-3";
  const fallbackInputs = {};
  for (const [value, labelText] of [
    [fallbackNone, "Fail the fight visibly (no server re-run)"],
    [fallbackServer, "Re-run it on the server"],
  ]) {
    const label = document.createElement("label");
    label.className = "form-check form-check-inline mb-0";
    const input = document.createElement("input");
    input.type = "radio";
    input.className = "form-check-input";
    input.name = "battle-fallback";
    input.value = value;
    input.id = "battle-fallback-" + value.toLowerCase();
    const text = document.createElement("span");
    text.className = "form-check-label";
    text.textContent = labelText;
    label.append(input, text);
    fallbackOptions.append(label);
    fallbackInputs[value] = input;
  }
  const fallbackStatus = document.createElement("p");
  fallbackStatus.className = "status mt-2 mb-0";
  fallbackStatus.id = "battle-fallback-status";
  fallbackStatus.setAttribute("role", "status");
  fallbackGroup.append(fallbackLegend, fallbackOptions, fallbackStatus);
  routeCard.append(routeTitle, routeGroup, fallbackGroup);

  const perModeSection = document.createElement("div");
  perModeSection.className = "mt-3";
  perModeSection.id = "battle-simulation-per-mode";
  perModeSection.hidden = true;
  const perModeLegend = document.createElement("div");
  perModeLegend.className = "module-help mb-2";
  perModeLegend.id = "battle-simulation-per-mode-legend";
  const tableTitle = document.createElement("h2");
  tableTitle.className = "h5";
  tableTitle.textContent = "Per-mode routes";
  const responsive = document.createElement("div");
  responsive.className = "table-responsive";
  const table = document.createElement("table");
  table.className = "table table-sm";
  table.id = "battle-simulation-table";
  const head = document.createElement("thead");
  const headRow = document.createElement("tr");
  for (const label of ["Mode", "Key", "Configured", "Effective now", "Runs on", "Bench"]) {
    const cell = document.createElement("th");
    cell.textContent = label;
    headRow.append(cell);
  }
  head.append(headRow);
  const body = document.createElement("tbody");
  body.id = "battle-simulation-rows";
  table.append(head, body);
  responsive.append(table);
  perModeSection.append(perModeLegend, tableTitle, responsive);

  const actions = document.createElement("div");
  actions.className = "action-row mt-2";
  const pending = document.createElement("span");
  pending.className = "hint";
  pending.id = "battle-simulation-pending";
  const discard = document.createElement("button");
  discard.type = "button";
  discard.className = "btn btn-outline-secondary";
  discard.id = "battle-simulation-discard";
  discard.textContent = "Discard changes";
  discard.disabled = true;
  const reset = document.createElement("button");
  reset.type = "button";
  reset.className = "btn btn-outline-danger";
  reset.id = "battle-simulation-reset";
  reset.textContent = "Reset to shipped defaults (client, visible failure)";
  const apply = document.createElement("button");
  apply.type = "button";
  apply.className = "btn btn-primary";
  apply.id = "battle-simulation-apply";
  apply.textContent = "Apply";
  apply.disabled = true;
  actions.append(pending, discard, reset, apply);
  perModeSection.append(actions);
  routeCard.append(perModeSection);
  const clientRule = document.createElement("hr");
  const clientNote = document.createElement("p");
  clientNote.className = "module-help mb-0";
  clientNote.id = "battle-simulation-client-modes";
  routeCard.append(clientRule, clientNote);

  const jobsCard = document.createElement("div");
  jobsCard.className = "card card-body mb-3";
  const jobsTitle = document.createElement("h2");
  jobsTitle.className = "card-title";
  jobsTitle.textContent = "Client job health";
  const jobsNote = document.createElement("p");
  jobsNote.className = "module-help mb-2";
  jobsNote.id = "battle-simulation-jobs-note";
  const countsTable = document.createElement("table");
  countsTable.className = "table table-sm";
  countsTable.id = "battle-simulation-job-counts";
  const countsHead = document.createElement("thead");
  const countsHeadRow = document.createElement("tr");
  for (const label of ["State", "Meaning", "Count"]) {
    const cell = document.createElement("th");
    cell.textContent = label;
    countsHeadRow.append(cell);
  }
  countsHead.append(countsHeadRow);
  const countsBody = document.createElement("tbody");
  countsBody.id = "battle-simulation-job-count-rows";
  countsTable.append(countsHead, countsBody);
  const failuresTitle = document.createElement("h3");
  failuresTitle.className = "h5 mt-3";
  failuresTitle.textContent = "Recent client failures (newest first)";
  const failuresTable = document.createElement("table");
  failuresTable.className = "table table-sm";
  failuresTable.id = "battle-simulation-job-failures";
  const failuresHead = document.createElement("thead");
  const failuresHeadRow = document.createElement("tr");
  for (const label of ["Mode", "Outcome", "What happened", "Reason", "When (local time)"]) {
    const cell = document.createElement("th");
    cell.textContent = label;
    failuresHeadRow.append(cell);
  }
  failuresHead.append(failuresHeadRow);
  const failuresBody = document.createElement("tbody");
  failuresBody.id = "battle-simulation-job-failure-rows";
  failuresTable.append(failuresHead, failuresBody);
  const refusalsLine = document.createElement("p");
  refusalsLine.className = "module-help mb-0";
  refusalsLine.id = "battle-simulation-refusals";
  jobsCard.append(jobsTitle, jobsNote, countsTable, failuresTitle, failuresTable, refusalsLine);

  const revisionsSection = collapsibleSection("Route settings history", { id: "route-settings-history", page: "battle_simulation" });
  const revisionsCard = revisionsSection.element;
  const revisionsNote = document.createElement("p");
  revisionsNote.className = "module-help mb-2";
  revisionsNote.textContent = "Restore re-applies an older route setting as a new revision.";
  const revisionsTable = document.createElement("table");
  revisionsTable.className = "table table-sm";
  revisionsTable.id = "battle-simulation-revisions";
  const revisionsHead = document.createElement("thead");
  const revisionsHeadRow = document.createElement("tr");
  for (const label of ["Revision", "Command", "Applied", "Restored from", ""]) {
    const cell = document.createElement("th");
    cell.textContent = label;
    revisionsHeadRow.append(cell);
  }
  revisionsHead.append(revisionsHeadRow);
  const revisionsBody = document.createElement("tbody");
  revisionsBody.id = "battle-simulation-revision-rows";
  revisionsTable.append(revisionsHead, revisionsBody);
  const revisionsStatus = document.createElement("p");
  revisionsStatus.className = "status";
  revisionsStatus.id = "battle-simulation-revisions-status";
  revisionsStatus.setAttribute("role", "status");
  revisionsSection.body.append(revisionsNote, revisionsTable, revisionsStatus);

  container.append(heading, help, status, summary, routeCard, revisionsCard);

  const benchHeading = document.createElement("h2");
  benchHeading.className = "mt-4 mb-2";
  benchHeading.textContent = "Client bench";
  const benchSection = document.createElement("div");
  benchSection.id = "battle-simulation-client-bench";
  container.append(benchHeading, benchSection, jobsCard);
  renderClientBenchSection(benchSection);

  const state = { status: null, staged: new Map(), revisions: [] };

  body.addEventListener("change", (event) => {
    const input = event.target;
    if (!(input instanceof HTMLInputElement) || input.type !== "radio" || state.status === null) {
      return;
    }
    stage(input.dataset.mode, input.value);
  });
  fallbackOptions.addEventListener("change", (event) => {
    const input = event.target;
    if (!(input instanceof HTMLInputElement) || input.type !== "radio" || !input.checked || state.status === null) {
      return;
    }
    void applyFallback(input.value);
  });
  routeOptions.addEventListener("change", (event) => {
    const input = event.target;
    if (!(input instanceof HTMLInputElement) || input.type !== "radio" || !input.checked) {
      return;
    }
    if (input.value === battleRouteCustom) {
      showPerModeTable();
      routeStatus.textContent = "Choose a route per mode below.";
      return;
    }
    void applyAllModes(input.value);
  });
  apply.addEventListener("click", () => {
    void applyChanges();
  });
  reset.addEventListener("click", () => {
    void resetToFactory();
  });
  discard.addEventListener("click", () => {
    void load();
  });

  function modeRow(key) {
    if (state.status === null) {
      return null;
    }
    return state.status.modes.find((mode) => mode.mode === key) || null;
  }

  function stage(key, route) {
    const row = modeRow(key);
    if (row === null) {
      return;
    }
    if (row.configured === route) {
      state.staged.delete(key);
    } else {
      state.staged.set(key, route);
    }
    updatePending();
    showPerModeTable();
    routeStatus.textContent = "Staged changes; apply them below.";
  }

  function showPerModeTable() {
    routeInputs[battleRouteCustom].checked = true;
    perModeSection.hidden = false;
    apply.hidden = false;
  }

  function showRouteGroup(group) {
    for (const [choice, input] of Object.entries(routeInputs)) {
      input.checked = choice === group;
    }
    perModeSection.hidden = group !== battleRouteCustom;
    apply.hidden = group !== battleRouteCustom;
    if (group !== battleRouteCustom) {
      state.staged.clear();
      updatePending();
    }
    if (group === battleRouteServer) {
      routeStatus.textContent = "Every switchable mode resolves on the server.";
      return;
    }
    if (group === battleRouteClient) {
      routeStatus.textContent = "Every switchable mode resolves on the player's phone.";
      return;
    }
    routeStatus.textContent = "The modes use different routes; choose Custom per mode to change one.";
  }

  function showFallback(value) {
    const current = value === fallbackServer ? fallbackServer : fallbackNone;
    for (const [choice, input] of Object.entries(fallbackInputs)) {
      input.checked = choice === current;
    }
    fallbackStatus.textContent = current === fallbackNone
      ? "A failed phone battle fails the fight visibly; the server does not re-run it."
      : "A failed phone battle is re-run on the server and the fight still finishes.";
  }

  function setFallbackDisabled(disabled) {
    for (const input of Object.values(fallbackInputs)) {
      input.disabled = disabled;
    }
  }

  // applyFallback is the fallback switch's one writer: it confirms the
  // consequence, then writes the whole document at the revision it was read at.
  async function applyFallback(value) {
    if (state.status === null) {
      return;
    }
    const document = state.status.document && typeof state.status.document === "object" ? state.status.document : {};
    const current = document.fallback === fallbackServer ? fallbackServer : fallbackNone;
    if (value === current) {
      return;
    }
    const consequence = value === fallbackNone
      ? "A failed phone battle now fails the fight visibly; the server never re-runs it."
      : "A failed phone battle is now re-run on the server instead of failing the fight.";
    const confirmation = await confirmAction({
      title: value === fallbackNone ? "Fail phone battles visibly" : "Re-run failed phone battles on the server",
      summary: "Change the fallback from " + fallbackWords[current] + " to " + fallbackWords[value] + ". " + consequence + " This affects new battles only.",
      confirmLabel: "Set fallback to " + value,
    });
    if (confirmation === null) {
      showFallback(current);
      return;
    }
    const payload = editableDocument();
    payload.fallback = value;
    setFallbackDisabled(true);
    const reply = await request(routeSetCommand, commandBody(payload, confirmation, state.status.revision));
    setFallbackDisabled(false);
    await settle(reply, "Applied: a failed phone battle will " + fallbackWords[value] + ".");
  }

  function configuredLabel(row) {
    if (row.configured === autoRoute) {
      return "automatic (now " + routeText(row.effective) + ")";
    }
    return routeText(row.configured);
  }

  function benchPolicyLabel(row) {
    if (row.server_only_reason) {
      return row.server_only_reason;
    }
    if (row.bench && row.bench.excluded) {
      return "Bench excluded: " + (row.bench.reason || "owner hold");
    }
    return "Benchable";
  }

  function updatePending() {
    const count = state.staged.size;
    apply.disabled = count === 0;
    discard.disabled = count === 0;
    pending.textContent = count === 0 ? "No staged changes." : count + " staged change" + (count === 1 ? "." : "s.");
  }

  function fillTable() {
    body.replaceChildren();
    const rows = state.status.modes
      .filter((mode) => mode.simulation === serverSimulation)
      .sort((left, right) => left.name.localeCompare(right.name));
    for (const row of rows) {
      const line = document.createElement("tr");
      const name = document.createElement("td");
      name.textContent = row.name;
      const key = document.createElement("td");
      const code = document.createElement("code");
      code.textContent = row.mode;
      key.append(code);
      const configured = document.createElement("td");
      configured.textContent = configuredLabel(row);
      const effective = document.createElement("td");
      effective.textContent = routeText(row.effective);
      const choose = document.createElement("td");
      choose.append(routeChoice(row, "SERVER", "Server"), document.createTextNode(" "), routeChoice(row, "CLIENT", "Player's phone"), document.createTextNode(" "), routeChoice(row, "AUTO", "Automatic"));
      if (row.reason) {
        const reason = document.createElement("div");
        reason.className = "hint";
        reason.textContent = row.reason;
        choose.append(reason);
      }
      const bench = document.createElement("td");
      bench.textContent = benchPolicyLabel(row);
      line.append(name, key, configured, effective, choose, bench);
      body.append(line);
    }
    const clientNames = state.status.modes
      .filter((mode) => mode.simulation !== serverSimulation)
      .map((mode) => mode.name)
      .sort((left, right) => left.localeCompare(right));
    clientNote.textContent = "These modes already run the battle on the player's device and cannot be changed: " +
      clientNames.join(", ") + ".";
  }

  function routeChoice(row, value, label) {
    const wrapper = document.createElement("label");
    wrapper.className = "form-check form-check-inline mb-0";
    const input = document.createElement("input");
    input.type = "radio";
    input.className = "form-check-input";
    input.name = "battle-route-" + row.mode;
    input.value = value;
    input.dataset.mode = row.mode;
    input.checked = row.configured === value;
    input.disabled = !row.client_capable;
    const text = document.createElement("span");
    text.className = "form-check-label";
    text.textContent = label;
    wrapper.append(input, text);
    return wrapper;
  }

  function fillSummary() {
    const document = state.status.document && typeof state.status.document === "object" ? state.status.document : {};
    const auto = state.status.auto && typeof state.status.auto === "object" ? state.status.auto : {};
    const autoState = typeof auto.state === "string" && auto.state !== "" ? auto.state : "unknown";
    const fallback = document.fallback === fallbackServer ? fallbackServer : fallbackNone;
    summary.textContent = "Tuning revision " + state.status.revision + " · default route " + routeText(document.default) +
      " · fallback " + (fallback === fallbackNone ? "visible failure" : "server re-run") +
      " · automatic switching " + autoState + " · this process only, counting from " + formatTimeText(auto.reset_at_restart);
    showFallback(fallback);
    fillPerModeLegend();
    fillJobs();
  }

  function fillPerModeLegend() {
    const auto = state.status.auto && typeof state.status.auto === "object" ? state.status.auto : {};
    const lines = [
      "Server: the server runs every battle of this mode.",
      "Player's phone: the phone runs it and uploads the result; the server checks it.",
      "Automatic: the server decides per battle from live load: phone when, in the last " + numberValue(auto.saturated_window_seconds) +
        " s, admission refusals reached " + numberValue(auto.saturated_threshold) +
        ", or when at least " + numberValue(auto.min_samples) + " server resolves have a p95 at or above " +
        numberValue(auto.p95_resolve_ms) + " ms; otherwise server. The samples reset when the backend restarts.",
      "Configured = what you chose; Effective now = what the server uses right now; Runs on = the choices for this mode; Bench = whether this mode may be benchmarked.",
    ];
    perModeLegend.replaceChildren();
    for (const lineText of lines) {
      const line = document.createElement("p");
      line.className = "mb-1";
      line.textContent = lineText;
      perModeLegend.append(line);
    }
  }

  function fillJobs() {
    const jobs = state.status.jobs && typeof state.status.jobs === "object" ? state.status.jobs : {};
    countsBody.replaceChildren();
    failuresBody.replaceChildren();
    if (jobs.available && Array.isArray(jobs.counts)) {
      const counts = new Map(jobs.counts.map((count) => [count.state, numberValue(count.count)]));
      const noneFailures = numberValue(jobs.client_failures_none);
      const serverFallbacks = numberValue(jobs.server_fallbacks);
      for (const stateName of ["UPLOADED", "DECLINED", "EXPIRED", "FALLBACK", "ISSUED"]) {
        const count = stateName === "FALLBACK" ? serverFallbacks : (counts.get(stateName) || 0);
        const line = document.createElement("tr");
        const name = document.createElement("th");
        name.textContent = stateName;
        line.append(name, textCell(jobMeanings[stateName]), textCell(count));
        countsBody.append(line);
      }
      const noneLine = document.createElement("tr");
      const noneName = document.createElement("th");
      noneName.textContent = "NONE failures";
      noneLine.append(noneName, textCell("Client failures without a fallback"), textCell(noneFailures));
      countsBody.append(noneLine);
      jobsNote.textContent = "Counts cover jobs " + (typeof jobs.note === "string" ? jobs.note : "still within job retention") + ".";
    } else {
      emptyCell(countsBody, 3, typeof jobs.note === "string" ? jobs.note : "Job counts are not available.");
    }
    const lastReasons = Array.isArray(jobs.last_reasons) ? jobs.last_reasons : [];
    if (lastReasons.length === 0) {
      emptyCell(failuresBody, 5, "No client job failure in the retention window.");
    }
    for (const entry of lastReasons) {
      const happened = entry.fallback === fallbackNone ? "failed visibly" : "fell back to the server";
      const line = document.createElement("tr");
      line.append(textCell(textValue(entry.mode)), textCell(jobStateText(entry.state)), textCell(happened),
        textCell(textValue(entry.reason)), textCell(formatTimeText(entry.at)));
      failuresBody.append(line);
    }
    const auto = state.status.auto && typeof state.status.auto === "object" ? state.status.auto : {};
    const refusals = Array.isArray(auto.last_refusals) ? auto.last_refusals : [];
    refusalsLine.textContent = refusals.length === 0 ? "Last admission refusals: none in this process." :
      "Last admission refusals (newest first): " + refusals.map(formatTimeText).join(", ");
  }

  async function load() {
    state.staged.clear();
    updatePending();
    const reply = await request(routeStatusRead);
    if (reply.unauthorized) {
      return;
    }
    if (!reply.ok) {
      setStatus(status, describeReply(reply), "error");
      return;
    }
    state.status = reply.body && typeof reply.body === "object" ? reply.body : null;
    if (state.status === null || !Array.isArray(state.status.modes) || !state.status.document) {
      setStatus(status, "The route status answer is incomplete.", "error");
      return;
    }
    fillSummary();
    fillTable();
    showRouteGroup(battleRouteGroup(state.status.modes));
    await loadRevisions();
    setStatus(status, "Loaded " + state.status.modes.length + " registered modes.", "");
  }

  async function loadRevisions() {
    const reply = await request(routeRevisionsRead + "?limit=" + revisionLimit);
    if (reply.unauthorized) {
      return;
    }
    if (!reply.ok) {
      setStatus(revisionsStatus, describeReply(reply), "error");
      return;
    }
    const body = reply.body && typeof reply.body === "object" ? reply.body : {};
    state.revisions = Array.isArray(body.revisions) ? body.revisions : [];
    revisionsBody.replaceChildren();
    for (const revision of state.revisions) {
      const line = document.createElement("tr");
      const number = document.createElement("td");
      number.textContent = String(revision.revision);
      const command = document.createElement("td");
      command.textContent = revisionActionText(revision.command);
      command.title = revision.command;
      const applied = document.createElement("td");
      applied.append(formatTime(revision.applied_at));
      const restored = document.createElement("td");
      restored.textContent = revision.restored_from ? "revision " + revision.restored_from : "";
      line.append(number, command, applied, restored);
      const action = document.createElement("td");
      const restore = document.createElement("button");
      restore.type = "button";
      restore.className = "btn btn-outline-secondary btn-sm";
      restore.textContent = "Restore";
      restore.disabled = state.status !== null && revision.revision === state.status.revision;
      restore.dataset.revision = revision.revision;
      restore.addEventListener("click", () => {
        void restoreRevision(revision.revision);
      });
      action.append(restore);
      line.append(action);
      revisionsBody.append(line);
    }
    revisionsStatus.textContent = state.revisions.length === 0 ? "No route revision history yet." : "";
  }

  // editableDocument copies the document and drops entries the registry no
  // longer recognises, so a bulk write never sends a key the backend refuses.
  function editableDocument() {
    const payload = JSON.parse(JSON.stringify(state.status.document));
    if (payload.modes === null || typeof payload.modes !== "object") {
      payload.modes = {};
    }
    const unregistered = Array.isArray(state.status.unregistered) ? state.status.unregistered : [];
    for (const entry of unregistered) {
      delete payload.modes[entry.mode];
    }
    return payload;
  }

  function changeSummary(changes) {
    const parts = [];
    for (const [key, route] of changes) {
      const row = modeRow(key);
      const from = row === null ? "unknown" : routeText(row.configured);
      parts.push((row === null ? key : row.name) + " from " + from + " to " + routeText(route));
    }
    return "Change " + parts.length + " mode" + (parts.length === 1 ? ": " : "s: ") + parts.join("; ") + ".";
  }

  function switchableModes() {
    return state.status.modes.filter((mode) => mode.simulation === serverSimulation && mode.client_capable);
  }

  function allModesSummary(changes, route) {
    const parts = changes.map((mode) => mode.name + " (" + routeText(mode.configured) + " to " + routeText(route) + ")");
    return "Set " + parts.length + " switchable mode" + (parts.length === 1 ? "" : "s") + " to " + routeText(route) + ": " + parts.join("; ") + ".";
  }

  async function applyAllModes(group) {
    if (state.status === null) {
      return;
    }
    const route = group === battleRouteServer ? "SERVER" : "CLIENT";
    const changes = switchableModes().filter((mode) => mode.configured !== route);
    if (changes.length === 0) {
      showRouteGroup(battleRouteGroup(state.status.modes));
      setStatus(routeStatus, "Every switchable mode is already " + routeText(route) + ".", "");
      return;
    }
    const confirmation = await confirmAction({
      title: route === "SERVER" ? "Resolve every battle on the server" : "Resolve every battle on the player's phone",
      summary: allModesSummary(changes, route),
      confirmLabel: "Set " + changes.length + " mode" + (changes.length === 1 ? "" : "s") + " to " + routeText(route),
    });
    if (confirmation === null) {
      showRouteGroup(battleRouteGroup(state.status.modes));
      return;
    }
    const payload = editableDocument();
    for (const mode of switchableModes()) {
      payload.modes[mode.mode] = route;
    }
    routeInputs[group].disabled = true;
    const reply = await request(routeSetCommand, commandBody(payload, confirmation, state.status.revision));
    routeInputs[group].disabled = false;
    await settle(reply, "Applied: " + changes.length + " switchable mode" + (changes.length === 1 ? "" : "s") + " set to " + routeText(route) + ".");
  }

  async function applyChanges() {
    if (state.status === null || state.staged.size === 0) {
      return;
    }
    const changes = Array.from(state.staged.entries());
    const confirmation = await confirmAction({
      title: "Apply battle route changes",
      summary: changeSummary(changes),
      confirmLabel: "Apply",
    });
    if (confirmation === null) {
      return;
    }
    const payload = editableDocument();
    for (const [key, route] of changes) {
      payload.modes[key] = route;
    }
    apply.disabled = true;
    const reply = await request(routeSetCommand, commandBody(payload, confirmation, state.status.revision));
    await settle(reply, "Applied: " + changeSummary(changes));
  }

  async function restoreRevision(revision) {
    if (state.status === null) {
      return;
    }
    const confirmation = await confirmAction({
      title: "Restore route revision " + revision,
      summary: "Write revision " + revision + " as the next revision. The history keeps both rows.",
      confirmLabel: "Restore",
    });
    if (confirmation === null) {
      return;
    }
    const reply = await request(routeRestoreCommand, commandBody({ revision }, confirmation, state.status.revision));
    await settle(reply, "Restored revision " + revision + " as the next revision.");
  }

  async function resetToFactory() {
    if (state.status === null) {
      return;
    }
    const confirmation = await confirmAction({
      title: "Reset to shipped defaults",
      summary: "Write the shipped defaults: the default route is the player's phone, no per-mode entries are written, and a failed phone battle fails visibly (fallback none).",
      confirmLabel: "Reset to shipped defaults",
    });
    if (confirmation === null) {
      return;
    }
    reset.disabled = true;
    const reply = await request(routeResetCommand, commandBody({}, confirmation, state.status.revision));
    await settle(reply, "Reset to the shipped defaults.");
  }

  // settle reports one command's answer and reloads on every path, so a stale
  // revision or any other refusal never leaves the operator with a stale table.
  async function settle(reply, success) {
    reset.disabled = false;
    if (reply.unauthorized) {
      return;
    }
    const stale = refusalCode(reply) === staleRevisionCode;
    const message = reply.ok ? success : describeReply(reply);
    await load();
    if (reply.ok) {
      setStatus(status, message, "success");
      return;
    }
    if (stale) {
      setStatus(status, "Not applied: the route tuning changed since this page was read. The table was reloaded; stage the change again.", "error");
      return;
    }
    setStatus(status, message, "error");
  }

  void load();
}

function commandBody(payload, confirmation, revision) {
  return {
    method: "POST",
    body: {
      reason: confirmation.reason,
      semantic_key: confirmation.semantic_key,
      expected_revision: revision,
      payload: payload,
    },
  };
}

function refusalCode(reply) {
  const body = reply.body && typeof reply.body === "object" ? reply.body : {};
  const result = body.result && typeof body.result === "object" ? body.result : body;
  return typeof result.error_code === "string" ? result.error_code : "";
}

function routeText(route) {
  return routeWords[route] || "unknown";
}

function jobStateText(jobState) {
  return jobWords[jobState] || "unknown";
}

function revisionActionText(command) {
  return revisionActionWords[command] || "unknown";
}

function textCell(value) {
  const cell = document.createElement("td");
  cell.textContent = String(value);
  return cell;
}

function emptyCell(body, columns, message) {
  const line = document.createElement("tr");
  const cell = document.createElement("td");
  cell.colSpan = columns;
  cell.className = "hint";
  cell.textContent = message;
  line.append(cell);
  body.append(line);
}

function textValue(value) {
  return typeof value === "string" && value !== "" ? value : "—";
}

function numberValue(value) {
  return Number.isFinite(Number(value)) ? Number(value) : 0;
}
