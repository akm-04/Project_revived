"use strict";

// formatTime renders one RFC3339 value as local time and keeps the UTC value
// in the title, so hovering shows the wire value (G24). An unparseable value
// stays as it is; a missing one reads "unknown".
export function formatTime(value) {
  const element = document.createElement("time");
  const raw = typeof value === "string" ? value : "";
  const parsed = raw === "" ? NaN : Date.parse(raw);
  element.title = raw === "" ? "unknown" : raw;
  if (Number.isNaN(parsed)) {
    element.textContent = raw === "" ? "unknown" : raw;
    return element;
  }
  element.dateTime = raw;
  element.textContent = new Date(parsed).toLocaleString();
  return element;
}

export function formatTimeText(value) {
  return formatTime(value).textContent;
}

const byteUnits = ["bytes", "KB", "MB", "GB", "TB"];

// formatBytes renders a byte count the way an operator reads a build size; the
// exact count belongs in a title (BR18).
export function formatBytes(value) {
  const size = Number(value);
  if (!Number.isFinite(size) || size <= 0) {
    return "unknown";
  }
  let remaining = size;
  let unit = 0;
  while (remaining >= 1024 && unit < byteUnits.length - 1) {
    remaining /= 1024;
    unit += 1;
  }
  const rounded = unit === 0 ? String(remaining) : String(Number(remaining.toFixed(remaining >= 10 ? 0 : 1)));
  return rounded + " " + byteUnits[unit];
}

// setStatus paints a status line by tone: neutral for progress and plain facts,
// text-danger for errors, text-warning for a caution such as an APK rebuild,
// text-success for a completed action.
export function setStatus(element, text, tone) {
  element.textContent = text;
  element.classList.toggle("text-danger", tone === "error");
  element.classList.toggle("text-warning", tone === "warning");
  element.classList.toggle("text-success", tone === "success");
}

export function emptyState(text) {
  const box = document.createElement("div");
  box.className = "empty";
  const title = document.createElement("p");
  title.className = "empty-title";
  title.textContent = text;
  box.append(title);
  return box;
}

// navigateButton opens another page through the shell's one navigation event;
// a page never imports the shell directly.
export function navigateButton(label, pageId) {
  const button = document.createElement("button");
  button.type = "button";
  button.className = "btn btn-link btn-sm p-0 align-baseline";
  button.textContent = label;
  button.addEventListener("click", () => {
    document.dispatchEvent(new CustomEvent("gxb:navigate", { detail: pageId }));
  });
  return button;
}

export function pageHeader(text) {
  const header = document.createElement("div");
  header.className = "page-header mb-3";
  const title = document.createElement("h1");
  title.className = "page-title";
  title.textContent = text;
  header.append(title);
  return header;
}

// actionRow groups a card's buttons in one wrapping flex row; the primary
// action is passed last.
export function actionRow(...controls) {
  const row = document.createElement("div");
  row.className = "action-row";
  row.append(...controls);
  return row;
}
