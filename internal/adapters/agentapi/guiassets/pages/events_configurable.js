"use strict";

import { describeReply, getToken, loadPicture, request } from "../transport.js";
import { openResourcePicker } from "../components/resource_picker.js";

// The configurable skin-event composer (I11A_SKIN_EVENT_BUILDER_V1 rule 7).
// It keeps only presentation state and rule 3 defaults; validation, staging and
// every price/gift/exclusion decision are the backend's.

const templateID = "skin_consume_pair";
const activityID = 1149;
const defaultPrices = { 1: 9388, 2: 15820, 3: 10388 };
const defaultLeftPack = 50009443;
const defaultRightPack = 50009445;
const frameWidth = 832;
const frameHeight = 661;
const tabWidth = 199;
const tabHeight = 104;
const selectedTabWidth = 229;
const selectedTabHeight = 125;
const backgroundPath = "windows/activities/1149/1149_bg.png";
const defaultMIDLabel = "Bundle";

export function renderPage(container, context) {
  container.replaceChildren();
  mountConfigurableEvents(container, context || {});
}

export function mountConfigurableEvents(container, context, options = {}) {
  const state = {
    context,
    skins: { left: null, right: null },
    name: "",
    background: { path: backgroundPath },
    images: { left: null, right: null, background: null },
    view: { left: { zoom: 1, x: 0, y: 0 }, right: { zoom: 1, x: 0, y: 0 } },
    rows: null,
    rowsCustomized: false,
    bundleEqualsBoth: true,
    font: null,
    lastView: null,
  };

  const card = document.createElement("section");
  card.className = "card mb-3";
  card.id = "events-configurable";
  const header = document.createElement("div");
  header.className = "card-header";
  header.textContent = "Configurable events";
  const body = document.createElement("div");
  body.className = "card-body";
  card.append(header, body);
  container.append(card);

  const intro = document.createElement("p");
  intro.className = "module-help";
  intro.textContent = "Build one skin_consume_pair run: pick two skins, compose the 832x661 cutouts on the two canvases, choose the background and name, then validate and stage it. Every price, gift and picture is written into one immutable run.";
  body.append(intro);

  const skinRow = document.createElement("div");
  skinRow.className = "row g-2 align-items-end";
  const skinFields = {};
  for (const side of ["left", "right"]) {
    const column = document.createElement("div");
    column.className = "col-md-4";
    const label = document.createElement("label");
    label.className = "form-label";
    label.textContent = side === "left" ? "Left skin" : "Right skin";
    const button = actionButton(side === "left" ? "Pick left skin" : "Pick right skin", false);
    const value = document.createElement("div");
    value.className = "form-text";
    value.textContent = "No skin chosen.";
    button.addEventListener("click", () => pickSkin(side));
    column.append(label, button, value);
    skinRow.append(column);
    skinFields[side] = { button, value };
  }
  const nameColumn = document.createElement("div");
  nameColumn.className = "col-md-4";
  const nameLabel = document.createElement("label");
  nameLabel.className = "form-label";
  nameLabel.textContent = "Run name";
  const nameInput = document.createElement("input");
  nameInput.className = "form-control";
  nameInput.maxLength = 32;
  nameInput.placeholder = "the left skin's name";
  nameInput.addEventListener("input", () => {
    state.name = nameInput.value.trim();
    drawTabs();
  });
  nameColumn.append(nameLabel, nameInput);
  skinRow.append(nameColumn);
  body.append(skinRow);

  const backgroundRow = document.createElement("div");
  backgroundRow.className = "row g-2 align-items-end mt-1";
  const backgroundFileColumn = document.createElement("div");
  backgroundFileColumn.className = "col-md-5";
  const backgroundLabel = document.createElement("label");
  backgroundLabel.className = "form-label";
  backgroundLabel.textContent = "Background picture (uploaded as a media item)";
  const backgroundInput = document.createElement("input");
  backgroundInput.type = "file";
  backgroundInput.accept = "image/png";
  backgroundInput.className = "form-control";
  backgroundInput.addEventListener("change", () => uploadBackground(backgroundInput));
  backgroundFileColumn.append(backgroundLabel, backgroundInput);
  const keepCurrentColumn = document.createElement("div");
  keepCurrentColumn.className = "col-md-3";
  const keepCurrent = actionButton("Keep current background", false);
  keepCurrent.addEventListener("click", () => useCurrentBackground());
  keepCurrentColumn.append(keepCurrent);
  const backgroundStatus = paragraph("hint", "Using the current 1149_bg.png.");
  backgroundStatus.id = "events-run-background-status";
  const backgroundStatusColumn = document.createElement("div");
  backgroundStatusColumn.className = "col-md-4";
  backgroundStatusColumn.append(backgroundStatus);
  backgroundRow.append(backgroundFileColumn, keepCurrentColumn, backgroundStatusColumn);
  body.append(backgroundRow);

  const canvasRow = document.createElement("div");
  canvasRow.className = "row g-3 mt-1";
  const canvases = {};
  for (const side of ["left", "right"]) {
    const column = document.createElement("div");
    column.className = "col-md-6";
    const caption = document.createElement("div");
    caption.className = "form-label";
    caption.textContent = side === "left" ? "Left picture (832x661)" : "Right picture (832x661)";
    const canvas = document.createElement("canvas");
    canvas.width = frameWidth;
    canvas.height = frameHeight;
    canvas.className = "events-run-canvas";
    canvas.id = "events-run-canvas-" + side;
    const controls = document.createElement("div");
    controls.className = "row g-1 mt-1";
    const zoom = slider(controls, side + "-zoom", "Zoom", 1, 3, 0.01, 1);
    const offsetX = slider(controls, side + "-x", "X", -400, 400, 1, 0);
    const offsetY = slider(controls, side + "-y", "Y", -400, 400, 1, 0);
    for (const control of [zoom, offsetX, offsetY]) {
      control.addEventListener("input", () => {
        state.view[side] = { zoom: Number(zoom.value), x: Number(offsetX.value), y: Number(offsetY.value) };
        drawFrame(side);
        drawTabs();
      });
    }
    column.append(caption, canvas, controls);
    canvasRow.append(column);
    canvases[side] = canvas;
  }
  body.append(canvasRow);

  const tabRow = document.createElement("div");
  tabRow.className = "row g-3 mt-1";
  const tabHost = document.createElement("div");
  tabHost.className = "col-md-6";
  const tabCaption = document.createElement("div");
  tabCaption.className = "form-label";
  tabCaption.textContent = "List tab 199x104";
  const tabCanvas = document.createElement("canvas");
  tabCanvas.width = tabWidth;
  tabCanvas.height = tabHeight;
  tabCanvas.className = "events-run-tab";
  tabCanvas.id = "events-run-tab";
  tabHost.append(tabCaption, tabCanvas);
  const selectedHost = document.createElement("div");
  selectedHost.className = "col-md-6";
  const selectedCaption = document.createElement("div");
  selectedCaption.className = "form-label";
  selectedCaption.textContent = "Selected tab 229x125";
  const selectedCanvas = document.createElement("canvas");
  selectedCanvas.width = selectedTabWidth;
  selectedCanvas.height = selectedTabHeight;
  selectedCanvas.className = "events-run-tab";
  selectedCanvas.id = "events-run-selected-tab";
  selectedHost.append(selectedCaption, selectedCanvas);
  tabRow.append(tabHost, selectedHost);
  body.append(tabRow);

  const rowsHost = document.createElement("div");
  rowsHost.className = "mt-2";
  rowsHost.id = "events-run-rows";
  body.append(rowsHost);

  const bundleLabel = document.createElement("div");
  bundleLabel.className = "form-check mt-2";
  const bundleBox = document.createElement("input");
  bundleBox.type = "checkbox";
  bundleBox.className = "form-check-input";
  bundleBox.checked = true;
  bundleBox.id = "events-run-bundle-both";
  const bundleText = document.createElement("label");
  bundleText.className = "form-check-label";
  bundleText.htmlFor = bundleBox.id;
  bundleText.textContent = "Bundle gift = both side rows";
  bundleBox.addEventListener("change", () => {
    state.bundleEqualsBoth = bundleBox.checked;
    if (bundleBox.checked) {
      recomputeBundleGift();
    }
    renderRows();
  });
  bundleLabel.append(bundleBox, bundleText);
  body.append(bundleLabel);

  const actions = document.createElement("div");
  actions.className = "action-row mt-2";
  const currentButton = actionButton("Use current rows", false);
  currentButton.addEventListener("click", () => {
    state.rows = defaultRows();
    state.rowsCustomized = false;
    renderRows();
  });
  const validateButton = actionButton("Validate", true);
  validateButton.addEventListener("click", () => validateRun());
  const stageButton = actionButton("Stage", true);
  stageButton.disabled = true;
  stageButton.addEventListener("click", () => stageRun());
  const buildAssets = actionButton("Build assets with this run", false);
  buildAssets.addEventListener("click", () => buildLane("assets"));
  const buildCode = actionButton("Build code with this run", false);
  buildCode.addEventListener("click", () => buildLane("code"));
  actions.append(validateButton, stageButton, buildAssets, buildCode);
  body.append(actions);

  const status = paragraph("hint", "Pick two skins to begin.");
  status.id = "events-run-status";
  body.append(status);

  const catalogueHost = document.createElement("div");
  catalogueHost.className = "mt-2";
  catalogueHost.id = "events-run-catalogue";
  body.append(catalogueHost);

  const runsHost = document.createElement("div");
  runsHost.className = "mt-3";
  runsHost.id = "events-run-list";
  body.append(runsHost);

  void loadFont();
  void refreshRuns();
  void useCurrentBackground();
  renderRows();

  async function loadFont() {
    try {
      const token = getToken();
      const response = await fetch("/agent/v1/eventsrun/res/fonts/main_font.ttf", {
        headers: token === "" ? {} : { Authorization: "Bearer " + token },
      });
      if (!response.ok) {
        return;
      }
      const face = new FontFace("MainFont", "url(" + URL.createObjectURL(await response.blob()) + ")");
      await face.load();
      document.fonts.add(face);
      state.font = "MainFont";
      drawTabs();
    } catch (error) {
      state.font = null;
    }
  }

  async function pickSkin(side) {
    const lines = await openResourcePicker({ title: "Pick a skin", subType: 8, withEntries: true });
    if (lines === null || lines.length !== 1) {
      return;
    }
    const entry = lines[0].entry;
    if (entry === undefined || !Number.isInteger(entry.item_id)) {
      setStatus(status, "The catalogue row has no numeric item id.", true);
      return;
    }
    state.skins[side] = {
      item_id: entry.item_id,
      name: plainSkinName(entry.name),
      card_id: entry.card_id,
      icon: entry.icon,
    };
    skinFields[side].value.textContent = entry.name + " (item " + entry.item_id + ")";
    if (side === "left") {
      state.name = plainSkinName(entry.name);
      nameInput.value = state.name;
      if (!state.rowsCustomized) {
        state.rows = defaultRows();
      }
    } else if (!state.rowsCustomized) {
      state.rows = defaultRows();
    }
    await loadSkinImage(side);
    drawFrame("left");
    drawFrame("right");
    drawTabs();
    renderRows();
    stageButton.disabled = true;
    setStatus(status, "Skins chosen. Compose the two pictures, then Validate.", false);
  }

  async function loadSkinImage(side) {
    const skin = state.skins[side];
    state.images[side] = null;
    if (skin === null || !Number.isInteger(skin.card_id)) {
      return;
    }
    const target = "/agent/v1/eventsrun/res/images/home_card/" + encodeURIComponent(String(skin.card_id + 1000) + ".png");
    const url = await loadPicture(target);
    if (url === null) {
      setStatus(status, "The home-card portrait " + skin.card_id + " is not in the res tree.", true);
      return;
    }
    const image = new Image();
    image.onload = () => {
      state.images[side] = image;
      drawFrame(side);
      drawTabs();
    };
    image.src = url;
  }

  function defaultRows() {
    const left = state.skins.left || { item_id: 0 };
    const right = state.skins.right || { item_id: 0 };
    const rows = [
      { id: 1, name: state.skins.left?.name || "", skin_item_id: left.item_id, consume: defaultPrices[1], vip_limit: 0, gift_items: sideGift(left.item_id, defaultLeftPack) },
      { id: 2, name: defaultMIDLabel, skin_item_id: 0, consume: defaultPrices[2], vip_limit: 0, gift_items: [] },
      { id: 3, name: state.skins.right?.name || "", skin_item_id: right.item_id, consume: defaultPrices[3], vip_limit: 0, gift_items: sideGift(right.item_id, defaultRightPack) },
    ];
    rows[1].gift_items = unionGift(rows[0].gift_items, rows[2].gift_items);
    return rows;
  }

  function sideGift(skinItemID, packItemID) {
    const items = [];
    if (Number.isInteger(skinItemID) && skinItemID > 0) {
      items.push({ item_id: skinItemID, num: 1 });
    }
    items.push({ item_id: packItemID, num: 1 });
    return items;
  }

  function unionGift(left, right) {
    const out = [];
    const positions = new Map();
    for (const item of left) {
      positions.set(item.item_id, out.length);
      out.push({ item_id: item.item_id, num: item.num });
    }
    for (const item of right) {
      if (positions.has(item.item_id)) {
        out[positions.get(item.item_id)].num += item.num;
      } else {
        positions.set(item.item_id, out.length);
        out.push({ item_id: item.item_id, num: item.num });
      }
    }
    return out;
  }

  function recomputeBundleGift() {
    if (state.rows === null) {
      return;
    }
    if (state.bundleEqualsBoth) {
      state.rows[1].gift_items = unionGift(state.rows[0].gift_items, state.rows[2].gift_items);
    }
  }

  function renderRows() {
    rowsHost.replaceChildren();
    if (state.rows === null) {
      return;
    }
    const table = document.createElement("table");
    table.className = "table table-sm align-middle";
    const head = document.createElement("thead");
    const headRow = document.createElement("tr");
    for (const title of ["Row", "Name", "Skin item", "Price", "VIP", "Gift items", "Actions"]) {
      const cell = document.createElement("th");
      cell.textContent = title;
      headRow.append(cell);
    }
    head.append(headRow);
    const tbody = document.createElement("tbody");
    for (const row of state.rows) {
      const line = document.createElement("tr");
      line.append(cellOf(String(row.id)), cellOf(row.name), cellOf(row.skin_item_id === 0 ? "—" : String(row.skin_item_id)));
      const priceCell = document.createElement("td");
      priceCell.append(numberInput(row.consume, 1, 100000000, (value) => {
        row.consume = value;
      }));
      const vipCell = document.createElement("td");
      vipCell.append(numberInput(row.vip_limit, 0, 100, (value) => {
        row.vip_limit = value;
      }));
      const giftCell = document.createElement("td");
      const giftList = document.createElement("div");
      giftList.className = "small";
      for (const item of row.gift_items) {
        const entry = document.createElement("span");
        entry.className = "badge text-bg-secondary me-1";
        entry.textContent = item.item_id + " × " + item.num;
        giftCell.append(entry);
      }
      giftCell.append(giftList);
      const actionCell = document.createElement("td");
      const add = actionButton("Add reward", false);
      add.addEventListener("click", () => addReward(row));
      actionCell.append(add);
      line.append(priceCell, vipCell, giftCell, actionCell);
      tbody.append(line);
    }
    table.append(head, tbody);
    rowsHost.append(table);
  }

  async function addReward(row) {
    const lines = await openResourcePicker({ title: "Add rewards", withEntries: true });
    if (lines === null) {
      return;
    }
    for (const line of lines) {
      const itemID = line.entry !== undefined && Number.isInteger(line.entry.item_id) ? line.entry.item_id : Number(line.id);
      if (!Number.isInteger(itemID) || itemID <= 0) {
        continue;
      }
      const existing = row.gift_items.find((item) => item.item_id === itemID);
      if (existing !== undefined) {
        existing.num += line.amount;
      } else {
        row.gift_items.push({ item_id: itemID, num: line.amount });
      }
    }
    state.rowsCustomized = true;
    if (row.id === 1 || row.id === 3) {
      recomputeBundleGift();
    }
    renderRows();
  }

  function currentDefinition() {
    const rows = state.rows === null ? [] : state.rows.map((row) => ({
      id: row.id,
      name: row.name,
      skin_item_id: row.skin_item_id || undefined,
      consume: row.consume,
      vip_limit: row.vip_limit,
      gift_items: row.gift_items.map((item) => ({ item_id: item.item_id, num: item.num })),
    }));
    const leftName = state.skins.left?.name || "";
    const rightName = state.skins.right?.name || "";
    return {
      template: templateID,
      activity_id: activityID,
      name: state.name || leftName,
      rows,
      labels: { left: leftName, mid: defaultMIDLabel, right: rightName },
      bundle_equals_both: state.bundleEqualsBoth,
      art: {
        background: state.background.media !== undefined ? { media: state.background.media } : { path: state.background.path },
        left: { media: "" },
        right: { media: "" },
        tab: { media: "" },
        selected_tab: { media: "" },
      },
    };
  }

  async function validateRun() {
    if (state.skins.left === null || state.skins.right === null) {
      setStatus(status, "Pick both skins first.", true);
      return;
    }
    try {
      const art = await uploadRunArt();
      if (art === null) {
        return;
      }
      const definition = currentDefinition();
      Object.assign(definition.art, art);
      const reply = await request("/agent/v1/commands/events.run.validate", {
        method: "POST",
        body: { reason: "validate configurable skin-event run", semantic_key: "events-run-validate-" + Date.now(), payload: { definition, art_probe: {} } },
      });
      if (!reply.ok) {
        stageButton.disabled = true;
        setStatus(status, describeReply(reply), true);
        return;
      }
      state.lastView = reply.body && reply.body.result !== undefined ? reply.body.result : reply.body;
      stageButton.disabled = false;
      setStatus(status, "Valid run. Stage it to make it immutable.", false);
      renderCatalogue(state.lastView);
    } catch (error) {
      setStatus(status, String(error), true);
    }
  }

  async function stageRun() {
    if (state.lastView === null) {
      return;
    }
    try {
      const art = await uploadRunArt();
      if (art === null) {
        return;
      }
      const definition = currentDefinition();
      Object.assign(definition.art, art);
      const reply = await request("/agent/v1/commands/events.run.stage", {
        method: "POST",
        body: { reason: "stage configurable skin-event run", semantic_key: "events-run-stage-" + Date.now(), payload: { definition, art_probe: {} } },
      });
      if (!reply.ok) {
        setStatus(status, describeReply(reply), true);
        return;
      }
      state.lastView = reply.body && reply.body.result !== undefined ? reply.body.result : reply.body;
      setStatus(status, "Staged run " + state.lastView.run_id + " (" + state.lastView.sha256 + ").", false);
      stageButton.disabled = true;
      await refreshRuns();
      if (typeof options.onRunStaged === "function") {
        options.onRunStaged();
      }
    } catch (error) {
      setStatus(status, String(error), true);
    }
  }

  async function uploadRunArt() {
    const left = canvases.left;
    const right = canvases.right;
    const tab = document.getElementById("events-run-tab");
    const selectedTab = document.getElementById("events-run-selected-tab");
    const names = {};
    for (const [key, canvas] of [["left", left], ["right", right], ["tab", tab], ["selected_tab", selectedTab]]) {
      const name = await uploadCanvas(canvas);
      if (name === null) {
        setStatus(status, "The " + key + " canvas could not be uploaded.", true);
        return null;
      }
      names[key] = name;
    }
    return { left: { media: names.left }, right: { media: names.right }, tab: { media: names.tab }, selected_tab: { media: names.selected_tab } };
  }

  async function uploadCanvas(canvas) {
    const data = canvas.toDataURL("image/png");
    const reply = await request("/agent/v1/media/upload", {
      method: "POST",
      body: { data_base64: data },
    });
    if (!reply.ok || reply.body === null || typeof reply.body.name !== "string") {
      return null;
    }
    return reply.body.name;
  }

  async function uploadBackground(input) {
    const file = input.files && input.files[0];
    if (file === undefined) {
      return;
    }
    const reader = new FileReader();
    reader.onload = async () => {
      const reply = await request("/agent/v1/media/upload", { method: "POST", body: { data_base64: String(reader.result) } });
      if (!reply.ok || reply.body === null) {
        setStatus(backgroundStatus, describeReply(reply), true);
        return;
      }
      state.background = { media: reply.body.name };
      backgroundStatus.textContent = "Background media " + reply.body.name + ".";
      state.images.background = null;
      void loadBackground();
    };
    reader.readAsDataURL(file);
  }

  async function useCurrentBackground() {
    state.background = { path: backgroundPath };
    backgroundStatus.textContent = "Using the current 1149_bg.png.";
    state.images.background = null;
    await loadBackground();
  }

  async function loadBackground() {
    const target = state.background.media !== undefined
      ? "/agent/v1/media/file/" + encodeURIComponent(state.background.media)
      : "/agent/v1/eventsrun/res/" + state.background.path.split("/").map(encodeURIComponent).join("/");
    const url = await loadPicture(target);
    if (url === null) {
      return;
    }
    const image = new Image();
    image.onload = () => {
      state.images.background = image;
      drawFrame("left");
      drawFrame("right");
      drawTabs();
    };
    image.src = url;
  }

  function drawFrame(side) {
    const canvas = canvases[side];
    const context2D = canvas.getContext("2d");
    // The person frames replace bg_person_left/right in the atlas, so the
    // canvas must stay transparent around the girl; the background is its own
    // 1149_bg.png asset.
    context2D.clearRect(0, 0, canvas.width, canvas.height);
    const image = state.images[side];
    if (image !== null) {
      drawPortrait(context2D, image, state.view[side], canvas.width, canvas.height);
    }
  }

  function drawTabs() {
    const tab = document.getElementById("events-run-tab");
    const selected = document.getElementById("events-run-selected-tab");
    if (tab === null || selected === null) {
      return;
    }
    drawTab(tab, tabWidth, tabHeight, false);
    drawTab(selected, selectedTabWidth, selectedTabHeight, true);
  }

  function drawTab(canvas, width, height, selected) {
    const context2D = canvas.getContext("2d");
    context2D.clearRect(0, 0, width, height);
    context2D.fillStyle = "#1b2230";
    context2D.fillRect(0, 0, width, height);
    const half = width / 2;
    for (const [side, start] of [["left", 0], ["right", half]]) {
      const image = state.images[side];
      if (image === null) {
        continue;
      }
      context2D.save();
      context2D.beginPath();
      context2D.rect(start, 0, half, height);
      context2D.clip();
      drawPortrait(context2D, image, state.view[side], half, height, start);
      context2D.restore();
    }
    if (selected) {
      context2D.strokeStyle = "#d8b45a";
      context2D.lineWidth = 4;
      context2D.strokeRect(2, 2, width - 4, height - 4);
    }
    const caption = state.name || state.skins.left?.name || "";
    if (caption !== "") {
      context2D.font = "bold " + Math.max(12, Math.round(height / 5)) + "px " + (state.font || "MainFont") + ", sans-serif";
      context2D.textAlign = "center";
      context2D.textBaseline = "bottom";
      context2D.fillStyle = "#fff4cf";
      context2D.strokeStyle = "#1b2230";
      context2D.lineWidth = 3;
      context2D.strokeText(caption, width / 2, height - 6);
      context2D.fillText(caption, width / 2, height - 6);
    }
  }

  async function refreshRuns() {
    const reply = await request("/agent/v1/commands/events.run.list", {
      method: "POST",
      body: { reason: "list staged skin-event runs", semantic_key: "events-run-list-" + Date.now(), payload: { limit: 20 } },
    });
    runsHost.replaceChildren();
    const title = document.createElement("h6");
    title.textContent = "Staged runs";
    runsHost.append(title);
    if (!reply.ok) {
      runsHost.append(paragraph("hint", describeReply(reply)));
      return;
    }
    const page = reply.body && reply.body.result !== undefined ? reply.body.result : reply.body;
    const runs = page && Array.isArray(page.runs) ? page.runs : [];
    if (runs.length === 0) {
      runsHost.append(paragraph("hint", "No run is staged yet."));
      return;
    }
    const table = document.createElement("table");
    table.className = "table table-sm";
    const head = document.createElement("tr");
    for (const label of ["Run", "Name", "SHA", "Created"]) {
      const cell = document.createElement("th");
      cell.textContent = label;
      head.append(cell);
    }
    table.append(head);
    for (const run of runs) {
      const line = document.createElement("tr");
      line.append(cellOf(String(run.run_id)), cellOf(run.name), cellOf(String(run.sha256 || "").slice(0, 12)), cellOf(run.created_at || ""));
      table.append(line);
    }
    runsHost.append(table);
  }

  function renderCatalogue(view) {
    catalogueHost.replaceChildren();
    const catalogue = view && view.catalogue;
    if (catalogue === undefined || !Array.isArray(catalogue.rows)) {
      return;
    }
    const table = document.createElement("table");
    table.className = "table table-sm";
    const head = document.createElement("tr");
    for (const label of ["Row", "Name", "Price", "VIP", "Gift items", "Blocks"]) {
      const cell = document.createElement("th");
      cell.textContent = label;
      head.append(cell);
    }
    table.append(head);
    for (const row of catalogue.rows) {
      const line = document.createElement("tr");
      const items = Array.isArray(row.items) ? row.items.map((item) => item.item_id + "×" + item.item_num).join(", ") : "";
      const exclude = Array.isArray(row.exclude) ? row.exclude.join(",") : "";
      line.append(cellOf(String(row.id)), cellOf(row.name), cellOf(String(row.consume)), cellOf(String(row.vip_limit)), cellOf(items), cellOf(exclude));
      table.append(line);
    }
    catalogueHost.append(table);
  }

  async function buildLane(lane) {
    if (state.lastView === null || state.lastView.run_id === undefined) {
      setStatus(status, "Stage the run before building a release.", true);
      return;
    }
    const reply = await request("/agent/v1/ota/build", {
      method: "POST",
      body: { lane, run_id: state.lastView.run_id, reason: "build " + lane + " with run " + state.lastView.run_id, semantic_key: "ota-build-run-" + lane + "-" + state.lastView.run_id + "-" + Date.now() },
    });
    if (!reply.ok) {
      setStatus(status, describeReply(reply), true);
      return;
    }
    setStatus(status, "Build started: operation " + (reply.body && reply.body.operation_id ? reply.body.operation_id : "?"), false);
  }

  function plainSkinName(name) {
    return String(name || "").replace(/\s*\([^)]*skin\)\s*$/i, "").trim();
  }
}

function drawPortrait(context2D, image, settings, width, height, offsetX) {
  const startX = offsetX || 0;
  const scale = Math.max(width / image.width, height / image.height) * settings.zoom;
  const drawWidth = image.width * scale;
  const drawHeight = image.height * scale;
  context2D.drawImage(image, startX + (width - drawWidth) / 2 + settings.x, (height - drawHeight) / 2 + settings.y, drawWidth, drawHeight);
}

function actionButton(label, primary) {
  const button = document.createElement("button");
  button.type = "button";
  button.className = "btn btn-sm " + (primary ? "btn-primary" : "btn-outline-light");
  button.textContent = label;
  return button;
}

function paragraph(className, text) {
  const element = document.createElement("p");
  element.className = className;
  element.textContent = text;
  return element;
}

function cellOf(text) {
  const cell = document.createElement("td");
  cell.textContent = text;
  return cell;
}

function numberInput(value, min, max, onChange) {
  const input = document.createElement("input");
  input.type = "number";
  input.className = "form-control form-control-sm";
  input.value = String(value);
  input.min = String(min);
  input.max = String(max);
  input.step = "1";
  input.addEventListener("input", () => onChange(Number(input.value)));
  return input;
}

function slider(container, identifier, label, min, max, step, value) {
  const column = document.createElement("div");
  column.className = "col-4";
  const caption = document.createElement("label");
  caption.className = "form-label small mb-0";
  caption.htmlFor = identifier;
  caption.textContent = label;
  const input = document.createElement("input");
  input.type = "range";
  input.className = "form-range";
  input.id = identifier;
  input.min = String(min);
  input.max = String(max);
  input.step = String(step);
  input.value = String(value);
  column.append(caption, input);
  container.append(column);
  return input;
}

function setStatus(element, text, failure) {
  element.textContent = text;
  element.className = failure ? "text-danger" : "hint";
}
