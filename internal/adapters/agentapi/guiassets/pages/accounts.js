"use strict";

import { confirmAction } from "../components/confirm_action.js";
import { mountExpandableList } from "../components/expandable_list.js";
import { formatTime, formatTimeText, pageHeader, setStatus } from "../components/format.js";
import { openPlayerPicker } from "../components/player_picker.js";
import { mountServerPicker } from "../components/server_picker.js";
import { describeReply, request } from "../transport.js";

const loginsRead = "/agent/v1/reads/accounts.logins";
const setPasswordCommand = "/agent/v1/commands/accounts.set_password";
const cloneCommand = "/agent/v1/commands/accounts.clone";
const pageSize = 50;
const passwordMinimumLength = 6;
const passwordMaximumLength = 128;

// renderPage is the Accounts screen (BR15): the logins list with search and
// paging, the per-login password change, and the account clone form.
export function renderPage(container, context) {
  container.replaceChildren();
  container.append(pageHeader(context.page.label));
  const help = document.createElement("p");
  help.className = "module-help";
  help.textContent = "Player logins with their account and characters. Setting a password ends that account's live sessions; cloning copies one player's own progress into a new account and character.";
  const logins = buildLogins();
  const clone = buildClone();
  container.append(help, logins.card, clone.card);

  let list = null;
  list = mountExpandableList(logins.body, {
    search: "Login contains",
    emptyText: "No logins match.",
    load: (query) => loadLogins(query),
    summary: loginSummary,
    detail: (row) => loginDetail(row, list),
  });

  ensureServerPicker(clone);
  clone.pick.addEventListener("click", () => {
    void chooseSource(clone);
  });
  clone.submit.addEventListener("click", () => {
    void cloneAccount(clone);
  });
}

async function loadLogins(query) {
  const parameters = new URLSearchParams();
  parameters.set("limit", String(pageSize));
  if (query.search !== "") {
    parameters.set("login", query.search);
  }
  if (query.after !== "") {
    parameters.set("cursor", query.after);
  }
  const reply = await request(loginsRead + "?" + parameters.toString());
  if (reply.unauthorized) {
    return { rows: [], next: "" };
  }
  if (!reply.ok) {
    throw new Error(describeReply(reply));
  }
  const body = reply.body && typeof reply.body === "object" ? reply.body : {};
  const rows = Array.isArray(body.logins) ? body.logins.filter((row) => row && typeof row === "object") : [];
  return {
    rows,
    next: typeof body.next_after === "string" ? body.next_after : "",
  };
}

function accountKindText(value) {
  if (value === "guest") {
    return "Guest";
  }
  if (value === "normal") {
    return "Password login";
  }
  return presentText(value, "unknown");
}

function loginSummary(row) {
  const kind = presentText(row.kind, "");
  const badges = [];
  if (kind === "guest") {
    badges.push({ text: "guest", tone: "yellow" });
  } else if (kind !== "") {
    badges.push({ text: "password login", tone: "grey" });
  }
  return {
    title: presentText(row.login, "unknown login"),
    subtitle: presentText(row.account_uid, "unknown account") + " · created " + formatTimeText(row.created_at),
    badges,
  };
}

function loginDetail(row, list) {
  const wrap = document.createElement("div");
  const facts = document.createElement("dl");
  facts.className = "row mb-2";
  appendFact(facts, "Login", presentText(row.login, "unknown"));
  appendFact(facts, "Account uid", presentText(row.account_uid, "unknown"));
  appendFact(facts, "Kind", accountKindText(row.kind));
  appendFactElement(facts, "Created", formatTime(row.created_at));
  appendFactElement(facts, "Password changed", formatTime(row.password_changed_at));
  const players = Array.isArray(row.players) ? row.players : [];
  appendFact(facts, "Characters", players.length === 0
    ? "none"
    : players.map((player) => "player #" + presentText(player.player_id, "?") + " on server #" + presentText(player.server_id, "?")).join(", "));
  wrap.append(facts);

  const form = document.createElement("div");
  form.className = "mt-2";
  const heading = document.createElement("h3");
  heading.className = "module-title";
  heading.textContent = "Set password";
  const passwordLabel = document.createElement("label");
  passwordLabel.className = "form-label";
  passwordLabel.htmlFor = "accounts-password-" + presentText(row.account_uid, "account");
  passwordLabel.textContent = "New password (" + passwordMinimumLength + " to " + passwordMaximumLength + " characters)";
  const password = document.createElement("input");
  password.type = "password";
  password.className = "form-control";
  password.id = "accounts-password-" + presentText(row.account_uid, "account");
  password.autocomplete = "new-password";
  const repeatLabel = document.createElement("label");
  repeatLabel.className = "form-label mt-2";
  repeatLabel.htmlFor = "accounts-password-repeat-" + presentText(row.account_uid, "account");
  repeatLabel.textContent = "Repeat password";
  const repeat = document.createElement("input");
  repeat.type = "password";
  repeat.className = "form-control";
  repeat.id = "accounts-password-repeat-" + presentText(row.account_uid, "account");
  repeat.autocomplete = "new-password";
  const note = document.createElement("p");
  note.className = "hint";
  note.textContent = "Every live session of this account ends after the change. The password is never shown again.";
  const button = document.createElement("button");
  button.type = "button";
  button.className = "btn btn-primary";
  button.textContent = "Set password";
  const status = document.createElement("p");
  status.className = "status mt-2";
  status.setAttribute("role", "status");
  button.addEventListener("click", () => {
    void setPassword(row, password, repeat, button, status, list);
  });
  form.append(heading, passwordLabel, password, repeatLabel, repeat, note, button, status);
  wrap.append(form);
  return wrap;
}

async function setPassword(row, password, repeat, button, status, list) {
  status.textContent = "";
  const value = password.value;
  if ([...value].length < passwordMinimumLength || [...value].length > passwordMaximumLength) {
    setStatus(status, "The password must be " + passwordMinimumLength + " to " + passwordMaximumLength + " characters.", "error");
    return;
  }
  if (value !== repeat.value) {
    setStatus(status, "The two passwords do not match.", "error");
    return;
  }
  const confirmation = await confirmAction({
    title: "Set the password for " + presentText(row.login, "this login"),
    summary: "Change this login's password and end every live session of its account. The password is never shown in the tool log or the reply.",
    confirmLabel: "Set password",
  });
  if (confirmation === null) {
    return;
  }
  button.disabled = true;
  const reply = await request(setPasswordCommand, {
    method: "POST",
    body: {
      reason: confirmation.reason,
      semantic_key: confirmation.semantic_key,
      payload: { login: presentText(row.login, ""), password: value },
    },
  });
  password.value = "";
  repeat.value = "";
  button.disabled = false;
  if (reply.unauthorized) {
    return;
  }
  if (!reply.ok) {
    setStatus(status, describeReply(reply), "error");
    return;
  }
  const result = reply.body && typeof reply.body === "object" && reply.body.result && typeof reply.body.result === "object" ? reply.body.result : {};
  const revoked = Number.isFinite(Number(result.revoked)) ? result.revoked : "0";
  setStatus(status, "Password changed; " + revoked + " live session(s) ended.", "success");
  await list.reload();
}

function buildLogins() {
  const card = document.createElement("div");
  card.className = "card card-body";
  const heading = document.createElement("h2");
  heading.className = "card-title";
  heading.textContent = "Logins";
  const hint = document.createElement("p");
  hint.className = "hint";
  hint.textContent = "Search by login text and open a row to change its password.";
  const body = document.createElement("div");
  card.append(heading, hint, body);
  return { card, body };
}

function buildClone() {
  const card = document.createElement("div");
  card.className = "card card-body";
  card.id = "accounts-clone";
  const heading = document.createElement("h2");
  heading.className = "card-title";
  heading.textContent = "Clone an account";
  const help = document.createElement("p");
  help.className = "module-help";
  help.textContent = "Copy one player's own progress into a new account, login and character on a chosen server. Shared data (guild, friends, rankings) stays with the source player.";
  const sourceRow = document.createElement("div");
  sourceRow.className = "mb-3";
  const pick = document.createElement("button");
  pick.type = "button";
  pick.className = "btn btn-outline-secondary btn-sm";
  pick.id = "accounts-clone-pick-source";
  pick.textContent = "Choose source player";
  const sourceSummary = document.createElement("p");
  sourceSummary.className = "hint mb-0";
  sourceSummary.id = "accounts-clone-source";
  sourceSummary.textContent = "No source player chosen.";
  sourceRow.append(pick, sourceSummary);
  const serverHost = document.createElement("div");
  serverHost.className = "mb-3";
  serverHost.id = "accounts-clone-server";
  const fields = document.createElement("div");
  fields.className = "row g-2";
  const login = labeledInput(fields, "accounts-clone-login", "New login", "text");
  login.autocomplete = "off";
  const name = labeledInput(fields, "accounts-clone-name", "New character name", "text");
  name.maxLength = 16;
  name.autocomplete = "off";
  const password = labeledInput(fields, "accounts-clone-password", "New password", "password");
  password.autocomplete = "new-password";
  const repeat = labeledInput(fields, "accounts-clone-repeat", "Repeat password", "password");
  repeat.autocomplete = "new-password";
  const submit = document.createElement("button");
  submit.type = "button";
  submit.className = "btn btn-primary mt-2";
  submit.id = "accounts-clone-submit";
  submit.textContent = "Clone account";
  const status = document.createElement("p");
  status.className = "status mt-2";
  status.id = "accounts-clone-status";
  status.setAttribute("role", "status");
  card.append(heading, help, sourceRow, serverHost, fields, submit, status);
  return { card, pick, sourceSummary, serverHost, login, name, password, repeat, submit, status, source: null, serverPicker: null };
}

function ensureServerPicker(clone) {
  if (clone.serverPicker !== null) {
    return;
  }
  clone.serverPicker = mountServerPicker(clone.serverHost, {
    includeGlobal: false,
    multiple: false,
    idPrefix: "accounts-clone-server",
  });
}

async function chooseSource(clone) {
  const players = await openPlayerPicker({ title: "Clone source player", single: true });
  if (players === null || players.length !== 1) {
    return;
  }
  clone.source = players[0];
  clone.sourceSummary.textContent = "Source: " + presentText(clone.source.name, "unknown") + " (#" + presentText(clone.source.player_id, "?") + ") on server #" + presentText(clone.source.server_id, "?");
}

async function cloneAccount(clone) {
  clone.status.textContent = "";
  if (clone.source === null) {
    setStatus(clone.status, "Choose a source player first.", "error");
    return;
  }
  const serverValue = clone.serverPicker.value();
  if (serverValue.global || serverValue.server_ids.length !== 1) {
    setStatus(clone.status, "Choose the target server.", "error");
    return;
  }
  const login = clone.login.value.trim();
  if (login === "") {
    setStatus(clone.status, "Enter a login for the new account.", "error");
    return;
  }
  const name = clone.name.value.trim();
  if (name === "") {
    setStatus(clone.status, "Enter a character name for the clone.", "error");
    return;
  }
  const password = clone.password.value;
  if ([...password].length < passwordMinimumLength || [...password].length > passwordMaximumLength) {
    setStatus(clone.status, "The password must be " + passwordMinimumLength + " to " + passwordMaximumLength + " characters.", "error");
    return;
  }
  if (password !== clone.repeat.value) {
    setStatus(clone.status, "The two passwords do not match.", "error");
    return;
  }
  const confirmation = await confirmAction({
    title: "Clone the account",
    summary: "Copy " + presentText(clone.source.name, "the source player") + " (#" + presentText(clone.source.player_id, "?") +
      ") into " + name + " with login " + login + " on server #" + serverValue.server_ids[0] + ". Shared data stays with the source.",
    confirmLabel: "Clone account",
  });
  if (confirmation === null) {
    return;
  }
  clone.submit.disabled = true;
  const reply = await request(cloneCommand, {
    method: "POST",
    body: {
      reason: confirmation.reason,
      semantic_key: confirmation.semantic_key,
      payload: {
        source_player_id: Number(clone.source.player_id),
        target_server: Number(serverValue.server_ids[0]),
        login,
        password,
        name,
      },
    },
  });
  clone.password.value = "";
  clone.repeat.value = "";
  clone.submit.disabled = false;
  if (reply.unauthorized) {
    return;
  }
  if (!reply.ok) {
    setStatus(clone.status, describeReply(reply), "error");
    return;
  }
  const result = reply.body && typeof reply.body === "object" && reply.body.result && typeof reply.body.result === "object" ? reply.body.result : {};
  const rows = Number.isFinite(Number(result.rows)) ? ", " + result.rows + " rows copied" : "";
  setStatus(clone.status, "Created player #" + presentText(result.player_id, "?") + " " + presentText(result.name, name) +
    " on server #" + presentText(result.logical_server_id, serverValue.server_ids[0]) + rows + ".", "success");
}

function labeledInput(container, identifier, label, type) {
  const column = document.createElement("div");
  column.className = "col-12 col-md-6";
  const element = document.createElement("label");
  element.className = "form-label";
  element.htmlFor = identifier;
  element.textContent = label;
  const input = document.createElement("input");
  input.type = type;
  input.className = "form-control";
  input.id = identifier;
  column.append(element, input);
  container.append(column);
  return input;
}

function appendFact(list, label, value) {
  const term = document.createElement("dt");
  term.className = "col-sm-3 text-secondary";
  term.textContent = label;
  const cell = document.createElement("dd");
  cell.className = "col-sm-9";
  cell.textContent = value;
  list.append(term, cell);
}

function appendFactElement(list, label, value) {
  const term = document.createElement("dt");
  term.className = "col-sm-3 text-secondary";
  term.textContent = label;
  const cell = document.createElement("dd");
  cell.className = "col-sm-9";
  cell.append(value);
  list.append(term, cell);
}

function presentText(value, fallback) {
  if (value === undefined || value === null || value === "") {
    return fallback;
  }
  return String(value);
}
