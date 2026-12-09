"use strict";

import { describeReply, request } from "../transport.js";
import { navigateButton, pageHeader } from "../components/format.js";

const summaryRead = "/agent/v1/reads/dashboard.summary";
const pingsRead = "/agent/v1/reads/dashboard.pings";
const refreshChoices = [1, 3, 10, 30, 60];
const defaultRefreshSeconds = 10;
const refreshStorageKey = "gxbDashboardRefreshSeconds";

// Inline SVG needs its namespace, which is not an external resource fetch.
const svgNamespace = "http://www.w3.org/2000/svg";
const chartWidth = 320;
const chartHeight = 96;
const chartLeft = 44;
const chartRight = 312;
const chartTop = 12;
const chartBottom = 76;

// renderPage draws dashboard.summary as overview cards (G7, G20, G21). The
// facts render as soon as that one read answers and the ping graphs follow it,
// so the first open never waits for both (G33). The auto-refresh choice is kept
// per browser; a tick is skipped while a request is in flight, and the timer
// stops once the page is left.
export function renderPage(container, context) {
  container.replaceChildren();
  const heading = pageHeader(context.page.label);
  const help = document.createElement("p");
  help.className = "module-help";
  help.textContent = "Server URL, backend version, configured paths, servers, events, OTA lanes and lazy asset downloads at a glance.";
  const controls = document.createElement("div");
  controls.className = "d-flex flex-wrap gap-2 align-items-center mb-2";
  const refreshLabel = document.createElement("label");
  refreshLabel.className = "form-label mb-0";
  refreshLabel.htmlFor = "dashboard-refresh-seconds";
  refreshLabel.textContent = "Auto-refresh";
  const refreshSelect = document.createElement("select");
  refreshSelect.className = "form-select form-select-sm w-auto";
  refreshSelect.id = "dashboard-refresh-seconds";
  for (const seconds of refreshChoices) {
    const option = document.createElement("option");
    option.value = String(seconds);
    option.textContent = seconds + " s";
    refreshSelect.append(option);
  }
  refreshSelect.value = String(readRefreshSeconds());
  controls.append(refreshLabel, refreshSelect);
  const status = document.createElement("p");
  status.className = "status";
  status.id = "dashboard-status";
  status.setAttribute("role", "status");
  const overview = document.createElement("div");
  overview.className = "row g-2";
  overview.id = "dashboard-overview";
  const pings = document.createElement("section");
  pings.className = "mt-3";
  pings.id = "dashboard-pings";
  const details = document.createElement("section");
  details.className = "mt-3";
  details.id = "dashboard-details";
  container.append(heading, help, controls, status, overview, pings, details);

  let timer = null;
  let inFlight = false;

  // The overview cards (server URL, versions, paths, online count) paint before
  // the network charts are requested, so the cheap facts never wait for them.
  async function tick() {
    if (inFlight) {
      return;
    }
    if (!container.isConnected) {
      stop();
      return;
    }
    inFlight = true;
    try {
      await loadSummary(overview, details, status);
      await loadPings(pings);
    } finally {
      inFlight = false;
    }
  }

  function schedule(seconds) {
    if (timer !== null) {
      clearInterval(timer);
    }
    timer = setInterval(() => {
      void tick();
    }, seconds * 1000);
  }

  function stop() {
    if (timer !== null) {
      clearInterval(timer);
      timer = null;
    }
  }

  refreshSelect.addEventListener("change", () => {
    const seconds = readChoice(refreshSelect.value);
    writeRefreshSeconds(seconds);
    schedule(seconds);
  });

  paintLoadingPlaceholder(overview);
  void tick();
  schedule(readRefreshSeconds());
}

// BR17: the first paint is a skeleton of spinner cards until dashboard.summary
// answers, so the page is never an empty card.
function paintLoadingPlaceholder(overview) {
  overview.dataset.loading = "true";
  overview.replaceChildren();
  for (let index = 0; index < 4; index += 1) {
    const column = document.createElement("div");
    column.className = "col-sm-6 col-lg-4";
    const body = document.createElement("div");
    body.className = "card card-body h-100";
    const label = document.createElement("div");
    label.className = "text-secondary";
    label.textContent = "Loading dashboard facts";
    const spinner = document.createElement("div");
    spinner.className = "spinner-border spinner-border-sm text-secondary mt-2";
    spinner.setAttribute("role", "status");
    spinner.setAttribute("aria-label", "Loading the dashboard summary");
    body.append(label, spinner);
    column.append(body);
    overview.append(column);
  }
}

async function loadSummary(overview, details, status) {
  const reply = await request(summaryRead);
  if (reply.unauthorized) {
    return;
  }
  if (!reply.ok) {
    status.textContent = describeReply(reply);
    if (overview.dataset.loading === "true") {
      overview.dataset.loading = "false";
      overview.replaceChildren(card("Dashboard summary", "Unavailable", "dashboard-summary-error", describeReply(reply)));
    }
    return;
  }
  status.textContent = "Updated " + new Date().toLocaleTimeString();
  const summary = reply.body && typeof reply.body === "object" ? reply.body : {};
  const reachable = summary.api && summary.api.reachable === true;
  overview.dataset.loading = "false";
  overview.replaceChildren();
  const warning = setupWarning(summary.setup);
  if (warning) {
    overview.append(warning);
  }
  overview.append(
    serverURLCard(summary),
    card("Backend version", versionText(summary.version), "dashboard-backend-version", versionNote(summary.version)),
    card("Backend", backendText(summary.backend), "dashboard-backend"),
    card("API ping", pingText(summary.api), "dashboard-api-ping"),
    card("Players online", onlineText(summary.servers, reachable), "dashboard-players-online"),
    card("Last DB snapshot", snapshotText(summary.db_snapshot), "dashboard-db-snapshot"),
    card("OTA code", laneText(summary.ota, "code"), "dashboard-ota-code"),
    card("OTA assets", laneText(summary.ota, "assets"), "dashboard-ota-assets"),
    card("OTA catalog", laneText(summary.ota, "catalog"), "dashboard-ota-catalog"),
    card("Active events", countText(summary.events), "dashboard-active-events"),
    card("Lazy asset downloads", assetText(summary.assets), "dashboard-lazy-assets", "Files the OTA server served, and files it could not find."),
    card("Cloudflare metrics", cloudflareText(summary.cloudflare_metrics), "dashboard-cloudflare"),
    pathsCard(summary),
  );
  details.replaceChildren();
  const errors = Array.isArray(summary.errors) ? summary.errors : [];
  if (errors.length === 0) {
    return;
  }
  const heading = document.createElement("h3");
  heading.className = "module-title";
  heading.textContent = "Partial readings";
  const list = document.createElement("ul");
  list.id = "dashboard-errors";
  for (const error of errors) {
    const item = document.createElement("li");
    item.textContent = String(error);
    list.append(item);
  }
  details.append(heading, list);
}

async function loadPings(section) {
  const reply = await request(pingsRead);
  if (reply.unauthorized) {
    return;
  }
  renderPings(section, reply);
}

function card(title, value, identifier, note) {
  const column = document.createElement("div");
  column.className = "col-sm-6 col-lg-4";
  const body = document.createElement("div");
  body.className = "card card-body h-100";
  const label = document.createElement("div");
  label.className = "text-secondary";
  label.textContent = title;
  const content = document.createElement("div");
  content.className = "h3 mb-0";
  if (value instanceof Node) {
    content.append(value);
  } else {
    content.textContent = value;
  }
  if (identifier) {
    content.id = identifier;
  }
  body.append(label, content);
  if (note) {
    const hint = document.createElement("div");
    hint.className = "text-secondary small mt-1";
    hint.textContent = note;
    if (identifier) {
      hint.id = identifier + "-note";
    }
    body.append(hint);
  }
  column.append(body);
  return column;
}

function pathsCard(summary) {
  const column = document.createElement("div");
  column.className = "col-12";
  const body = document.createElement("div");
  body.className = "card card-body";
  const title = document.createElement("h3");
  title.className = "card-title";
  title.textContent = "Configured paths";
  const list = document.createElement("dl");
  list.className = "row mb-0";
  list.id = "dashboard-paths";
  const settings = settingsOf(summary);
  const rows = [
    ["Backend path", settings.backend_path],
    ["Res path", settings.res_path],
    ["APK res path", settings.apk_res_path],
    ["Recovered res path", settings.recovered_res_path],
    ["Backup folder", settings.backup_path],
    ["App repack folder", settings.app_repack_path],
    ["Toolchain", settings.toolchain_path === "" ? "system-wide" : settings.toolchain_path],
  ];
  for (const [label, value] of rows) {
    const term = document.createElement("dt");
    term.className = "col-5 col-md-3";
    term.textContent = label;
    const description = document.createElement("dd");
    description.className = "col-7 col-md-9 text-break";
    if (typeof value === "string" && value !== "") {
      description.textContent = value;
    } else {
      description.append("Not set ", navigateButton("Set on Settings", "settings"));
    }
    list.append(term, description);
  }
  body.append(title, list);
  column.append(body);
  return column;
}

// setupWarning lists every P1/P2 item the start, build and publish gate
// refuses on, so the operator fixes them on Settings before trying again. A
// ready report adds nothing to the page.
function setupWarning(setup) {
  if (!setup || typeof setup !== "object" || setup.ready !== false) {
    return null;
  }
  const items = Array.isArray(setup.items) ? setup.items : [];
  const failing = items.filter((item) => item && item.ok === false);
  const column = document.createElement("div");
  column.className = "col-12";
  const alert = document.createElement("div");
  alert.className = "alert alert-warning";
  alert.id = "dashboard-setup-warning";
  alert.setAttribute("role", "alert");
  const title = document.createElement("h3");
  title.className = "alert-title";
  title.textContent = "Setup is incomplete";
  const intro = document.createElement("p");
  intro.className = "mb-1";
  intro.textContent = "Starting the backend, building OTA and publishing are refused until these are fixed:";
  const list = document.createElement("ul");
  list.className = "mb-2";
  for (const item of failing) {
    const row = document.createElement("li");
    row.textContent = presentText(item.label, presentText(item.key, "Unknown item")) + ": " + presentText(item.message, "not ready");
    list.append(row);
  }
  if (failing.length === 0) {
    const row = document.createElement("li");
    row.textContent = "The readiness check itself failed.";
    list.append(row);
  }
  alert.append(title, intro, list, navigateButton("Open Settings", "settings"));
  column.append(alert);
  return column;
}

function settingsOf(summary) {
  return summary.settings && typeof summary.settings === "object" ? summary.settings : {};
}

// serverURLText names each public URL by its role, so the operator sees the
// SDK, game API and assets addresses apart instead of one unlabelled string.
// BR7: the addresses stay on one monospace line each, never broken mid-word;
// one copy button copies them all for a support ticket.
function serverURLCard(summary) {
  const column = document.createElement("div");
  column.className = "col-sm-6 col-lg-4";
  const body = document.createElement("div");
  body.className = "card card-body h-100";
  const label = document.createElement("div");
  label.className = "text-secondary";
  label.textContent = "Server URL";
  const lines = document.createElement("div");
  lines.id = "dashboard-server-url";
  const text = serverURLText(summary);
  if (text === "Not set") {
    lines.className = "h3 mb-0";
    lines.textContent = text;
  } else {
    lines.className = "server-url";
    for (const part of text.split(", ")) {
      const line = document.createElement("code");
      line.textContent = part;
      lines.append(line);
    }
  }
  const copy = document.createElement("button");
  copy.type = "button";
  copy.className = "btn btn-sm btn-outline-secondary mt-0";
  copy.id = "dashboard-server-url-copy";
  copy.textContent = "Copy";
  copy.disabled = text === "Not set";
  copy.addEventListener("click", () => {
    void copyText(text, copy);
  });
  body.append(label, lines, copy);
  const note = serverURLNote(summary);
  if (note) {
    const hint = document.createElement("div");
    hint.className = "text-secondary small mt-1";
    hint.textContent = note;
    body.append(hint);
  }
  column.append(body);
  return column;
}

async function copyText(text, button) {
  try {
    await navigator.clipboard.writeText(text);
    button.textContent = "Copied";
  } catch (error) {
    button.textContent = "Copy failed";
  }
}

function serverURLText(summary) {
  const urls = publicURLsOf(summary);
  const parts = [];
  for (const [role, label] of [["sdk", "SDK"], ["api", "Game API"], ["assets", "Assets"]]) {
    if (urls.get(role)) {
      parts.push(label + ": " + urls.get(role));
    }
  }
  if (parts.length > 0) {
    return parts.join(", ");
  }
  return "Not set";
}

function publicURLsOf(summary) {
  const urls = new Map();
  const values = summary && typeof summary === "object" ? summary.public_urls : null;
  if (Array.isArray(values)) {
    if (typeof values[0] === "string" && values[0] !== "") {
      urls.set("api", values[0]);
    }
  } else if (values && typeof values === "object") {
    for (const [role, value] of Object.entries(values)) {
      if (typeof value === "string" && value !== "") {
        urls.set(role, value);
      }
    }
  }
  const settings = settingsOf(summary);
  if (!urls.has("api") && typeof settings.server_url === "string" && settings.server_url !== "") {
    urls.set("api", settings.server_url);
  }
  return urls;
}

// serverURLNote names where the URL came from, so an environment-provided value
// is not mistaken for a setting the page can change (G32).
function serverURLNote(summary) {
  const settings = settingsOf(summary);
  if (settings.server_url_source === "env_file") {
    return "from the backend env file";
  }
  if (settings.server_url_source === "agent_environment") {
    return "from the agent's environment; set an env file to change it here";
  }
  if (publicURLsOf(summary).size === 0) {
    return "Set the SDK, Game API and Assets URLs on the Server page.";
  }
  return undefined;
}

function renderPings(section, reply) {
  section.replaceChildren();
  const heading = document.createElement("h3");
  heading.className = "module-title";
  heading.textContent = "Network";
  section.append(heading);
  if (!reply.ok) {
    const failure = document.createElement("p");
    failure.className = "status";
    failure.textContent = "Ping history is unavailable: " + describeReply(reply);
    section.append(failure);
    return;
  }
  const body = reply.body && typeof reply.body === "object" ? reply.body : {};
  const targets = Array.isArray(body.targets) ? body.targets : [];
  // The loopback ports always answer in about a millisecond, so their charts
  // are noise; one status line keeps the fact without two flat graphs (BR7).
  const local = targets.filter((target) => isLocalPingTarget(target));
  const remote = targets.filter((target) => !isLocalPingTarget(target));
  if (remote.length === 0 && local.length === 0) {
    const empty = document.createElement("p");
    empty.className = "status";
    empty.textContent = "No network target is configured.";
    section.append(empty);
  } else {
    if (remote.length > 0) {
      const grid = document.createElement("div");
      grid.className = "row g-2";
      grid.id = "dashboard-ping-cards";
      for (const target of remote) {
        grid.append(pingCard(target));
      }
      section.append(grid);
    }
    if (local.length > 0) {
      section.append(localPortsLine(local));
    }
  }
  const omitted = Array.isArray(body.omitted) ? body.omitted : [];
  if (omitted.length > 0) {
    const note = document.createElement("p");
    note.className = "small text-secondary mt-2 mb-0";
    note.id = "dashboard-ping-omitted";
    note.textContent = "Not probed: " + omitted.map(omissionText).join("; ");
    section.append(note);
  }
}

function isLocalPingTarget(target) {
  const entry = target && typeof target === "object" ? target : {};
  return entry.id === "backend_operator" || entry.id === "backend_api" || entry.id === "backend_realtime";
}

function localPortsLine(targets) {
  const line = document.createElement("p");
  line.className = "small text-secondary mt-2 mb-0";
  line.id = "dashboard-local-ports";
  line.textContent = "Local ports: " + targets.map(localPortText).join(" · ");
  return line;
}

function localPortText(target) {
  const entry = target && typeof target === "object" ? target : {};
  const label = presentText(entry.label, presentText(entry.id, "unknown")).replace(" (TCP connect time)", "");
  const samples = Array.isArray(entry.samples) ? entry.samples : [];
  const latest = samples.length > 0 ? samples[samples.length - 1] : null;
  const milliseconds = sampleMilliseconds(latest);
  if (milliseconds === null) {
    return label + ": down";
  }
  return label + ": up " + formatMilliseconds(milliseconds);
}

function omissionText(omission) {
  const entry = omission && typeof omission === "object" ? omission : {};
  return presentText(entry.id, "unknown") + " (" + presentText(entry.reason, "no reason given") + ")";
}

function pingCard(target) {
  const entry = target && typeof target === "object" ? target : {};
  const samples = Array.isArray(entry.samples) ? entry.samples : [];
  const column = document.createElement("div");
  column.className = "col-12 col-lg-6";
  const body = document.createElement("div");
  body.className = "card card-body";
  const title = document.createElement("div");
  title.className = "text-secondary";
  title.textContent = presentText(entry.label, presentText(entry.id, "unknown"));
  const address = document.createElement("div");
  address.className = "small text-break";
  address.textContent = presentText(entry.address, "unknown");
  const chart = pingChart(samples);
  const summary = document.createElement("div");
  summary.className = "small mt-1";
  summary.textContent = pingSummary(samples);
  body.append(title, address, chart, summary);
  column.append(body);
  return column;
}

// pingChart draws the retained samples as an inline SVG line chart. Successful
// samples are a polyline; failed ones are dots on the baseline in the danger
// colour. Colours come from Tabler classes through currentColor, so light and
// dark themes both work without inline styles (CSP).
function pingChart(samples) {
  const svg = svgElement("svg", {
    viewBox: "0 0 " + chartWidth + " " + chartHeight,
    class: "w-100",
    role: "img",
    "aria-label": "Latency samples over time",
  });
  const successful = [];
  for (const sample of samples) {
    if (sampleMilliseconds(sample) !== null) {
      successful.push(sampleMilliseconds(sample));
    }
  }
  const maximum = successful.length > 0 ? Math.max(...successful) : 1;
  const minimum = successful.length > 0 ? Math.min(...successful) : 0;
  const scaleMaximum = maximum <= 0 ? 1 : maximum;
  const span = Math.max(1, samples.length - 1);
  const xAt = (index) => chartLeft + (index / span) * (chartRight - chartLeft);
  const yAt = (value) => chartBottom - (Math.min(value, scaleMaximum) / scaleMaximum) * (chartBottom - chartTop);

  svg.append(
    svgElement("line", {
      x1: chartLeft, y1: chartBottom, x2: chartRight, y2: chartBottom,
      class: "text-secondary", stroke: "currentColor", "stroke-width": "1", opacity: "0.4",
    }),
    chartLabel(formatMilliseconds(maximum), 0, chartTop + 4, "start"),
    chartLabel(formatMilliseconds(minimum), 0, chartBottom, "start"),
  );

  const points = [];
  for (let index = 0; index < samples.length; index += 1) {
    const milliseconds = sampleMilliseconds(samples[index]);
    if (milliseconds === null) {
      svg.append(svgElement("circle", {
        cx: xAt(index).toFixed(1), cy: chartBottom, r: "1.8",
        class: "text-danger", fill: "currentColor",
      }));
      continue;
    }
    points.push(xAt(index).toFixed(1) + "," + yAt(milliseconds).toFixed(1));
  }
  if (points.length > 0) {
    svg.append(svgElement("polyline", {
      points: points.join(" "),
      class: "text-primary", fill: "none", stroke: "currentColor", "stroke-width": "2",
    }));
  } else {
    svg.append(chartLabel("no samples yet", chartLeft, (chartTop + chartBottom) / 2, "start"));
  }
  if (samples.length > 0) {
    svg.append(
      chartLabel(clockText(samples[0]), chartLeft, chartHeight - 4, "start"),
      chartLabel(clockText(samples[samples.length - 1]), chartRight, chartHeight - 4, "end"),
    );
  }
  return svg;
}

function svgElement(name, attributes) {
  const element = document.createElementNS(svgNamespace, name);
  for (const [key, value] of Object.entries(attributes || {})) {
    element.setAttribute(key, value);
  }
  return element;
}

function chartLabel(text, x, y, anchor) {
  const label = svgElement("text", {
    x: x, y: y, "text-anchor": anchor, "font-size": "11",
    class: "text-secondary", fill: "currentColor",
  });
  label.textContent = text;
  return label;
}

function sampleMilliseconds(sample) {
  if (!sample || typeof sample !== "object") {
    return null;
  }
  return typeof sample.ms === "number" && Number.isFinite(sample.ms) ? sample.ms : null;
}

function formatMilliseconds(value) {
  return Math.round(value) + " ms";
}

function clockText(sample) {
  if (!sample || typeof sample.at !== "string") {
    return "unknown";
  }
  const parsed = Date.parse(sample.at);
  return Number.isNaN(parsed) ? "unknown" : new Date(parsed).toLocaleTimeString();
}

function pingSummary(samples) {
  if (samples.length === 0) {
    return "No samples yet.";
  }
  let lost = 0;
  let total = 0;
  let sum = 0;
  let successful = 0;
  let last = "none";
  for (const sample of samples) {
    total += 1;
    const milliseconds = sampleMilliseconds(sample);
    if (milliseconds === null) {
      lost += 1;
      last = "failed";
      continue;
    }
    successful += 1;
    sum += milliseconds;
    last = formatMilliseconds(milliseconds);
  }
  const average = successful > 0 ? formatMilliseconds(sum / successful) : "none";
  return "Last " + last + " · average " + average + " · lost " + lost + " of " + total;
}

function valueText(value) {
  if (value === undefined || value === null || value === "") {
    return "unknown";
  }
  return String(value);
}

function presentText(value, fallback) {
  return typeof value === "string" && value !== "" ? value : fallback;
}

function countText(values) {
  return Array.isArray(values) ? String(values.length) : "unknown";
}

function backendText(backend) {
  if (!backend || typeof backend !== "object") {
    return "unknown";
  }
  const word = backend.running === true ? "running" : "stopped";
  const pid = backend.pid ? " (pid " + backend.pid + ")" : "";
  return word + pid;
}

function pingText(api) {
  if (!api || typeof api !== "object") {
    return "unknown";
  }
  if (api.reachable !== true) {
    return "unreachable";
  }
  if (api.ping_ms === undefined || api.ping_ms === null) {
    return "reachable";
  }
  return api.ping_ms + " ms";
}

function onlineText(servers, reachable) {
  if (!reachable || !Array.isArray(servers)) {
    return "unknown";
  }
  let total = 0;
  for (const server of servers) {
    total += Number(server.online_count) || 0;
  }
  return String(total);
}

function snapshotText(snapshot) {
  if (!snapshot || typeof snapshot !== "object") {
    return "unknown";
  }
  if (snapshot.age_seconds === undefined || snapshot.age_seconds === null) {
    return valueText(snapshot.status);
  }
  return formatAge(Number(snapshot.age_seconds)) + " ago (" + valueText(snapshot.status) + ")";
}

function laneText(ota, lane) {
  if (!ota || typeof ota !== "object") {
    return "unknown";
  }
  if (lane === "catalog") {
    return Array.isArray(ota.catalog) && ota.catalog.length > 0 ? ota.catalog.join(", ") : "Nothing published";
  }
  if (!Object.prototype.hasOwnProperty.call(ota, lane)) {
    return "unknown";
  }
  const value = ota[lane];
  return typeof value === "string" && value !== "" ? value : "Nothing published";
}

function assetText(assets) {
  if (!assets || typeof assets !== "object") {
    return "unknown";
  }
  return (assets.served_paths || 0) + " served, " + (assets.missing_paths || 0) + " missing";
}

// versionText shows the facts the backend reports. A source build has no module
// version, so the migration number is the real value it can prove.
function versionText(version) {
  if (!version || typeof version !== "object") {
    return "unknown";
  }
  const parts = [];
  if (typeof version.backend_version === "string" && version.backend_version !== "") {
    parts.push(version.backend_version);
  }
  if (typeof version.git_commit === "string" && version.git_commit !== "") {
    parts.push("commit " + version.git_commit.slice(0, 12));
  }
  return parts.length === 0 ? "source build" : parts.join(", ");
}

// The migration number is the database schema the backend expects, not the
// build's own version; it reads as a note under the version.
function versionNote(version) {
  if (!version || typeof version !== "object" || typeof version.migration !== "number" || version.migration <= 0) {
    return undefined;
  }
  return "Database schema " + version.migration;
}

// cloudflare_metrics is a build capability, not a measurement; its raw enum
// never reaches the operator.
function cloudflareText(value) {
  switch (value) {
    case "not_in_v2":
      return "Not available in this build";
    case undefined:
    case null:
    case "":
      return "unknown";
    default:
      return String(value);
  }
}

function formatAge(seconds) {
  if (!Number.isFinite(seconds) || seconds < 0) {
    return "unknown";
  }
  if (seconds < 60) {
    return seconds + " s";
  }
  if (seconds < 3600) {
    return Math.floor(seconds / 60) + " min";
  }
  return Math.floor(seconds / 3600) + " h";
}

function readChoice(value) {
  const seconds = Number(value);
  return refreshChoices.includes(seconds) ? seconds : defaultRefreshSeconds;
}

function readRefreshSeconds() {
  try {
    return readChoice(localStorage.getItem(refreshStorageKey));
  } catch (error) {
    return defaultRefreshSeconds;
  }
}

function writeRefreshSeconds(seconds) {
  try {
    localStorage.setItem(refreshStorageKey, String(seconds));
  } catch (error) {
    // A browser that refuses storage keeps the default for this session.
  }
}
