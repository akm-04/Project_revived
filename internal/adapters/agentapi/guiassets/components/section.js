"use strict";

const storagePrefix = "gxbOperatorSection";

// collapsibleSection is the shared collapsed card (G46). Its open state is
// remembered per page and id for the browser session, so a page reload keeps
// the operator's choice without remembering it forever.
export function collapsibleSection(title, options) {
  const settings = options || {};
  const identifier = typeof settings.id === "string" && settings.id !== "" ? settings.id : sectionIdentifier(title);
  const page = pageName(settings.page);
  const storageKey = storagePrefix + ":" + page + ":" + identifier;

  const element = document.createElement("details");
  element.className = "card section-card";
  element.id = "section-" + identifier;
  const summary = document.createElement("summary");
  summary.className = "section-summary";
  const heading = document.createElement("h2");
  heading.className = "card-title mb-0";
  heading.textContent = title;
  summary.append(heading);
  const body = document.createElement("div");
  body.className = "card-body section-body";
  element.append(summary, body);

  const stored = readOpenState(storageKey);
  element.open = stored === null ? settings.open === true : stored;
  element.addEventListener("toggle", () => writeOpenState(storageKey, element.open));
  return { element, body };
}

function pageName(explicit) {
  if (typeof explicit === "string" && explicit !== "") {
    return explicit;
  }
  const title = document.title.split(" · ")[0].trim();
  return title === "" ? "page" : title.toLowerCase();
}

function sectionIdentifier(title) {
  const slug = String(title).toLowerCase().replace(/[^a-z0-9]+/g, "-").replace(/^-+|-+$/g, "");
  return slug === "" ? "section" : slug;
}

function readOpenState(storageKey) {
  try {
    const stored = sessionStorage.getItem(storageKey);
    if (stored === "open") {
      return true;
    }
    if (stored === "closed") {
      return false;
    }
    return null;
  } catch (error) {
    return null;
  }
}

function writeOpenState(storageKey, open) {
  try {
    sessionStorage.setItem(storageKey, open ? "open" : "closed");
  } catch (error) {
    return;
  }
}
