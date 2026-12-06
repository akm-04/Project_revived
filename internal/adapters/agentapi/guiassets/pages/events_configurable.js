"use strict";

import { describeReply, getToken, loadPicture, request } from "../transport.js";
import { assetBasePath } from "../pictures.js";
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
const academyTemplateID = "academy_market";
const academyActivityID = 1185;
const academyDefaultName = "Academy Supermarket";
const academyMaxSlots = 100;
const academyDefaultRows = [
  { id: 1, item_id: 50005021, name: "Snow Shoveler", num: 1, price: 4388, personal_limit: 1, allserver_limit: -1, hero: false },
  { id: 2, item_id: 10001035, name: "Sonya", num: 1, price: 4388, personal_limit: 1, allserver_limit: -1, hero: true },
  { id: 3, item_id: 50001472, name: "Sweet Devil", num: 1, price: 4268, personal_limit: 1, allserver_limit: -1, hero: false },
  { id: 4, item_id: 10001039, name: "Succuba", num: 1, price: 2188, personal_limit: 1, allserver_limit: -1, hero: true },
  { id: 5, item_id: 50001662, name: "Freehand Girl", num: 1, price: 4288, personal_limit: 1, allserver_limit: -1, hero: false },
  { id: 6, item_id: 10001183, name: "Puny", num: 1, price: 3388, personal_limit: 1, allserver_limit: -1, hero: true },
  { id: 7, item_id: 50001802, name: "Mech Shield", num: 1, price: 4188, personal_limit: 1, allserver_limit: -1, hero: false },
  { id: 8, item_id: 10001138, name: "Yasuna", num: 1, price: 2288, personal_limit: 1, allserver_limit: -1, hero: true },
  { id: 9, item_id: 50001608, name: "Mercury Pilot", num: 1, price: 2688, personal_limit: 1, allserver_limit: -1, hero: false },
  { id: 10, item_id: 40001023, name: "Fanny", num: 40, price: 1888, personal_limit: 1, allserver_limit: -1, hero: false },
  { id: 11, item_id: 50001894, name: "Night Dragon", num: 1, price: 6388, personal_limit: 1, allserver_limit: -1, hero: false },
  { id: 12, item_id: 40001169, name: "Yonky", num: 40, price: 3488, personal_limit: 1, allserver_limit: -1, hero: false },
  { id: 13, item_id: 50002164, name: "Def Horcrux Pack", num: 1, price: 700, personal_limit: 30, allserver_limit: 1000, hero: false },
  { id: 14, item_id: 50002165, name: "Atk Horcrux Pack", num: 1, price: 600, personal_limit: 30, allserver_limit: 1000, hero: false },
  { id: 15, item_id: 50001016, name: "Tonkatsu", num: 5, price: 1300, personal_limit: 10, allserver_limit: -1, hero: false },
  { id: 16, item_id: 50035016, name: "Dorm Key", num: 1, price: 2300, personal_limit: 1, allserver_limit: -1, hero: false },
  { id: 17, item_id: 50005163, name: "Extend Permit I", num: 1, price: 6888, personal_limit: 1, allserver_limit: -1, hero: false },
  { id: 18, item_id: 50005164, name: "Extend Permit II", num: 1, price: 8888, personal_limit: 1, allserver_limit: -1, hero: false },
  { id: 19, item_id: 50005165, name: "Extend Permit III", num: 1, price: 10888, personal_limit: 1, allserver_limit: -1, hero: false },
  { id: 20, item_id: 50009128, name: "Frame Bag", num: 1, price: 2888, personal_limit: 1, allserver_limit: -1, hero: false },
  { id: 21, item_id: 50009148, name: "Frame Bag Ⅱ", num: 1, price: 2888, personal_limit: 1, allserver_limit: -1, hero: false },
  { id: 22, item_id: 50009160, name: "Frame Bag Ⅲ", num: 1, price: 2888, personal_limit: 1, allserver_limit: -1, hero: false },
  { id: 23, item_id: 50001407, name: "Random Application", num: 1, price: 888, personal_limit: 10, allserver_limit: -1, hero: false },
];

export function renderPage(container, context) {
  container.replaceChildren();
  mountConfigurableEvents(container, context || {});
}

export function mountConfigurableEvents(container, context, options = {}) {
  const embedded = options.embedded === true;
  const identifierPrefix = typeof options.identifierPrefix === "string" && options.identifierPrefix !== ""
    ? options.identifierPrefix + "-"
    : "";
  const selectedTemplate = options.template === templateID || options.template === academyTemplateID
    ? options.template
    : null;
  function identifier(name) {
    return identifierPrefix + name;
  }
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

  const card = document.createElement(embedded ? "div" : "section");
  card.className = embedded ? "events-configurable-embedded" : "card mb-3";
  card.id = identifier("events-configurable");
  const body = document.createElement("div");
  body.className = embedded ? "" : "card-body";
  if (!embedded) {
    const header = document.createElement("div");
    header.className = "card-header";
    header.textContent = "Configurable events";
    card.append(header);
  }
  card.append(body);
  container.append(card);

  const templateSelect = document.createElement("select");
  if (selectedTemplate === null) {
    const templateRow = document.createElement("div");
    templateRow.className = "row g-2 align-items-end mb-2";
    const templateColumn = document.createElement("div");
    templateColumn.className = "col-md-6";
    const templateLabel = document.createElement("label");
    templateLabel.className = "form-label";
    templateLabel.htmlFor = identifier("events-run-template");
    templateLabel.textContent = "Template";
    templateSelect.className = "form-select";
    templateSelect.id = identifier("events-run-template");
    for (const option of [
      { value: templateID, label: "1149 · Double Skin Consume" },
      { value: academyTemplateID, label: "1185 · Academy Supermarket" },
    ]) {
      const element = document.createElement("option");
      element.value = option.value;
      element.textContent = option.label;
      templateSelect.append(element);
    }
    templateColumn.append(templateLabel, templateSelect);
    templateRow.append(templateColumn);
    body.append(templateRow);
  }

  const skinPanel = document.createElement("div");
  skinPanel.id = identifier("events-run-skin-panel");
  body.append(skinPanel);

  const intro = document.createElement("p");
  intro.className = "module-help";
  intro.textContent = "Build one skin_consume_pair run: pick two skins, compose the 832x661 cutouts on the two canvases, choose the background and name, then validate and stage it. Every price, gift and picture is written into one immutable run.";
  skinPanel.append(intro);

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
  skinPanel.append(skinRow);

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
  backgroundStatus.id = identifier("events-run-background-status");
  const backgroundStatusColumn = document.createElement("div");
  backgroundStatusColumn.className = "col-md-4";
  backgroundStatusColumn.append(backgroundStatus);
  backgroundRow.append(backgroundFileColumn, keepCurrentColumn, backgroundStatusColumn);
  skinPanel.append(backgroundRow);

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
    canvas.id = identifier("events-run-canvas-" + side);
    const controls = document.createElement("div");
    controls.className = "row g-1 mt-1";
    const zoom = slider(controls, identifier(side + "-zoom"), "Zoom", 1, 3, 0.01, 1);
    const offsetX = slider(controls, identifier(side + "-x"), "X", -400, 400, 1, 0);
    const offsetY = slider(controls, identifier(side + "-y"), "Y", -400, 400, 1, 0);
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
  skinPanel.append(canvasRow);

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
  tabCanvas.id = identifier("events-run-tab");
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
  selectedCanvas.id = identifier("events-run-selected-tab");
  selectedHost.append(selectedCaption, selectedCanvas);
  tabRow.append(tabHost, selectedHost);
  skinPanel.append(tabRow);

  const rowsHost = document.createElement("div");
  rowsHost.className = "mt-2";
  rowsHost.id = identifier("events-run-rows");
  skinPanel.append(rowsHost);

  const bundleLabel = document.createElement("div");
  bundleLabel.className = "form-check mt-2";
  const bundleBox = document.createElement("input");
  bundleBox.type = "checkbox";
  bundleBox.className = "form-check-input";
  bundleBox.checked = true;
  bundleBox.id = identifier("events-run-bundle-both");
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
  skinPanel.append(bundleLabel);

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
  skinPanel.append(actions);

  const status = paragraph("hint", "Pick two skins to begin.");
  status.id = identifier("events-run-status");
  skinPanel.append(status);

  const catalogueHost = document.createElement("div");
  catalogueHost.className = "mt-2";
  catalogueHost.id = identifier("events-run-catalogue");
  skinPanel.append(catalogueHost);

  const market = { name: academyDefaultName, rows: academyRows(), lastView: null };
  const marketPanel = buildAcademyMarketPanel();
  body.append(marketPanel);
  if (selectedTemplate === academyTemplateID) {
    skinPanel.hidden = true;
    marketPanel.hidden = false;
  } else {
    marketPanel.hidden = true;
    if (selectedTemplate === null) {
      templateSelect.addEventListener("change", () => {
        const academy = templateSelect.value === academyTemplateID;
        skinPanel.hidden = academy;
        marketPanel.hidden = !academy;
      });
    }
  }

  const runsHost = document.createElement("div");
  runsHost.className = "mt-3";
  runsHost.id = identifier("events-run-list");
  body.append(runsHost);

  void loadFont();
  void refreshRuns();
  void useCurrentBackground();
  renderRows();

  async function loadFont() {
    try {
      const token = getToken();
      const response = await fetch(assetBasePath + "fonts/main_font.ttf", {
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
    const names = {};
    for (const [key, canvas] of [["left", canvases.left], ["right", canvases.right], ["tab", tabCanvas], ["selected_tab", selectedCanvas]]) {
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
    drawTab(tabCanvas, tabWidth, tabHeight, false);
    drawTab(selectedCanvas, selectedTabWidth, selectedTabHeight, true);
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
    for (const label of ["Run", "Template", "Name", "SHA", "Created"]) {
      const cell = document.createElement("th");
      cell.textContent = label;
      head.append(cell);
    }
    table.append(head);
    for (const run of runs) {
      const line = document.createElement("tr");
      line.append(cellOf(String(run.run_id)), cellOf(run.template + " · " + run.activity_id), cellOf(run.name), cellOf(String(run.sha256 || "").slice(0, 12)), cellOf(run.created_at || ""));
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

  function academyRows() {
    return academyDefaultRows.map((row) => ({ ...row }));
  }

  function buildAcademyMarketPanel() {
    const panel = document.createElement("div");
    panel.id = identifier("events-run-market-panel");
    panel.hidden = true;

    const intro = paragraph("module-help", "Build one academy_market run: start from the 23 shipped goods, pick any slot's item or hero, edit the name, quantity, price and both limits, then validate and stage it. It ships one code-only client table.");
    const nameRow = document.createElement("div");
    nameRow.className = "row g-2 align-items-end mt-1";
    const nameColumn = document.createElement("div");
    nameColumn.className = "col-md-6";
    const nameLabel = document.createElement("label");
    nameLabel.className = "form-label";
    nameLabel.textContent = "Run name";
    const nameInput = document.createElement("input");
    nameInput.className = "form-control";
    nameInput.id = identifier("events-market-name");
    nameInput.maxLength = 32;
    nameInput.value = market.name;
    nameInput.addEventListener("input", () => {
      market.name = nameInput.value.trim();
    });
    nameColumn.append(nameLabel, nameInput);
    nameRow.append(nameColumn);

    const rowsHost = document.createElement("div");
    rowsHost.className = "mt-2";
    rowsHost.id = identifier("events-market-rows");

    const actions = document.createElement("div");
    actions.className = "action-row mt-2";
    const resetButton = actionButton("Reset to shipped defaults", false);
    resetButton.addEventListener("click", () => {
      market.rows = academyRows();
      market.lastView = null;
      stageButton.disabled = true;
      renderMarketRows();
      setStatus(status, "Reset to the 23 shipped goods. Validate again before staging.", false);
    });
    const addButton = actionButton("Add slot", false);
    addButton.addEventListener("click", () => {
      if (market.rows.length >= academyMaxSlots) {
        setStatus(status, "The market takes at most " + academyMaxSlots + " slots.", true);
        return;
      }
      market.rows.push({ id: market.rows.length + 1, item_id: 0, name: "", num: 1, price: 1, personal_limit: 1, allserver_limit: -1, hero: false });
      renderMarketRows();
    });
    const validateButton = actionButton("Validate", true);
    validateButton.addEventListener("click", () => validateMarketRun());
    const stageButton = actionButton("Stage", true);
    stageButton.disabled = true;
    stageButton.addEventListener("click", () => stageMarketRun());
    actions.append(resetButton, addButton, validateButton, stageButton);

    const status = paragraph("hint", "Start from the shipped goods, or reset them after editing. Validate, then stage.");
    status.id = identifier("events-market-status");
    const catalogueHost = document.createElement("div");
    catalogueHost.className = "mt-2";
    catalogueHost.id = identifier("events-market-catalogue");

    panel.append(intro, nameRow, rowsHost, actions, status, catalogueHost);
    renderMarketRows();
    return panel;

    function renderMarketRows() {
      rowsHost.replaceChildren();
      const table = document.createElement("table");
      table.className = "table table-sm align-middle";
      const head = document.createElement("thead");
      const headRow = document.createElement("tr");
      for (const title of ["Slot", "Item", "Hero", "Name", "Num", "Price", "Personal limit", "All-server limit", "Actions"]) {
        const cell = document.createElement("th");
        cell.textContent = title;
        headRow.append(cell);
      }
      head.append(headRow);
      const tbody = document.createElement("tbody");
      market.rows.forEach((row, index) => {
        row.id = index + 1;
        const line = document.createElement("tr");
        line.append(cellOf(String(row.id)));
        const itemCell = document.createElement("td");
        if (row.hero) {
          itemCell.append(numberInput(row.item_id, 1, 100000000, (value) => {
            row.item_id = value;
            stageButton.disabled = true;
          }));
        } else {
          const itemButton = actionButton(row.item_id > 0 ? String(row.item_id) : "Pick item", false);
          itemButton.addEventListener("click", () => pickMarketItem(row));
          itemCell.append(itemButton);
        }
        line.append(itemCell);
        const heroCell = document.createElement("td");
        const heroToggle = document.createElement("input");
        heroToggle.type = "checkbox";
        heroToggle.className = "form-check-input";
        heroToggle.checked = row.hero === true;
        heroToggle.addEventListener("change", () => {
          row.hero = heroToggle.checked;
          stageButton.disabled = true;
          renderMarketRows();
        });
        heroCell.append(heroToggle);
        line.append(heroCell);
        const nameCell = document.createElement("td");
        const rowName = document.createElement("input");
        rowName.className = "form-control form-control-sm";
        rowName.maxLength = 64;
        rowName.value = row.name;
        rowName.addEventListener("input", () => {
          row.name = rowName.value;
        });
        nameCell.append(rowName);
        line.append(nameCell);
        const numCell = document.createElement("td");
        numCell.append(numberInput(row.num, 1, 1000000, (value) => { row.num = value; }));
        line.append(numCell);
        const priceCell = document.createElement("td");
        priceCell.append(numberInput(row.price, 1, 100000000, (value) => { row.price = value; }));
        line.append(priceCell);
        const personalCell = document.createElement("td");
        personalCell.append(numberInput(row.personal_limit, -1, 1000000, (value) => { row.personal_limit = value; }));
        line.append(personalCell);
        const allserverCell = document.createElement("td");
        allserverCell.append(numberInput(row.allserver_limit, -1, 1000000, (value) => { row.allserver_limit = value; }));
        line.append(allserverCell);
        const actionCell = document.createElement("td");
        const removeButton = actionButton("Remove", false);
        removeButton.addEventListener("click", () => {
          market.rows.splice(index, 1);
          renderMarketRows();
          stageButton.disabled = true;
        });
        actionCell.append(removeButton);
        line.append(actionCell);
        tbody.append(line);
      });
      table.append(head, tbody);
      rowsHost.append(table);
    }

    async function pickMarketItem(row) {
      const lines = await openResourcePicker({ title: "Pick a market item", withEntries: true });
      if (lines === null || lines.length !== 1) {
        return;
      }
      const entry = lines[0].entry;
      if (entry === undefined || !Number.isInteger(entry.item_id)) {
        setStatus(status, "The catalogue row has no numeric item id.", true);
        return;
      }
      row.item_id = entry.item_id;
      row.name = entry.name;
      row.hero = entry.item_type === -1;
      renderMarketRows();
      stageButton.disabled = true;
    }

    function marketDefinition() {
      return {
        template: academyTemplateID,
        activity_id: academyActivityID,
        name: market.name || academyDefaultName,
        market_rows: market.rows.map((row, index) => ({
          id: index + 1,
          item_id: row.item_id,
          name: row.name,
          num: row.num,
          price: row.price,
          personal_limit: row.personal_limit,
          allserver_limit: row.allserver_limit,
          hero: row.hero === true,
        })),
      };
    }

    async function validateMarketRun() {
      try {
        const reply = await request("/agent/v1/commands/events.run.validate", {
          method: "POST",
          body: { reason: "validate academy market run", semantic_key: "events-run-validate-" + Date.now(), payload: { definition: marketDefinition() } },
        });
        if (!reply.ok) {
          stageButton.disabled = true;
          setStatus(status, describeReply(reply), true);
          return;
        }
        market.lastView = reply.body && reply.body.result !== undefined ? reply.body.result : reply.body;
        stageButton.disabled = false;
        setStatus(status, "Valid run. Stage it to make it immutable.", false);
        renderMarketCatalogue(market.lastView);
      } catch (error) {
        setStatus(status, String(error), true);
      }
    }

    async function stageMarketRun() {
      if (market.lastView === null) {
        return;
      }
      try {
        const reply = await request("/agent/v1/commands/events.run.stage", {
          method: "POST",
          body: { reason: "stage academy market run", semantic_key: "events-run-stage-" + Date.now(), payload: { definition: marketDefinition() } },
        });
        if (!reply.ok) {
          setStatus(status, describeReply(reply), true);
          return;
        }
        market.lastView = reply.body && reply.body.result !== undefined ? reply.body.result : reply.body;
        setStatus(status, "Staged run " + market.lastView.run_id + " (" + market.lastView.sha256 + "). Build and publish a code OTA release carrying this run, then schedule 1185 with run_id " + market.lastView.run_id + " on the Events tab.", false);
        stageButton.disabled = true;
        await refreshRuns();
        if (typeof options.onRunStaged === "function") {
          options.onRunStaged();
        }
      } catch (error) {
        setStatus(status, String(error), true);
      }
    }

    function renderMarketCatalogue(view) {
      catalogueHost.replaceChildren();
      const items = view && Array.isArray(view.market_catalogue) ? view.market_catalogue : [];
      if (items.length === 0) {
        return;
      }
      const table = document.createElement("table");
      table.className = "table table-sm";
      const head = document.createElement("tr");
      for (const label of ["Slot", "Item", "Name", "Num", "Price", "Personal limit", "All-server limit", "Hero"]) {
        const cell = document.createElement("th");
        cell.textContent = label;
        head.append(cell);
      }
      table.append(head);
      for (const item of items) {
        const line = document.createElement("tr");
        line.append(cellOf(String(item.id)), cellOf(String(item.item_id)), cellOf(item.name), cellOf(String(item.num)), cellOf(String(item.price)), cellOf(String(item.personal_limit)), cellOf(String(item.allserver_limit)), cellOf(item.hero ? "Hero" : ""));
        table.append(line);
      }
      catalogueHost.append(table);
    }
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
