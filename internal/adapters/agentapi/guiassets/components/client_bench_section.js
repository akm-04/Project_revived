"use strict";

import { confirmAction } from "./confirm_action.js";
import { formatTimeText, setStatus } from "./format.js";
import { openPlayerPicker } from "./player_picker.js";
import { barChart, horizontalBarChart, lineChart } from "./svg_chart.js";
import { stateText } from "../state_text.js";
import { describeReply, request } from "../transport.js";

const startCommand = "/agent/v1/commands/combat.client_bench.start";
const deleteCommand = "/agent/v1/commands/combat.client_bench.delete";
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
  const runChartTitle = document.createElement("h2");
  runChartTitle.className = "card-title";
  runChartTitle.textContent = "Timings over the run";
  const runChart = document.createElement("div");
  runChart.id = "client-bench-run-chart";
  const runChartNote = document.createElement("p");
  runChartNote.className = "module-help mb-1";
  runChartNote.id = "client-bench-run-chart-note";
  const modeTitle = document.createElement("h2");
  modeTitle.className = "card-title mt-3";
  modeTitle.textContent = "Phone vs server per mode";
  const modeChart = document.createElement("div");
  modeChart.id = "client-bench-mode-chart";
  const modeNote = document.createElement("p");
  modeNote.className = "module-help mb-1";
  modeNote.id = "client-bench-mode-note";
  const historyTitle = document.createElement("h2");
  historyTitle.className = "card-title mt-3";
  historyTitle.textContent = "Recent runs";
  const historyChart = document.createElement("div");
  historyChart.className = "row row-cards";
  historyChart.id = "client-bench-history-chart";
  const evidenceHost = document.createElement("div");
  evidenceHost.className = "mt-2";
  evidenceHost.id = "client-bench-evidence";
  chartsCard.append(runChartTitle, runChart, runChartNote, modeTitle, modeChart, modeNote, historyTitle, historyChart, evidenceHost);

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
  const historyWrap = document.createElement("div");
  historyWrap.className = "table-responsive";
  historyWrap.append(historyTable);
  historyCard.append(historyHeading, historyWrap);

  const summaryCard = document.createElement("div");
  summaryCard.className = "card card-body";
  summaryCard.id = "client-bench-summary-card";
  summaryCard.hidden = true;
  const summaryTitle = document.createElement("h2");
  summaryTitle.className = "card-title";
  summaryTitle.textContent = "Run summary";
  const summaryFactsTable = document.createElement("table");
  summaryFactsTable.className = "table table-sm";
  summaryFactsTable.id = "client-bench-summary-facts";
  const summaryFactsBody = document.createElement("tbody");
  summaryFactsBody.id = "client-bench-summary-facts-rows";
  summaryFactsTable.append(summaryFactsBody);
  const summaryStatsTitle = document.createElement("h3");
  summaryStatsTitle.className = "h5 mt-3";
  summaryStatsTitle.textContent = "Durations";
  const summaryStatsTable = document.createElement("table");
  summaryStatsTable.className = "table table-sm";
  summaryStatsTable.id = "client-bench-summary-table";
  const summaryStatsHead = document.createElement("thead");
  const summaryStatsHeadRow = document.createElement("tr");
  for (const label of ["Measure", "Mean", "Median", "p95"]) {
    const cell = document.createElement("th");
    cell.textContent = label;
    summaryStatsHeadRow.append(cell);
  }
  summaryStatsHead.append(summaryStatsHeadRow);
  const summaryStatsBody = document.createElement("tbody");
  summaryStatsBody.id = "client-bench-summary-rows";
  summaryStatsTable.append(summaryStatsHead, summaryStatsBody);
  const breakdownTitle = document.createElement("h3");
  breakdownTitle.className = "h5 mt-3";
  breakdownTitle.textContent = "Where the time goes";
  const breakdownNote = document.createElement("p");
  breakdownNote.className = "module-help mb-1";
  breakdownNote.textContent = "Mean per stage and its share of the mean phone wall time (wall = setup + engine + outside).";
  const breakdownTable = document.createElement("table");
  breakdownTable.className = "table table-sm";
  breakdownTable.id = "client-bench-breakdown-table";
  const breakdownHead = document.createElement("thead");
  const breakdownHeadRow = document.createElement("tr");
  for (const label of ["Stage", "Mean ms", "Share of mean wall"]) {
    const cell = document.createElement("th");
    cell.textContent = label;
    breakdownHeadRow.append(cell);
  }
  breakdownHead.append(breakdownHeadRow);
  const breakdownBody = document.createElement("tbody");
  breakdownBody.id = "client-bench-breakdown-rows";
  breakdownTable.append(breakdownHead, breakdownBody);
  summaryCard.append(summaryTitle, summaryFactsTable, summaryStatsTitle, summaryStatsTable, breakdownTitle, breakdownNote, breakdownTable);

  container.append(status, formCard, progressCard, summaryCard, chartsCard, historyCard);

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
    summaryCard.hidden = preparing;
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
    fillRunChart(delivery);
    fillModeChart(benchStatus);
    fillSummary(benchStatus, delivery);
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
      if (number(mode.jobs) === 0) {
        appendNoSampleRow(progressBody, mode.name || mode.mode, 6);
        continue;
      }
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

  function fillRunChart(delivery) {
    runChart.replaceChildren();
    const jobs = Array.isArray(delivery.jobs) ? delivery.jobs : [];
    const stored = jobs.filter((job) => job.state === "STORED" || job.state === "IDEMPOTENT");
    const engine = stored.map((job) => ({ x: number(job.index) + 1, y: number(job.engine_ms) }));
    const wall = stored
      .filter((job) => number(job.wall_ms) > 0)
      .map((job) => ({ x: number(job.index) + 1, y: number(job.wall_ms) }));
    const server = stored
      .filter((job) => number(job.server_ms) > 0)
      .map((job) => ({ x: number(job.index) + 1, y: number(job.server_ms) }));
    const series = [{ label: "Phone engine ms", color: "#206bc4", points: engine }];
    if (wall.length > 0) {
      series.push({ label: "Phone wall ms", color: "#f59f00", points: wall });
    }
    if (server.length > 0) {
      series.push({ label: "Server reference ms", color: "#2fb344", points: server });
    }
    runChart.append(lineChart(series, {
      label: "Phone engine, phone wall and server reference milliseconds per battle",
      xTitle: "Battle number (issue order)",
      yTitle: "Milliseconds",
      width: 1000,
      height: 340,
    }));
    runChartNote.textContent = wall.length > 0
      ? "Each battle's phone engine ms, whole-job phone wall ms and server reference ms."
      : "This run reports no phone wall_ms; the phone wall series and its summary rows are no sample.";
  }

  function fillModeChart(benchStatus) {
    modeChart.replaceChildren();
    const modes = statusModes(benchStatus);
    const withSample = modes.filter((mode) => number(mode.done) > 0);
    const withoutSample = modes.filter((mode) => number(mode.jobs) === 0).map((mode) => mode.name || mode.mode);
    const pending = modes.filter((mode) => number(mode.jobs) > 0 && number(mode.done) === 0).map((mode) => mode.name || mode.mode);
    if (withSample.length === 0) {
      modeChart.append(lineChart([], { label: "Phone mean and server median milliseconds per mode" }));
    } else {
      const groups = withSample.map((mode) => {
        const engine = mode.client_engine && typeof mode.client_engine === "object" ? mode.client_engine : {};
        const server = mode.server && typeof mode.server === "object" ? mode.server : {};
        return { label: mode.name || mode.mode, values: [number(engine.mean_ms), number(server.median_ms)] };
      });
      modeChart.append(horizontalBarChart(groups, [
        { label: "Phone mean ms", color: "#206bc4" },
        { label: "Server median ms", color: "#f59f00" },
      ], { label: "Phone mean and server median milliseconds per mode", labelWidth: 170 }));
    }
    const notes = [];
    if (withoutSample.length > 0) {
      notes.push("No sample: " + withoutSample.join(", "));
    }
    if (pending.length > 0) {
      notes.push("Waiting for a settled sample: " + pending.join(", "));
    }
    modeNote.textContent = notes.join(" · ");
  }

  function fillSummary(benchStatus, delivery) {
    summaryFactsBody.replaceChildren();
    const facts = [
      ["Battles", number(benchStatus.battles)],
      ["MATCH / DIVERGED", number(benchStatus.matches) + " / " + number(benchStatus.mismatches)],
      ["Total run time", secondsText(delivery.total_wall_ms)],
      ["Results per second", decimal(delivery.results_per_second)],
      ["Engine ABI", text(benchStatus.engine_abi)],
    ];
    for (const [label, value] of facts) {
      const line = document.createElement("tr");
      const name = document.createElement("th");
      name.textContent = label;
      const cell = textCell(value);
      line.append(name, cell);
      summaryFactsBody.append(line);
    }
    summaryStatsBody.replaceChildren();
    const stats = [
      ["Phone engine ms", benchStatus.client_engine],
      ["Phone wall ms", delivery.phone_wall],
      ["Phone setup ms", delivery.phone_setup],
      ["Phone outside engine ms", delivery.outside_engine],
      ["Gap between battles ms", delivery.gap],
      ["Issued to stored ms", delivery.time_to_arrival],
      ["Server reference ms", benchStatus.server],
    ];
    for (const [label, latency] of stats) {
      const line = document.createElement("tr");
      const name = document.createElement("th");
      name.textContent = label;
      line.append(name);
      if (latency && typeof latency === "object" && number(latency.samples) > 0) {
        line.append(textCell(oneDecimal(latency.mean_ms)), textCell(oneDecimal(latency.median_ms)), textCell(oneDecimal(latency.p95_ms)));
      } else {
        const cell = document.createElement("td");
        cell.colSpan = 3;
        cell.className = "hint";
        cell.textContent = "no sample";
        line.append(cell);
      }
      summaryStatsBody.append(line);
    }
    breakdownBody.replaceChildren();
    const wall = delivery.phone_wall && typeof delivery.phone_wall === "object" ? delivery.phone_wall : {};
    const engine = benchStatus.client_engine && typeof benchStatus.client_engine === "object" ? benchStatus.client_engine : {};
    const setup = delivery.phone_setup && typeof delivery.phone_setup === "object" ? delivery.phone_setup : {};
    const outside = delivery.outside_engine && typeof delivery.outside_engine === "object" ? delivery.outside_engine : {};
    const meanWall = number(wall.mean_ms);
    if (number(wall.samples) === 0 || meanWall <= 0) {
      appendNoSampleRow(breakdownBody, "Phone wall timing", 2);
      return;
    }
    const stages = [
      ["Setup", number(setup.mean_ms)],
      ["Engine", number(engine.mean_ms)],
      ["Outside engine (frame waits + job end)", number(outside.mean_ms)],
    ];
    for (const [label, mean] of stages) {
      const line = document.createElement("tr");
      const name = document.createElement("th");
      name.textContent = label;
      line.append(name, textCell(oneDecimal(mean)), textCell(oneDecimal((mean / meanWall) * 100) + " %"));
      breakdownBody.append(line);
    }
    const total = document.createElement("tr");
    const totalName = document.createElement("th");
    totalName.textContent = "Total phone wall";
    total.append(totalName, textCell(oneDecimal(meanWall)), textCell("100 %"));
    breakdownBody.append(total);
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
    if (state.benchID === "" && state.status === null) {
      hideRunViews();
    }
  }

  async function deleteRun(run) {
    const confirmation = await confirmAction({
      title: "Delete bench run",
      summary: "Delete bench " + run.bench_id + " and its stored job rows from the bench history. Nothing else is changed.",
      confirmLabel: "Delete run",
    });
    if (confirmation === null) {
      return;
    }
    const reply = await request(deleteCommand, {
      method: "POST",
      body: {
        reason: confirmation.reason,
        semantic_key: confirmation.semantic_key,
        payload: { bench_id: run.bench_id },
      },
    });
    if (reply.unauthorized) {
      return;
    }
    if (!reply.ok) {
      setStatus(status, describeReply(reply), "error");
      return;
    }
    const wasShowing = state.benchID === run.bench_id;
    if (wasShowing) {
      state.benchID = "";
      state.status = null;
    }
    setStatus(status, "Deleted bench " + run.bench_id + ".", "success");
    await loadHistory();
  }

  function hideRunViews() {
    progressCard.hidden = true;
    chartsCard.hidden = true;
    summaryCard.hidden = true;
    tiles.hidden = true;
    progressTable.hidden = true;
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
      const showing = state.benchID === run.bench_id;
      if (showing) {
        line.classList.add("table-active");
        const badge = document.createElement("span");
        badge.className = "badge bg-primary me-1";
        badge.textContent = "Showing";
        action.append(badge);
      }
      const open = document.createElement("button");
      open.type = "button";
      open.className = "btn btn-sm btn-outline-secondary";
      open.textContent = showing ? "Showing" : "Open";
      open.disabled = showing;
      open.addEventListener("click", () => {
        state.benchID = run.bench_id;
        void refresh();
      });
      const remove = document.createElement("button");
      remove.type = "button";
      remove.className = "btn btn-sm btn-outline-danger ms-1";
      remove.textContent = "Delete";
      remove.addEventListener("click", () => {
        void deleteRun(run);
      });
      action.append(open, remove);
      line.append(action);
      historyBody.append(line);
    }
  }

  function fillHistoryChart() {
    historyChart.replaceChildren();
    const runs = state.history.slice().reverse();
    if (runs.length === 0) {
      const note = document.createElement("p");
      note.className = "module-help mb-0";
      note.textContent = "No finished bench yet.";
      historyChart.append(note);
      return;
    }
    const labels = runs.map((run) => shortTimeLabel(run.started_at));
    const panels = [
      ["Total run time (s)", runs.map((run, index) => ({ label: labels[index], value: number(run.total_wall_ms) / 1000 })), "#206bc4"],
      ["Mean engine time (ms)", runs.map((run, index) => ({ label: labels[index], value: number(run.mean_engine_ms) })), "#2fb344"],
      ["Results per second", runs.map((run, index) => ({ label: labels[index], value: number(run.results_per_second) })), "#f59f00"],
      ["Diverged jobs", runs.map((run, index) => ({ label: labels[index], value: number(run.diverged) })), "#d63939"],
    ];
    for (const [title, rows, color] of panels) {
      const column = document.createElement("div");
      column.className = "col-12 col-lg-6";
      const heading = document.createElement("h3");
      heading.className = "h5 mb-1";
      heading.textContent = title;
      column.append(heading, barChart(rows, { label: title + " per run, x is the run start time", width: 520, height: 190, color }));
      historyChart.append(column);
    }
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

function appendNoSampleRow(body, label, columns) {
  const line = document.createElement("tr");
  const name = document.createElement("th");
  name.textContent = label;
  const cell = document.createElement("td");
  cell.colSpan = columns;
  cell.className = "hint";
  cell.textContent = "no sample";
  line.append(name, cell);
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

function oneDecimal(value) {
  const numeric = Number(value);
  return Number.isFinite(numeric) ? numeric.toFixed(1) : "0.0";
}

function secondsText(value) {
  const milliseconds = number(value);
  if (milliseconds <= 0) {
    return "no sample";
  }
  return (milliseconds / 1000).toFixed(milliseconds >= 10000 ? 1 : 2) + " s (" + Math.round(milliseconds) + " ms)";
}

function shortTimeLabel(value) {
  const raw = typeof value === "string" ? value : "";
  const parsed = raw === "" ? NaN : Date.parse(raw);
  if (Number.isNaN(parsed)) {
    return raw === "" ? "unknown" : raw;
  }
  const date = new Date(parsed);
  const pad = (part) => String(part).padStart(2, "0");
  return pad(date.getMonth() + 1) + "-" + pad(date.getDate()) + " " + pad(date.getHours()) + ":" + pad(date.getMinutes());
}

function text(value) {
  return typeof value === "string" && value !== "" ? value : "unknown";
}