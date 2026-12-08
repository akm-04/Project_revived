"use strict";

import { confirmAction } from "./confirm_action.js";
import { formatTimeText, setStatus } from "./format.js";
import { openPlayerPicker } from "./player_picker.js";
import { barChart, groupedBarChart, histogram, timelineBars } from "./svg_chart.js";
import { stateText } from "../state_text.js";
import { describeReply, request } from "../transport.js";

const startCommand = "/agent/v1/commands/combat.client_bench.start";
const statusRead = "/agent/v1/reads/combat.client_bench.status";
const historyRead = "/agent/v1/reads/combat.client_bench.history";
const evidenceRead = "/agent/v1/reads/combat.client_bench.evidence";
const routeStatusRead = "/agent/v1/reads/tuning.combat_route.status";
const defaultBattles = 20;
const maxBattles = 100;
const pollMilliseconds = 1500;
const terminalStates = ["DONE", "FAILED", "TIMED_OUT"];

// renderClientBenchSection is the Client bench section at the bottom of the
// Battle simulation engine page (CLIENT_BENCH_V2): pick one idle player, choose
// how many real battle jobs to run, then read the per-mode engine timings and
// the MATCH/DIVERGED comparison against the server. The run never starts or
// settles an attempt; history survives the backend restart.
export function renderClientBenchSection(container) {
  container.replaceChildren();
  const help = document.createElement("p");
  help.className = "module-help";
  help.textContent = "Bench one idle phone against the server. Every job is a real client battle delivered through the stock MID 9901 upload path; each stored result is compared with the server reference. Nothing is awarded, started or settled.";
  const status = document.createElement("p");
  status.className = "status";
  status.id = "client-bench-status";
  status.setAttribute("role", "status");

  const formCard = document.createElement("div");
  formCard.className = "card card-body mb-3";
  const formTitle = document.createElement("h2");
  formTitle.className = "card-title";
  formTitle.textContent = "Start a bench";
  const playerRow = document.createElement("div");
  playerRow.className = "row g-2 align-items-end mb-2";
  const playerField = document.createElement("div");
  playerField.className = "col-md-5";
  const playerLabel = document.createElement("label");
  playerLabel.className = "form-label";
  playerLabel.textContent = "Player";
  const playerDisplay = document.createElement("input");
  playerDisplay.type = "text";
  playerDisplay.className = "form-control";
  playerDisplay.id = "client-bench-player";
  playerDisplay.readOnly = true;
  playerDisplay.placeholder = "No player chosen";
  const playerButton = document.createElement("button");
  playerButton.type = "button";
  playerButton.className = "btn btn-outline-secondary mt-1";
  playerButton.id = "client-bench-player-choose";
  playerButton.textContent = "Choose player";
  playerField.append(playerLabel, playerDisplay, playerButton);
  const battlesField = document.createElement("div");
  battlesField.className = "col-md-4";
  const battlesLabel = document.createElement("label");
  battlesLabel.className = "form-label";
  battlesLabel.htmlFor = "client-bench-battles";
  battlesLabel.textContent = "Battles";
  const battles = document.createElement("input");
  battles.type = "range";
  battles.className = "form-range";
  battles.id = "client-bench-battles";
  battles.min = "1";
  battles.max = String(maxBattles);
  battles.step = "1";
  battles.value = String(defaultBattles);
  const battlesOutput = document.createElement("output");
  battlesOutput.className = "hint d-block";
  battlesOutput.id = "client-bench-battles-output";
  battlesOutput.textContent = defaultBattles + " battles";
  battlesField.append(battlesLabel, battles, battlesOutput);
  const startField = document.createElement("div");
  startField.className = "col-md-3";
  const startButton = document.createElement("button");
  startButton.type = "button";
  startButton.className = "btn btn-primary";
  startButton.id = "client-bench-start";
  startButton.textContent = "Start bench";
  startField.append(startButton);
  playerRow.append(playerField, battlesField, startField);
  const modesNote = document.createElement("p");
  modesNote.className = "module-help mb-1";
  modesNote.textContent = "Modes (all benchable modes are selected by default):";
  const modesHost = document.createElement("div");
  modesHost.className = "d-flex flex-wrap gap-3";
  modesHost.id = "client-bench-modes";
  const faultsNote = document.createElement("p");
  faultsNote.className = "module-help mb-0";
  faultsNote.textContent = "Harness faults are injected on the server side only; leave them off for a clean run.";
  formCard.append(formTitle, help, playerRow, modesNote, modesHost, faultsNote);

  const progressCard = document.createElement("div");
  progressCard.className = "card card-body mb-3";
  progressCard.id = "client-bench-progress-card";
  progressCard.hidden = true;
  const progressTitle = document.createElement("h2");
  progressTitle.className = "card-title";
  progressTitle.textContent = "Live progress";
  const progressLine = document.createElement("p");
  progressLine.className = "status mb-2";
  progressLine.id = "client-bench-progress";
  progressLine.setAttribute("role", "status");
  const progressBar = document.createElement("progress");
  progressBar.className = "w-100 mb-2";
  progressBar.id = "client-bench-progress-bar";
  progressBar.max = "1";
  progressBar.value = "0";
  const tiles = document.createElement("div");
  tiles.className = "row row-cards mb-2";
  tiles.id = "client-bench-tiles";
  const progressTable = document.createElement("table");
  progressTable.className = "table table-sm";
  progressTable.id = "client-bench-progress-table";
  const progressHead = document.createElement("thead");
  const progressHeadRow = document.createElement("tr");
  for (const label of ["Mode", "Done", "MATCH", "DIVERGED", "Mean engine ms", "p95 ms", "Server median ms"]) {
    const cell = document.createElement("th");
    cell.textContent = label;
    progressHeadRow.append(cell);
  }
  progressHead.append(progressHeadRow);
  const progressBody = document.createElement("tbody");
  progressBody.id = "client-bench-progress-rows";
  progressTable.append(progressHead, progressBody);
  progressCard.append(progressTitle, progressLine, progressBar, tiles, progressTable);

  const chartsCard = document.createElement("div");
  chartsCard.className = "card card-body mb-3";
  chartsCard.id = "client-bench-charts-card";
  chartsCard.hidden = true;
  const chartsTitle = document.createElement("h2");
  chartsTitle.className = "card-title";
  chartsTitle.textContent = "Engine time per mode";
  const modeChart = document.createElement("div");
  modeChart.id = "client-bench-mode-chart";
  const arrivalTitle = document.createElement("h2");
  arrivalTitle.className = "card-title mt-3";
  arrivalTitle.textContent = "Time to arrival";
  const arrivalChart = document.createElement("div");
  arrivalChart.id = "client-bench-arrival-chart";
  const timelineTitle = document.createElement("h2");
  timelineTitle.className = "card-title mt-3";
  timelineTitle.textContent = "Delivery timeline (issued to stored)";
  const timelineChart = document.createElement("div");
  timelineChart.id = "client-bench-timeline-chart";
  const requestTitle = document.createElement("h2");
  requestTitle.className = "card-title mt-3";
  requestTitle.textContent = "Results per upload request";
  const requestChart = document.createElement("div");
  requestChart.id = "client-bench-request-chart";
  const historyTitle = document.createElement("h2");
  historyTitle.className = "card-title mt-3";
  historyTitle.textContent = "Recent runs: total time, mean engine, results per second, diverged";
  const historyChart = document.createElement("div");
  historyChart.id = "client-bench-history-chart";
  const evidenceHost = document.createElement("div");
  evidenceHost.className = "mt-2";
  evidenceHost.id = "client-bench-evidence";
  chartsCard.append(chartsTitle, modeChart, arrivalTitle, arrivalChart, timelineTitle, timelineChart, requestTitle, requestChart, historyTitle, historyChart, evidenceHost);

  const historyCard = document.createElement("div");
  historyCard.className = "card card-body";
  const historyHeading = document.createElement("h2");
  historyHeading.className = "card-title";
  historyHeading.textContent = "History (newest first, last 20 runs)";
  const historyTable = document.createElement("table");
  historyTable.className = "table table-sm";
  historyTable.id = "client-bench-history";
  const historyHead = document.createElement("thead");
  const historyHeadRow = document.createElement("tr");
  for (const label of ["Player", "Started", "Battles", "Engine ABI", "MATCH x / N", "DIVERGED", "Total ms", "Mean engine ms", "Results/s", ""]) {
    const cell = document.createElement("th");
    cell.textContent = label;
    historyHeadRow.append(cell);
  }
  historyHead.append(historyHeadRow);
  const historyBody = document.createElement("tbody");
  historyBody.id = "client-bench-history-rows";
  historyTable.append(historyHead, historyBody);
  historyCard.append(historyHeading, historyTable);

  container.append(status, formCard, progressCard, chartsCard, historyCard);

  const state = { player: null, benchID: "", timer: null, status: null, history: [] };

  battles.addEventListener("input", () => {
    battlesOutput.textContent = battles.value + " battle" + (battles.value === "1" ? "" : "s");
  });
  playerButton.addEventListener("click", () => {
    void choosePlayer();
  });
  startButton.addEventListener("click", () => {
    void startBench();
  });

  async function choosePlayer() {
    const players = await openPlayerPicker({ title: "Bench player", single: true });
    if (players === null || players.length !== 1) {
      return;
    }
    state.player = players[0];
    playerDisplay.value = state.player.name + " (#" + state.player.player_id + ") on server " + state.player.server_id;
  }

  function selectedModes() {
    const chosen = [];
    for (const input of modesHost.querySelectorAll("input[type=checkbox]")) {
      if (input.checked) {
        chosen.push(input.value);
      }
    }
    return chosen;
  }

  async function startBench() {
    if (state.player === null) {
      setStatus(status, "Choose the player whose phone runs the bench.", "error");
      return;
    }
    const modes = selectedModes();
    if (modes.length === 0) {
      setStatus(status, "Select at least one mode.", "error");
      return;
    }
    const count = Number.parseInt(battles.value, 10);
    if (!Number.isInteger(count) || count < 1 || count > maxBattles) {
      setStatus(status, "Battles must be between 1 and " + maxBattles + ".", "error");
      return;
    }
    const confirmation = await confirmAction({
      title: "Start client bench",
      summary: "Push " + count + " real battle job" + (count === 1 ? "" : "s") + " to " + state.player.name + "'s live phone and compare the results with the server.",
      confirmLabel: "Start bench",
    });
    if (confirmation === null) {
      return;
    }
    startButton.disabled = true;
    const reply = await request(startCommand, {
      method: "POST",
      body: {
        reason: confirmation.reason,
        semantic_key: confirmation.semantic_key,
        payload: {
          player_id: state.player.player_id,
          server_id: state.player.server_id,
          player_name: state.player.name,
          battles: count,
          modes: modes,
        },
      },
    });
    startButton.disabled = false;
    if (reply.unauthorized) {
      return;
    }
    if (!reply.ok) {
      setStatus(status, describeReply(reply), "error");
      return;
    }
    const started = commandResult(reply);
    state.benchID = typeof started.bench_id === "string" ? started.bench_id : "";
    if (state.benchID === "") {
      setStatus(status, "The start reply carried no bench id.", "error");
      return;
    }
    renderStatus(started);
    setStatus(status, "Bench started: " + state.benchID, "success");
    schedulePoll();
  }

  function schedulePoll() {
    if (state.timer !== null) {
      return;
    }
    state.timer = setTimeout(() => {
      state.timer = null;
      void poll();
    }, pollMilliseconds);
  }

  async function poll() {
    if (state.benchID === "") {
      return;
    }
    const reply = await request(statusRead + "?bench_id=" + encodeURIComponent(state.benchID));
    if (reply.unauthorized) {
      return;
    }
    if (!reply.ok) {
      setStatus(progressLine, describeReply(reply), "error");
      return;
    }
    renderStatus(reply.body && typeof reply.body === "object" ? reply.body : {});
    if (active(state.status)) {
      schedulePoll();
    } else {
      await loadHistory();
    }
  }

  function active(benchStatus) {
    if (benchStatus === null || typeof benchStatus !== "object") {
      return false;
    }
    return !terminalStates.includes(benchStatus.state);
  }

  async function refresh() {
    if (state.benchID === "") {
      return;
    }
    const reply = await request(statusRead + "?bench_id=" + encodeURIComponent(state.benchID));
    if (reply.unauthorized) {
      return;
    }
    if (!reply.ok) {
      setStatus(progressLine, describeReply(reply), "error");
      return;
    }
    renderStatus(reply.body && typeof reply.body === "object" ? reply.body : {});
    await loadHistory();
  }

  function renderStatus(benchStatus) {
    state.status = benchStatus;
    const preparing = benchStatus.state === "PREPARING";
    progressCard.hidden = false;
    chartsCard.hidden = preparing;
    tiles.hidden = preparing;
    progressTable.hidden = preparing;
    const delivery = benchStatus.delivery && typeof benchStatus.delivery === "object" ? benchStatus.delivery : {};
    progressLine.textContent = preparing
      ? "Preparing " + number(benchStatus.battles) + " battle" + (number(benchStatus.battles) === 1 ? "" : "s") + " for " + playerDisplayText(benchStatus) + " …"
      : "Bench " + text(benchStatus.bench_id) + " · " + stateText(typeof benchStatus.state === "string" ? benchStatus.state : "") +
        " · done " + number(benchStatus.done) + " of " + number(benchStatus.job_count) +
        " · MATCH " + number(benchStatus.matches) + " · DIVERGED " + number(benchStatus.mismatches) +
        (benchStatus.failure ? " · " + benchStatus.failure : "");
    if (preparing) {
      progressBar.removeAttribute("value");
    } else {
      progressBar.max = String(Math.max(1, number(benchStatus.job_count)));
      progressBar.value = String(number(benchStatus.done));
    }
    fillTiles(benchStatus, delivery);
    fillProgressTable(benchStatus);
    fillModeChart(benchStatus);
    fillArrivalChart(delivery);
    fillTimelineChart(delivery);
    fillRequestChart(delivery);
    fillEvidence(benchStatus);
  }

  function fillTiles(benchStatus, delivery) {
    tiles.replaceChildren();
    const engine = benchStatus.client_engine && typeof benchStatus.client_engine === "object" ? benchStatus.client_engine : {};
    const entries = [
      [number(benchStatus.matches) + " / " + number(benchStatus.job_count), "MATCH x / N"],
      [number(benchStatus.mismatches), "DIVERGED"],
      [number(benchStatus.done) + " / " + number(benchStatus.job_count), "Stored / issued"],
      [number(delivery.total_wall_ms) + " ms", "Total time"],
      [number(engine.mean_ms) + " ms", "Mean engine"],
      [number(engine.median_ms) + " ms", "Median engine"],
      [number(engine.p95_ms) + " ms", "p95 engine"],
      [decimal(delivery.results_per_second), "Results/s"],
      [number(delivery.request_count), "Upload requests"],
      [decimal(delivery.mean_results_per_request), "Mean results/upload"],
      [number(delivery.resends), "Resends"],
      [number(delivery.duplicates), "Duplicates"],
      [number(delivery.refusals), "Refusals"],
      [text(benchStatus.engine_abi), "Engine ABI"],
    ];
    for (const [value, label] of entries) {
      const column = document.createElement("div");
      column.className = "col-6 col-md-3";
      const card = document.createElement("div");
      card.className = "card card-body p-2";
      const big = document.createElement("div");
      big.className = "h2 mb-0";
      big.textContent = value;
      const caption = document.createElement("div");
      caption.className = "text-muted";
      caption.textContent = label;
      card.append(big, caption);
      column.append(card);
      tiles.append(column);
    }
  }

  function fillProgressTable(benchStatus) {
    progressBody.replaceChildren();
    const modes = statusModes(benchStatus);
    if (modes.length === 0) {
      emptyRow(progressBody, 7, "No mode has answered yet.");
      return;
    }
    for (const mode of modes) {
      const engine = mode.client_engine && typeof mode.client_engine === "object" ? mode.client_engine : {};
      const server = mode.server && typeof mode.server === "object" ? mode.server : {};
      appendRow(progressBody, [
        mode.name || mode.mode,
        number(mode.done) + " / " + number(mode.jobs),
        number(mode.matches),
        number(mode.mismatches),
        number(engine.mean_ms),
        number(engine.p95_ms),
        number(server.median_ms),
      ]);
    }
  }

  function fillModeChart(benchStatus) {
    modeChart.replaceChildren();
    const modes = statusModes(benchStatus);
    const groups = modes
      .filter((mode) => mode.done > 0)
      .map((mode) => {
        const engine = mode.client_engine && typeof mode.client_engine === "object" ? mode.client_engine : {};
        return { label: mode.name || mode.mode, values: [number(engine.median_ms), number(engine.p95_ms)] };
      });
    modeChart.append(groupedBarChart(groups, ["p50", "p95"], { label: "Engine milliseconds per mode" }));
  }

  function fillArrivalChart(delivery) {
    arrivalChart.replaceChildren();
    const jobs = Array.isArray(delivery.jobs) ? delivery.jobs : [];
    const arrivals = jobs.filter((job) => job.time_to_arrival_ms > 0).map((job) => job.time_to_arrival_ms);
    arrivalChart.append(histogram(arrivals, 8, { label: "Time to arrival histogram in milliseconds" }));
  }

  function fillTimelineChart(delivery) {
    timelineChart.replaceChildren();
    const jobs = Array.isArray(delivery.jobs) ? delivery.jobs : [];
    const rows = jobs
      .filter((job) => job.time_to_arrival_ms > 0)
      .map((job) => ({ label: "#" + number(job.index), start: 0, end: number(job.time_to_arrival_ms) }));
    timelineChart.append(timelineBars(rows, { label: "Per-job time from issue to stored" }));
  }

  function fillRequestChart(delivery) {
    requestChart.replaceChildren();
    const requests = Array.isArray(delivery.requests) ? delivery.requests : [];
    const bars = requests.map((request) => ({ label: "#" + number(request.sequence), value: number(request.results) }));
    requestChart.append(barChart(bars, { label: "Results per upload request" }));
  }

  function fillEvidence(benchStatus) {
    evidenceHost.replaceChildren();
    const refs = Array.isArray(benchStatus.evidence) ? benchStatus.evidence : [];
    if (refs.length === 0) {
      return;
    }
    const note = document.createElement("p");
    note.className = "module-help mb-1";
    note.textContent = "Diverged jobs keep replay evidence:";
    evidenceHost.append(note);
    for (const ref of refs) {
      const open = document.createElement("button");
      open.type = "button";
      open.className = "btn btn-sm btn-outline-secondary me-1 mb-1";
      open.textContent = "Evidence: job " + number(ref.job_index);
      open.addEventListener("click", () => {
        void showEvidence(benchStatus.bench_id, ref.job_index);
      });
      evidenceHost.append(open);
    }
  }

  async function showEvidence(benchID, jobIndex) {
    const reply = await request(evidenceRead + "?bench_id=" + encodeURIComponent(benchID) + "&job=" + encodeURIComponent(jobIndex));
    if (reply.unauthorized) {
      return;
    }
    const pre = document.createElement("pre");
    pre.className = "mt-2 p-2 bg-light border rounded";
    pre.textContent = reply.ok ? JSON.stringify(reply.body, null, 2) : describeReply(reply);
    const existing = evidenceHost.querySelector("pre");
    if (existing !== null) {
      existing.remove();
    }
    evidenceHost.append(pre);
  }

  async function loadHistory() {
    const reply = await request(historyRead);
    if (reply.unauthorized) {
      return;
    }
    if (!reply.ok) {
      setStatus(status, describeReply(reply), "error");
      return;
    }
    const body = reply.body && typeof reply.body === "object" ? reply.body : {};
    state.history = Array.isArray(body.runs) ? body.runs : [];
    fillHistoryTable();
    fillHistoryChart();
    if (state.benchID === "" && state.status === null && state.history.length > 0) {
      state.benchID = state.history[0].bench_id;
      await refresh();
    }
  }

  function fillHistoryTable() {
    historyBody.replaceChildren();
    if (state.history.length === 0) {
      emptyRow(historyBody, 10, "No finished bench yet.");
      return;
    }
    for (const run of state.history) {
      const line = document.createElement("tr");
      const player = document.createElement("td");
      player.textContent = text(run.player_name) + " (#" + number(run.player_id) + ")";
      const started = document.createElement("td");
      started.append(formatTimeText(run.started_at));
      const cells = [
        player,
        started,
        textCell(number(run.battles)),
        textCell(text(run.engine_abi)),
        textCell(number(run.matches) + " / " + number(run.jobs)),
        textCell(number(run.diverged)),
        textCell(number(run.total_wall_ms)),
        textCell(number(run.mean_engine_ms)),
        textCell(decimal(run.results_per_second)),
      ];
      line.append(...cells);
      const action = document.createElement("td");
      const open = document.createElement("button");
      open.type = "button";
      open.className = "btn btn-sm btn-outline-secondary";
      open.textContent = "Open";
      open.addEventListener("click", () => {
        state.benchID = run.bench_id;
        void refresh();
      });
      action.append(open);
      line.append(action);
      historyBody.append(line);
    }
  }

  function fillHistoryChart() {
    historyChart.replaceChildren();
    const runs = state.history.slice().reverse();
    const total = runs.map((run) => ({ label: text(run.player_name), value: number(run.total_wall_ms) }));
    const engine = runs.map((run) => ({ label: text(run.player_name), value: number(run.mean_engine_ms) }));
    const diverged = runs.map((run) => ({ label: text(run.player_name), value: number(run.diverged) }));
    historyChart.append(
      barChart(total, { label: "Total upload time per run in milliseconds" }),
      barChart(engine, { label: "Mean engine time per run in milliseconds" }),
      barChart(diverged, { label: "Diverged jobs per run", color: "#d63939" }),
    );
  }

  async function loadModes() {
    const reply = await request(routeStatusRead);
    if (reply.unauthorized || !reply.ok || !reply.body || typeof reply.body !== "object") {
      return;
    }
    const modes = Array.isArray(reply.body.modes) ? reply.body.modes : [];
    modesHost.replaceChildren();
    for (const mode of modes) {
      if (mode.simulation !== "SERVER" || (mode.bench && mode.bench.excluded)) {
        continue;
      }
      const label = document.createElement("label");
      label.className = "form-check form-check-inline mb-0";
      const input = document.createElement("input");
      input.type = "checkbox";
      input.className = "form-check-input";
      input.value = mode.mode;
      input.checked = true;
      const name = document.createElement("span");
      name.className = "form-check-label";
      name.textContent = mode.name || mode.mode;
      label.append(input, name);
      modesHost.append(label);
    }
  }

  void loadModes();
  void loadHistory();
}

function statusModes(benchStatus) {
  const modes = Array.isArray(benchStatus.modes) ? benchStatus.modes : [];
  return modes.filter((mode) => mode !== null && typeof mode === "object");
}

function commandResult(reply) {
  const body = reply.body && typeof reply.body === "object" ? reply.body : {};
  return body.result && typeof body.result === "object" ? body.result : {};
}

function playerDisplayText(benchStatus) {
  const name = typeof benchStatus.player_name === "string" && benchStatus.player_name !== "" ? benchStatus.player_name : "the chosen player";
  return number(benchStatus.player_id) > 0 ? name + " (#" + number(benchStatus.player_id) + ")" : name;
}

function appendRow(body, values) {
  const line = document.createElement("tr");
  for (const value of values) {
    line.append(textCell(value));
  }
  body.append(line);
}

function textCell(value) {
  const cell = document.createElement("td");
  cell.textContent = String(value);
  return cell;
}

function emptyRow(body, columns, message) {
  const line = document.createElement("tr");
  const cell = document.createElement("td");
  cell.colSpan = columns;
  cell.className = "hint";
  cell.textContent = message;
  line.append(cell);
  body.append(line);
}

function number(value) {
  return Number.isFinite(Number(value)) ? Number(value) : 0;
}

function decimal(value) {
  const numeric = Number(value);
  return Number.isFinite(numeric) ? numeric.toFixed(2) : "0.00";
}

function text(value) {
  return typeof value === "string" && value !== "" ? value : "unknown";
}