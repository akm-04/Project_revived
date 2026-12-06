"use strict";

import { actionButton, createModal, errorParagraph } from "./modal.js";
import { pictureElement } from "../pictures.js";

const searchDebounceMilliseconds = 250;
const badgeTones = {
  green: "bg-green-lt",
  yellow: "bg-yellow-lt",
  red: "bg-red-lt",
  blue: "bg-blue-lt",
  grey: "bg-secondary-lt",
};

let listSequence = 0;

// openListPopup puts one expandable list in a wide modal and resolves when the
// popup closes. Its actions stay in the modal footer, so they remain visible
// while the list scrolls.
export function openListPopup(options) {
  const settings = options || {};
  return new Promise((resolve) => {
    let mounted = null;
    const dialog = createModal({
      title: settings.title || "Items",
      modalId: settings.modalId,
      wide: true,
      onClose: () => {
        if (mounted !== null) {
          mounted.destroy();
        }
        resolve(null);
      },
    });
    mounted = mountExpandableList(dialog.body, Object.assign({}, settings, { popup: true }));
    if (typeof settings.onMounted === "function") {
      settings.onMounted(mounted, dialog);
    }
    const close = actionButton(settings.closeLabel || "Close", false, "list-popup-close");
    close.addEventListener("click", () => dialog.close());
    dialog.footer.append(close, mounted.actionBar);
  });
}

// mountExpandableList renders the shared list (C1): exclusive <details> rows,
// lazy detail, one search/filter row, paging through Load more, and an action
// bar whose selection mode follows the chosen action.
export function mountExpandableList(container, options) {
  const settings = options || {};
  const listIdentifier = "expandable-" + (++listSequence);

  const root = document.createElement("div");
  root.className = "expandable-list" + (settings.popup === true ? " expandable-list-popup" : "");
  root.dataset.listId = listIdentifier;
  const filters = document.createElement("div");
  filters.className = "expandable-filters";
  const failure = errorParagraph();
  const status = document.createElement("p");
  status.className = "status expandable-status";
  status.setAttribute("role", "status");
  const rowsBox = document.createElement("div");
  rowsBox.className = "expandable-rows";
  const empty = document.createElement("p");
  empty.className = "expandable-empty";
  empty.hidden = true;
  const loadMore = actionButton("Load more", false, listIdentifier + "-load-more");
  loadMore.hidden = true;

  const filterControls = [];
  const actionButtons = [];
  const switchButtons = [];
  const actionBar = buildActionBar();
  const switchGroup = actionBar.querySelector(".segmented");
  const switchable = switchGroup !== null;
  const searchInput = buildFilters();

  let activeAction = (settings.actions || [])[0] || null;
  let busy = false;
  let destroyed = false;
  let searchTimer = null;
  let requestTicket = 0;
  let nextAfter = "";
  let rows = [];
  let rowViews = [];
  const selectedIndexes = new Set();

  root.append(filters, status, rowsBox, empty, loadMore, actionBar, failure);
  container.append(root);

  collectActionButtons();
  applySelectionMode();
  syncActions();
  void load(true);

  function buildFilters() {
    let input = null;
    if (settings.search !== false) {
      const column = document.createElement("div");
      column.className = "expandable-filter";
      const label = document.createElement("label");
      label.className = "form-label";
      label.htmlFor = listIdentifier + "-search";
      label.textContent = "Search";
      input = document.createElement("input");
      input.type = "search";
      input.className = "form-control";
      input.id = listIdentifier + "-search";
      input.placeholder = typeof settings.search === "string" ? settings.search : "Search";
      input.autocomplete = "off";
      input.addEventListener("input", scheduleSearch);
      input.addEventListener("keydown", (event) => {
        if (event.key === "Enter") {
          event.preventDefault();
          cancelPendingSearch();
          void load(true);
        }
      });
      column.append(label, input);
      filters.append(column);
    }
    for (const filter of settings.filters || []) {
      const column = document.createElement("div");
      column.className = "expandable-filter";
      const identifier = listIdentifier + "-" + filter.id;
      const label = document.createElement("label");
      label.className = "form-label";
      label.htmlFor = identifier;
      label.textContent = filter.label;
      const control = filter.type === "text" || filter.type === "number"
        ? numberOrTextInput(filter, identifier)
        : filterSelect(filter, identifier);
      filterControls.push(control);
      column.append(label, control);
      filters.append(column);
    }
    if (filters.childElementCount === 0) {
      filters.hidden = true;
    }
    return input;
  }

  function filterSelect(filter, identifier) {
    const select = document.createElement("select");
    select.className = "form-select";
    select.id = identifier;
    select.dataset.filterId = filter.id;
    for (const choice of filter.options || []) {
      const option = document.createElement("option");
      option.value = choice.value;
      option.textContent = choice.text;
      select.append(option);
    }
    select.addEventListener("change", () => {
      cancelPendingSearch();
      void load(true);
    });
    return select;
  }

  // A text or number filter lets a page filter by an id the server expects as
  // a query value instead of a fixed list (GM server and player filters).
  function numberOrTextInput(filter, identifier) {
    const input = document.createElement("input");
    input.type = filter.type;
    input.className = "form-control";
    input.id = identifier;
    input.dataset.filterId = filter.id;
    input.placeholder = typeof filter.placeholder === "string" ? filter.placeholder : "";
    input.autocomplete = "off";
    input.addEventListener("input", scheduleSearch);
    input.addEventListener("keydown", (event) => {
      if (event.key === "Enter") {
        event.preventDefault();
        cancelPendingSearch();
        void load(true);
      }
    });
    return input;
  }

  function scheduleSearch() {
    cancelPendingSearch();
    searchTimer = setTimeout(() => {
      searchTimer = null;
      void load(true);
    }, searchDebounceMilliseconds);
  }

  function cancelPendingSearch() {
    if (searchTimer !== null) {
      clearTimeout(searchTimer);
      searchTimer = null;
    }
  }

  function buildActionBar() {
    const bar = document.createElement("div");
    bar.className = "expandable-actions";
    const actions = settings.actions || [];
    if (actions.length === 0) {
      return bar;
    }
    const modes = new Set(actions.map((action) => action.selection || "none"));
    if (modes.size > 1) {
      const group = document.createElement("div");
      group.className = "segmented";
      group.setAttribute("role", "group");
      group.setAttribute("aria-label", "Action");
      for (const action of actions) {
        const button = document.createElement("button");
        button.type = "button";
        button.className = "segmented-choice";
        button.textContent = action.label;
        button.addEventListener("click", () => chooseAction(action));
        switchButtons.push({ action, button });
        group.append(button);
      }
      bar.append(group);
    }
    return bar;
  }

  function collectActionButtons() {
    const actions = settings.actions || [];
    for (const action of actions) {
      const button = actionButton(action.label, action.tone === "primary");
      if (action.tone === "danger") {
        button.classList.remove("btn-outline-secondary");
        button.classList.add("btn-outline-danger");
      }
      button.addEventListener("click", () => void runAction(action));
      actionButtons.push({ action, button });
      actionBar.append(button);
    }
  }

  function chooseAction(action) {
    activeAction = action;
    selectedIndexes.clear();
    applySelectionMode();
    syncActions();
  }

  function currentSelectionMode() {
    if (activeAction !== null) {
      return activeAction.selection || "none";
    }
    return settings.selection || "none";
  }

  function applySelectionMode() {
    const mode = currentSelectionMode();
    for (const view of rowViews) {
      view.controlHost.replaceChildren();
      if (mode === "none") {
        continue;
      }
      const control = document.createElement("input");
      control.type = mode === "single" ? "radio" : "checkbox";
      control.className = "form-check-input";
      if (mode === "single") {
        control.name = listIdentifier + "-selected";
      }
      control.id = listIdentifier + "-row-" + view.index;
      control.setAttribute("aria-label", "Select " + view.summary.title);
      control.disabled = !selectable(view.row);
      control.checked = selectedIndexes.has(view.index);
      control.addEventListener("click", (event) => event.stopPropagation());
      control.addEventListener("change", () => toggleSelection(view.index, control.checked, mode));
      view.controlHost.append(control);
    }
  }

  function selectable(row) {
    if (activeAction !== null && typeof activeAction.selectable === "function") {
      return activeAction.selectable(row) === true;
    }
    return true;
  }

  function toggleSelection(index, checked, mode) {
    if (mode === "single") {
      selectedIndexes.clear();
      if (checked) {
        selectedIndexes.add(index);
      }
      for (const view of rowViews) {
        const control = view.controlHost.querySelector("input");
        if (control !== null) {
          control.checked = selectedIndexes.has(view.index);
        }
      }
    } else if (checked) {
      selectedIndexes.add(index);
    } else {
      selectedIndexes.delete(index);
    }
    syncActions();
  }

  function selectionFits(action) {
    const mode = action.selection || "none";
    if (mode === "none") {
      return true;
    }
    if (mode === "single") {
      return selectedIndexes.size === 1;
    }
    return selectedIndexes.size > 0;
  }

  function syncActions() {
    for (const entry of actionButtons) {
      entry.button.hidden = switchable && entry.action !== activeAction;
      entry.button.disabled = busy || !selectionFits(entry.action);
    }
    for (const entry of switchButtons) {
      entry.button.classList.toggle("active", entry.action === activeAction);
      entry.button.setAttribute("aria-pressed", entry.action === activeAction ? "true" : "false");
      entry.button.disabled = busy;
    }
  }

  function selectedRows() {
    const picked = [];
    for (const index of selectedIndexes) {
      if (index < rows.length) {
        picked.push(rows[index]);
      }
    }
    return picked;
  }

  async function runAction(action) {
    if (busy || !selectionFits(action)) {
      return;
    }
    busy = true;
    failure.textContent = "";
    status.textContent = "Working…";
    syncActions();
    try {
      await action.run(selectedRows());
      status.textContent = "";
      await load(true);
    } catch (error) {
      failure.textContent = error && error.message ? error.message : "The action failed.";
      status.textContent = "";
    } finally {
      busy = false;
      syncActions();
    }
  }

  async function load(reset) {
    const ticket = ++requestTicket;
    if (reset) {
      nextAfter = "";
      rows = [];
      rowViews = [];
      selectedIndexes.clear();
      rowsBox.replaceChildren();
      empty.hidden = true;
      loadMore.hidden = true;
    }
    failure.textContent = "";
    status.textContent = reset ? "Loading…" : "Loading more…";
    let answer;
    try {
      answer = await settings.load({
        search: searchInput === null ? "" : searchInput.value.trim(),
        filters: currentFilters(),
        after: reset ? "" : nextAfter,
      });
    } catch (error) {
      if (destroyed || ticket !== requestTicket) {
        return;
      }
      status.textContent = "";
      failure.textContent = error && error.message ? error.message : "The list could not be loaded.";
      return;
    }
    if (destroyed || ticket !== requestTicket) {
      return;
    }
    const loaded = answer && Array.isArray(answer.rows) ? answer.rows : [];
    nextAfter = answer && typeof answer.next === "string" ? answer.next : "";
    for (const row of loaded) {
      appendRow(row);
    }
    applySelectionMode();
    loadMore.hidden = nextAfter === "";
    empty.textContent = typeof settings.emptyText === "string" ? settings.emptyText : "No items.";
    empty.hidden = rows.length !== 0;
    status.textContent = "Showing " + rows.length + " item" + (rows.length === 1 ? "" : "s");
    syncActions();
  }

  function appendRow(row) {
    const index = rows.length;
    rows.push(row);
    const summary = settings.summary(row) || {};
    const details = document.createElement("details");
    details.className = "expandable-row";
    details.setAttribute("name", listIdentifier);
    details.dataset.rowIndex = String(index);
    const summaryElement = document.createElement("summary");
    summaryElement.className = "expandable-summary";
    const controlHost = document.createElement("span");
    controlHost.className = "expandable-select";
    summaryElement.append(controlHost);
    if (typeof summary.picture === "string" && summary.picture !== "") {
      summaryElement.append(pictureElement(summary.picture));
    }
    const text = document.createElement("span");
    text.className = "expandable-text";
    const title = document.createElement("span");
    title.className = "expandable-title";
    title.textContent = summary.title === undefined || summary.title === "" ? "Untitled" : String(summary.title);
    text.append(title);
    if (typeof summary.subtitle === "string" && summary.subtitle !== "") {
      const subtitle = document.createElement("span");
      subtitle.className = "expandable-subtitle";
      subtitle.textContent = summary.subtitle;
      text.append(subtitle);
    }
    summaryElement.append(text);
    const badges = document.createElement("span");
    badges.className = "expandable-badges";
    for (const badge of summary.badges || []) {
      const mark = document.createElement("span");
      mark.className = "badge " + badgeToneClass(badge.tone);
      mark.textContent = badge.text;
      badges.append(mark);
    }
    summaryElement.append(badges);
    details.append(summaryElement);
    details.addEventListener("toggle", () => {
      if (details.open) {
        void openDetail(view, details);
      }
    });
    rowsBox.append(details);
    const view = {
      index,
      row,
      summary,
      controlHost,
      detailState: "idle",
    };
    rowViews.push(view);
  }

  async function openDetail(view, details) {
    if (view.detailState !== "idle") {
      return;
    }
    view.detailState = "loading";
    const holder = document.createElement("div");
    holder.className = "expandable-detail";
    holder.textContent = "Loading…";
    details.append(holder);
    try {
      const content = await settings.detail(view.row);
      if (destroyed || !details.isConnected) {
        return;
      }
      holder.replaceChildren(content instanceof Node ? content : document.createTextNode(String(content || "")));
    } catch (error) {
      holder.textContent = error && error.message ? error.message : "The detail could not be loaded.";
    }
    view.detailState = "ready";
  }

  function currentFilters() {
    const values = {};
    for (const control of filterControls) {
      values[control.dataset.filterId] = control.value;
    }
    return values;
  }

  loadMore.addEventListener("click", () => void load(false));

  return {
    actionBar,
    reload: () => load(true),
    selected: selectedRows,
    destroy: () => {
      destroyed = true;
      cancelPendingSearch();
      root.remove();
    },
  };
}

function badgeToneClass(tone) {
  if (typeof tone === "string" && Object.prototype.hasOwnProperty.call(badgeTones, tone)) {
    return badgeTones[tone];
  }
  return badgeTones.grey;
}
