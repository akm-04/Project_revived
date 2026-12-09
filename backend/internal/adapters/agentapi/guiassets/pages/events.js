"use strict";

import { describeReply, request } from "../transport.js";
import { confirmAction } from "../components/confirm_action.js";
import { openDurationPicker } from "../components/duration_picker.js";
import { mountExpandableList, openListPopup } from "../components/expandable_list.js";
import { actionRow, formatTime, formatTimeText, pageHeader, setStatus } from "../components/format.js";
import { actionButton, createModal, errorParagraph } from "../components/modal.js";
import { collapsibleSection } from "../components/section.js";
import { loadServers, mountServerPicker } from "../components/server_picker.js";
import { pictureElement } from "../pictures.js";
import { mountConfigurableEvents } from "./events_configurable.js";

const readEventsList = "events.list";
const readAssetStatus = "/agent/v1/reads/events.asset_status";
const commandDefinitionList = "events.definition.list";
const commandRunList = "events.run.list";
const commandSchedule = "events.schedule";
const commandExtend = "events.extend";
const commandEndNow = "events.end_now";
const commandCancel = "events.cancel";
const commandSetPermanent = "events.set_permanent";
const eventsListLimit = 200;
const listPageSize = 50;
let customMountSequence = 0;

const customTemplates = [
  {
    template: "skin_consume_pair",
    label: "1149 · Double Skin Consume",
    activityID: 1149,
    description: "The 832x661 event frame: a background, two composed skin cutouts, the list tab and the selected tab.",
    slots: [
      { label: "Background", path: "windows/activities/1149/1149_bg.png" },
      { label: "Left skin cutout 832x661", note: "composed from the chosen skin when the run is staged" },
      { label: "Right skin cutout 832x661", note: "composed from the chosen skin when the run is staged" },
      { label: "List tab 199x104", note: "drawn from both cutouts when the run is staged" },
      { label: "Selected tab 229x125", note: "drawn from both cutouts when the run is staged" },
    ],
  },
  {
    template: "academy_market",
    label: "1185 · Academy Supermarket",
    activityID: 1185,
    description: "The market panel is a code-only client table: slot, item, quantity, price and both limits. It has no pictures of its own.",
    slots: [{ label: "Market panel", note: "code-only client table with no picture assets" }],
  },
];

// Events (G39, G40, G41, BR11, BR12): the overview card opens the shared
// expandable list for Running, Scheduled and the catalogue; the schedule form
// stays behind its own section, and the configurable templates move to the
// Custom events section.
export function renderPage(container, context) {
  container.replaceChildren();
  container.append(pageHeader(context.page.label));
  container.setAttribute("aria-label", context.page.label);

  const state = {
    scope: "global",
    serverID: null,
    occurrences: [],
    groups: [],
    definitions: [],
    names: new Map(),
    assets: new Map(),
    runs: [],
    scheduleDuration: null,
  };
  const runPickers = new Map();

  const overview = createCard("Events", "events-overview");
  const serverPickerHost = document.createElement("div");
  serverPickerHost.id = "events-server-picker";
  const activeCount = paragraph("h3", "0 of 0 active");
  activeCount.id = "events-active-count";
  const runningButton = actionButton("Running (0)", false, "events-running");
  const scheduledButton = actionButton("Scheduled (0)", false, "events-scheduled");
  const catalogueButton = actionButton("Catalogue (0)", false, "events-catalogue");
  const refreshButton = actionButton("Refresh events", false, "events-refresh");
  const overviewStatus = errorParagraph();
  overviewStatus.id = "events-status";
  overview.body.append(
    serverPickerHost,
    activeCount,
    actionRow(runningButton, scheduledButton, catalogueButton, refreshButton),
    overviewStatus,
  );

  const scheduleSection = collapsibleSection("Schedule an event", {
    id: "events-schedule",
    page: context.page.id,
  });
  const scheduleBody = scheduleSection.body;
  const definitionsStatus = paragraph("hint", "Loading deployed event definitions…");
  definitionsStatus.id = "events-definitions-status";
  const definitionsFilter = document.createElement("input");
  definitionsFilter.type = "search";
  definitionsFilter.className = "form-control form-control-sm mb-2";
  definitionsFilter.id = "events-definitions-filter";
  definitionsFilter.placeholder = "Filter by activity name or id";
  definitionsFilter.setAttribute("aria-label", "filter deployed event definitions");
  const definitionsHost = document.createElement("div");
  definitionsHost.id = "events-definitions";
  const runsStatus = paragraph("hint", "");
  runsStatus.id = "events-runs-status";
  const pickScheduleDuration = actionButton("Choose duration", false, "events-schedule-duration");
  const scheduleDurationSummary = paragraph("hint", "No duration chosen.");
  scheduleDurationSummary.id = "events-schedule-duration-selected";
  const scheduleButton = actionButton("Schedule", true, "events-schedule");
  const scheduleResult = errorParagraph();
  scheduleResult.id = "events-schedule-result";
  scheduleBody.append(
    definitionsStatus,
    definitionsFilter,
    definitionsHost,
    runsStatus,
    scheduleDurationSummary,
    actionRow(pickScheduleDuration, scheduleButton),
    scheduleResult,
  );

  const customSection = collapsibleSection("Custom events", {
    id: "events-custom",
    page: context.page.id,
  });
  mountExpandableList(customSection.body, {
    search: false,
    selection: "none",
    emptyText: "No configurable event templates.",
    load: () => ({ rows: customTemplates, next: "" }),
    summary: (row) => ({
      title: row.label,
      subtitle: "template " + row.template + " · activity " + row.activityID,
    }),
    detail: (row) => customTemplateDetail(row, context),
  });

  container.append(overview.card, scheduleSection.element, customSection.element);

  refreshButton.addEventListener("click", () => void refreshEvents());
  runningButton.addEventListener("click", () => openEventList("Running events", liveRows("RUNNING"), { emptyText: "No event is running." }));
  scheduledButton.addEventListener("click", () => openEventList("Scheduled events", liveRows("SCHEDULED"), { emptyText: "No event is scheduled." }));
  catalogueButton.addEventListener("click", openCatalogue);
  pickScheduleDuration.addEventListener("click", chooseScheduleDuration);
  definitionsFilter.addEventListener("input", filterDefinitions);
  scheduleButton.addEventListener("click", scheduleEvents);

  start();

  async function start() {
    const loaded = await loadServers();
    if (loaded.servers.length > 0) {
      state.serverID = Number(loaded.servers[0].server_id);
    }
    mountServerPicker(serverPickerHost, {
      includeGlobal: true,
      multiple: false,
      global: true,
      selected: [],
      idPrefix: "events-server",
      onError: (message) => setStatus(overviewStatus, message, "error"),
      onChange: (value) => {
        state.scope = value.global ? "global" : "server";
        state.serverID = value.server_ids.length === 1 ? value.server_ids[0] : null;
        void refreshEvents();
      },
    });
    await Promise.all([loadAssets(), loadDefinitions(), loadRuns()]);
    await refreshEvents();
  }

  async function loadAssets() {
    const reply = await request(readAssetStatus);
    if (reply.unauthorized) {
      return;
    }
    if (!reply.ok) {
      setStatus(overviewStatus, describeReply(reply), "error");
      return;
    }
    const body = reply.body && typeof reply.body === "object" ? reply.body : {};
    const activities = Array.isArray(body.activities) ? body.activities : [];
    state.assets = new Map();
    for (const entry of activities) {
      if (Number.isInteger(entry.activity_id)) {
        state.assets.set(String(entry.activity_id), entry);
      }
    }
  }

  async function refreshEvents() {
    overviewStatus.textContent = "";
    if (state.scope === "global") {
      await refreshGlobalEvents();
      return;
    }
    if (state.serverID === null) {
      overviewStatus.textContent = "Select one server, or All servers.";
      state.occurrences = [];
      state.groups = [];
      updateCounts();
      return;
    }
    overviewStatus.textContent = "Loading events…";
    const [running, scheduled] = await Promise.all([
      readOccurrences(state.serverID, "RUNNING"),
      readOccurrences(state.serverID, "SCHEDULED"),
    ]);
    if (running.error !== "" || scheduled.error !== "") {
      setStatus(overviewStatus, running.error !== "" ? running.error : scheduled.error, "error");
      state.occurrences = [];
      state.groups = [];
      updateCounts();
      return;
    }
    state.groups = [];
    state.occurrences = running.occurrences.concat(scheduled.occurrences);
    state.occurrences.sort((left, right) => String(left.starts_at).localeCompare(String(right.starts_at)));
    overviewStatus.textContent = state.occurrences.length === 0 ? "No running or scheduled events on this server." : "";
    updateCounts();
  }

  // The global view reads groups plus server-only rows in one bounded page
  // (internal/application/events/service.go listGlobal).
  async function refreshGlobalEvents() {
    overviewStatus.textContent = "Loading events…";
    const reply = await request("/agent/v1/reads/" + encodeURIComponent(readEventsList) + "?limit=" + eventsListLimit);
    if (reply.unauthorized) {
      return;
    }
    if (!reply.ok) {
      setStatus(overviewStatus, describeReply(reply), "error");
      state.groups = [];
      state.occurrences = [];
      updateCounts();
      return;
    }
    const body = reply.body && typeof reply.body === "object" ? reply.body : {};
    const groups = Array.isArray(body.groups) ? body.groups : [];
    const occurrences = Array.isArray(body.occurrences) ? body.occurrences : [];
    state.groups = groups.filter(isLiveEvent);
    state.occurrences = occurrences.filter(isLiveEvent);
    state.groups.sort((left, right) => String(left.starts_at).localeCompare(String(right.starts_at)));
    state.occurrences.sort((left, right) => String(left.starts_at).localeCompare(String(right.starts_at)));
    overviewStatus.textContent = state.groups.length === 0 && state.occurrences.length === 0
      ? "No running or scheduled events."
      : "";
    updateCounts();
  }

  async function readOccurrences(serverID, phase) {
    const query = new URLSearchParams();
    query.set("server", String(serverID));
    query.set("state", phase);
    query.set("limit", String(eventsListLimit));
    const reply = await request("/agent/v1/reads/" + encodeURIComponent(readEventsList) + "?" + query.toString());
    if (reply.unauthorized) {
      return { occurrences: [], error: "" };
    }
    if (!reply.ok) {
      return { occurrences: [], error: describeReply(reply) };
    }
    const body = reply.body && typeof reply.body === "object" ? reply.body : {};
    return { occurrences: Array.isArray(body.occurrences) ? body.occurrences : [], error: "" };
  }

  function liveRows(phase) {
    const rows = [];
    for (const group of state.groups) {
      if (phase === undefined || group.state === phase) {
        rows.push({ kind: "group", group });
      }
    }
    for (const occurrence of state.occurrences) {
      if (phase === undefined || occurrence.state === phase) {
        rows.push({ kind: "occurrence", occurrence });
      }
    }
    return rows;
  }

  function updateCounts() {
    const live = liveRows();
    const active = new Set(live.map((row) => String(activityIDOf(row))));
    const ready = state.definitions.filter((definition) => definition.readiness === "READY").length;
    activeCount.textContent = active.size + " of " + ready + " active";
    runningButton.textContent = "Running (" + liveRows("RUNNING").length + ")";
    scheduledButton.textContent = "Scheduled (" + liveRows("SCHEDULED").length + ")";
    catalogueButton.textContent = "Catalogue (" + state.definitions.length + ")";
  }

  function openCatalogue() {
    openEventList("Event catalogue", state.definitions.map((definition) => ({ kind: "definition", definition })), {
      emptyText: "No event definitions are deployed.",
      filters: [{
        id: "assets",
        label: "Assets",
        options: [
          { value: "all", text: "All" },
          { value: "complete", text: "Complete only" },
          { value: "gaps", text: "With gaps" },
        ],
      }],
      actions: [{
        label: "Schedule",
        tone: "primary",
        selection: "single",
        run: (selected) => prefillSchedule(selected[0].definition.activity_id),
      }],
    });
  }

  function openEventList(title, rows, options) {
    const settings = options || {};
    let mounted = null;
    let dialog = null;
    void openListPopup({
      title,
      search: "Search by activity name or id",
      filters: settings.filters || [],
      selection: settings.selection || "none",
      emptyText: settings.emptyText || "No events.",
      actions: (settings.actions || []).map((action) => ({
        label: action.label,
        tone: action.tone,
        selection: action.selection,
        run: async (selected) => {
          await action.run(selected);
          if (dialog !== null) {
            dialog.close();
          }
        },
      })),
      load: ({ search, filters, after }) => pagedRows(rows.filter((row) => matchesSearch(row, search) && matchesAssetFilter(row, filters.assets)), after),
      summary: eventSummary,
      detail: (row) => eventDetail(row, () => {
        if (mounted !== null) {
          void mounted.reload();
        }
      }),
      onMounted: (instance, modal) => {
        mounted = instance;
        dialog = modal;
      },
    });
  }

  function pagedRows(rows, after) {
    const start = after === "" ? 0 : Number(after);
    if (!Number.isInteger(start) || start < 0) {
      return { rows: [], next: "" };
    }
    const page = rows.slice(start, start + listPageSize);
    const next = start + page.length < rows.length ? String(start + page.length) : "";
    return { rows: page, next };
  }

  function matchesSearch(row, search) {
    if (search === "") {
      return true;
    }
    const term = search.toLowerCase();
    const identifier = String(activityIDOf(row));
    return identifier.includes(term) || activityName(identifier).toLowerCase().includes(term) || stateOf(row).toLowerCase().includes(term);
  }

  function matchesAssetFilter(row, value) {
    if (value === undefined || value === "" || value === "all") {
      return true;
    }
    const entry = assetEntry(activityIDOf(row));
    if (entry === undefined) {
      return false;
    }
    if (value === "complete") {
      return entry.verdict === "COMPLETE";
    }
    return entry.verdict === "GAPS";
  }

  function eventSummary(row) {
    const identifier = activityIDOf(row);
    return {
      title: activityName(identifier),
      subtitle: subtitleOf(row),
      picture: "images/activities/" + identifier + ".png",
      badges: [stateBadge(row), scopeBadge(row), assetBadge(identifier)],
    };
  }

  function subtitleOf(row) {
    const identifier = activityIDOf(row);
    if (row.kind === "group") {
      return "activity " + identifier + " · group #" + row.group.id + runSuffix(row.group.run_id);
    }
    if (row.kind === "definition") {
      return "activity " + identifier + " · revision " + row.definition.revision + " · " + readinessText(row.definition.readiness);
    }
    return "activity " + identifier + " · " + serversText(row) + runSuffix(row.occurrence.run_id);
  }

  function stateBadge(row) {
    if (row.kind === "definition") {
      const readiness = row.definition.readiness;
      return { text: readinessText(readiness), tone: readiness === "READY" ? "green" : readiness === "CLIENT_CONTENT_MISSING" ? "yellow" : "grey" };
    }
    const phase = stateOf(row);
    const tones = { RUNNING: "green", SCHEDULED: "blue", CLAIM_WINDOW: "yellow", ENDED: "grey", ARCHIVED: "grey", CANCELLED: "red" };
    return { text: phase === "" ? "unknown" : phase, tone: tones[phase] || "grey" };
  }

  function scopeBadge(row) {
    if (row.kind === "definition") {
      return { text: "Catalogue", tone: "grey" };
    }
    if (row.kind === "group" || !isServerOnly(row.occurrence)) {
      return { text: "All servers", tone: "blue" };
    }
    return { text: "Server " + row.occurrence.logical_server_id, tone: "grey" };
  }

  function assetBadge(identifier) {
    const entry = assetEntry(identifier);
    if (entry === undefined) {
      return { text: "assets unknown", tone: "grey" };
    }
    const text = "assets " + entry.available + "/" + entry.referenced;
    if (entry.verdict === "COMPLETE") {
      return { text, tone: "green" };
    }
    if (entry.verdict === "GAPS") {
      return { text, tone: "yellow" };
    }
    return { text, tone: "grey" };
  }

  function eventDetail(row, reload) {
    const box = document.createElement("div");
    box.className = "d-flex flex-column gap-2";
    const identifier = activityIDOf(row);
    box.append(pictureElement("images/activities/" + identifier + ".png"));
    if (row.kind === "definition") {
      fillDefinitionDetail(box, row.definition);
      return box;
    }
    const entity = row.kind === "group" ? row.group : row.occurrence;
    fillEventDetail(box, row, entity);
    const status = errorParagraph();
    box.append(eventActions(row, status, reload), status);
    return box;
  }

  function fillDefinitionDetail(box, definition) {
    box.append(
      factLine("revision", String(definition.revision)),
      factLine("archetype", definition.archetype || "unknown"),
      factLine("deployed", definition.deployed_at === undefined ? "unknown" : formatTime(definition.deployed_at)),
      factLine("readiness", readinessText(definition.readiness)),
      factLine("default duration", Number.isInteger(definition.default_days) && definition.default_days > 0 ? definition.default_days + " days" : "no default"),
    );
    if (Array.isArray(definition.missing_paths) && definition.missing_paths.length > 0) {
      box.append(factLine("missing client content", definition.missing_paths.join(", ")));
    }
    if (definition.readiness_detail) {
      box.append(factLine("readiness check failed", definition.readiness_detail));
    }
    box.append(assetDetail(definition.activity_id));
  }

  function fillEventDetail(box, row, entity) {
    box.append(
      factLine("state", stateOf(row) || "unknown"),
      factLine("start", entity.starts_at === undefined ? "unknown" : formatTime(entity.starts_at)),
      factLine("end", entity.ends_at === null || entity.ends_at === undefined ? "permanent" : formatTime(entity.ends_at)),
    );
    if (stateOf(row) === "RUNNING") {
      box.append(factLine("days left", daysLeftText(entity.ends_at)));
    }
    if (stateOf(row) === "SCHEDULED") {
      box.append(factLine("starts in", startsInText(entity.starts_at)));
    }
    box.append(factLine("servers", serversText(row)), assetDetail(activityIDOf(row)));
    if (Number.isInteger(entity.run_id)) {
      box.append(factLine("staged run", "run #" + entity.run_id));
    }
  }

  function serversText(row) {
    if (row.kind === "group") {
      const group = row.group;
      const missing = missingServers(group);
      return coverageText(group) + (missing === "" ? "" : " · " + missing);
    }
    if (isServerOnly(row.occurrence)) {
      return "Server #" + row.occurrence.logical_server_id;
    }
    return "All servers (group #" + row.occurrence.global_group_id + ")";
  }

  function assetDetail(identifier) {
    const entry = assetEntry(identifier);
    if (entry === undefined) {
      return factLine("assets", "No asset record for activity " + identifier + "; completeness is unknown.");
    }
    const line = document.createElement("p");
    line.className = "mb-0";
    line.append(textNode("available " + entry.available + " of " + entry.referenced +
      " · missing " + entry.missing + " · needs publish " + entry.needs_publish + " · " + verdictText(entry.verdict)));
    return line;
  }

  function verdictText(verdict) {
    if (verdict === "COMPLETE") {
      return "complete";
    }
    if (verdict === "GAPS") {
      return "with gaps";
    }
    if (verdict === "NO_LUA") {
      return "no Lua references";
    }
    return "unknown";
  }

  function readinessText(readiness) {
    if (readiness === "READY") {
      return "ready";
    }
    if (readiness === "CLIENT_CONTENT_MISSING") {
      return "missing client content";
    }
    if (readiness === "SYNC_CONFLICT") {
      return "sync conflict";
    }
    return typeof readiness === "string" && readiness !== "" ? readiness.toLowerCase().replace(/_/g, " ") : "unknown";
  }

  function eventActions(row, status, reload) {
    if (row.kind === "group") {
      return groupActions(row.group, status, reload);
    }
    return occurrenceActions(row.occurrence, status, reload);
  }

  function occurrenceActions(occurrence, status, reload) {
    const buttons = [];
    if (occurrence.state === "SCHEDULED") {
      buttons.push(cancelButton(occurrence, status, reload));
    }
    if (occurrence.state === "RUNNING" || occurrence.state === "CLAIM_WINDOW") {
      buttons.push(occurrenceEndButton(occurrence, status, reload));
    }
    if ((occurrence.state === "SCHEDULED" || occurrence.state === "RUNNING") && hasEnd(occurrence)) {
      buttons.push(occurrenceExtendButton(occurrence, status, reload), occurrencePermanentButton(occurrence, status, reload));
    }
    if (buttons.length === 0) {
      return paragraph("hint", "No action is available for this state.");
    }
    return actionRow(...buttons);
  }

  function groupActions(group, status, reload) {
    const buttons = [];
    if (group.state === "RUNNING") {
      const endButton = actionButton("End now", false, "event-group-end-" + group.id);
      endButton.addEventListener("click", () => endGroupNow(group, status, reload));
      buttons.push(endButton);
    }
    if ((group.state === "RUNNING" || group.state === "SCHEDULED") && hasEnd(group)) {
      const permanentButton = actionButton("Make permanent", false, "event-group-permanent-" + group.id);
      permanentButton.addEventListener("click", () => makeGroupPermanent(group, status, reload));
      buttons.push(permanentButton);
    }
    if (buttons.length === 0) {
      return paragraph("hint", "No action is available for this state.");
    }
    return actionRow(...buttons);
  }

  function cancelButton(occurrence, status, reload) {
    const button = actionButton("Cancel", false, "event-cancel-" + occurrence.id);
    button.addEventListener("click", () => cancelOccurrence(occurrence, status, reload));
    return button;
  }

  function occurrenceEndButton(occurrence, status, reload) {
    const button = actionButton("End now", false, "event-end-" + occurrence.id);
    button.addEventListener("click", () => endOccurrenceNow(occurrence, status, reload));
    return button;
  }

  function occurrenceExtendButton(occurrence, status, reload) {
    const button = actionButton("Extend", false, "event-extend-" + occurrence.id);
    button.addEventListener("click", () => extendOccurrence(occurrence, status, reload));
    return button;
  }

  function occurrencePermanentButton(occurrence, status, reload) {
    const button = actionButton("Make permanent", false, "event-permanent-" + occurrence.id);
    button.addEventListener("click", () => makeOccurrencePermanent(occurrence, status, reload));
    return button;
  }

  function hasEnd(entity) {
    return entity.ends_at !== null && entity.ends_at !== undefined;
  }

  function coverageText(group) {
    if (!Number.isInteger(group.server_count) || !Number.isInteger(group.joined_count)) {
      return "unknown servers";
    }
    if (group.joined_count === group.server_count) {
      return "all " + group.server_count + " servers";
    }
    return group.joined_count + " of " + group.server_count + " servers";
  }

  function missingServers(group) {
    if (!Array.isArray(group.missing_servers) || group.missing_servers.length === 0) {
      return "";
    }
    const names = group.missing_servers.map((server) =>
      "#" + server.server_id + " " + (typeof server.name === "string" && server.name !== "" ? server.name : "unknown") +
      " (" + (typeof server.reason === "string" && server.reason !== "" ? server.reason : "unknown") + ")");
    return "not in this event: " + names.join(", ");
  }

  function activityIDOf(row) {
    if (row.kind === "definition") {
      return row.definition.activity_id;
    }
    return row.kind === "group" ? row.group.activity_id : row.occurrence.activity_id;
  }

  function stateOf(row) {
    if (row.kind === "definition") {
      return row.definition.readiness || "";
    }
    return row.kind === "group" ? row.group.state || "" : row.occurrence.state || "";
  }

  function runSuffix(runID) {
    return Number.isInteger(runID) ? " · run #" + runID : "";
  }

  function isServerOnly(occurrence) {
    return occurrence.global_group_id === null || occurrence.global_group_id === undefined;
  }

  function isLiveEvent(entry) {
    return entry.state === "RUNNING" || entry.state === "SCHEDULED";
  }

  function assetEntry(activityID) {
    return state.assets.get(String(activityID));
  }

  function activityName(activityID) {
    const identifier = String(activityID);
    const deployed = state.names.get(identifier);
    if (typeof deployed === "string" && deployed !== "") {
      return deployed;
    }
    const entry = assetEntry(activityID);
    if (entry !== undefined && typeof entry.name === "string" && entry.name !== "") {
      return entry.name;
    }
    return "Activity " + identifier;
  }

  function daysLeftText(endsAt) {
    if (endsAt === null || endsAt === undefined) {
      return "permanent";
    }
    const end = Date.parse(endsAt);
    if (Number.isNaN(end)) {
      return "unknown";
    }
    const days = Math.ceil((end - Date.now()) / 86400000);
    if (days <= 0) {
      return "less than a day left";
    }
    return days + (days === 1 ? " day left" : " days left");
  }

  function startsInText(startsAt) {
    const start = Date.parse(startsAt);
    if (Number.isNaN(start)) {
      return "unknown";
    }
    const days = Math.ceil((start - Date.now()) / 86400000);
    if (days <= 0) {
      return "starts now";
    }
    return "in " + days + (days === 1 ? " day" : " days");
  }

  function factLine(label, value) {
    const line = document.createElement("p");
    line.className = "mb-0";
    const name = document.createElement("strong");
    name.textContent = label + ": ";
    line.append(name);
    if (value instanceof Node) {
      line.append(value);
    } else {
      line.append(textNode(String(value)));
    }
    return line;
  }

  function textNode(text) {
    return document.createTextNode(text);
  }

  function prefillSchedule(activityID) {
    scheduleSection.element.open = true;
    const box = document.getElementById("event-definition-" + activityID);
    if (box !== null) {
      box.checked = true;
      scheduleSection.element.scrollIntoView({ block: "start" });
      setStatus(scheduleResult, "Activity " + activityID + " is chosen. Pick a duration, then press Schedule.", "");
      return;
    }
    setStatus(scheduleResult, "Activity " + activityID + " has no deployed definition to schedule.", "error");
  }

  // events.definition.list carries the operator name when the presentation
  // catalogue has the activity; the client name and the asset status fill the
  // rest, so a row never shows only a bare id (BR12).
  async function loadDefinitions() {
    definitionsStatus.textContent = "Loading deployed event definitions…";
    definitionsHost.replaceChildren();
    const reply = await request("/agent/v1/commands/" + encodeURIComponent(commandDefinitionList), {
      method: "POST",
      body: {
        reason: "list deployed event definitions for the events page",
        semantic_key: newSemanticKey(),
        payload: { limit: eventsListLimit },
      },
    });
    if (reply.unauthorized) {
      return;
    }
    if (!reply.ok) {
      setStatus(definitionsStatus, describeReply(reply), "error");
      return;
    }
    const result = commandResult(reply);
    state.definitions = Array.isArray(result.definitions) ? result.definitions : [];
    state.names.clear();
    for (const definition of state.definitions) {
      if (typeof definition.name === "string" && definition.name !== "") {
        state.names.set(String(definition.activity_id), definition.name);
      }
    }
    if (state.definitions.length === 0) {
      definitionsStatus.textContent = "No event definitions are deployed; deploy one under Advanced.";
      updateCounts();
      return;
    }
    definitionsStatus.textContent = "";
    for (const definition of state.definitions) {
      definitionsHost.append(definitionRow(definition));
    }
    refreshRunSelects();
    updateCounts();
  }

  function filterDefinitions() {
    const needle = definitionsFilter.value.trim().toLowerCase();
    for (const row of definitionsHost.children) {
      row.hidden = needle !== "" && !row.textContent.toLowerCase().includes(needle);
    }
  }

  function definitionRow(definition) {
    const row = document.createElement("div");
    row.className = "form-check d-flex flex-wrap align-items-center gap-2";
    const label = document.createElement("label");
    label.className = "form-check-label";
    const box = document.createElement("input");
    box.type = "checkbox";
    box.className = "form-check-input";
    box.id = "event-definition-" + definition.activity_id;
    const text = document.createElement("span");
    text.textContent = activityName(definition.activity_id) + " · activity " + definition.activity_id +
      " · " + (definition.archetype || "unknown") +
      " · readiness " + readinessText(definition.readiness) +
      (Number.isInteger(definition.default_days) && definition.default_days > 0 ? " · default " + definition.default_days + "d" : "");
    label.append(box, text);
    const runSelect = createRunSelect(definition.activity_id);
    runPickers.set(box, { activityID: definition.activity_id, select: runSelect });
    row.append(label, runSelect);
    return row;
  }

  async function loadRuns() {
    const reply = await request("/agent/v1/commands/" + encodeURIComponent(commandRunList), {
      method: "POST",
      body: {
        reason: "list staged skin-event runs for the schedule form",
        semantic_key: newSemanticKey(),
        payload: { limit: 100 },
      },
    });
    if (reply.unauthorized) {
      return;
    }
    if (!reply.ok) {
      setStatus(runsStatus, describeReply(reply), "error");
      return;
    }
    runsStatus.textContent = "";
    const result = commandResult(reply);
    state.runs = Array.isArray(result.runs) ? result.runs : [];
    refreshRunSelects();
  }

  function createRunSelect(activityID) {
    const select = document.createElement("select");
    select.className = "form-select form-select-sm";
    select.id = "event-definition-run-" + activityID;
    select.setAttribute("aria-label", "staged run for activity " + activityID);
    return select;
  }

  function refreshRunSelects() {
    for (const { activityID, select } of runPickers.values()) {
      const previous = select.value;
      const runs = runsForActivity(activityID);
      select.replaceChildren();
      const blank = document.createElement("option");
      blank.value = "";
      blank.textContent = "No staged run (built-in content)";
      select.append(blank);
      for (const run of runs) {
        const option = document.createElement("option");
        option.value = String(run.run_id);
        option.textContent = "run #" + run.run_id + " · " + runLabel(run);
        select.append(option);
      }
      select.value = previous;
      select.disabled = runs.length === 0;
      select.hidden = runs.length === 0;
    }
  }

  function runsForActivity(activityID) {
    const identifier = String(activityID);
    return state.runs.filter((run) =>
      Number.isInteger(run.run_id) && String(run.activity_id) === identifier);
  }

  function runLabel(run) {
    const name = typeof run.name === "string" && run.name !== "" ? run.name : "unnamed";
    const sha = typeof run.sha256 === "string" && run.sha256 !== "" ? " · " + run.sha256.slice(0, 12) : "";
    return name + sha;
  }

  function selectedRunID(box) {
    const entry = runPickers.get(box);
    if (entry === undefined || entry.select.value === "") {
      return null;
    }
    const runID = Number(entry.select.value);
    return Number.isInteger(runID) && runID > 0 ? runID : null;
  }

  async function chooseScheduleDuration() {
    const duration = await openDurationPicker({ title: "Event duration" });
    if (duration === null) {
      return;
    }
    state.scheduleDuration = duration;
    scheduleDurationSummary.textContent = "From " + formatTimeText(duration.start) + " to " + formatTimeText(duration.end) + ".";
  }

  async function scheduleEvents() {
    scheduleResult.textContent = "";
    if (state.scope === "server" && state.serverID === null) {
      setStatus(scheduleResult, "Select one server, or All servers.", "error");
      return;
    }
    if (state.scheduleDuration === null) {
      setStatus(scheduleResult, "Choose a duration first.", "error");
      return;
    }
    const duration = durationText(state.scheduleDuration);
    if (duration.error) {
      setStatus(scheduleResult, duration.error, "error");
      return;
    }
    const ticked = Array.from(definitionsHost.querySelectorAll("input[type=checkbox]:checked"));
    if (ticked.length === 0) {
      setStatus(scheduleResult, "Tick at least one event.", "error");
      return;
    }
    const targets = ticked.map((box) => {
      const activityID = Number(box.id.slice("event-definition-".length));
      return { activityID, runID: selectedRunID(box) };
    });
    const target = state.scope === "global" ? "every current and future server" : "server #" + state.serverID;
    const confirmation = await confirmAction({
      title: "Schedule events",
      summary: "Schedule " + targets.map((entry) =>
        activityName(entry.activityID) + " (activity " + entry.activityID + ")" +
        (entry.runID === null ? "" : " with run #" + entry.runID)).join(", ") +
        " on " + target +
        " from " + formatTimeText(state.scheduleDuration.start) + " for " + duration.text + ".",
      confirmLabel: "Schedule",
    });
    if (confirmation === null) {
      return;
    }
    scheduleButton.disabled = true;
    const outcomes = [];
    let allApplied = true;
    for (let index = 0; index < targets.length; index += 1) {
      const semanticKey = targets.length === 1
        ? confirmation.semantic_key
        : confirmation.semantic_key + "-" + index;
      const payload = {
        activity_id: targets[index].activityID,
        start: state.scheduleDuration.start,
        duration: duration.text,
      };
      if (targets[index].runID !== null) {
        payload.run_id = targets[index].runID;
      }
      if (state.scope === "global") {
        payload.scope = "global";
      } else {
        payload.scope = "server";
        payload.logical_server_ids = [state.serverID];
      }
      const reply = await request("/agent/v1/commands/" + encodeURIComponent(commandSchedule), {
        method: "POST",
        body: {
          reason: confirmation.reason,
          semantic_key: semanticKey,
          payload,
        },
      });
      if (reply.unauthorized) {
        scheduleButton.disabled = false;
        return;
      }
      if (!reply.ok) {
        allApplied = false;
      }
      outcomes.push("activity " + targets[index].activityID +
        (targets[index].runID === null ? "" : " run #" + targets[index].runID) + ": " + describeOccurrenceReply(reply));
    }
    scheduleButton.disabled = false;
    setStatus(scheduleResult, outcomes.join("\n") + "\nreason: " + confirmation.reason, allApplied ? "success" : "error");
    if (allApplied) {
      await refreshEvents();
    }
  }

  async function cancelOccurrence(occurrence, status, reload) {
    status.textContent = "";
    const confirmation = await confirmAction({
      title: "Cancel occurrence",
      summary: "Cancel occurrence #" + occurrence.id + " of " + activityName(occurrence.activity_id) + " before it starts.",
      confirmLabel: "Cancel occurrence",
    });
    if (confirmation === null) {
      return;
    }
    await runOccurrenceCommand(commandCancel, { occurrence_id: occurrence.id }, occurrence, confirmation, "cancel", status, reload);
  }

  async function extendOccurrence(occurrence, status, reload) {
    status.textContent = "";
    const duration = await openDurationPicker({ title: "Extend by" });
    if (duration === null) {
      return;
    }
    const text = durationText(duration);
    if (text.error) {
      setStatus(status, text.error, "error");
      return;
    }
    const confirmation = await confirmAction({
      title: "Extend occurrence",
      summary: "Extend occurrence #" + occurrence.id + " by " + text.text + ".",
      confirmLabel: "Extend",
    });
    if (confirmation === null) {
      return;
    }
    await runOccurrenceCommand(commandExtend, { occurrence_id: occurrence.id, duration: text.text }, occurrence, confirmation, "extend", status, reload);
  }

  async function endOccurrenceNow(occurrence, status, reload) {
    status.textContent = "";
    const confirmation = await confirmAction({
      title: "End occurrence now",
      summary: "End occurrence #" + occurrence.id + " now; its claim window still opens.",
      confirmLabel: "End now",
    });
    if (confirmation === null) {
      return;
    }
    await runOccurrenceCommand(commandEndNow, { occurrence_id: occurrence.id }, occurrence, confirmation, "end now", status, reload);
  }

  async function makeOccurrencePermanent(occurrence, status, reload) {
    status.textContent = "";
    const confirmation = await confirmAction({
      title: "Make occurrence permanent",
      summary: "Make occurrence #" + occurrence.id + " permanent; it then runs until ended by hand.",
      confirmLabel: "Make permanent",
    });
    if (confirmation === null) {
      return;
    }
    await runOccurrenceCommand(commandSetPermanent, { occurrence_id: occurrence.id }, occurrence, confirmation, "make permanent", status, reload);
  }

  async function runOccurrenceCommand(name, payload, occurrence, confirmation, label, status, reload) {
    const reply = await request("/agent/v1/commands/" + encodeURIComponent(name), {
      method: "POST",
      body: {
        reason: confirmation.reason,
        semantic_key: confirmation.semantic_key,
        expected_revision: occurrence.revision,
        payload,
      },
    });
    if (reply.unauthorized) {
      return;
    }
    setStatus(status, label + ": " + describeOccurrenceReply(reply) + "\nreason: " + confirmation.reason, reply.ok ? "success" : "error");
    if (reply.ok) {
      await refreshEvents();
      reload();
    }
  }

  async function endGroupNow(group, status, reload) {
    const confirmation = await confirmAction({
      title: "End all-server event",
      summary: "End group #" + group.id + " now on every server; each claim window still opens.",
      confirmLabel: "End now",
    });
    if (confirmation === null) {
      return;
    }
    await runGroupCommand(commandEndNow, { group_id: group.id }, group, confirmation, "end now", status, reload);
  }

  async function makeGroupPermanent(group, status, reload) {
    const confirmation = await confirmAction({
      title: "Make all-server event permanent",
      summary: "Make group #" + group.id + " permanent on every server; it then runs until ended by hand.",
      confirmLabel: "Make permanent",
    });
    if (confirmation === null) {
      return;
    }
    await runGroupCommand(commandSetPermanent, { group_id: group.id }, group, confirmation, "make permanent", status, reload);
  }

  async function runGroupCommand(name, payload, group, confirmation, label, status, reload) {
    const reply = await request("/agent/v1/commands/" + encodeURIComponent(name), {
      method: "POST",
      body: {
        reason: confirmation.reason,
        semantic_key: confirmation.semantic_key,
        expected_revision: group.revision,
        payload,
      },
    });
    if (reply.unauthorized) {
      return;
    }
    setStatus(status, "group " + label + ": " + describeGroupReply(reply) + "\nreason: " + confirmation.reason, reply.ok ? "success" : "error");
    if (reply.ok) {
      await refreshEvents();
      reload();
    }
  }

  function customTemplateDetail(row, pageContext) {
    const host = document.createElement("div");
    customMountSequence += 1;
    const prefix = "events-custom-" + row.template + "-" + customMountSequence;
    const previewButton = actionButton("Preview", false, prefix + "-preview");
    previewButton.addEventListener("click", () => openTemplatePreview(row));
    const formHost = document.createElement("div");
    formHost.className = "mt-2";
    host.append(actionRow(previewButton), formHost);
    mountConfigurableEvents(formHost, pageContext, {
      template: row.template,
      embedded: true,
      identifierPrefix: prefix,
      onRunStaged: () => { void loadRuns(); },
    });
    return host;
  }

  function openTemplatePreview(template) {
    const dialog = createModal({ title: "Preview " + template.label, modalId: "events-template-preview", wide: true });
    const intro = paragraph("module-help", template.description);
    const layout = document.createElement("div");
    layout.className = "row g-3";
    for (const slot of template.slots) {
      const column = document.createElement("div");
      column.className = "col-md-6";
      const title = document.createElement("div");
      title.className = "form-label";
      title.textContent = slot.label;
      const frame = document.createElement("div");
      frame.className = "border rounded bg-secondary-lt p-4 text-center";
      if (typeof slot.path === "string" && slot.path !== "") {
        frame.append(pictureElement(slot.path));
        const path = document.createElement("code");
        path.className = "d-block mt-2";
        path.textContent = slot.path;
        frame.append(path);
      } else {
        const missing = document.createElement("span");
        missing.className = "text-secondary";
        missing.textContent = slot.note + " (no picture path)";
        frame.append(missing);
      }
      column.append(title, frame);
      layout.append(column);
    }
    dialog.body.append(intro, layout);
    const close = actionButton("Close", false, "events-template-preview-close");
    close.addEventListener("click", () => dialog.close());
    dialog.footer.append(close);
  }
}

// durationText maps the picker's span onto the duration strings the events
// owner parses: the day presets, whole hours, or "permanent"
// (internal/domain/events/cycle.go:27-45).
function durationText(duration) {
  const span = Date.parse(duration.end) - Date.parse(duration.start);
  if (Number.isNaN(span) || span <= 0) {
    return { error: "The end must be after the start." };
  }
  const hours = span / 3600000;
  if (!Number.isInteger(hours)) {
    return { error: "Event durations are whole hours; adjust the end time." };
  }
  const presets = { 24: "1d", 72: "3d", 168: "7d", 336: "14d", 720: "30d" };
  if (presets[hours] !== undefined) {
    return { text: presets[hours] };
  }
  if (hours < 1 || hours > 24 * 365) {
    return { error: "Event durations are 1 to 8760 hours." };
  }
  return { text: hours + "h" };
}

function commandResult(reply) {
  const body = reply.body && typeof reply.body === "object" ? reply.body : {};
  return body.result && typeof body.result === "object" ? body.result : {};
}

function describeOccurrenceReply(reply) {
  if (!reply.ok) {
    return describeReply(reply);
  }
  const body = reply.body && typeof reply.body === "object" ? reply.body : {};
  const result = body.result && typeof body.result === "object" ? body.result : {};
  const parts = ["state " + (typeof body.state === "string" && body.state !== "" ? body.state : "unknown")];
  if (Array.isArray(result.occurrences)) {
    parts.push(result.occurrences.length + " occurrence(s)");
  }
  if (result.group && typeof result.group === "object" && Number.isInteger(result.group.group_id)) {
    parts.push("group #" + result.group.group_id + " " + (typeof result.group.state === "string" ? result.group.state : "unknown"));
  }
  if (Number.isInteger(result.id)) {
    parts.push("occurrence #" + result.id + " " + (typeof result.state === "string" ? result.state : "unknown"));
  }
  if (result.ends_at === null) {
    parts.push("permanent");
  } else if (typeof result.ends_at === "string" && result.ends_at !== "") {
    parts.push("ends " + result.ends_at);
  }
  return parts.join(", ");
}

function describeGroupReply(reply) {
  if (!reply.ok) {
    return describeReply(reply);
  }
  const result = commandResult(reply);
  const parts = [];
  if (Number.isInteger(result.group_id)) {
    parts.push("group #" + result.group_id);
  }
  if (typeof result.state === "string" && result.state !== "") {
    parts.push("state " + result.state);
  }
  if (Number.isInteger(result.occurrence_count)) {
    parts.push(result.occurrence_count + " occurrence(s)");
  }
  if (result.ends_at === null) {
    parts.push("permanent");
  } else if (typeof result.ends_at === "string" && result.ends_at !== "") {
    parts.push("ends " + result.ends_at);
  }
  return parts.length === 0 ? "unknown" : parts.join(", ");
}

function newSemanticKey() {
  if (window.crypto && typeof window.crypto.randomUUID === "function") {
    return window.crypto.randomUUID();
  }
  const bytes = new Uint8Array(16);
  window.crypto.getRandomValues(bytes);
  return Array.from(bytes, (value) => value.toString(16).padStart(2, "0")).join("");
}

function createCard(title, identifier) {
  const card = document.createElement("section");
  card.className = "card mb-3";
  if (identifier) {
    card.id = identifier;
  }
  const header = document.createElement("div");
  header.className = "card-header";
  const heading = document.createElement("h2");
  heading.className = "card-title mb-0";
  heading.textContent = title;
  header.append(heading);
  const body = document.createElement("div");
  body.className = "card-body";
  card.append(header, body);
  return { card, body };
}

function paragraph(className, text) {
  const element = document.createElement("p");
  element.className = className;
  element.textContent = text;
  return element;
}
