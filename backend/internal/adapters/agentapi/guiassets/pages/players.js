"use strict";

import { describeReply, request } from "../transport.js";
import { confirmAction } from "../components/confirm_action.js";
import { formatTime, pageHeader, setStatus } from "../components/format.js";
import { mountServerPicker } from "../components/server_picker.js";
import { createTargetPicker } from "../target_picker.js";
import { stateText } from "../state_text.js";

const onlineRead = "/agent/v1/reads/session.online";
const findRead = "/agent/v1/reads/player.find";
const summaryRead = "/agent/v1/reads/player.summary";
const inventoryRead = "/agent/v1/reads/player.inventory";
const heroesRead = "/agent/v1/reads/player.heroes";
const heroSetCommand = "/agent/v1/commands/player.hero.set";
const serverListRead = "/agent/v1/reads/server.list";
const logoutCommand = "/agent/v1/commands/session.logout";
const logoutAllCommand = "/agent/v1/commands/session.logout_all";
const renameCommand = "/agent/v1/commands/player.rename";
const removeItemsCommand = "/agent/v1/commands/player.remove_items";
const setLevelCommand = "/agent/v1/commands/player.set_level";
const setVIPCommand = "/agent/v1/commands/player.set_vip";
const pageSize = 50;
const removeItemsMaximum = 1000000;

// renderPage is the online-players view (G8): paged session.online, a server
// filter, player.find search, player.summary on a row click, and the three
// logout scopes with the backend's hold default (G11).
export function renderPage(container, context) {
  container.replaceChildren();
  container.append(pageHeader(context.page.label));
  const help = document.createElement("p");
  help.className = "module-help";
  help.textContent = "Live sessions, player search and logout by player, server or all servers.";
  const refresh = actionButton("Refresh online", true, "players-refresh");
  const status = document.createElement("p");
  status.className = "status";
  status.id = "players-status";
  status.setAttribute("role", "status");
  const renameStatus = paragraph("status", "");
  renameStatus.id = "players-rename-status";
  renameStatus.setAttribute("role", "status");
  const overview = document.createElement("div");
  overview.className = "row g-2";
  overview.id = "players-overview";
  const selectedCount = overviewCard("Selected players", "0");
  selectedCount.value.id = "players-selected-count";
  const onlineCard = overviewCard("Players online", "unknown");
  onlineCard.value.id = "players-online-count";
  const serverCard = overviewCard("Registered servers", "unknown");
  serverCard.value.id = "players-server-count";
  overview.append(onlineCard.card, serverCard.card, selectedCount.card);

  const filterSection = section("card card-body mt-3");
  const filterTitle = document.createElement("h3");
  filterTitle.className = "card-title";
  filterTitle.textContent = "Online server filter";
  const filterHost = document.createElement("div");
  filterHost.id = "players-filter";
  filterSection.append(filterTitle, filterHost);

  const onlineSection = section("card card-body mt-3");
  const onlineTitle = document.createElement("h3");
  onlineTitle.className = "card-title";
  onlineTitle.textContent = "Online players";
  const onlineStatus = paragraph("module-help", "Loading live sessions…");
  onlineStatus.id = "players-online-status";
  const onlineTable = document.createElement("div");
  onlineTable.className = "player-table-scroll table-responsive";
  onlineTable.id = "players-online-table";
  const loadMore = actionButton("Load more", false, "players-online-more");
  loadMore.hidden = true;
  onlineSection.append(onlineTitle, onlineStatus, onlineTable, loadMore);

  const searchSection = section("card card-body mt-3");
  const searchTitle = document.createElement("h3");
  searchTitle.className = "card-title";
  searchTitle.textContent = "Find a player";
  const searchFields = document.createElement("div");
  searchFields.className = "row g-2 mb-2";
  const uidInput = labeledInput(searchFields, "players-search-uid", "Account uid");
  const nameInput = labeledInput(searchFields, "players-search-name", "Name prefix");
  const searchButton = actionButton("Search", true, "players-search-button");
  const searchActions = document.createElement("div");
  searchActions.className = "btn-list mb-2";
  searchActions.append(searchButton);
  const searchStatus = paragraph("module-help", "");
  searchStatus.id = "players-search-status";
  const searchTable = document.createElement("div");
  searchTable.className = "player-table-scroll table-responsive";
  searchTable.id = "players-search-table";
  searchSection.append(searchTitle, searchFields, searchActions, searchStatus, searchTable);

  const summarySection = section("card card-body mt-3");
  const summaryTitle = document.createElement("h3");
  summaryTitle.className = "card-title";
  summaryTitle.textContent = "Player summary";
  const summaryStatus = paragraph("module-help", "Click a player row, or select it, to load its summary.");
  summaryStatus.id = "players-summary-status";
  const summaryHost = document.createElement("div");
  summaryHost.id = "players-summary";
  summarySection.append(summaryTitle, summaryStatus, summaryHost);

  const progression = buildProgressionCard();
  const heroesSection = section("card card-body mt-3");
  const heroesTitle = document.createElement("h3");
  heroesTitle.className = "card-title";
  heroesTitle.textContent = "Heroes";
  const heroesHelp = paragraph("module-help", "Set one hero's level, star or color for the selected player. Awakening is not editable here: it follows objective progress. The player sees the change after relog.");
  const heroesStatus = paragraph("module-help", "Click a player row to load its heroes.");
  heroesStatus.id = "players-heroes-status";
  const heroesHost = document.createElement("div");
  heroesHost.id = "players-heroes";
  heroesSection.append(heroesTitle, heroesHelp, heroesStatus, heroesHost);

  const inventorySection = section("card card-body mt-3");
  const inventoryTitle = document.createElement("h3");
  inventoryTitle.className = "card-title";
  inventoryTitle.textContent = "Inventory";
  const inventoryHelp = paragraph("module-help", "Bag stacks, currencies and regenerating resources of the selected player. A removal settles every line in one transaction; a line above the held amount refuses the whole removal.");
  const inventoryActions = document.createElement("div");
  inventoryActions.className = "btn-list mb-2";
  const inventoryGrant = actionButton("Grant resources", false, "players-inventory-grant");
  inventoryGrant.disabled = true;
  const inventoryLogoutLabel = document.createElement("label");
  inventoryLogoutLabel.className = "form-check form-check-inline";
  const inventoryLogout = document.createElement("input");
  inventoryLogout.type = "checkbox";
  inventoryLogout.className = "form-check-input";
  inventoryLogout.id = "players-inventory-logout";
  inventoryLogout.checked = true;
  const inventoryLogoutText = document.createElement("span");
  inventoryLogoutText.className = "form-check-label";
  inventoryLogoutText.textContent = "Log the player out after removal so the client shows the new values";
  inventoryLogoutLabel.append(inventoryLogout, inventoryLogoutText);
  inventoryActions.append(inventoryGrant, inventoryLogoutLabel);
  const inventoryStatus = paragraph("module-help", "Click a player row to load its inventory.");
  inventoryStatus.id = "players-inventory-status";
  const inventoryHost = document.createElement("div");
  inventoryHost.id = "players-inventory";
  inventorySection.append(inventoryTitle, inventoryHelp, inventoryActions, inventoryStatus, inventoryHost);

  const logoutSection = section("card card-body mt-3");
  const logoutTitle = document.createElement("h3");
  logoutTitle.className = "card-title";
  logoutTitle.textContent = "Logout";
  const holdDefault = holdDefaultSeconds(context.modules);
  const holdRow = document.createElement("div");
  holdRow.className = "row g-2 mb-3";
  const holdColumn = document.createElement("div");
  holdColumn.className = "col-md-3";
  const holdLabel = document.createElement("label");
  holdLabel.className = "form-label";
  holdLabel.htmlFor = "players-hold-seconds";
  holdLabel.textContent = "Hold seconds";
  const holdInput = document.createElement("input");
  holdInput.type = "number";
  holdInput.className = "form-control";
  holdInput.id = "players-hold-seconds";
  holdInput.min = "0";
  if (holdDefault !== null) {
    holdInput.value = String(holdDefault);
  }
  const holdHint = paragraph("hint", holdDefault === null ? "The backend did not report a hold default (unknown)." : "Backend default: " + holdDefault + " s.");
  holdHint.id = "players-hold-hint";
  holdColumn.append(holdLabel, holdInput, holdHint);
  holdRow.append(holdColumn);

  const targetHost = document.createElement("div");
  targetHost.id = "players-logout-target";
  const logoutButton = actionButton("Log out", true, "players-logout-run");
  const logoutResult = resultBox("players-logout-result");
  logoutSection.append(logoutTitle, holdRow, targetHost, logoutButton, logoutResult);

  const resetSection = buildResetCounters();

  container.append(help, refresh, status, renameStatus, overview, filterSection, onlineSection, searchSection, summarySection, progression.section, heroesSection, inventorySection, logoutSection, resetSection);

  const state = {
    serverFilter: { global: true, server_ids: [] },
    onlineRows: [],
    onlineAfter: "",
    onlineRequest: 0,
    onlineTable,
    onlineStatus,
    onlineMore: loadMore,
    searchRequest: 0,
    selected: new Map(),
    selectedCount: selectedCount.value,
    summaryStatus,
    summaryHost,
    summaryRequest: 0,
    inventoryStatus,
    inventoryHost,
    inventoryLogout,
    inventoryGrant,
    inventoryPlayer: null,
    inventoryRequest: 0,
    heroesPlayer: null,
    heroesRows: [],
    heroesRequest: 0,
    heroesStatus,
    heroesHost,
    searchRows: [],
    searchTable,
    renameStatus,
    progression,
  };
  progression.state = state;
  const logoutTarget = createTargetPicker(targetHost, {
    idPrefix: "players-logout",
    selectedPlayers: () => Array.from(state.selected.values()),
  });
  state.refreshTarget = () => logoutTarget.refresh();

  mountServerPicker(filterHost, {
    includeGlobal: true,
    multiple: false,
    idPrefix: "players-filter",
    onChange: (value) => {
      state.serverFilter = value;
      void loadOnline(state, onlineStatus, onlineTable, loadMore, true);
    },
  });
  refresh.addEventListener("click", () => {
    void loadOverview(onlineCard.value, serverCard.value, status);
    void loadOnline(state, onlineStatus, onlineTable, loadMore, true);
  });
  loadMore.addEventListener("click", () => {
    void loadOnline(state, onlineStatus, onlineTable, loadMore, false);
  });
  searchButton.addEventListener("click", () => {
    void runSearch(uidInput, nameInput, state, searchStatus, searchTable);
  });
  uidInput.addEventListener("keydown", (event) => {
    if (event.key === "Enter") {
      event.preventDefault();
      void runSearch(uidInput, nameInput, state, searchStatus, searchTable);
    }
  });
  nameInput.addEventListener("keydown", (event) => {
    if (event.key === "Enter") {
      event.preventDefault();
      void runSearch(uidInput, nameInput, state, searchStatus, searchTable);
    }
  });
  logoutButton.addEventListener("click", () => {
    void logoutTargetValue(logoutTarget, holdInput, logoutResult);
  });
  inventoryGrant.addEventListener("click", () => {
    void openGrantForPlayer(state);
  });
  void loadOverview(onlineCard.value, serverCard.value, status);
  void loadOnline(state, onlineStatus, onlineTable, loadMore, true);
  updateSelectedCount(state);
}

function overviewCard(title, value) {
  const column = document.createElement("div");
  column.className = "col-sm-4";
  const body = document.createElement("div");
  body.className = "card card-body h-100";
  const label = document.createElement("div");
  label.className = "text-secondary";
  label.textContent = title;
  const content = document.createElement("div");
  content.className = "h3 mb-0";
  content.textContent = value;
  body.append(label, content);
  column.append(body);
  return { card: column, value: content };
}

async function loadOverview(onlineValue, serverValue, status) {
  const reply = await request(serverListRead);
  if (reply.unauthorized) {
    return;
  }
  if (!reply.ok) {
    onlineValue.textContent = "unknown";
    serverValue.textContent = "unknown";
    setStatus(status, describeReply(reply), "error");
    return;
  }
  const body = reply.body && typeof reply.body === "object" ? reply.body : {};
  const servers = Array.isArray(body.servers) ? body.servers : [];
  let online = 0;
  for (const server of servers) {
    online += Number(server.online_count) || 0;
  }
  onlineValue.textContent = String(online);
  serverValue.textContent = String(servers.length);
}

async function loadOnline(state, onlineStatus, onlineTable, loadMore, reset) {
  const ticket = ++state.onlineRequest;
  if (reset) {
    state.onlineRows = [];
    state.onlineAfter = "";
  }
  onlineStatus.textContent = reset ? "Loading live sessions…" : "Loading more…";
  const query = new URLSearchParams();
  query.set("limit", String(pageSize));
  if (!reset && state.onlineAfter !== "") {
    query.set("after", state.onlineAfter);
  }
  const serverID = serverIDFilter(state.serverFilter);
  if (serverID !== null) {
    query.set("server_id", String(serverID));
  }
  const reply = await request(onlineRead + "?" + query.toString());
  if (ticket !== state.onlineRequest) {
    return;
  }
  if (reply.unauthorized) {
    return;
  }
  if (!reply.ok) {
    setStatus(onlineStatus, describeReply(reply), "error");
    return;
  }
  const body = reply.body && typeof reply.body === "object" ? reply.body : {};
  const sessions = Array.isArray(body.sessions) ? body.sessions : [];
  state.onlineRows = reset ? sessions : state.onlineRows.concat(sessions);
  state.onlineAfter = typeof body.next_after === "string" ? body.next_after : "";
  onlineStatus.textContent = state.onlineRows.length === 0 ? "No players are online." : state.onlineRows.length + " session(s) listed.";
  loadMore.hidden = state.onlineAfter === "";
  renderOnline(state, onlineTable);
}

function renderOnline(state, onlineTable) {
  onlineTable.replaceChildren();
  if (state.onlineRows.length === 0) {
    return;
  }
  const columns = [
    { label: "Player", text: (row) => valueText(row.name) + " (#" + valueText(row.player_id) + ")" },
    { label: "Server", text: (row) => valueText(row.server_id) },
    { label: "Session length", text: (row) => formatDuration(durationFrom(row.started_at)) },
    { label: "Started", text: (row) => formatTime(row.started_at) },
    { label: "Last seen", text: (row) => formatTime(row.last_seen_at) },
  ];
  onlineTable.append(createRowTable(
    state,
    state.onlineRows,
    columns,
    "players-online-select-all",
    () => loadOnline(state, state.onlineStatus, state.onlineTable, state.onlineMore, true),
  ));
}

async function runSearch(uidInput, nameInput, state, searchStatus, searchTable) {
  const ticket = ++state.searchRequest;
  const uid = uidInput.value.trim();
  const namePrefix = nameInput.value.trim();
  if (uid === "" && namePrefix === "") {
    setStatus(searchStatus, "Enter an account uid or a name prefix.", "error");
    return;
  }
  searchStatus.textContent = "Searching…";
  const query = new URLSearchParams();
  if (uid !== "") {
    query.set("uid", uid);
  }
  if (namePrefix !== "") {
    query.set("name_prefix", namePrefix);
  }
  query.set("limit", String(pageSize));
  const serverID = serverIDFilter(state.serverFilter);
  if (serverID !== null) {
    query.set("server_id", String(serverID));
  }
  const reply = await request(findRead + "?" + query.toString());
  if (ticket !== state.searchRequest) {
    return;
  }
  if (reply.unauthorized) {
    return;
  }
  if (!reply.ok) {
    setStatus(searchStatus, describeReply(reply), "error");
    return;
  }
  const body = reply.body && typeof reply.body === "object" ? reply.body : {};
  const players = Array.isArray(body.players) ? body.players : [];
  searchTable.replaceChildren();
  searchStatus.textContent = players.length === 0 ? "No players match." : players.length + " match(es)." + (body.truncated === true ? " Narrow the search to see the rest." : "");
  state.searchRows = players.map((player) => ({
    player_id: player.player_id,
    name: player.name,
    server_id: player.logical_server_id,
    level: player.level,
  }));
  state.searchStatus = searchStatus;
  state.searchTable = searchTable;
  renderSearch(state, uidInput, nameInput);
}

function renderSearch(state, uidInput, nameInput) {
  state.searchTable.replaceChildren();
  if (state.searchRows.length === 0) {
    return;
  }
  state.searchTable.append(createRowTable(
    state,
    state.searchRows,
    [
      { label: "Player", text: (row) => valueText(row.name) + " (#" + valueText(row.player_id) + ")" },
      { label: "Server", text: (row) => valueText(row.server_id) },
      { label: "Level", text: (row) => valueText(row.level) },
    ],
    "players-search-select-all",
    () => runSearch(uidInput, nameInput, state, state.searchStatus, state.searchTable),
  ));
}

function createRowTable(state, rows, columns, selectAllIdentifier, onRename) {
  const table = document.createElement("table");
  table.className = "table table-sm table-vcenter card-table mb-0";
  const head = document.createElement("thead");
  const headRow = document.createElement("tr");
  const selectCell = document.createElement("th");
  const selectAll = document.createElement("input");
  selectAll.type = "checkbox";
  selectAll.className = "form-check-input";
  selectAll.id = selectAllIdentifier;
  selectCell.append(selectAll);
  headRow.append(selectCell);
  for (const column of columns) {
    const cell = document.createElement("th");
    cell.textContent = column.label;
    headRow.append(cell);
  }
  if (typeof onRename === "function") {
    const cell = document.createElement("th");
    cell.textContent = "Actions";
    headRow.append(cell);
  }
  head.append(headRow);
  const body = document.createElement("tbody");
  const visible = [];
  for (const row of rows) {
    const tableRow = document.createElement("tr");
    const checkCell = document.createElement("td");
    const box = document.createElement("input");
    box.type = "checkbox";
    box.className = "form-check-input";
    const key = selectionKey(row);
    box.id = selectAllIdentifier + "-" + key;
    box.checked = state.selected.has(key);
    box.addEventListener("change", () => {
      if (box.checked) {
        state.selected.set(key, { player_id: row.player_id, name: row.name, server_id: row.server_id });
        void loadSummary(row.player_id, state, row);
      } else {
        state.selected.delete(key);
      }
      updateSelectedCount(state);
      refreshSelectAll();
    });
    checkCell.append(box);
    tableRow.append(checkCell);
    for (const column of columns) {
      const cell = document.createElement("td");
      const rendered = column.text(row);
      if (rendered instanceof Node) {
        cell.append(rendered);
      } else {
        cell.textContent = rendered;
      }
      tableRow.append(cell);
    }
    if (typeof onRename === "function") {
      const cell = document.createElement("td");
      const button = document.createElement("button");
      button.type = "button";
      button.className = "btn btn-outline-secondary btn-sm";
      button.id = selectAllIdentifier + "-rename-" + key;
      button.textContent = "Rename";
      button.addEventListener("click", (event) => {
        event.stopPropagation();
        void renamePlayer(row, onRename, state.renameStatus);
      });
      cell.append(button);
      tableRow.append(cell);
    }
    tableRow.addEventListener("click", (event) => {
      if (event.target === box) {
        return;
      }
      void loadSummary(row.player_id, state, row);
    });
    body.append(tableRow);
    visible.push({ row, box });
  }
  function refreshSelectAll() {
    selectAll.checked = visible.length > 0 && visible.every((entry) => entry.box.checked);
  }
  selectAll.addEventListener("change", () => {
    for (const entry of visible) {
      entry.box.checked = selectAll.checked;
      if (selectAll.checked) {
        state.selected.set(selectionKey(entry.row), {
          player_id: entry.row.player_id,
          name: entry.row.name,
          server_id: entry.row.server_id,
        });
      } else {
        state.selected.delete(selectionKey(entry.row));
      }
    }
    updateSelectedCount(state);
    refreshSelectAll();
  });
  refreshSelectAll();
  table.append(head, body);
  return table;
}

async function renamePlayer(row, afterRename, statusElement) {
  statusElement.textContent = "";
  const playerID = Number(row.player_id);
  const confirmation = await confirmAction({
    title: "Rename player",
    summary: "Rename " + valueText(row.name) + " (#" + valueText(row.player_id) + "). The client name rules apply and no rename cost is charged.",
    confirmLabel: "Rename",
    input: { label: "New name", value: typeof row.name === "string" ? row.name : "", required: true },
  });
  if (confirmation === null) {
    return;
  }
  const name = confirmation.inputValue.trim();
  if (name === "") {
    setStatus(statusElement, "Enter a new name.", "error");
    return;
  }
  const reply = await request(renameCommand, {
    method: "POST",
    body: {
      reason: confirmation.reason,
      semantic_key: confirmation.semantic_key,
      payload: { player_id: playerID, name },
    },
  });
  if (reply.unauthorized) {
    return;
  }
  if (!reply.ok) {
    setStatus(statusElement, describeReply(reply), "error");
    return;
  }
  const result = reply.body && typeof reply.body === "object" && reply.body.result && typeof reply.body.result === "object" ? reply.body.result : {};
  setStatus(statusElement, "Renamed player #" + playerID + " to " + valueText(result.name || name) + ".", "success");
  await afterRename();
}

async function loadSummary(playerID, state, selectedPlayer) {
  const ticket = ++state.summaryRequest;
  state.summaryStatus.textContent = "Loading player summary…";
  state.summaryHost.replaceChildren();
  setProgressionTarget(state, null, "Loading player progression…");
  state.inventoryPlayer = selectedPlayer && Number(selectedPlayer.player_id) === Number(playerID) ? selectedPlayer : { player_id: playerID, name: null };
  state.inventoryGrant.disabled = false;
  void loadInventory(playerID, state);
  void loadHeroes(playerID, state, selectedPlayer);
  const reply = await request(summaryRead + "?player_id=" + encodeURIComponent(String(playerID)));
  if (ticket !== state.summaryRequest) {
    return;
  }
  if (reply.unauthorized) {
    return;
  }
  if (!reply.ok) {
    // G36: the reason stays inside the card, never as an empty summary.
    state.summaryStatus.textContent = "";
    state.summaryHost.replaceChildren(paragraph("status text-danger", "The player summary could not be read: " + describeReply(reply)));
    setProgressionTarget(state, null, "The selected player's progression is unavailable.");
    return;
  }
  const player = reply.body && typeof reply.body === "object" ? reply.body : {};
  const walletError = typeof player.wallet_error === "string" ? player.wallet_error : "";
  // A partial reply still shows the identity; the named wallet failure is
  // visible instead of leaving the card blank.
  setStatus(state.summaryStatus, walletError === "" ? "" : "Identity shown; the wallet and VIP read failed: " + walletError, walletError === "" ? "" : "error");
  const list = document.createElement("dl");
  list.className = "row mb-0";
  list.id = "players-summary-table";
  for (const [label, value] of [
    ["Player", player.name],
    ["Player id", player.player_id],
    ["Account uid", player.account_uid],
    ["Level", player.level],
    ["Exp", player.exp],
    ["Server", player.logical_server_id],
    ["VIP level", player.vip_level],
    ["Gold", player.gold],
    ["Crystals", player.crystals],
    ["Created", player.created_at],
    ["Last login", player.last_login],
  ]) {
    const term = document.createElement("dt");
    term.className = "col-sm-4 text-secondary";
    term.textContent = label;
    const valueCell = document.createElement("dd");
    valueCell.className = "col-sm-8";
    if ((label === "Created" || label === "Last login") && typeof value === "string") {
      valueCell.append(formatTime(value));
    } else {
      valueCell.textContent = valueText(value);
    }
    list.append(term, valueCell);
  }
  state.summaryHost.append(list);
  updateProgressionCard(state, player);
}

function buildProgressionCard() {
  const sectionElement = section("card card-body mt-3");
  const title = document.createElement("h3");
  title.className = "card-title";
  title.textContent = "Progression";
  const help = paragraph("module-help", "Set one player's level and cumulative exp, or its VIP level. An upward level change runs the normal level-up effects (energy awards, function unlocks, directory level); a downward change moves level and exp only and keeps awards already granted. Energy is not changed here: use Grant resources with temporal:energy. The player sees the change after relog.");
  const current = paragraph("hint", "Select a player to show its current progression.");
  current.id = "players-progression-current";

  const levelRow = document.createElement("div");
  levelRow.className = "row g-2 mb-2";
  const levelColumn = document.createElement("div");
  levelColumn.className = "col-md-3";
  const levelLabel = document.createElement("label");
  levelLabel.className = "form-label";
  levelLabel.htmlFor = "players-progression-level";
  levelLabel.textContent = "Level (1 to 100)";
  const levelInput = document.createElement("input");
  levelInput.type = "number";
  levelInput.className = "form-control";
  levelInput.id = "players-progression-level";
  levelInput.min = "1";
  levelInput.max = "100";
  levelColumn.append(levelLabel, levelInput);
  const expColumn = document.createElement("div");
  expColumn.className = "col-md-3";
  const expLabel = document.createElement("label");
  expLabel.className = "form-label";
  expLabel.htmlFor = "players-progression-exp";
  expLabel.textContent = "Cumulative exp (optional)";
  const expInput = document.createElement("input");
  expInput.type = "number";
  expInput.className = "form-control";
  expInput.id = "players-progression-exp";
  expInput.min = "0";
  expInput.max = "613614";
  expInput.placeholder = "the level's threshold";
  expColumn.append(expLabel, expInput);
  const levelAction = document.createElement("div");
  levelAction.className = "col-md-3 d-flex align-items-end";
  const levelButton = actionButton("Set level", true, "players-progression-level-apply");
  levelButton.disabled = true;
  levelAction.append(levelButton);
  levelRow.append(levelColumn, expColumn, levelAction);

  const vipRow = document.createElement("div");
  vipRow.className = "row g-2 mb-2";
  const vipColumn = document.createElement("div");
  vipColumn.className = "col-md-3";
  const vipLabel = document.createElement("label");
  vipLabel.className = "form-label";
  vipLabel.htmlFor = "players-progression-vip";
  vipLabel.textContent = "VIP level (0 to 15)";
  const vipInput = document.createElement("input");
  vipInput.type = "number";
  vipInput.className = "form-control";
  vipInput.id = "players-progression-vip";
  vipInput.min = "0";
  vipInput.max = "15";
  vipColumn.append(vipLabel, vipInput);
  const vipAction = document.createElement("div");
  vipAction.className = "col-md-3 d-flex align-items-end";
  const vipButton = actionButton("Set VIP", true, "players-progression-vip-apply");
  vipButton.disabled = true;
  vipAction.append(vipButton);
  vipRow.append(vipColumn, vipAction);

  const status = paragraph("hint", "VIP award claims are left unchanged. A downward VIP change is refused outside this command.");
  status.id = "players-progression-status";
  status.setAttribute("role", "status");
  sectionElement.append(title, help, current, levelRow, vipRow, status);

  const card = { section: sectionElement, current, level: levelInput, exp: expInput, vip: vipInput, levelButton, vipButton, status, player: null, state: null };
  levelButton.addEventListener("click", () => {
    void applyProgressionLevel(card);
  });
  vipButton.addEventListener("click", () => {
    void applyProgressionVIP(card);
  });
  return card;
}

function updateProgressionCard(state, player) {
  const card = state.progression;
  if (!card) {
    return;
  }
  setProgressionTarget(state, { player_id: Number(player.player_id), name: typeof player.name === "string" ? player.name : null }, "Current level " + valueText(player.level) + ", exp " + valueText(player.exp) + ", VIP level " + valueText(player.vip_level) + ".");
  card.level.value = Number.isInteger(Number(player.level)) ? String(player.level) : "";
  card.exp.value = Number.isInteger(Number(player.exp)) ? String(player.exp) : "";
  card.vip.value = Number.isInteger(Number(player.vip_level)) ? String(player.vip_level) : "";
}

function setProgressionTarget(state, player, currentText) {
  const card = state.progression;
  if (!card) {
    return;
  }
  card.player = player;
  card.current.textContent = currentText;
  card.levelButton.disabled = player === null;
  card.vipButton.disabled = player === null;
}

async function applyProgressionLevel(card) {
  const player = card.player;
  if (!player) {
    setStatus(card.status, "Select a player first.", "error");
    return;
  }
  const level = Number(card.level.value);
  if (!Number.isInteger(level) || level < 1 || level > 100) {
    setStatus(card.status, "Enter a whole level between 1 and 100.", "error");
    return;
  }
  const expText = card.exp.value.trim();
  let exp = null;
  if (expText !== "") {
    exp = Number(expText);
    if (!Number.isInteger(exp) || exp < 0 || exp > 613614) {
      setStatus(card.status, "Enter a whole cumulative exp between 0 and 613614, or leave it empty for the level's threshold.", "error");
      return;
    }
  }
  const confirmation = await confirmAction({
    title: "Set player progression",
    summary: "Set " + valueText(player.name) + " (#" + player.player_id + ") to level " + level + (exp === null ? " at the level's threshold." : " with " + exp + " cumulative exp."),
    confirmLabel: "Set level",
  });
  if (confirmation === null) {
    return;
  }
  const payload = { target: { player_ids: [player.player_id] }, level };
  if (exp !== null) {
    payload.exp = exp;
  }
  card.levelButton.disabled = true;
  const reply = await request(setLevelCommand, {
    method: "POST",
    body: { reason: confirmation.reason, semantic_key: confirmation.semantic_key, payload },
  });
  card.levelButton.disabled = false;
  if (reply.unauthorized) {
    return;
  }
  if (!reply.ok) {
    setStatus(card.status, describeReply(reply), "error");
    return;
  }
  const body = reply.body && typeof reply.body === "object" ? reply.body : {};
  const result = body.result && typeof body.result === "object" ? body.result : {};
  const parts = ["Level set to " + valueText(result.level) + " with exp " + valueText(result.exp) + "."];
  if (result.direction === "UP") {
    parts.push("Energy awarded: " + valueText(result.energy_award) + ".");
    if (Array.isArray(result.new_function_ids) && result.new_function_ids.length > 0) {
      parts.push("New functions: " + result.new_function_ids.join(", ") + ".");
    }
  } else if (result.direction === "DOWN") {
    parts.push("Awards already granted stay.");
  }
  parts.push("The player sees the change after relog.");
  await loadSummary(player.player_id, card.state, player);
  setStatus(card.status, parts.join(" "), "success");
}

async function applyProgressionVIP(card) {
  const player = card.player;
  if (!player) {
    setStatus(card.status, "Select a player first.", "error");
    return;
  }
  const vipLevel = Number(card.vip.value);
  if (!Number.isInteger(vipLevel) || vipLevel < 0 || vipLevel > 15) {
    setStatus(card.status, "Enter a whole VIP level between 0 and 15.", "error");
    return;
  }
  const confirmation = await confirmAction({
    title: "Set player VIP",
    summary: "Set " + valueText(player.name) + " (#" + player.player_id + ") to VIP level " + vipLevel + ". The qualifying charge moves to that level's catalog threshold; VIP award claims stay unchanged.",
    confirmLabel: "Set VIP",
  });
  if (confirmation === null) {
    return;
  }
  card.vipButton.disabled = true;
  const reply = await request(setVIPCommand, {
    method: "POST",
    body: { reason: confirmation.reason, semantic_key: confirmation.semantic_key, payload: { target: { player_ids: [player.player_id] }, vip_level: vipLevel } },
  });
  card.vipButton.disabled = false;
  if (reply.unauthorized) {
    return;
  }
  if (!reply.ok) {
    setStatus(card.status, describeReply(reply), "error");
    return;
  }
  const body = reply.body && typeof reply.body === "object" ? reply.body : {};
  const result = body.result && typeof body.result === "object" ? body.result : {};
  await loadSummary(player.player_id, card.state, player);
  setStatus(card.status, "VIP level set to " + valueText(result.vip_level) + " (charge " + valueText(result.charge) + "). The player sees the change after relog.", "success");
}

async function loadInventory(playerID, state) {
  const ticket = ++state.inventoryRequest;
  state.inventoryStatus.textContent = "Loading inventory…";
  state.inventoryHost.replaceChildren();
  const reply = await request(inventoryRead + "?player_id=" + encodeURIComponent(String(playerID)));
  if (ticket !== state.inventoryRequest) {
    return;
  }
  if (reply.unauthorized) {
    return;
  }
  if (!reply.ok) {
    setStatus(state.inventoryStatus, "The inventory could not be read: " + describeReply(reply), "error");
    return;
  }
  const inventory = reply.body && typeof reply.body === "object" ? reply.body : {};
  const failures = [];
  for (const [label, key] of [["bag stacks", "stacks_error"], ["currencies", "scalars_error"], ["temporal resources", "temporals_error"]]) {
    if (typeof inventory[key] === "string" && inventory[key] !== "") {
      failures.push(label + ": " + inventory[key]);
    }
  }
  setStatus(state.inventoryStatus, failures.join(" "), failures.length === 0 ? "" : "error");
  renderInventory(state, inventory);
}

function renderInventory(state, inventory) {
  state.inventoryHost.replaceChildren();
  state.inventoryHost.append(
    inventoryTable("Bag stacks", state, inventory.stacks, inventory.stacks_truncated === true),
    inventoryTable("Currencies", state, inventory.scalars, false),
    inventoryTable("Temporal resources", state, inventory.temporals, false),
  );
}


async function loadHeroes(playerID, state, selectedPlayer) {
  const ticket = ++state.heroesRequest;
  state.heroesStatus.textContent = "Loading heroes…";
  state.heroesHost.replaceChildren();
  state.heroesPlayer = selectedPlayer && Number(selectedPlayer.player_id) === Number(playerID) ? selectedPlayer : { player_id: playerID, name: null };
  const reply = await request(heroesRead + "?player_id=" + encodeURIComponent(String(playerID)));
  if (ticket !== state.heroesRequest) {
    return;
  }
  if (reply.unauthorized) {
    return;
  }
  if (!reply.ok) {
    state.heroesStatus.textContent = "";
    state.heroesHost.replaceChildren(paragraph("status text-danger", "The heroes could not be read: " + describeReply(reply)));
    return;
  }
  const body = reply.body && typeof reply.body === "object" ? reply.body : {};
  state.heroesRows = Array.isArray(body.heroes) ? body.heroes : [];
  state.heroesStatus.textContent = state.heroesRows.length === 0 ? "This player owns no heroes." : state.heroesRows.length + " hero(es).";
  renderHeroes(state);
}

function renderHeroes(state) {
  state.heroesHost.replaceChildren();
  if (state.heroesRows.length === 0) {
    return;
  }
  const pickerLabel = document.createElement("label");
  pickerLabel.className = "form-label";
  pickerLabel.htmlFor = "players-heroes-picker";
  pickerLabel.textContent = "Hero";
  const picker = document.createElement("select");
  picker.className = "form-select mb-3";
  picker.id = "players-heroes-picker";
  for (const row of state.heroesRows) {
    const option = document.createElement("option");
    option.value = String(row.partner_id);
    option.textContent = "Hero #" + row.partner_id + " (table " + row.table_id + ")";
    picker.append(option);
  }
  const editor = document.createElement("div");
  editor.id = "players-heroes-editor";
  picker.addEventListener("change", () => {
    renderHeroEditor(state, Number(picker.value), editor);
  });
  state.heroesHost.append(pickerLabel, picker, editor);
  renderHeroEditor(state, Number(picker.value), editor);
}

function renderHeroEditor(state, partnerID, editor) {
  editor.replaceChildren();
  const hero = state.heroesRows.find((row) => Number(row.partner_id) === partnerID);
  if (!hero) {
    return;
  }
  const current = document.createElement("dl");
  current.className = "row mb-3";
  for (const [label, value] of [["Level", hero.level], ["Star", hero.star], ["Color", hero.color], ["EXP", hero.exp]]) {
    const term = document.createElement("dt");
    term.className = "col-sm-3 text-secondary";
    term.textContent = label;
    const valueCell = document.createElement("dd");
    valueCell.className = "col-sm-9";
    valueCell.textContent = valueText(value);
    current.append(term, valueCell);
  }
  const fields = document.createElement("div");
  fields.className = "row g-2 mb-2";
  const levelInput = heroNumberInput(fields, "players-heroes-level", "Level", hero.level, 1, 100);
  const starInput = heroNumberInput(fields, "players-heroes-star", "Star", hero.star, 1, 8);
  const colorInput = heroNumberInput(fields, "players-heroes-color", "Color", hero.color, 1, 7);
  const apply = actionButton("Apply", true, "players-heroes-apply");
  apply.addEventListener("click", () => {
    void applyHeroEdit(state, hero, levelInput, starInput, colorInput);
  });
  editor.append(current, fields, apply);
}

function heroNumberInput(container, identifier, label, value, minimum, maximum) {
  const column = document.createElement("div");
  column.className = "col-md-3";
  const element = document.createElement("label");
  element.className = "form-label";
  element.htmlFor = identifier;
  element.textContent = label;
  const input = document.createElement("input");
  input.type = "number";
  input.className = "form-control";
  input.id = identifier;
  input.min = String(minimum);
  input.max = String(maximum);
  input.value = String(value);
  column.append(element, input);
  container.append(column);
  return input;
}

async function applyHeroEdit(state, hero, levelInput, starInput, colorInput) {
  const level = Number(levelInput.value);
  const star = Number(starInput.value);
  const color = Number(colorInput.value);
  if (!Number.isInteger(level) || level < 1 || level > 100 || !Number.isInteger(star) || star < 1 || star > 8 || !Number.isInteger(color) || color < 1 || color > 7) {
    setStatus(state.heroesStatus, "Level must be 1 to 100, star 1 to 8 and color 1 to 7 (the current color policy cap).", "error");
    return;
  }
  const playerID = Number(state.heroesPlayer ? state.heroesPlayer.player_id : 0);
  if (playerID <= 0) {
    setStatus(state.heroesStatus, "Select a player first.", "error");
    return;
  }
  const confirmation = await confirmAction({
    title: "Edit hero #" + hero.partner_id,
    summary: "Set hero #" + hero.partner_id + " of " + valueText(state.heroesPlayer.name) + " (#" + playerID + ") to level " + level + ", star " + star + ", color " + color + ". The game's Hero level cap and color policy apply, and the player sees the change after relog.",
    confirmLabel: "Apply",
  });
  if (confirmation === null) {
    return;
  }
  state.heroesStatus.textContent = "Applying…";
  const reply = await request(heroSetCommand, {
    method: "POST",
    body: {
      reason: confirmation.reason,
      semantic_key: confirmation.semantic_key,
      payload: {
        target: { player_ids: [playerID] },
        hero: Number(hero.partner_id),
        level,
        star,
        color,
      },
    },
  });
  if (reply.unauthorized) {
    return;
  }
  if (!reply.ok) {
    setStatus(state.heroesStatus, describeReply(reply), "error");
    return;
  }
  await loadHeroes(playerID, state, state.heroesPlayer);
  setStatus(state.heroesStatus, "Hero #" + hero.partner_id + " set to level " + level + ", star " + star + ", color " + color + ". The player sees the change after relog.", "success");
}
function inventoryTable(title, state, rows, truncated) {
  const block = document.createElement("section");
  block.className = "mb-3";
  const heading = document.createElement("h4");
  heading.className = "card-title";
  heading.textContent = title;
  block.append(heading);
  if (truncated) {
    block.append(paragraph("hint", "Showing the first 2000 stacks."));
  }
  if (!Array.isArray(rows) || rows.length === 0) {
    block.append(paragraph("hint", "None."));
    return block;
  }
  const table = document.createElement("table");
  table.className = "table table-sm table-vcenter card-table mb-0";
  const head = document.createElement("thead");
  const headRow = document.createElement("tr");
  for (const label of ["Resource", "Held", "Remove quantity", ""]) {
    const cell = document.createElement("th");
    cell.textContent = label;
    headRow.append(cell);
  }
  head.append(headRow);
  const body = document.createElement("tbody");
  for (const row of rows) {
    const tableRow = document.createElement("tr");
    const resource = document.createElement("td");
    resource.textContent = inventoryRowLabel(row);
    const held = document.createElement("td");
    const heldValue = row && row.count !== undefined ? row.count : row ? row.balance : null;
    held.textContent = valueText(heldValue);
    const quantityCell = document.createElement("td");
    const quantityInput = document.createElement("input");
    quantityInput.type = "number";
    quantityInput.className = "form-control form-control-sm";
    quantityInput.min = "1";
    quantityInput.max = String(Math.min(Number(heldValue) || 0, removeItemsMaximum));
    quantityInput.value = "1";
    quantityCell.append(quantityInput);
    const actionCell = document.createElement("td");
    const remove = actionButton("Remove", true, "");
    remove.disabled = !Number.isInteger(Number(heldValue)) || Number(heldValue) <= 0;
    remove.addEventListener("click", () => {
      void removeInventoryLine(state, row, Number(heldValue), quantityInput);
    });
    actionCell.append(remove);
    tableRow.append(resource, held, quantityCell, actionCell);
    body.append(tableRow);
  }
  table.append(head, body);
  block.append(table);
  return block;
}

function inventoryRowLabel(row) {
  if (row && row.item_id !== undefined) {
    const name = typeof row.name === "string" && row.name !== "" ? row.name : "item " + row.item_id;
    return name + " (#" + row.item_id + ")";
  }
  if (row && typeof row.key === "string") {
    const name = typeof row.name === "string" && row.name !== "" ? row.name : row.key;
    return name + " (" + row.key + ")";
  }
  return "resource";
}

async function removeInventoryLine(state, row, held, quantityInput) {
  const player = state.inventoryPlayer;
  if (!player || !row || typeof row.catalogue_id !== "string") {
    return;
  }
  const maximum = Math.min(held, removeItemsMaximum);
  const quantity = Number(quantityInput.value);
  if (!Number.isInteger(quantity) || quantity < 1 || quantity > maximum) {
    setStatus(state.inventoryStatus, "Enter a quantity between 1 and " + maximum + ".", "error");
    return;
  }
  const label = inventoryRowLabel(row);
  const confirmation = await confirmAction({
    title: "Remove resources",
    summary: "Remove " + quantity + " x " + label + " from " + valueText(player.name) + " (#" + valueText(player.player_id) + "). Every line settles or the whole removal is refused.",
    confirmLabel: "Remove",
  });
  if (confirmation === null) {
    return;
  }
  state.inventoryStatus.textContent = "Removing…";
  const reply = await request(removeItemsCommand, {
    method: "POST",
    body: {
      reason: confirmation.reason,
      semantic_key: confirmation.semantic_key,
      payload: {
        player_id: Number(player.player_id),
        lines: [{ resource_key: row.catalogue_id, quantity }],
        logout: state.inventoryLogout.checked,
      },
    },
  });
  if (reply.unauthorized) {
    return;
  }
  if (!reply.ok) {
    setStatus(state.inventoryStatus, describeReply(reply), "error");
    return;
  }
  const body = reply.body && typeof reply.body === "object" ? reply.body : {};
  const result = body.result && typeof body.result === "object" ? body.result : {};
  let message = "Removed " + quantity + " x " + label + ".";
  if (typeof result.session_revoke_error === "string" && result.session_revoke_error !== "") {
    message += " The logout failed: " + result.session_revoke_error + ".";
  } else if (state.inventoryLogout.checked) {
    message += " Session revoked: " + (result.session_revoked === true ? "yes" : "no") + ".";
  } else {
    message += " The client shows the change after the next relog.";
  }
  await loadSummary(Number(player.player_id), state, player);
  setStatus(state.inventoryStatus, message, "success");
}

async function openGrantForPlayer(state) {
  const player = state.inventoryPlayer;
  if (!player) {
    return;
  }
  const rewards = await import("./rewards.js");
  rewards.prefillGrantPlayers([{ player_id: Number(player.player_id), name: player.name }]);
  document.dispatchEvent(new CustomEvent("gxb:navigate", { detail: "rewards" }));
}

async function logoutTargetValue(picker, holdInput, result) {
  const target = picker.value();
  if (target.error) {
    result.replaceChildren(paragraph("status text-danger", target.error));
    return;
  }
  if (target.kind === "players") {
    await logoutPlayers(target.players, holdInput, result);
    return;
  }
  if (target.kind === "server") {
    await logoutServerIDs([target.serverID], holdInput, result);
    return;
  }
  await logoutGlobal(holdInput, result);
}

async function logoutPlayers(players, holdInput, result) {
  const hold = parseHoldSeconds(holdInput);
  if (holdInput.value.trim() !== "" && hold === null) {
    result.replaceChildren(paragraph("status text-danger", "Hold seconds must be a whole number of seconds."));
    return;
  }
  const playerIDs = players.map((player) => Number(player.player_id));
  const confirmed = await confirmAction({
    title: "Log out " + playerIDs.length + " player(s)",
    confirmLabel: "Log out",
    summary: "Revoke every live session of " + playerIDs.length + " player(s). New logins are held for " + holdText(hold) + ".",
  });
  if (confirmed === null) {
    return;
  }
  const payload = { player_ids: playerIDs };
  if (hold !== null) {
    payload.hold_seconds = hold;
  }
  await runLogoutInto(result, logoutCommand, payload, confirmed.reason, confirmed.semantic_key, hold, "");
}

async function logoutServerIDs(serverIDs, holdInput, result) {
  const hold = parseHoldSeconds(holdInput);
  if (holdInput.value.trim() !== "" && hold === null) {
    result.replaceChildren(paragraph("status text-danger", "Hold seconds must be a whole number of seconds."));
    return;
  }
  const confirmed = await confirmAction({
    title: "Log out " + serverIDs.length + " server(s)",
    confirmLabel: "Log out servers",
    summary: "Revoke every live session on server(s) " + serverIDs.join(", ") + ". New logins are held for " + holdText(hold) + ".",
  });
  if (confirmed === null) {
    return;
  }
  result.replaceChildren(paragraph("hint", "One session.logout_all command per selected server."));
  for (const serverID of serverIDs) {
    const payload = { server_id: serverID };
    if (hold !== null) {
      payload.hold_seconds = hold;
    }
    // The bus keys idempotency by semantic key, so each server needs its own.
    const semanticKey = confirmed.semantic_key + "-server-" + serverID;
    const outcome = await runLogout(logoutAllCommand, payload, confirmed.reason, semanticKey, hold, "Server " + serverID + ": ");
    if (outcome === null) {
      return;
    }
    result.append(outcome.line);
    if (outcome.ok) {
      result.append(logBox(outcome.body));
    }
  }
}

async function logoutGlobal(holdInput, result) {
  const hold = parseHoldSeconds(holdInput);
  if (holdInput.value.trim() !== "" && hold === null) {
    result.replaceChildren(paragraph("status text-danger", "Hold seconds must be a whole number of seconds."));
    return;
  }
  const confirmed = await confirmAction({
    title: "Log out every server",
    confirmLabel: "Log out all",
    summary: "Revoke every live session on every server. All players log in again; new logins are held for " + holdText(hold) + ".",
  });
  if (confirmed === null) {
    return;
  }
  const payload = {};
  if (hold !== null) {
    payload.hold_seconds = hold;
  }
  await runLogoutInto(result, logoutAllCommand, payload, confirmed.reason, confirmed.semantic_key, hold, "");
}

async function runLogoutInto(result, path, payload, reason, semanticKey, hold, prefix) {
  result.replaceChildren(paragraph("hint", "Running…"));
  const outcome = await runLogout(path, payload, reason, semanticKey, hold, prefix);
  if (outcome === null) {
    return;
  }
  result.replaceChildren(outcome.line);
  if (outcome.ok) {
    result.append(logBox(outcome.body));
  }
}

async function runLogout(path, payload, reason, semanticKey, hold, prefix) {
  const reply = await request(path, {
    method: "POST",
    body: { reason, semantic_key: semanticKey, payload },
  });
  if (reply.unauthorized) {
    return null;
  }
  if (!reply.ok) {
    return { ok: false, line: paragraph("status text-danger", prefix + describeReply(reply)) };
  }
  const body = reply.body && typeof reply.body === "object" ? reply.body : {};
  const result = body.result && typeof body.result === "object" ? body.result : {};
  const revoked = Number.isFinite(Number(result.revoked)) ? String(result.revoked) : "unknown";
  return {
    ok: true,
    body: result,
    line: paragraph("hint", prefix + "Revoked sessions: " + revoked + ". Requested hold: " + holdText(hold) + "."),
  };
}

function holdDefaultSeconds(modules) {
  const session = Array.isArray(modules) ? modules.find((module) => module.id === "session") : null;
  const values = session && session.defaults && typeof session.defaults.values === "object" ? session.defaults.values : null;
  if (values === null || !Number.isInteger(values.hold_seconds)) {
    return null;
  }
  return values.hold_seconds;
}

function parseHoldSeconds(input) {
  const text = input.value.trim();
  if (text === "") {
    return null;
  }
  const value = Number(text);
  if (!Number.isInteger(value) || value < 0) {
    return null;
  }
  return value;
}

function holdText(hold) {
  return hold === null ? "the backend default" : hold + " s";
}

function serverIDFilter(filter) {
  if (!filter || filter.global === true || !Array.isArray(filter.server_ids) || filter.server_ids.length !== 1) {
    return null;
  }
  return filter.server_ids[0];
}

function selectionKey(row) {
  return row.player_id + ":" + row.server_id;
}

function updateSelectedCount(state) {
  state.selectedCount.textContent = String(state.selected.size);
  if (typeof state.refreshTarget === "function") {
    state.refreshTarget();
  }
}

function durationFrom(startedAt) {
  const started = Date.parse(startedAt);
  if (Number.isNaN(started)) {
    return null;
  }
  return Math.max(0, Math.floor((Date.now() - started) / 1000));
}

function formatDuration(seconds) {
  if (seconds === null) {
    return "unknown";
  }
  const hours = Math.floor(seconds / 3600);
  const minutes = Math.floor((seconds % 3600) / 60);
  if (hours > 0) {
    return hours + "h " + String(minutes).padStart(2, "0") + "m";
  }
  return minutes + "m " + String(seconds % 60).padStart(2, "0") + "s";
}

function valueText(value) {
  if (value === undefined || value === null || value === "") {
    return "unknown";
  }
  return String(value);
}

function labeledInput(container, identifier, label) {
  const column = document.createElement("div");
  column.className = "col-md-4";
  const element = document.createElement("label");
  element.className = "form-label";
  element.htmlFor = identifier;
  element.textContent = label;
  const input = document.createElement("input");
  input.type = "text";
  input.className = "form-control";
  input.id = identifier;
  column.append(element, input);
  container.append(column);
  return input;
}

function resultBox(identifier) {
  const box = section("result");
  box.id = identifier;
  return box;
}

function section(className) {
  const element = document.createElement("section");
  element.className = className;
  return element;
}

function paragraph(className, text) {
  const element = document.createElement("p");
  element.className = className;
  element.textContent = text;
  return element;
}

function logBox(value) {
  const box = document.createElement("pre");
  box.textContent = JSON.stringify(value, null, 2);
  return box;
}

function actionButton(label, primary, identifier) {
  const button = document.createElement("button");
  button.type = "button";
  button.className = "btn " + (primary ? "btn-primary" : "btn-secondary");
  button.textContent = label;
  if (identifier) {
    button.id = identifier;
  }
  return button;
}

const resetCounterChoices = [
  { name: "daily_buys", label: "Daily buys (stamina, gold, skill points, trials)" },
  { name: "campaign_daily", label: "Campaign daily raids and elite resets" },
  { name: "top_floor", label: "Top-floor ticket buys" },
  { name: "one_on_one", label: "One-on-one ticket buys" },
  { name: "world_boss", label: "World boss buys" },
  { name: "illusion", label: "Illusion buys" },
  { name: "dorm_glue", label: "Dorm glue buys" },
  { name: "arena_daily", label: "Arena daily fights" },
  { name: "summon_free", label: "Free summons" },
  { name: "occult_tickets", label: "Sorcery War tickets" },
  { name: "skill_points", label: "Skill points" },
];
const unbuiltResetFeatures = ["Incubus buys", "Treasure team SP", "Worship", "Crusade", "Soul box", "Goblin", "Black market"];
const resetBulkPollMilliseconds = 1500;
const resetBulkPollAttempts = 20;

function buildResetCounters() {
  const sectionElement = section("card card-body mt-3");
  const title = document.createElement("h3");
  title.className = "card-title";
  title.textContent = "Reset counters";
  const help = paragraph("module-help", "Sets the chosen counters back to the start of the current period for selected players, one server or every player. Players see the new counts after relog or reopening the window.");

  const countersFieldset = document.createElement("fieldset");
  countersFieldset.className = "mb-3";
  const countersLegend = document.createElement("legend");
  countersLegend.className = "form-label";
  countersLegend.textContent = "Counters";
  const selectAllLabel = document.createElement("label");
  selectAllLabel.className = "form-check form-check-inline";
  const selectAll = document.createElement("input");
  selectAll.type = "checkbox";
  selectAll.className = "form-check-input";
  selectAll.id = "reset-counters-select-all";
  const selectAllText = document.createElement("span");
  selectAllText.className = "form-check-label";
  selectAllText.textContent = "Select all";
  selectAllLabel.append(selectAll, selectAllText);
  countersFieldset.append(countersLegend, selectAllLabel);

  const checkboxes = [];
  for (const choice of resetCounterChoices) {
    const label = document.createElement("label");
    label.className = "form-check";
    const box = document.createElement("input");
    box.type = "checkbox";
    box.className = "form-check-input";
    box.id = "reset-counter-" + choice.name;
    const text = document.createElement("span");
    text.className = "form-check-label";
    text.textContent = choice.label;
    label.append(box, text);
    countersFieldset.append(label);
    checkboxes.push({ name: choice.name, label: choice.label, box });
  }
  const unbuilt = paragraph("hint", "Not available (feature not built): " + unbuiltResetFeatures.join(", ") + ".");

  const targetCard = document.createElement("div");
  targetCard.className = "mb-3";
  const targetHost = document.createElement("div");
  targetHost.id = "reset-target";
  targetCard.append(targetHost);

  const submitButton = document.createElement("button");
  submitButton.type = "button";
  submitButton.className = "btn btn-primary";
  submitButton.id = "reset-submit";
  submitButton.textContent = "Reset counters";
  const result = document.createElement("p");
  result.className = "status";
  result.id = "reset-result";
  result.setAttribute("role", "status");

  sectionElement.append(title, help, countersFieldset, unbuilt, targetCard, submitButton, result);

  const targetPicker = createTargetPicker(targetHost, { idPrefix: "reset" });

  selectAll.addEventListener("change", () => {
    for (const entry of checkboxes) {
      entry.box.checked = selectAll.checked;
    }
  });
  submitButton.addEventListener("click", () => {
    void submitReset();
  });

  function selectedCounters() {
    return checkboxes.filter((entry) => entry.box.checked);
  }

  function collectTargets() {
    const target = targetPicker.value();
    if (target.error) {
      return { error: target.error };
    }
    if (target.kind === "players") {
      const playerIDs = target.players.map((player) => Number(player.player_id));
      return {
        kind: "players",
        label: target.label,
        entries: [{ label: target.label, target: { player_ids: playerIDs } }],
      };
    }
    if (target.kind === "server") {
      return {
        kind: "servers",
        label: target.label,
        entries: [{ label: target.label, target: { server_id: target.serverID } }],
      };
    }
    return { kind: "servers", label: "every player (global)", entries: [{ label: "global", target: { global: true } }] };
  }

  async function submitReset() {
    result.textContent = "";
    const counters = selectedCounters();
    if (counters.length === 0) {
      setStatus(result, "Select at least one counter.", "error");
      return;
    }
    const targets = collectTargets();
    if (targets.error) {
      setStatus(result, targets.error, "error");
      return;
    }
    const confirmation = await confirmAction({
      title: "Reset counters",
      summary: "Reset " + describeCounterLabels(counters) + " for " + targets.label + ".",
      confirmLabel: "Reset counters",
    });
    if (confirmation === null) {
      return;
    }
    submitButton.disabled = true;
    const outcomes = [];
    let allApplied = true;
    for (let index = 0; index < targets.entries.length; index += 1) {
      const entry = targets.entries[index];
      const semanticKey = targets.entries.length === 1
        ? confirmation.semantic_key
        : confirmation.semantic_key + "-" + index;
      const reply = await request("/agent/v1/commands/player.reset_counters", {
        method: "POST",
        body: {
          reason: confirmation.reason,
          semantic_key: semanticKey,
          payload: { target: entry.target, counters: counters.map((counter) => counter.name) },
        },
      });
      if (reply.unauthorized) {
        submitButton.disabled = false;
        return;
      }
      if (!reply.ok) {
        allApplied = false;
      }
      outcomes.push(entry.label + ": " + describeResetReply(reply));
      const bulkKey = reply.ok ? bulkSemanticKey(reply) : "";
      if (bulkKey !== "") {
        outcomes.push(entry.label + " progress: " + awaitBulkProgress(bulkKey));
      }
    }
    submitButton.disabled = false;
    setStatus(
      result,
      (targets.entries.length > 1 ? "One command per selected server.\n" : "") +
        outcomes.join("\n") +
        "\nreason: " + confirmation.reason +
        "\nPlayers see the new counts after relog or reopening the window.",
      allApplied ? "success" : "error",
    );
  }

  return sectionElement;
}

function describeCounterLabels(counters) {
  return counters.map((counter) => counter.label).join(", ");
}

function describeResetReply(reply) {
  if (!reply.ok) {
    return describeReply(reply);
  }
  const body = reply.body && typeof reply.body === "object" ? reply.body : {};
  const result = body.result && typeof body.result === "object" ? body.result : {};
  const parts = ["state " + stateText(body.state)];
  if (Number.isInteger(result.player_count)) {
    parts.push(result.player_count + " recipient(s)");
  }
  return parts.join(", ");
}

function bulkSemanticKey(reply) {
  const body = reply.body && typeof reply.body === "object" ? reply.body : {};
  const result = body.result && typeof body.result === "object" ? body.result : {};
  return typeof result.semantic_key === "string" ? result.semantic_key : "";
}

async function awaitBulkProgress(semanticKey) {
  for (let attempt = 0; attempt < resetBulkPollAttempts; attempt += 1) {
    const reply = await request("/agent/v1/reads/operator.bulk.show?semantic_key=" + encodeURIComponent(semanticKey));
    if (reply.unauthorized || !reply.ok) {
      return "progress unavailable";
    }
    const body = reply.body && typeof reply.body === "object" ? reply.body : {};
    const text = "state " + stateText(body.state) +
      ", processed " + presentCounter(body.processed) + " of " + presentCounter(body.player_count) +
      ", applied " + presentCounter(body.applied) +
      ", refused " + presentCounter(body.refused);
    if (body.state === "DONE" || body.state === "FAILED") {
      return typeof body.last_error === "string" && body.last_error !== "" ? text + " (" + body.last_error + ")" : text;
    }
    await new Promise((resolve) => setTimeout(resolve, resetBulkPollMilliseconds));
  }
  return "still pending";
}

function presentCounter(value) {
  return Number.isInteger(value) ? String(value) : "unknown";
}

