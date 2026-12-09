"use strict";

import { describeReply, request } from "../transport.js";
import { pageHeader } from "../components/format.js";
import { openPathPicker } from "../components/path_picker.js";

const settingsRead = "/agent/v1/reads/agent.settings";
const agentSettingsCommand = "/agent/v1/commands/agent.settings.set";
const agentPathsCommand = "/agent/v1/commands/agent.paths.set";
const otaSettingsCommand = "/agent/v1/commands/ota.settings.set";

// renderPage is the Settings screen (G22): the paths in agent.json and the OTA
// settings plus the client-facing server URL. Every value is validated by its
// owner; a refused value keeps the old one.
export function renderPage(container, context) {
  container.replaceChildren();
  const heading = pageHeader(context.page.label);
  const help = document.createElement("p");
  help.className = "module-help";
  help.textContent = "The paths the operator tool and the backend read, and the address the clients use.";
  const loadStatus = document.createElement("p");
  loadStatus.className = "status";
  loadStatus.id = "settings-load-status";
  loadStatus.setAttribute("role", "status");
  const paths = buildPathsSection();
  container.append(heading, help, loadStatus, paths.card);

  const state = { otaSettings: null, agentPaths: {} };

  async function loadSettings() {
    loadStatus.textContent = "";
    const reply = await request(settingsRead);
    if (reply.unauthorized) {
      return;
    }
    if (!reply.ok) {
      loadStatus.textContent = describeReply(reply);
      return;
    }
    const values = reply.body && typeof reply.body === "object" ? reply.body : {};
    state.otaSettings = values.ota_settings && typeof values.ota_settings === "object" ? values.ota_settings : null;
    paths.backendPath.value = presentText(values.backend_path, "");
    paths.appRepackPath.value = presentText(values.app_repack_path, "");
    paths.toolchainPath.value = presentText(values.toolchain_path, "");
    paths.mediaPath.value = presentText(values.media_path, "");
    paths.otaRoot.value = presentText(values.ota_root, "");
    paths.clientTree.value = presentText(values.client_tree, "");
    paths.stockBaseline.value = presentText(values.stock_baseline, "");
    paths.stockSource.value = presentText(values.stock_source, "");
    paths.stockCatalog.value = presentText(values.stock_catalog, "");
    state.agentPaths = {
      ota_root: paths.otaRoot.value,
      client_tree: paths.clientTree.value,
      stock_baseline: paths.stockBaseline.value,
      stock_source: paths.stockSource.value,
      stock_catalog: paths.stockCatalog.value,
    };
    paths.resPath.value = presentText(values.res_path, "");
    paths.apkResPath.value = presentText(values.apk_res_path, "");
    paths.recoveredResPath.value = presentText(values.recovered_res_path, "");
    paths.save.disabled = state.otaSettings === null;
  }

  paths.save.addEventListener("click", () => {
    void savePaths(paths, state, loadSettings);
  });

  void loadSettings();
}

async function savePaths(paths, state, reloadAll) {
  paths.status.replaceChildren();
  const agentPayload = {
    backend_path: paths.backendPath.value.trim(),
    app_repack_path: paths.appRepackPath.value.trim(),
    toolchain_path: paths.toolchainPath.value.trim(),
  };
  const otaPayload = Object.assign({}, state.otaSettings, {
    res_path: paths.resPath.value.trim(),
    apk_res_path: paths.apkResPath.value.trim(),
    recovered_res_path: paths.recoveredResPath.value.trim(),
  });
  const agentReply = await request(agentSettingsCommand, commandBody(agentPayload, "Settings: save the agent paths"));
  if (agentReply.unauthorized) {
    return;
  }
  paths.status.append(resultLine("Agent paths", agentReply));
  const otaReply = await request(otaSettingsCommand, commandBody(otaPayload, "Settings: save the OTA paths"));
  if (otaReply.unauthorized) {
    return;
  }
  paths.status.append(resultLine("OTA paths", otaReply));
  const pathChanges = {
    client_tree: paths.clientTree.value.trim(),
    stock_baseline: paths.stockBaseline.value.trim(),
    stock_source: paths.stockSource.value.trim(),
    stock_catalog: paths.stockCatalog.value.trim(),
    ota_root: paths.otaRoot.value.trim(),
  };
  let pathsOK = true;
  for (const [key, value] of Object.entries(pathChanges)) {
    if (value === presentText(state.agentPaths[key], "")) {
      continue;
    }
    const pathReply = await request(agentPathsCommand, commandBody({ key, path: value }, "Settings: set " + key));
    if (pathReply.unauthorized) {
      return;
    }
    paths.status.append(resultLine("Path " + key, pathReply));
    pathsOK = pathsOK && pathReply.ok;
  }
  if (agentReply.ok && otaReply.ok && pathsOK) {
    await reloadAll();
  }
}

function buildPathsSection() {
  const card = document.createElement("section");
  card.className = "card card-body mb-3";
  const fieldset = document.createElement("fieldset");
  const legend = document.createElement("legend");
  legend.className = "card-title h3";
  legend.textContent = "Paths";
  const help = document.createElement("p");
  help.className = "module-help";
  help.textContent = "The agent and the OTA owner validate every path; a refused value keeps the old one. The client tree, stock folders and OTA root apply at the next OTA build; changing the OTA root needs the backend stopped.";
  const form = document.createElement("form");
  form.id = "settings-paths-form";
  form.addEventListener("submit", (event) => {
    event.preventDefault();
  });
  const grid = document.createElement("div");
  grid.className = "row g-2";
  const fields = {
    backendPath: pathField(grid, "settings-backend-path", "Backend path", "absolute path of the gxb-api binary", "file"),
    appRepackPath: pathField(grid, "settings-app-repack-path", "App repack folder", "absolute app_repack folder for the APK build", "folder"),
    toolchainPath: pathField(grid, "settings-toolchain-path", "Toolchain folder", "empty uses the system PATH", "folder"),
    mediaPath: pathField(grid, "settings-media-path", "Media folder", "set media_path with gxb-operator paths set media_path", null),
    otaRoot: pathField(grid, "settings-ota-root", "OTA root", "absolute OTA root; changing it needs the backend stopped", "folder"),
    clientTree: pathField(grid, "settings-client-tree", "Client tree", "absolute client/ota tree the OTA build reads", "folder"),
    stockBaseline: pathField(grid, "settings-stock-baseline", "Stock baseline", "absolute stock client folder the patches apply to", "folder"),
    stockSource: pathField(grid, "settings-stock-source", "Stock source", "absolute decompiled stock source for patch hashes", "folder"),
    stockCatalog: pathField(grid, "settings-stock-catalog", "Stock catalogue", "optional catalogue folder when the baseline has none", "folder"),
    resPath: pathField(grid, "settings-res-path", "Res path", "absolute asset folder the OTA server serves", "folder"),
    apkResPath: pathField(grid, "settings-apk-res-path", "APK res path", "optional second picture root", "folder"),
    recoveredResPath: pathField(grid, "settings-recovered-res-path", "Recovered res path", "absolute asset-recovery folder", "folder"),
  };
  fields.mediaPath.readOnly = true;
  const save = document.createElement("button");
  save.type = "button";
  save.className = "btn btn-primary mt-3";
  save.id = "settings-paths-save";
  save.textContent = "Save paths";
  save.disabled = true;
  const status = document.createElement("div");
  status.className = "status mt-2";
  status.id = "settings-paths-status";
  status.setAttribute("role", "status");
  form.append(grid, save, status);
  fieldset.append(legend, help, form);
  card.append(fieldset);
  return Object.assign({ card, save, status }, fields);
}

function pathField(grid, identifier, label, hint, mode) {
  const column = document.createElement("div");
  column.className = "col-12 col-md-6";
  const labelElement = document.createElement("label");
  labelElement.className = "form-label";
  labelElement.htmlFor = identifier;
  labelElement.textContent = label;
  const input = document.createElement("input");
  input.type = "text";
  input.className = "form-control";
  input.id = identifier;
  input.autocomplete = "off";
  input.spellcheck = false;
  input.placeholder = hint;
  const group = document.createElement("div");
  group.className = "input-group";
  group.append(input);
  if (mode !== null) {
    const browse = document.createElement("button");
    browse.type = "button";
    browse.className = "btn btn-outline-secondary";
    browse.id = identifier + "-browse";
    browse.textContent = "Browse...";
    browse.setAttribute("aria-label", "Browse for " + label);
    browse.addEventListener("click", () => void browsePath(input, label, mode));
    group.append(browse);
  }
  column.append(labelElement, group);
  grid.append(column);
  return input;
}

// browsePath fills the field and fires input; nothing is saved until the page's
// Save button runs.
async function browsePath(input, label, mode) {
  const chosen = await openPathPicker({ title: label, start: input.value.trim(), mode });
  if (chosen === null) {
    return;
  }
  input.value = chosen;
  input.dispatchEvent(new Event("input", { bubbles: true }));
}

function commandBody(payload, reason) {
  return {
    method: "POST",
    body: { reason: reason, semantic_key: newSemanticKey(), payload: payload },
  };
}

function newSemanticKey() {
  if (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function") {
    return crypto.randomUUID();
  }
  return "gui-" + Date.now() + "-" + Math.random().toString(16).slice(2);
}

function resultLine(label, reply) {
  const line = document.createElement("p");
  line.className = "mb-1";
  if (!reply.ok) {
    line.textContent = label + ": " + describeReply(reply);
    return line;
  }
  const body = reply.body && typeof reply.body === "object" ? reply.body : {};
  line.textContent = label + ": saved." + (body.message ? " " + body.message : "");
  return line;
}

function presentText(value, fallback) {
  return typeof value === "string" && value !== "" ? value : fallback;
}
