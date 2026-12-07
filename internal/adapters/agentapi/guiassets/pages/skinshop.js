"use strict";

import { confirmAction } from "../components/confirm_action.js";
import { formatTime, formatTimeText, pageHeader, setStatus } from "../components/format.js";
import { describeReply, request } from "../transport.js";

const currentRead = "/agent/v1/reads/tuning.skinshop.get";
const catalogueRead = "/agent/v1/reads/tuning.skinshop.catalog";
const revisionsRead = "/agent/v1/reads/tuning.skinshop.revisions";
const setCommand = "/agent/v1/commands/tuning.skinshop.set";
const restoreCommand = "/agent/v1/commands/tuning.skinshop.restore";
const resetCommand = "/agent/v1/commands/tuning.skinshop.reset";
const itemSearchRead = "/agent/v1/reads/catalog.search";
const staleRevisionCode = "OPERATOR_REVISION_STALE";
const revisionLimit = 20;
const maximumDiscount = 90;
const maximumRotationHours = 8760;
const maximumRotationCount = 262;
const itemNameBatch = 10;
const modes = ["stock_only", "all_skins", "manual", "auto_rotate"];
const modeWords = {
  stock_only: "Stock rows only",
  all_skins: "Every skin",
  manual: "Pinned rows",
  auto_rotate: "Automatic rotation",
};
const currencyWords = {
  2: "crystal",
  3: "skin coin",
  9: "old skin ticket",
  10: "skin fragment",
};
// The stock client switches a row's sale type only for these two currencies
// (client/ota/patches/skinshop_window_2_currency/overlay.lua:10-14), and the
// domain accepts the same set (internal/domain/skinshop/overlay.go:50-60).
const currencyChoices = [2, 3];
const stockOnlyCurrencies = [9, 10];
const revisionActionWords = {
  factory: "shipped defaults",
  "tuning.skinshop.set": "a manual change",
  "tuning.skinshop.restore": "an earlier revision restored",
  "tuning.skinshop.reset": "the factory defaults restored",
};

// renderPage is the Skin Shop page: it edits the tuning.skinshop overlay in one
// document, prices every compiled row through the catalog read the shop itself
// uses, and writes the whole document at the revision it was read at.
export function renderPage(container, context) {
  container.replaceChildren();
  const heading = pageHeader(context.page.label);
  const help = document.createElement("p");
  help.className = "module-help";
  help.textContent = "Run the skin shop: choose which of the 262 skins are visible, set discounts, prices and currency overrides per row, and write the whole overlay at the revision this page was read at. Changes reach the next MID 2980 read and the next MID 2981 purchase.";
  const status = document.createElement("p");
  status.className = "status";
  status.id = "skinshop-status";
  status.setAttribute("role", "status");

  const statusCard = document.createElement("div");
  statusCard.className = "card card-body mb-3";
  const statusTitle = document.createElement("h2");
  statusTitle.className = "card-title";
  statusTitle.textContent = "Overlay in force";
  const statusLine = document.createElement("p");
  statusLine.className = "mb-1";
  statusLine.id = "skinshop-overlay";
  const windowLine = document.createElement("p");
  windowLine.className = "module-help mb-0";
  windowLine.id = "skinshop-window";
  windowLine.hidden = true;
  statusCard.append(statusTitle, statusLine, windowLine);

  const formCard = document.createElement("div");
  formCard.className = "card card-body mb-3";
  const formTitle = document.createElement("h2");
  formTitle.className = "card-title";
  formTitle.textContent = "Shop rules";
  const formRow = document.createElement("div");
  formRow.className = "row g-2 align-items-end";
  const modeLabel = document.createElement("label");
  modeLabel.className = "form-label";
  modeLabel.htmlFor = "skinshop-mode";
  modeLabel.textContent = "Mode";
  const modeSelect = document.createElement("select");
  modeSelect.className = "form-select";
  modeSelect.id = "skinshop-mode";
  for (const mode of modes) {
    const option = document.createElement("option");
    option.value = mode;
    option.textContent = modeWords[mode];
    modeSelect.append(option);
  }
  const discountLabel = document.createElement("label");
  discountLabel.className = "form-label";
  discountLabel.htmlFor = "skinshop-global-discount";
  discountLabel.textContent = "Global discount (0-90%)";
  const discountInput = document.createElement("input");
  discountInput.type = "number";
  discountInput.className = "form-control";
  discountInput.id = "skinshop-global-discount";
  discountInput.min = "0";
  discountInput.max = String(maximumDiscount);
  discountInput.step = "1";
  const modeCell = document.createElement("div");
  modeCell.className = "col-md-6";
  modeCell.append(modeLabel, modeSelect);
  const discountCell = document.createElement("div");
  discountCell.className = "col-md-6";
  discountCell.append(discountLabel, discountInput);

  const rotationGroup = document.createElement("fieldset");
  rotationGroup.className = "mt-3 mb-0";
  rotationGroup.id = "skinshop-rotation";
  const rotationLegend = document.createElement("legend");
  rotationLegend.className = "form-label";
  rotationLegend.textContent = "Rotation window";
  const rotationRow = document.createElement("div");
  rotationRow.className = "row g-2 align-items-end";
  const periodLabel = document.createElement("label");
  periodLabel.className = "form-label";
  periodLabel.htmlFor = "skinshop-rotation-period";
  periodLabel.textContent = "Period (hours)";
  const periodInput = document.createElement("input");
  periodInput.type = "number";
  periodInput.className = "form-control";
  periodInput.id = "skinshop-rotation-period";
  periodInput.min = "1";
  periodInput.max = String(maximumRotationHours);
  periodInput.step = "1";
  const seedLabel = document.createElement("label");
  seedLabel.className = "form-label";
  seedLabel.htmlFor = "skinshop-rotation-seed";
  seedLabel.textContent = "Seed";
  const seedInput = document.createElement("input");
  seedInput.type = "number";
  seedInput.className = "form-control";
  seedInput.id = "skinshop-rotation-seed";
  seedInput.min = "0";
  seedInput.step = "1";
  const countLabel = document.createElement("label");
  countLabel.className = "form-label";
  countLabel.htmlFor = "skinshop-rotation-count";
  countLabel.textContent = "Skins per window";
  const countInput = document.createElement("input");
  countInput.type = "number";
  countInput.className = "form-control";
  countInput.id = "skinshop-rotation-count";
  countInput.min = "1";
  countInput.max = String(maximumRotationCount);
  countInput.step = "1";
  for (const [label, input] of [[periodLabel, periodInput], [seedLabel, seedInput], [countLabel, countInput]]) {
    const cell = document.createElement("div");
    cell.className = "col-md-4";
    cell.append(label, input);
    rotationRow.append(cell);
  }
  rotationGroup.append(rotationLegend, rotationRow);
  formCard.append(formTitle, formRow, rotationGroup);
  formRow.append(modeCell, discountCell);

  const tableCard = document.createElement("div");
  tableCard.className = "card card-body mb-3";
  const tableTitle = document.createElement("h2");
  tableTitle.className = "card-title";
  tableTitle.textContent = "Catalogue";
  const filterRow = document.createElement("div");
  filterRow.className = "row g-2 align-items-end mb-2";
  const filterLabel = document.createElement("label");
  filterLabel.className = "form-label";
  filterLabel.htmlFor = "skinshop-filter";
  filterLabel.textContent = "Filter";
  const filterInput = document.createElement("input");
  filterInput.type = "search";
  filterInput.className = "form-control";
  filterInput.id = "skinshop-filter";
  filterInput.placeholder = "Row id, item id or name";
  filterInput.autocomplete = "off";
  const filterCell = document.createElement("div");
  filterCell.className = "col-md-5";
  filterCell.append(filterLabel, filterInput);
  const visibleLabel = document.createElement("label");
  visibleLabel.className = "form-check mb-2";
  const visibleBox = document.createElement("input");
  visibleBox.type = "checkbox";
  visibleBox.className = "form-check-input";
  visibleBox.id = "skinshop-only-visible";
  const visibleText = document.createElement("span");
  visibleText.className = "form-check-label";
  visibleText.textContent = "Only visible now";
  visibleLabel.append(visibleBox, visibleText);
  const overriddenLabel = document.createElement("label");
  overriddenLabel.className = "form-check mb-2";
  const overriddenBox = document.createElement("input");
  overriddenBox.type = "checkbox";
  overriddenBox.className = "form-check-input";
  overriddenBox.id = "skinshop-only-overridden";
  const overriddenText = document.createElement("span");
  overriddenText.className = "form-check-label";
  overriddenText.textContent = "Only overridden";
  overriddenLabel.append(overriddenBox, overriddenText);
  const togglesCell = document.createElement("div");
  togglesCell.className = "col-md-7 d-flex flex-wrap gap-3 align-items-end";
  togglesCell.append(visibleLabel, overriddenLabel);
  filterRow.append(filterCell, togglesCell);
  const responsive = document.createElement("div");
  responsive.className = "table-responsive";
  const table = document.createElement("table");
  table.className = "table table-sm";
  table.id = "skinshop-table";
  const tableHead = document.createElement("thead");
  const tableHeadRow = document.createElement("tr");
  for (const label of ["Row", "Item", "Stock", "Base price", "Effective now", "Visible now", "Pinned", "Disabled", "Discount %", "Price", "Currency"]) {
    const cell = document.createElement("th");
    cell.textContent = label;
    tableHeadRow.append(cell);
  }
  tableHead.append(tableHeadRow);
  const tableBody = document.createElement("tbody");
  tableBody.id = "skinshop-rows";
  table.append(tableHead, tableBody);
  responsive.append(table);
  const tableStatus = document.createElement("p");
  tableStatus.className = "module-help mb-0";
  tableStatus.id = "skinshop-table-status";
  const actions = document.createElement("div");
  actions.className = "action-row mt-2";
  const discardButton = document.createElement("button");
  discardButton.type = "button";
  discardButton.className = "btn btn-outline-secondary";
  discardButton.id = "skinshop-discard";
  discardButton.textContent = "Discard changes";
  const resetButton = document.createElement("button");
  resetButton.type = "button";
  resetButton.className = "btn btn-outline-danger";
  resetButton.id = "skinshop-reset";
  resetButton.textContent = "Reset to factory";
  const applyButton = document.createElement("button");
  applyButton.type = "button";
  applyButton.className = "btn btn-primary";
  applyButton.id = "skinshop-apply";
  applyButton.textContent = "Apply";
  actions.append(discardButton, resetButton, applyButton);
  tableCard.append(tableTitle, filterRow, responsive, tableStatus, actions);

  const revisionsCard = document.createElement("div");
  revisionsCard.className = "card card-body mb-3";
  const revisionsTitle = document.createElement("h2");
  revisionsTitle.className = "card-title";
  revisionsTitle.textContent = "Revision history";
  const revisionsNote = document.createElement("p");
  revisionsNote.className = "module-help";
  revisionsNote.textContent = "Restoring writes a past revision as the next revision; the history is append-only.";
  const revisionsTable = document.createElement("table");
  revisionsTable.className = "table table-sm";
  revisionsTable.id = "skinshop-revisions";
  const revisionsHead = document.createElement("thead");
  const revisionsHeadRow = document.createElement("tr");
  for (const label of ["Revision", "Command", "Applied", "Restored from", ""]) {
    const cell = document.createElement("th");
    cell.textContent = label;
    revisionsHeadRow.append(cell);
  }
  revisionsHead.append(revisionsHeadRow);
  const revisionsBody = document.createElement("tbody");
  revisionsBody.id = "skinshop-revision-rows";
  revisionsTable.append(revisionsHead, revisionsBody);
  const revisionsStatus = document.createElement("p");
  revisionsStatus.className = "status";
  revisionsStatus.id = "skinshop-revisions-status";
  revisionsStatus.setAttribute("role", "status");
  revisionsCard.append(revisionsTitle, revisionsNote, revisionsTable, revisionsStatus);

  container.append(heading, help, status, statusCard, formCard, tableCard, revisionsCard);

  const state = { current: null, catalogue: null, revisions: [], itemNames: new Map(), overlay: null };
  const rowControls = new Map();
  const nameCells = new Map();

  filterInput.addEventListener("input", renderRows);
  visibleBox.addEventListener("change", renderRows);
  overriddenBox.addEventListener("change", renderRows);
  modeSelect.addEventListener("change", () => {
    if (state.overlay === null) {
      return;
    }
    state.overlay.mode = modeSelect.value;
    showRotation();
  });
  discountInput.addEventListener("change", () => {
    if (state.overlay === null) {
      return;
    }
    const value = wholeNumber(discountInput.value);
    if (value === null || value < 0 || value > maximumDiscount) {
      setStatus(status, "The global discount must be a whole number from 0 to 90.", "error");
      return;
    }
    state.overlay.global_discount = value;
  });
  for (const [input, field] of [[periodInput, "period_hours"], [seedInput, "seed"], [countInput, "count"]]) {
    input.addEventListener("change", () => {
      if (state.overlay === null) {
        return;
      }
      const value = wholeNumber(input.value);
      if (value === null || value < 0) {
        setStatus(status, "The rotation fields are whole numbers; the period and count must be at least 1 in automatic rotation.", "error");
        return;
      }
      state.overlay.rotation[field] = value;
    });
  }
  applyButton.addEventListener("click", () => {
    void applyChanges();
  });
  discardButton.addEventListener("click", () => {
    void load();
  });
  resetButton.addEventListener("click", () => {
    void resetToFactory();
  });

  function showRotation() {
    const automatic = state.overlay !== null && state.overlay.mode === "auto_rotate";
    rotationGroup.hidden = !automatic;
  }

  function fillStatus() {
    const mode = state.overlay.mode;
    statusLine.textContent = "Revision " + state.current.revision + " · " + (modeWords[mode] || mode) +
      " · written by " + (revisionActionWords[state.current.source] || state.current.source || "unknown") + " · applied ";
    statusLine.append(formatTime(state.current.applied_at));
    const start = state.catalogue.window_start;
    const end = state.catalogue.window_end;
    if (mode === "auto_rotate" && Number.isInteger(start) && start > 0) {
      windowLine.textContent = "Rotation window " + unixTimeText(start) + " to " + unixTimeText(end) + ".";
      windowLine.hidden = false;
      return;
    }
    windowLine.hidden = true;
    windowLine.textContent = "";
  }

  function fillForm() {
    modeSelect.value = state.overlay.mode;
    discountInput.value = String(state.overlay.global_discount);
    periodInput.value = String(state.overlay.rotation.period_hours);
    seedInput.value = String(state.overlay.rotation.seed);
    countInput.value = String(state.overlay.rotation.count);
    showRotation();
  }

  async function load() {
    setStatus(status, "Loading the overlay and catalogue…", "");
    const [currentReply, catalogueReply] = await Promise.all([request(currentRead), request(catalogueRead)]);
    if (currentReply.unauthorized || catalogueReply.unauthorized) {
      return;
    }
    if (!currentReply.ok) {
      setStatus(status, describeReply(currentReply), "error");
      return;
    }
    if (!catalogueReply.ok) {
      setStatus(status, describeReply(catalogueReply), "error");
      return;
    }
    const current = currentReply.body && typeof currentReply.body === "object" ? currentReply.body : null;
    const catalogue = catalogueReply.body && typeof catalogueReply.body === "object" ? catalogueReply.body : null;
    if (current === null || current.document === null || typeof current.document !== "object") {
      setStatus(status, "The skin shop overlay answer is incomplete.", "error");
      return;
    }
    if (catalogue === null || !Array.isArray(catalogue.rows) || catalogue.rows.length === 0) {
      setStatus(status, "The skin shop catalogue answer is incomplete.", "error");
      return;
    }
    state.current = current;
    state.catalogue = catalogue;
    state.overlay = normalizeOverlay(current.document);
    fillStatus();
    fillForm();
    renderRows();
    await loadRevisions();
    setStatus(status, "Loaded " + catalogue.rows.length + " catalogue rows.", "");
    void loadItemNames(catalogue.rows.map((row) => row.item_id));
  }

  async function loadRevisions() {
    const reply = await request(revisionsRead + "?limit=" + revisionLimit);
    if (reply.unauthorized) {
      return;
    }
    if (!reply.ok) {
      setStatus(revisionsStatus, describeReply(reply), "error");
      return;
    }
    const body = reply.body && typeof reply.body === "object" ? reply.body : {};
    state.revisions = Array.isArray(body.revisions) ? body.revisions : [];
    revisionsBody.replaceChildren();
    for (const revision of state.revisions) {
      const line = document.createElement("tr");
      const number = document.createElement("td");
      number.textContent = String(revision.revision);
      const command = document.createElement("td");
      command.textContent = revisionActionWords[revision.command] || revision.command;
      command.title = revision.command;
      const applied = document.createElement("td");
      applied.append(formatTime(revision.applied_at));
      const restored = document.createElement("td");
      restored.textContent = revision.restored_from ? "revision " + revision.restored_from : "";
      line.append(number, command, applied, restored);
      const action = document.createElement("td");
      const restore = document.createElement("button");
      restore.type = "button";
      restore.className = "btn btn-outline-secondary btn-sm";
      restore.textContent = "Restore";
      restore.disabled = state.current !== null && revision.revision === state.current.revision;
      restore.dataset.revision = revision.revision;
      restore.addEventListener("click", () => {
        void restoreRevision(revision.revision);
      });
      action.append(restore);
      line.append(action);
      revisionsBody.append(line);
    }
    revisionsStatus.textContent = state.revisions.length === 0 ? "No skin shop revision history yet." : "";
  }

  // loadItemNames resolves item ids through the same catalogue read the
  // resource picker uses; a row without a match keeps its id as the name.
  async function loadItemNames(itemIDs) {
    const unresolved = itemIDs.filter((itemID) => !state.itemNames.has(itemID));
    for (let start = 0; start < unresolved.length; start += itemNameBatch) {
      const batch = unresolved.slice(start, start + itemNameBatch);
      const replies = await Promise.all(batch.map((itemID) => request(itemSearchRead + "?limit=5&query=" + encodeURIComponent(String(itemID)))));
      for (let index = 0; index < batch.length; index += 1) {
        const reply = replies[index];
        if (reply.unauthorized || !reply.ok) {
          continue;
        }
        const body = reply.body && typeof reply.body === "object" ? reply.body : {};
        const entries = Array.isArray(body.entries) ? body.entries : [];
        const entry = entries.find((candidate) => candidate.item_id === batch[index]);
        if (entry === undefined || typeof entry.name !== "string" || entry.name === "") {
          continue;
        }
        state.itemNames.set(batch[index], entry.name);
        const cell = nameCells.get(batch[index]);
        if (cell !== undefined) {
          cell.textContent = entry.name;
        }
      }
    }
  }

  function renderRows() {
    if (state.catalogue === null || state.overlay === null) {
      return;
    }
    rowControls.clear();
    nameCells.clear();
    tableBody.replaceChildren();
    const filter = filterInput.value.trim().toLowerCase();
    const onlyVisible = visibleBox.checked;
    const onlyOverridden = overriddenBox.checked;
    let shown = 0;
    for (const row of state.catalogue.rows) {
      if (onlyVisible && !row.visible_now) {
        continue;
      }
      if (onlyOverridden && !rowIsOverridden(row.id)) {
        continue;
      }
      if (filter !== "") {
        const name = state.itemNames.get(row.item_id) || "";
        const haystack = "row " + row.id + " item " + row.item_id + " " + name.toLowerCase();
        if (!haystack.includes(filter)) {
          continue;
        }
      }
      tableBody.append(renderRow(row));
      shown += 1;
    }
    tableStatus.textContent = shown + " of " + state.catalogue.rows.length + " rows shown.";
  }

  function renderRow(row) {
    const line = document.createElement("tr");
    line.id = "skinshop-row-" + row.id;
    const identifier = document.createElement("td");
    identifier.textContent = String(row.id);
    const name = document.createElement("td");
    name.textContent = state.itemNames.get(row.item_id) || String(row.item_id);
    name.title = "item " + row.item_id;
    nameCells.set(row.item_id, name);
    const stock = document.createElement("td");
    stock.textContent = row.stock ? "stock" : "added";
    const base = document.createElement("td");
    base.textContent = basePriceText(row);
    const effective = document.createElement("td");
    effective.textContent = effectivePriceText(row.effective);
    const visible = document.createElement("td");
    visible.textContent = row.visible_now ? "yes" : "no";

    const pinned = document.createElement("td");
    const pinnedBox = document.createElement("input");
    pinnedBox.type = "checkbox";
    pinnedBox.className = "form-check-input";
    pinnedBox.id = "skinshop-pinned-" + row.id;
    pinnedBox.checked = state.overlay.pinned.includes(row.id);
    pinned.append(pinnedBox);

    const disabled = document.createElement("td");
    const disabledBox = document.createElement("input");
    disabledBox.type = "checkbox";
    disabledBox.className = "form-check-input";
    disabledBox.id = "skinshop-disabled-" + row.id;
    disabledBox.checked = state.overlay.disabled.includes(row.id);
    disabled.append(disabledBox);

    const discount = document.createElement("td");
    const discountBox = document.createElement("input");
    discountBox.type = "number";
    discountBox.className = "form-control form-control-sm";
    discountBox.id = "skinshop-discount-" + row.id;
    discountBox.min = "0";
    discountBox.max = String(maximumDiscount);
    discountBox.step = "1";
    discountBox.placeholder = "global";
    discountBox.value = mapValue(state.overlay.discount, row.id);
    discount.append(discountBox);

    const price = document.createElement("td");
    const priceBox = document.createElement("input");
    priceBox.type = "number";
    priceBox.className = "form-control form-control-sm";
    priceBox.id = "skinshop-price-" + row.id;
    priceBox.min = "1";
    priceBox.step = "1";
    priceBox.placeholder = "base";
    priceBox.value = mapValue(state.overlay.price, row.id);
    price.append(priceBox);

    const currency = document.createElement("td");
    const currencySelect = document.createElement("select");
    currencySelect.className = "form-select form-select-sm";
    currencySelect.id = "skinshop-currency-" + row.id;
    const rowDefault = document.createElement("option");
    rowDefault.value = "";
    const primary = primaryCurrency(row);
    rowDefault.textContent = "row default (" + (currencyWords[primary] || primary) + ")";
    currencySelect.append(rowDefault);
    for (const choice of currencyChoices) {
      const option = document.createElement("option");
      option.value = String(choice);
      option.textContent = currencyWords[choice] || String(choice);
      currencySelect.append(option);
    }
    for (const choice of stockOnlyCurrencies) {
      const option = document.createElement("option");
      option.value = String(choice);
      option.textContent = (currencyWords[choice] || String(choice)) + " (stock only)";
      option.disabled = true;
      currencySelect.append(option);
    }
    currencySelect.title = "The stock client switches a row only between crystal and skin coin; old skin ticket and skin fragment stay stock-priced.";
    currencySelect.value = mapValue(state.overlay.currency, row.id);
    const hint = document.createElement("span");
    hint.className = "hint";
    currency.append(currencySelect, hint);

    pinnedBox.addEventListener("change", () => {
      setMembership(state.overlay.pinned, row.id, pinnedBox.checked);
      if (pinnedBox.checked) {
        setMembership(state.overlay.disabled, row.id, false);
        disabledBox.checked = false;
      }
      if (overriddenBox.checked) {
        renderRows();
      }
    });
    disabledBox.addEventListener("change", () => {
      setMembership(state.overlay.disabled, row.id, disabledBox.checked);
      if (disabledBox.checked) {
        setMembership(state.overlay.pinned, row.id, false);
        pinnedBox.checked = false;
      }
      if (overriddenBox.checked) {
        renderRows();
      }
    });
    discountBox.addEventListener("change", () => {
      const message = setRowNumber("discount", row.id, discountBox.value, 0, maximumDiscount);
      hint.textContent = "";
      discountBox.classList.toggle("is-invalid", message !== "");
      if (message !== "") {
        hint.textContent = message;
      }
      if (overriddenBox.checked) {
        renderRows();
      }
    });
    priceBox.addEventListener("change", () => {
      const message = setRowNumber("price", row.id, priceBox.value, 1, Number.MAX_SAFE_INTEGER);
      hint.textContent = "";
      priceBox.classList.toggle("is-invalid", message !== "");
      if (message !== "") {
        hint.textContent = message;
      }
      if (overriddenBox.checked) {
        renderRows();
      }
    });
    currencySelect.addEventListener("change", () => {
      const key = String(row.id);
      if (currencySelect.value === "") {
        delete state.overlay.currency[key];
      } else {
        state.overlay.currency[key] = Number(currencySelect.value);
      }
      if (overriddenBox.checked) {
        renderRows();
      }
    });

    line.append(identifier, name, stock, base, effective, visible, pinned, disabled, discount, price, currency);
    rowControls.set(row.id, { pinned: pinnedBox, disabled: disabledBox, discount: discountBox, price: priceBox, currency: currencySelect, hint });
    return line;
  }

  function rowIsOverridden(rowID) {
    if (state.overlay.pinned.includes(rowID) || state.overlay.disabled.includes(rowID)) {
      return true;
    }
    const key = String(rowID);
    return hasKey(state.overlay.discount, key) || hasKey(state.overlay.price, key) || hasKey(state.overlay.currency, key);
  }

  function setRowNumber(field, rowID, raw, minimum, maximum) {
    const key = String(rowID);
    if (raw.trim() === "") {
      delete state.overlay[field][key];
      return "";
    }
    const value = wholeNumber(raw);
    if (value === null || value < minimum || value > maximum) {
      return field === "discount" ? "Discount is 0 to 90." : "Price must be a positive whole number.";
    }
    state.overlay[field][key] = value;
    return "";
  }

  // buildDocument reads every visible control, so a click on Apply also picks
  // up a value the operator typed without leaving the field.
  function buildDocument() {
    const overlay = JSON.parse(JSON.stringify(state.overlay));
    overlay.mode = modeSelect.value;
    if (!modes.includes(overlay.mode)) {
      return { error: "Choose a mode." };
    }
    const globalDiscount = wholeNumber(discountInput.value);
    if (globalDiscount === null || globalDiscount < 0 || globalDiscount > maximumDiscount) {
      return { error: "The global discount must be a whole number from 0 to 90." };
    }
    overlay.global_discount = globalDiscount;
    const rotation = {
      period_hours: wholeNumber(periodInput.value),
      seed: wholeNumber(seedInput.value),
      count: wholeNumber(countInput.value),
    };
    if (rotation.seed === null || rotation.seed < 0) {
      return { error: "The rotation seed must be zero or a positive whole number." };
    }
    if (overlay.mode === "auto_rotate") {
      if (rotation.period_hours === null || rotation.period_hours < 1 || rotation.period_hours > maximumRotationHours) {
        return { error: "The rotation period must be 1 to " + maximumRotationHours + " hours." };
      }
      if (rotation.count === null || rotation.count < 1 || rotation.count > maximumRotationCount) {
        return { error: "Automatic rotation must show 1 to " + maximumRotationCount + " skins per window." };
      }
    } else {
      rotation.period_hours = rotation.period_hours === null ? 0 : rotation.period_hours;
      rotation.count = rotation.count === null ? 0 : rotation.count;
      if (rotation.period_hours < 0 || rotation.period_hours > maximumRotationHours) {
        return { error: "The rotation period must be 0 to " + maximumRotationHours + " hours." };
      }
      if (rotation.count < 0 || rotation.count > maximumRotationCount) {
        return { error: "The rotation count must be 0 to " + maximumRotationCount + "." };
      }
    }
    overlay.rotation = rotation;

    const pinned = new Set(overlay.pinned);
    const disabled = new Set(overlay.disabled);
    overlay.discount = Object.assign({}, overlay.discount);
    overlay.price = Object.assign({}, overlay.price);
    overlay.currency = Object.assign({}, overlay.currency);
    for (const row of state.catalogue.rows) {
      const controls = rowControls.get(row.id);
      if (controls === undefined) {
        continue;
      }
      if (controls.pinned.checked) {
        pinned.add(row.id);
      } else {
        pinned.delete(row.id);
      }
      if (controls.disabled.checked) {
        disabled.add(row.id);
      } else {
        disabled.delete(row.id);
      }
      const key = String(row.id);
      if (controls.discount.value.trim() === "") {
        delete overlay.discount[key];
      } else {
        const value = wholeNumber(controls.discount.value);
        if (value === null || value < 0 || value > maximumDiscount) {
          return { error: "Row " + row.id + ": the discount must be a whole number from 0 to 90." };
        }
        overlay.discount[key] = value;
      }
      if (controls.price.value.trim() === "") {
        delete overlay.price[key];
      } else {
        const value = wholeNumber(controls.price.value);
        if (value === null || value <= 0) {
          return { error: "Row " + row.id + ": the price must be a positive whole number." };
        }
        overlay.price[key] = value;
      }
      if (controls.currency.value === "") {
        delete overlay.currency[key];
      } else {
        const value = Number(controls.currency.value);
        if (!currencyChoices.includes(value)) {
          return { error: "Row " + row.id + ": choose crystal or skin coin." };
        }
        overlay.currency[key] = value;
        if (!hasKey(overlay.price, key) && rowBasePrice(row, value) <= 0) {
          return { error: "Row " + row.id + ": " + currencyWords[value] + " needs a price override on this row." };
        }
      }
    }
    for (const rowID of pinned) {
      if (disabled.has(rowID)) {
        return { error: "Row " + rowID + " cannot be both pinned and disabled." };
      }
    }
    overlay.pinned = Array.from(pinned).sort((left, right) => left - right);
    overlay.disabled = Array.from(disabled).sort((left, right) => left - right);
    return { overlay };
  }

  async function applyChanges() {
    if (state.current === null || state.catalogue === null) {
      return;
    }
    const built = buildDocument();
    if (built.error !== undefined) {
      setStatus(status, built.error, "error");
      return;
    }
    const overlay = built.overlay;
    const confirmation = await confirmAction({
      title: "Apply skin shop overlay",
      summary: "Write " + (modeWords[overlay.mode] || overlay.mode) + " with a global discount of " + overlay.global_discount +
        "%, " + overlay.pinned.length + " pinned, " + overlay.disabled.length + " disabled and " +
        (Object.keys(overlay.discount).length + Object.keys(overlay.price).length + Object.keys(overlay.currency).length) +
        " row override(s). This affects every player's next shop read.",
      confirmLabel: "Apply",
    });
    if (confirmation === null) {
      return;
    }
    applyButton.disabled = true;
    const reply = await request(setCommand, commandBody(overlay, confirmation, state.current.revision));
    applyButton.disabled = false;
    await settle(reply, "Applied: the overlay was written at the revision this page was read at.");
  }

  async function restoreRevision(revision) {
    if (state.current === null) {
      return;
    }
    const confirmation = await confirmAction({
      title: "Restore skin shop revision " + revision,
      summary: "Write revision " + revision + " as the next revision. The history keeps both rows.",
      confirmLabel: "Restore",
    });
    if (confirmation === null) {
      return;
    }
    const reply = await request(restoreCommand, commandBody({ revision }, confirmation, state.current.revision));
    await settle(reply, "Restored revision " + revision + " as the next revision.");
  }

  async function resetToFactory() {
    if (state.current === null) {
      return;
    }
    const confirmation = await confirmAction({
      title: "Reset the skin shop to factory",
      summary: "Write the factory document: the 32 stock rows, no pinned or disabled rows and no discounts, prices or currency overrides.",
      confirmLabel: "Reset to factory",
    });
    if (confirmation === null) {
      return;
    }
    resetButton.disabled = true;
    const reply = await request(resetCommand, commandBody({}, confirmation, state.current.revision));
    resetButton.disabled = false;
    await settle(reply, "Reset to the factory document.");
  }

  // settle reports one command's answer and reloads on every path, so a stale
  // revision or any other refusal never leaves the operator with a stale table.
  async function settle(reply, success) {
    if (reply.unauthorized) {
      return;
    }
    const stale = refusalCode(reply) === staleRevisionCode;
    const refusal = describeReply(reply);
    await load();
    if (reply.ok) {
      setStatus(status, success, "success");
      return;
    }
    if (stale) {
      setStatus(status, "Not applied: the skin shop overlay changed since this page was read. The table was reloaded; make the change again.", "error");
      return;
    }
    setStatus(status, refusal, "error");
  }

  void load();
}

function commandBody(payload, confirmation, revision) {
  return {
    method: "POST",
    body: {
      reason: confirmation.reason,
      semantic_key: confirmation.semantic_key,
      expected_revision: revision,
      payload: payload,
    },
  };
}

function refusalCode(reply) {
  const body = reply.body && typeof reply.body === "object" ? reply.body : {};
  const result = body.result && typeof body.result === "object" ? body.result : body;
  return typeof result.error_code === "string" ? result.error_code : "";
}

function normalizeOverlay(source) {
  const overlay = source && typeof source === "object" ? JSON.parse(JSON.stringify(source)) : {};
  overlay.mode = modes.includes(overlay.mode) ? overlay.mode : "stock_only";
  overlay.pinned = Array.isArray(overlay.pinned) ? overlay.pinned.map(Number) : [];
  overlay.disabled = Array.isArray(overlay.disabled) ? overlay.disabled.map(Number) : [];
  overlay.global_discount = Number.isInteger(overlay.global_discount) ? overlay.global_discount : 0;
  overlay.discount = plainMap(overlay.discount);
  overlay.price = plainMap(overlay.price);
  overlay.currency = plainMap(overlay.currency);
  const rotation = overlay.rotation && typeof overlay.rotation === "object" ? overlay.rotation : {};
  overlay.rotation = {
    period_hours: Number.isInteger(rotation.period_hours) ? rotation.period_hours : 24,
    seed: Number.isInteger(rotation.seed) ? rotation.seed : 0,
    count: Number.isInteger(rotation.count) ? rotation.count : 0,
  };
  return overlay;
}

function plainMap(value) {
  const out = {};
  if (value === null || typeof value !== "object") {
    return out;
  }
  for (const [key, entry] of Object.entries(value)) {
    if (Number.isInteger(entry)) {
      out[key] = entry;
    }
  }
  return out;
}

function mapValue(map, rowID) {
  const value = map[String(rowID)];
  return Number.isInteger(value) ? String(value) : "";
}

function hasKey(map, key) {
  return Object.prototype.hasOwnProperty.call(map, key);
}

function setMembership(list, rowID, present) {
  const index = list.indexOf(rowID);
  if (present && index < 0) {
    list.push(rowID);
  }
  if (!present && index >= 0) {
    list.splice(index, 1);
  }
}

function wholeNumber(raw) {
  const text = String(raw).trim();
  if (text === "" || !/^[0-9]+$/.test(text)) {
    return null;
  }
  const value = Number(text);
  return Number.isSafeInteger(value) ? value : null;
}

function primaryCurrency(row) {
  if (row.base.crystal > 0) {
    return 2;
  }
  if (row.base.fragment > 0) {
    return 10;
  }
  return 3;
}

function rowBasePrice(row, currency) {
  if (currency === 2) {
    return row.base.crystal;
  }
  if (currency === 3) {
    return row.base.coin;
  }
  if (currency === 10) {
    return row.base.fragment;
  }
  return 0;
}

function basePriceText(row) {
  const parts = [];
  if (row.base.crystal > 0) {
    parts.push(row.base.crystal + " " + currencyWords[2]);
  }
  if (row.base.fragment > 0) {
    parts.push(row.base.fragment + " " + currencyWords[10]);
  }
  if (row.base.coin > 0) {
    parts.push(row.base.coin + " " + currencyWords[3]);
  }
  return parts.length === 0 ? "none" : parts.join(" / ");
}

function effectivePriceText(effective) {
  if (effective === null || typeof effective !== "object" || !Number.isInteger(effective.price) || effective.price <= 0) {
    return "not purchasable";
  }
  const word = currencyWords[effective.currency] || "currency " + effective.currency;
  const discount = Number.isInteger(effective.discount) && effective.discount > 0 ? " · " + effective.discount + "% off" : "";
  return effective.price + " " + word + discount;
}

function unixTimeText(seconds) {
  return Number.isInteger(seconds) && seconds > 0 ? formatTimeText(new Date(seconds * 1000).toISOString()) : "unknown";
}
