"use strict";

import { confirmAction } from "../components/confirm_action.js";
import { mountExpandableList } from "../components/expandable_list.js";
import { pageHeader, setStatus } from "../components/format.js";
import { openPlayerPicker } from "../components/player_picker.js";
import { loadServers, mountServerPicker } from "../components/server_picker.js";
import { describeReply, request } from "../transport.js";

const guildsRead = "/agent/v1/reads/guild.list";
const guildPointsCommand = "/agent/v1/commands/guild.set_points";
const worldBossCommand = "/agent/v1/commands/worldboss.set_cycle";
const adventureCommand = "/agent/v1/commands/adventure.trigger";
const guildPageSize = 100;
const activityPointsMaximum = 280000;
const bossIDs = [10011, 10012, 10013, 10014, 10015];
const adventureIDs = [10001, 10002, 10003, 10004, 10005, 10006];
const fixedCycleSlots = 5;

// renderPage is the Guilds & World screen (BR16): guilds and their activity
// points per server, the world boss cycle, and the adventure debug trigger.
export function renderPage(container, context) {
  container.replaceChildren();
  container.append(pageHeader(context.page.label));
  const help = document.createElement("p");
  help.className = "module-help";
  help.textContent = "Guilds and their activity points per server, the world boss cycle for one or every server, and the debug adventure trigger.";
  const guilds = buildGuildsCard();
  const boss = buildWorldBossCard();
  const adventure = buildAdventureCard();
  container.append(help, guilds.card, boss.card, adventure.card);

  boss.mode.addEventListener("change", () => {
    renderBossInputs(boss);
  });
  boss.submit.addEventListener("click", () => {
    void submitWorldBoss(boss);
  });
  adventure.pick.addEventListener("click", () => {
    void chooseAdventurePlayer(adventure);
  });
  adventure.submit.addEventListener("click", () => {
    void triggerAdventure(adventure);
  });
  renderBossInputs(boss);
  boss.serverPicker = mountServerPicker(boss.serverHost, {
    includeGlobal: true,
    multiple: false,
    idPrefix: "world-server",
  });
  void initGuilds(guilds);
}

async function initGuilds(guilds) {
  const loaded = await loadServers();
  if (loaded.error !== "") {
    setStatus(guilds.status, loaded.error, "error");
    return;
  }
  if (loaded.servers.length === 0) {
    guilds.status.textContent = "No servers are registered.";
    return;
  }
  guilds.status.textContent = "";
  const options = loaded.servers.map((server) => ({
    value: String(server.server_id),
    text: "#" + server.server_id + " " + presentText(server.name, "unknown"),
  }));
  guilds.list = mountExpandableList(guilds.body, {
    search: "Guild name contains",
    filters: [{ id: "server", label: "Server", options }],
    emptyText: "No guilds match.",
    load: fetchGuilds,
    summary: guildSummary,
    detail: (row) => guildDetail(row, guilds.list),
  });
}

async function fetchGuilds(query) {
  const server = Number(query.filters.server);
  if (!Number.isInteger(server) || server <= 0) {
    return { rows: [], next: "" };
  }
  const page = query.after === "" ? 1 : Number(query.after);
  const parameters = new URLSearchParams();
  parameters.set("server", String(server));
  parameters.set("page", String(page));
  if (query.search !== "") {
    parameters.set("search", query.search);
  }
  const reply = await request(guildsRead + "?" + parameters.toString());
  if (reply.unauthorized) {
    return { rows: [], next: "" };
  }
  if (!reply.ok) {
    throw new Error(describeReply(reply));
  }
  const body = reply.body && typeof reply.body === "object" ? reply.body : {};
  const rows = Array.isArray(body.guilds) ? body.guilds.filter((row) => row && typeof row === "object") : [];
  const total = Number(body.total);
  const pageSize = Number.isFinite(Number(body.page_size)) && Number(body.page_size) > 0 ? Number(body.page_size) : guildPageSize;
  const more = Number.isFinite(total) && page * pageSize < total;
  return { rows, next: more ? String(page + 1) : "" };
}

function guildSummary(row) {
  const points = Number(row.activity_points);
  return {
    title: presentText(row.name, "Guild #" + presentText(row.guild_id, "?")),
    subtitle: "Level " + presentText(row.level, "?") + " · " + presentText(row.members, "?") + " members · leader " +
      presentText(row.leader_name, "unknown") + " (#" + presentText(row.leader_player_id, "?") + ")",
    badges: [{ text: (Number.isFinite(points) ? points : "unknown") + " activity points", tone: "grey" }],
  };
}

function guildDetail(row, list) {
  const wrap = document.createElement("div");
  const form = document.createElement("div");
  const label = document.createElement("label");
  label.className = "form-label";
  label.htmlFor = "guild-points-" + presentText(row.guild_id, "guild");
  label.textContent = "Activity points (0 to " + activityPointsMaximum + ")";
  const points = document.createElement("input");
  points.type = "number";
  points.className = "form-control";
  points.id = "guild-points-" + presentText(row.guild_id, "guild");
  points.min = "0";
  points.max = String(activityPointsMaximum);
  points.step = "1";
  points.value = presentText(row.activity_points, "0");
  const note = document.createElement("p");
  note.className = "hint";
  note.textContent = "The guild list and guild window show this value. Points below what members already earned this period are refused.";
  const button = document.createElement("button");
  button.type = "button";
  button.className = "btn btn-primary";
  button.textContent = "Set points";
  const status = document.createElement("p");
  status.className = "status mt-2";
  status.setAttribute("role", "status");
  button.addEventListener("click", () => {
    void setGuildPoints(row, points, button, status, list);
  });
  form.append(label, points, note, button, status);
  wrap.append(form);
  return wrap;
}

async function setGuildPoints(row, points, button, status, list) {
  status.textContent = "";
  const value = Number(points.value);
  if (!Number.isInteger(value) || value < 0 || value > activityPointsMaximum) {
    setStatus(status, "Activity points must be a whole number from 0 to " + activityPointsMaximum + ".", "error");
    return;
  }
  const confirmation = await confirmAction({
    title: "Set guild activity points",
    summary: "Set " + presentText(row.name, "the guild") + " to " + value + " activity points.",
    confirmLabel: "Set points",
  });
  if (confirmation === null) {
    return;
  }
  button.disabled = true;
  const reply = await request(guildPointsCommand, {
    method: "POST",
    body: {
      reason: confirmation.reason,
      semantic_key: confirmation.semantic_key,
      payload: { guild_id: Number(row.guild_id), points: value },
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
  setStatus(status, "Activity points set to " + value + ".", "success");
  await list.reload();
}

function buildGuildsCard() {
  const card = document.createElement("div");
  card.className = "card card-body";
  const heading = document.createElement("h2");
  heading.className = "card-title";
  heading.textContent = "Guilds";
  const hint = document.createElement("p");
  hint.className = "hint";
  hint.textContent = "Pick a server, search by guild name and open a row to set its activity points.";
  const body = document.createElement("div");
  const status = document.createElement("p");
  status.className = "status";
  status.setAttribute("role", "status");
  card.append(heading, hint, body, status);
  return { card, body, status, list: null };
}

function buildWorldBossCard() {
  const card = document.createElement("div");
  card.className = "card card-body";
  card.id = "world-boss";
  const heading = document.createElement("h2");
  heading.className = "card-title";
  heading.textContent = "World boss";
  const hint = document.createElement("p");
  hint.className = "hint";
  hint.textContent = "Default restores the shipped order. The current boss starts fresh when it changes: the running boss loses its courage and progress.";
  const modeLabel = document.createElement("label");
  modeLabel.className = "form-label";
  modeLabel.htmlFor = "world-boss-mode";
  modeLabel.textContent = "Mode";
  const mode = document.createElement("select");
  mode.className = "form-select";
  mode.id = "world-boss-mode";
  for (const choice of [
    { value: "default", text: "Default (shipped order)" },
    { value: "current_boss", text: "Set the current boss now" },
    { value: "fixed_cycle", text: "Fixed cycle order" },
  ]) {
    const option = document.createElement("option");
    option.value = choice.value;
    option.textContent = choice.text;
    mode.append(option);
  }
  const currentBossSection = document.createElement("div");
  currentBossSection.className = "mt-2";
  currentBossSection.id = "world-boss-current";
  const currentBossLabel = document.createElement("label");
  currentBossLabel.className = "form-label";
  currentBossLabel.htmlFor = "world-boss-current-boss";
  currentBossLabel.textContent = "Boss to start now";
  const currentBoss = bossSelect("world-boss-current-boss", true);
  currentBossSection.append(currentBossLabel, currentBoss);
  const fixedCycleSection = document.createElement("div");
  fixedCycleSection.className = "mt-2";
  fixedCycleSection.id = "world-boss-cycle";
  const cycleLabel = document.createElement("div");
  cycleLabel.className = "form-label";
  cycleLabel.textContent = "Boss order (slot 1 plays first; leave a slot empty to stop)";
  fixedCycleSection.append(cycleLabel);
  const slots = [];
  for (let index = 0; index < fixedCycleSlots; index += 1) {
    const slotLabel = document.createElement("label");
    slotLabel.className = "form-label mt-1";
    slotLabel.htmlFor = "world-boss-slot-" + (index + 1);
    slotLabel.textContent = "Slot " + (index + 1);
    const slot = bossSelect("world-boss-slot-" + (index + 1), false);
    fixedCycleSection.append(slotLabel, slot);
    slots.push(slot);
  }
  const scopeLabel = document.createElement("div");
  scopeLabel.className = "form-label mt-3";
  scopeLabel.textContent = "Servers";
  const serverHost = document.createElement("div");
  serverHost.id = "world-boss-servers";
  const submit = document.createElement("button");
  submit.type = "button";
  submit.className = "btn btn-primary mt-2";
  submit.id = "world-boss-submit";
  submit.textContent = "Apply world boss change";
  const status = document.createElement("p");
  status.className = "status mt-2";
  status.id = "world-boss-status";
  status.setAttribute("role", "status");
  card.append(heading, hint, modeLabel, mode, currentBossSection, fixedCycleSection, scopeLabel, serverHost, submit, status);
  return { card, mode, currentBossSection, currentBoss, fixedCycleSection, slots, serverHost, submit, status, serverPicker: null };
}

function bossSelect(identifier, required) {
  const select = document.createElement("select");
  select.className = "form-select";
  select.id = identifier;
  const placeholder = document.createElement("option");
  placeholder.value = "";
  placeholder.textContent = required ? "Choose a boss" : "None";
  select.append(placeholder);
  for (const identifierValue of bossIDs) {
    const option = document.createElement("option");
    option.value = String(identifierValue);
    option.textContent = "Boss " + identifierValue;
    select.append(option);
  }
  return select;
}

function renderBossInputs(boss) {
  const mode = boss.mode.value;
  boss.currentBossSection.hidden = mode !== "current_boss";
  boss.fixedCycleSection.hidden = mode !== "fixed_cycle";
}

function worldBossCycleIDs(boss) {
  if (boss.mode.value === "current_boss") {
    const value = Number(boss.currentBoss.value);
    return Number.isInteger(value) && value > 0 ? [value] : [];
  }
  if (boss.mode.value !== "fixed_cycle") {
    return [];
  }
  return boss.slots
    .map((slot) => Number(slot.value))
    .filter((value) => Number.isInteger(value) && value > 0);
}

async function submitWorldBoss(boss) {
  boss.status.textContent = "";
  const scope = boss.serverPicker.value();
  if (!scope.global && scope.server_ids.length !== 1) {
    setStatus(boss.status, "Choose one server or all servers.", "error");
    return;
  }
  const cycle = worldBossCycleIDs(boss);
  if (boss.mode.value === "current_boss" && cycle.length !== 1) {
    setStatus(boss.status, "Choose the boss to start now.", "error");
    return;
  }
  if (boss.mode.value === "fixed_cycle") {
    if (cycle.length === 0) {
      setStatus(boss.status, "Choose at least one boss for the fixed cycle.", "error");
      return;
    }
    if (new Set(cycle).size !== cycle.length) {
      setStatus(boss.status, "A boss appears twice in the fixed cycle.", "error");
      return;
    }
  }
  const scopeText = scope.global ? "every server" : "server #" + scope.server_ids[0];
  const confirmation = await confirmAction({
    title: "Apply the world boss change",
    summary: "Set the world boss to " + worldBossModeText(boss.mode.value) + " on " + scopeText +
      (cycle.length === 0 ? "." : " with bosses " + cycle.join(", ") + ".") +
      " Changing the current boss resets the running boss: its courage and progress are lost.",
    confirmLabel: "Apply change",
  });
  if (confirmation === null) {
    return;
  }
  const payload = { mode: boss.mode.value };
  if (scope.global) {
    payload.all = true;
  } else {
    payload.server = Number(scope.server_ids[0]);
  }
  if (cycle.length > 0) {
    payload.boss_ids = cycle;
  }
  boss.submit.disabled = true;
  const reply = await request(worldBossCommand, {
    method: "POST",
    body: { reason: confirmation.reason, semantic_key: confirmation.semantic_key, payload },
  });
  boss.submit.disabled = false;
  if (reply.unauthorized) {
    return;
  }
  if (!reply.ok) {
    setStatus(boss.status, describeReply(reply), "error");
    return;
  }
  const body = reply.body && typeof reply.body === "object" ? reply.body : {};
  const result = body.result && typeof body.result === "object" ? body.result : {};
  const servers = Array.isArray(result.servers) ? result.servers : [];
  setStatus(boss.status, describeWorldBossReply(servers), "success");
}

function describeWorldBossReply(servers) {
  if (servers.length === 0) {
    return "The world boss change was applied.";
  }
  const lines = servers.map((entry) => "#" + presentText(entry.server_id, "?") + ": " +
    worldBossModeText(presentText(entry.mode, "")) + ", boss " + presentText(entry.current_boss, "unknown"));
  return "Applied to " + servers.length + " server(s): " + lines.join("; ") + ".";
}

function worldBossModeText(mode) {
  if (mode === "default") {
    return "the shipped order";
  }
  if (mode === "current_boss") {
    return "the chosen current boss";
  }
  if (mode === "fixed_cycle") {
    return "the fixed cycle";
  }
  return "unknown";
}

function buildAdventureCard() {
  const card = document.createElement("div");
  card.className = "card card-body";
  card.id = "adventure-trigger";
  const heading = document.createElement("h2");
  heading.className = "card-title";
  heading.textContent = "Adventure trigger (debug)";
  const hint = document.createElement("p");
  hint.className = "hint";
  hint.textContent = "Debug action: force the next Adventure event for one player, bypassing the source trigger rate.";
  const pick = document.createElement("button");
  pick.type = "button";
  pick.className = "btn btn-outline-secondary btn-sm";
  pick.id = "adventure-pick-player";
  pick.textContent = "Choose player";
  const playerSummary = document.createElement("p");
  playerSummary.className = "hint mb-0";
  playerSummary.id = "adventure-player";
  playerSummary.textContent = "No player chosen.";
  const eventLabel = document.createElement("label");
  eventLabel.className = "form-label mt-2";
  eventLabel.htmlFor = "adventure-event";
  eventLabel.textContent = "Adventure event";
  const event = document.createElement("select");
  event.className = "form-select";
  event.id = "adventure-event";
  const nextEvent = document.createElement("option");
  nextEvent.value = "";
  nextEvent.textContent = "Server chooses the next idle event";
  event.append(nextEvent);
  for (const identifierValue of adventureIDs) {
    const option = document.createElement("option");
    option.value = String(identifierValue);
    option.textContent = "Event " + identifierValue;
    event.append(option);
  }
  const submit = document.createElement("button");
  submit.type = "button";
  submit.className = "btn btn-primary mt-2";
  submit.id = "adventure-submit";
  submit.textContent = "Trigger adventure";
  const status = document.createElement("p");
  status.className = "status mt-2";
  status.id = "adventure-status";
  status.setAttribute("role", "status");
  card.append(heading, hint, pick, playerSummary, eventLabel, event, submit, status);
  return { card, pick, playerSummary, event, submit, status, player: null };
}

async function chooseAdventurePlayer(adventure) {
  const players = await openPlayerPicker({ title: "Adventure trigger player", single: true });
  if (players === null || players.length !== 1) {
    return;
  }
  adventure.player = players[0];
  adventure.playerSummary.textContent = "Player: " + presentText(adventure.player.name, "unknown") +
    " (#" + presentText(adventure.player.player_id, "?") + ") on server #" + presentText(adventure.player.server_id, "?");
}

async function triggerAdventure(adventure) {
  adventure.status.textContent = "";
  if (adventure.player === null) {
    setStatus(adventure.status, "Choose a player first.", "error");
    return;
  }
  const eventID = adventure.event.value === "" ? 0 : Number(adventure.event.value);
  const confirmation = await confirmAction({
    title: "Trigger an adventure event",
    summary: "Debug action: force " + (eventID === 0 ? "the next idle adventure event" : "adventure event " + eventID) +
      " for " + presentText(adventure.player.name, "the player") + " (#" + presentText(adventure.player.player_id, "?") + ").",
    confirmLabel: "Trigger event",
  });
  if (confirmation === null) {
    return;
  }
  const payload = { player_id: Number(adventure.player.player_id) };
  if (eventID !== 0) {
    payload.adventure_id = eventID;
  }
  adventure.submit.disabled = true;
  const reply = await request(adventureCommand, {
    method: "POST",
    body: { reason: confirmation.reason, semantic_key: confirmation.semantic_key, payload },
  });
  adventure.submit.disabled = false;
  if (reply.unauthorized) {
    return;
  }
  if (!reply.ok) {
    setStatus(adventure.status, describeReply(reply), "error");
    return;
  }
  const body = reply.body && typeof reply.body === "object" ? reply.body : {};
  const result = body.result && typeof body.result === "object" ? body.result : {};
  setStatus(adventure.status, "Triggered adventure event " + presentText(result.event_type, eventID === 0 ? "unknown" : eventID) +
    " for player #" + presentText(result.player_id, adventure.player.player_id) + ".", "success");
}

function presentText(value, fallback) {
  if (value === undefined || value === null || value === "") {
    return fallback;
  }
  return String(value);
}
