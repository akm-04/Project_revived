"use strict";

import { confirmAction } from "../components/confirm_action.js";
import { mountExpandableList } from "../components/expandable_list.js";
import { formatTime, formatTimeText, pageHeader, setStatus } from "../components/format.js";
import { describeReply, request } from "../transport.js";

const inboxRead = "/agent/v1/reads/gm.list";
const answerCommand = "/agent/v1/commands/gm.answer";
const catcherCommand = "/agent/v1/commands/gm.catcher_mode";
const pageSize = 50;
const maximumAnswerLength = 4096;

const catcherModes = [
  { value: "off", label: "Off (automatic turned-off reply)" },
  { value: "allow-list", label: "Allow-list (listed account uids only)" },
  { value: "everyone", label: "Everyone" },
];

// renderPage is the GM screen on the T0087 contract: gm.list's questions[] as
// one exclusive expandable row each, the answer on the open row, and the
// catcher switch showing the mode gm.list reports (BR13).
export function renderPage(container, context) {
  container.replaceChildren();
  container.append(pageHeader(context.page.label));
  const help = document.createElement("p");
  help.className = "module-help";
  help.textContent = "Player questions from the in-game GM window, answered here and served in the in-game GM chat. The command catcher answers /get commands by mail.";
  const inbox = buildInbox();
  const catcher = buildCatcher();
  container.append(help, inbox.card, catcher.card);

  let list = null;
  list = mountExpandableList(inbox.body, {
    search: false,
    filters: [
      { id: "status", label: "Status", options: [
        { value: "all", text: "All questions" },
        { value: "unanswered", text: "Unanswered" },
        { value: "answered", text: "Answered" },
      ] },
      { id: "server_id", label: "Server id", type: "number", placeholder: "Any server" },
      { id: "player_id", label: "Player id", type: "number", placeholder: "Any player" },
    ],
    emptyText: "No GM questions match these filters.",
    load: (query) => loadQuestions(query, catcher),
    summary: questionSummary,
    detail: (row) => questionDetail(row, list),
  });

  catcher.mode.addEventListener("change", () => {
    catcher.allowListSection.hidden = catcher.mode.value !== "allow-list";
  });
  catcher.apply.addEventListener("click", () => {
    void submitCatcher(catcher, list);
  });
}

async function loadQuestions(query, catcher) {
  const parameters = new URLSearchParams();
  parameters.set("limit", String(pageSize));
  const status = query.filters.status || "all";
  if (status !== "all") {
    parameters.set("status", status);
  }
  const serverID = digitsOnly(query.filters.server_id);
  if (serverID !== "") {
    parameters.set("server_id", serverID);
  }
  const playerID = digitsOnly(query.filters.player_id);
  if (playerID !== "") {
    parameters.set("player_id", playerID);
  }
  if (query.after !== "") {
    parameters.set("cursor", query.after);
  }
  const reply = await request(inboxRead + "?" + parameters.toString());
  if (reply.unauthorized) {
    return { rows: [], next: "" };
  }
  if (!reply.ok) {
    throw new Error(describeReply(reply));
  }
  const body = reply.body && typeof reply.body === "object" ? reply.body : {};
  const questions = Array.isArray(body.questions) ? body.questions.filter((row) => row && typeof row === "object") : [];
  applyCatcherMode(catcher, body.catcher_mode, body.allow_list);
  return {
    rows: questions,
    next: typeof body.next_cursor === "string" ? body.next_cursor : "",
  };
}

function digitsOnly(value) {
  const text = typeof value === "string" ? value.trim() : "";
  return /^[0-9]+$/.test(text) ? text : "";
}

function questionSummary(row) {
  const answered = row.answered === true;
  const badges = [{ text: answered ? "answered" : "unanswered", tone: answered ? "green" : "grey" }];
  if (row.automatic === true) {
    badges.push({ text: "automatic", tone: "yellow" });
  }
  const message = presentText(row.message, "");
  const preview = message.length > 90 ? message.slice(0, 90) + "…" : message;
  return {
    title: presentText(row.player_name, "Player #" + presentText(row.player_id, "?")),
    subtitle: preview + " · Server #" + presentText(row.logical_server_id, "?") + " · " + presentText(row.account_uid, "unknown uid") + " · asked " + formatTimeText(row.asked_at),
    badges,
  };
}

function questionDetail(row, list) {
  const wrap = document.createElement("div");
  const facts = document.createElement("dl");
  facts.className = "row mb-2";
  appendFact(facts, "Player", presentText(row.player_name, "unknown"));
  appendFact(facts, "Player id", presentText(row.player_id, "unknown"));
  appendFact(facts, "Server", "#" + presentText(row.logical_server_id, "unknown"));
  appendFact(facts, "Account uid", presentText(row.account_uid, "unknown"));
  appendFactElement(facts, "Asked", formatTime(row.asked_at));
  if (row.answered === true) {
    appendFactElement(facts, "Answered", formatTime(row.answered_at));
  }
  wrap.append(facts);

  const messageLabel = document.createElement("div");
  messageLabel.className = "text-secondary";
  messageLabel.textContent = "Message";
  const message = document.createElement("pre");
  message.className = "component-output";
  message.textContent = presentText(row.message, "");
  wrap.append(messageLabel, message);

  if (row.answered === true) {
    const answerLabel = document.createElement("div");
    answerLabel.className = "text-secondary mt-2";
    answerLabel.textContent = row.automatic === true ? "Automatic answer" : "Stored answer";
    const answer = document.createElement("pre");
    answer.className = "component-output";
    answer.textContent = presentText(row.answer, "");
    wrap.append(answerLabel, answer);
  }

  const form = document.createElement("div");
  form.className = "mt-2";
  const label = document.createElement("label");
  label.className = "form-label";
  label.htmlFor = "gm-answer-" + row.question_id;
  label.textContent = row.answered === true ? "Replace the answer" : "Answer";
  const text = document.createElement("textarea");
  text.className = "form-control";
  text.id = "gm-answer-" + row.question_id;
  text.maxLength = maximumAnswerLength;
  const note = document.createElement("p");
  note.className = "hint";
  note.textContent = row.answered === true
    ? "This question already has an answer. Sending a new answer replaces it, and the audit keeps both."
    : "The player reads the answer in the in-game GM chat.";
  const button = document.createElement("button");
  button.type = "button";
  button.className = "btn btn-primary";
  button.textContent = row.answered === true ? "Replace answer" : "Send answer";
  const status = document.createElement("p");
  status.className = "status mt-2";
  status.setAttribute("role", "status");
  button.addEventListener("click", () => {
    void submitAnswer(row, text, status, button, list);
  });
  form.append(label, text, note, button, status);
  wrap.append(form);
  return wrap;
}

async function submitAnswer(row, text, status, button, list) {
  const answer = text.value.trim();
  if (answer === "") {
    setStatus(status, "Type an answer first.", "error");
    return;
  }
  if (answer.length > maximumAnswerLength) {
    setStatus(status, "The answer must hold at most " + maximumAnswerLength + " characters.", "error");
    return;
  }
  const replacing = row.answered === true;
  const confirmation = await confirmAction({
    title: replacing ? "Replace the GM answer" : "Answer the GM question",
    summary: replacing
      ? "The stored answer is replaced. The player reads the new answer in the in-game GM chat, and the audit keeps both answers."
      : "Send this answer to " + presentText(row.player_name, "the player") + ". It is stored as a GM answer row and served in the in-game GM chat.",
    confirmLabel: replacing ? "Replace answer" : "Send answer",
  });
  if (confirmation === null) {
    return;
  }
  button.disabled = true;
  const reply = await request(answerCommand, {
    method: "POST",
    body: {
      reason: confirmation.reason,
      semantic_key: confirmation.semantic_key,
      payload: { question_id: row.question_id, text: answer },
    },
  });
  button.disabled = false;
  if (reply.unauthorized) {
    return;
  }
  if (!reply.ok) {
    setStatus(status, describeReply(reply), "error");
    return;
  }
  const result = reply.body && typeof reply.body === "object" && reply.body.result && typeof reply.body.result === "object" ? reply.body.result : {};
  setStatus(status, result.replaced === true ? "Answer replaced." : "Answer saved.", "success");
  await list.reload();
}

function buildInbox() {
  const card = document.createElement("div");
  card.className = "card card-body";
  const heading = document.createElement("h2");
  heading.className = "card-title";
  heading.textContent = "Inbox";
  const hint = document.createElement("p");
  hint.className = "hint";
  hint.textContent = "Newest first. Open a row to read the whole question and answer it.";
  const body = document.createElement("div");
  card.append(heading, hint, body);
  return { card, body };
}

function buildCatcher() {
  const card = document.createElement("div");
  card.className = "card card-body";
  const heading = document.createElement("h2");
  heading.className = "card-title";
  heading.textContent = "Command catcher";
  const current = document.createElement("p");
  current.className = "hint";
  current.id = "gm-catcher-current";
  current.textContent = "Current mode: unknown";
  const label = document.createElement("label");
  label.className = "form-label";
  label.htmlFor = "gm-catcher-mode";
  label.textContent = "Mode";
  const mode = document.createElement("select");
  mode.className = "form-select";
  mode.id = "gm-catcher-mode";
  for (const choice of catcherModes) {
    const option = document.createElement("option");
    option.value = choice.value;
    option.textContent = choice.label;
    mode.append(option);
  }
  const allowListSection = document.createElement("div");
  allowListSection.hidden = true;
  const listLabel = document.createElement("label");
  listLabel.className = "form-label";
  listLabel.htmlFor = "gm-catcher-list";
  listLabel.textContent = "Allowed account uids (one per line)";
  const allowList = document.createElement("textarea");
  allowList.className = "form-control";
  allowList.id = "gm-catcher-list";
  const listHint = document.createElement("p");
  listHint.className = "hint";
  listHint.textContent = "Only these account uids reach the catcher. The stored list is loaded from the server; edit it and apply to change it.";
  allowListSection.append(listLabel, allowList, listHint);
  const apply = document.createElement("button");
  apply.type = "button";
  apply.className = "btn btn-primary";
  apply.id = "gm-catcher-apply";
  apply.textContent = "Apply catcher mode";
  const status = document.createElement("p");
  status.className = "status mt-2";
  status.setAttribute("role", "status");
  card.append(heading, current, label, mode, allowListSection, apply, status);
  const catcher = { card, current, mode, allowListSection, allowList, apply, status, synced: false, listEdited: false };
  allowList.addEventListener("input", () => {
    catcher.listEdited = true;
  });
  return catcher;
}

function applyCatcherMode(catcher, value, allowList) {
  const known = typeof value === "string" && catcherModes.some((choice) => choice.value === value);
  const mode = known ? value : "off";
  catcher.current.textContent = "Current mode: " + catcherModeLabel(value);
  if (!catcher.synced) {
    catcher.synced = true;
    catcher.mode.value = mode;
    catcher.allowListSection.hidden = mode !== "allow-list";
  }
  if (!catcher.listEdited) {
    catcher.allowList.value = Array.isArray(allowList) ? allowList.join("\n") : "";
  }
}

function catcherModeLabel(value) {
  const choice = catcherModes.find((candidate) => candidate.value === value);
  return choice === undefined ? "unknown" : choice.label;
}

async function submitCatcher(catcher, list) {
  catcher.status.textContent = "";
  const mode = catcher.mode.value;
  const players = splitUIDs(catcher.allowList.value);
  if (mode === "allow-list" && players.length === 0) {
    setStatus(catcher.status, "Allow-list mode needs at least one account uid.", "error");
    return;
  }
  const confirmation = await confirmAction({
    title: "Command catcher",
    summary: mode === "allow-list"
      ? "Only the " + players.length + " listed account uid(s) reach the catcher. Every other player gets the automatic turned-off reply."
      : mode === "everyone"
        ? "Every player reaches the catcher and can use its /get commands."
        : "Players get the automatic \"Functionality turned off!\" reply.",
    confirmLabel: "Apply mode",
  });
  if (confirmation === null) {
    return;
  }
  const payload = { mode };
  if (mode === "allow-list") {
    payload.players = players;
  }
  catcher.apply.disabled = true;
  const reply = await request(catcherCommand, {
    method: "POST",
    body: { reason: confirmation.reason, semantic_key: confirmation.semantic_key, payload },
  });
  catcher.apply.disabled = false;
  if (reply.unauthorized) {
    return;
  }
  if (!reply.ok) {
    setStatus(catcher.status, describeReply(reply), "error");
    return;
  }
  const result = reply.body && typeof reply.body === "object" && reply.body.result && typeof reply.body.result === "object" ? reply.body.result : {};
  catcher.listEdited = false;
  applyCatcherMode(catcher, result.mode || mode, result.players);
  setStatus(catcher.status, "Catcher mode is now " + catcherModeLabel(result.mode || mode) + ".", "success");
  await list.reload();
}

function splitUIDs(text) {
  return text.split(/[\s,]+/).map((token) => token.trim()).filter((token) => token !== "");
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
