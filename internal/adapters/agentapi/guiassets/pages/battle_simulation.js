"use strict";

import { confirmAction } from "../components/confirm_action.js";
import { pageHeader, setStatus } from "../components/format.js";
import { describeReply, request } from "../transport.js";

const routeStatusRead = "/agent/v1/reads/tuning.combat_route.status";
const routeSetCommand = "/agent/v1/commands/tuning.combat_route.set";
const routeResetCommand = "/agent/v1/commands/tuning.combat_route.reset";
const staleRevisionCode = "OPERATOR_REVISION_STALE";
const serverSimulation = "SERVER";
const autoRoute = "AUTO";

// renderPage is the Battle simulation engine page (CLIENT_BATTLE_ROUTE_V3
// ruling 4, CPO-41): per bench-qualified mode the operator picks whether the
// server or the player's phone runs the battle. The page renders the shared
// route status read and stages every click; one Apply writes the whole
// document against the revision it was read at.
export function renderPage(container, context) {
  container.replaceChildren();
  const heading = pageHeader(context.page.label);
  const help = document.createElement("p");
  help.className = "module-help";
  help.textContent = "Choose, for each bench-qualified mode, whether the server or the player's phone simulates the battle. Changes affect new battles only.";
  const status = document.createElement("p");
  status.className = "status";
  status.id = "battle-simulation-status";
  status.setAttribute("role", "status");

  const summary = document.createElement("p");
  summary.className = "mb-2";
  summary.id = "battle-simulation-summary";

  const tableCard = document.createElement("div");
  tableCard.className = "card card-body mb-3";
  const tableTitle = document.createElement("h2");
  tableTitle.className = "card-title";
  tableTitle.textContent = "Server-resolved modes";
  const responsive = document.createElement("div");
  responsive.className = "table-responsive";
  const table = document.createElement("table");
  table.className = "table table-sm";
  table.id = "battle-simulation-table";
  const head = document.createElement("thead");
  const headRow = document.createElement("tr");
  for (const label of ["Mode", "Key", "Configured", "Effective now", "Runs on"]) {
    const cell = document.createElement("th");
    cell.textContent = label;
    headRow.append(cell);
  }
  head.append(headRow);
  const body = document.createElement("tbody");
  body.id = "battle-simulation-rows";
  table.append(head, body);
  responsive.append(table);
  tableCard.append(tableTitle, responsive);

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
  reset.textContent = "Reset to factory (all Server)";
  const apply = document.createElement("button");
  apply.type = "button";
  apply.className = "btn btn-primary";
  apply.id = "battle-simulation-apply";
  apply.textContent = "Apply";
  apply.disabled = true;
  actions.append(pending, discard, reset, apply);
  tableCard.append(actions);

  const benchCard = document.createElement("div");
  benchCard.className = "card card-body mb-3";
  const benchTitle = document.createElement("h2");
  benchTitle.className = "card-title";
  benchTitle.textContent = "Qualification";
  const benchNote = document.createElement("p");
  benchNote.className = "module-help mb-0";
  benchNote.append(document.createTextNode("Only modes qualified on the bench can be switched. Measure a phone with "));
  const benchStart = document.createElement("code");
  benchStart.textContent = "gxb-operator combat bench start --account <uuid> --reason <text>";
  benchNote.append(benchStart, document.createTextNode(", then read "));
  const benchStatus = document.createElement("code");
  benchStatus.textContent = "gxb-operator combat bench status <bench_id>";
  benchNote.append(benchStatus, document.createTextNode(" and compare the phone with the server."));
  benchCard.append(benchTitle, benchNote);

  const clientCard = document.createElement("div");
  clientCard.className = "card card-body";
  const clientTitle = document.createElement("h2");
  clientTitle.className = "card-title";
  clientTitle.textContent = "Always on the player's device";
  const clientNote = document.createElement("p");
  clientNote.className = "module-help mb-0";
  clientNote.id = "battle-simulation-client-modes";
  clientCard.append(clientTitle, clientNote);

  container.append(heading, help, status, summary, tableCard, benchCard, clientCard);

  const state = { status: null, staged: new Map() };

  body.addEventListener("change", (event) => {
    const input = event.target;
    if (!(input instanceof HTMLInputElement) || input.type !== "radio" || state.status === null) {
      return;
    }
    stage(input.dataset.mode, input.value);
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
  }

  function configuredLabel(row) {
    if (row.configured === autoRoute) {
      return "Auto (set from CLI) - effective " + row.effective;
    }
    return row.configured;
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
      effective.textContent = row.effective;
      const choose = document.createElement("td");
      choose.append(routeChoice(row, "SERVER", "Server"), document.createTextNode(" "), routeChoice(row, "CLIENT", "Client"));
      if (row.reason) {
        const reason = document.createElement("div");
        reason.className = "hint";
        reason.textContent = row.reason;
        choose.append(reason);
      }
      line.append(name, key, configured, effective, choose);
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
    const autoState = typeof auto.state === "string" ? auto.state : "unknown";
    summary.textContent = "Tuning revision " + state.status.revision + " · default route " + present(document.default) +
      " · AUTO " + autoState + " (process-local, " + (auto.reset || "resets at restart") + ")";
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
    setStatus(status, "Loaded " + state.status.modes.length + " registered modes.", "");
  }

  function changeSummary(changes) {
    const parts = [];
    for (const [key, route] of changes) {
      const row = modeRow(key);
      parts.push((row === null ? key : row.name) + " " + (row === null ? "" : row.configured) + " -> " + route);
    }
    return "Change " + parts.length + " mode" + (parts.length === 1 ? ": " : "s: ") + parts.join("; ") + ".";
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
    const payload = JSON.parse(JSON.stringify(state.status.document));
    for (const [key, route] of changes) {
      payload.modes[key] = route;
    }
    apply.disabled = true;
    const reply = await request(routeSetCommand, commandBody(payload, confirmation, state.status.revision));
    await settle(reply, "Applied: " + changeSummary(changes));
  }

  async function resetToFactory() {
    if (state.status === null) {
      return;
    }
    const confirmation = await confirmAction({
      title: "Reset to factory",
      summary: "Write the factory document: every mode resolves on the server (default SERVER, no per-mode entries).",
      confirmLabel: "Reset to factory",
    });
    if (confirmation === null) {
      return;
    }
    reset.disabled = true;
    const reply = await request(routeResetCommand, commandBody({}, confirmation, state.status.revision));
    await settle(reply, "Reset to the factory document.");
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

function present(value) {
  return typeof value === "string" && value !== "" ? value : "unknown";
}
