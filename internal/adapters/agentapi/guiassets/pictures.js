"use strict";

import { loadPicture } from "./transport.js";

// BR11: every catalogue and activity picture resolves from this one asset base;
// the font uses the same base, so no page-relative res/ path is requested.
export const assetBasePath = "/agent/v1/res/";

export function assetURL(relativePath) {
  return assetBasePath + relativePath.split("/").map(encodeURIComponent).join("/");
}

// One fetch per path per page life. A missing picture therefore shows its
// placeholder once and is not requested again on every render.
const pictureRequests = new Map();

function requestPicture(targetPath) {
  if (!pictureRequests.has(targetPath)) {
    pictureRequests.set(targetPath, loadPicture(targetPath));
  }
  return pictureRequests.get(targetPath);
}

// pictureElement draws one catalogue picture; a missing or unreadable file
// keeps a neat placeholder instead of a broken image (G24).
export function pictureElement(iconPath) {
  const wrapper = document.createElement("span");
  const placeholder = document.createElement("span");
  placeholder.className = "placeholder";
  placeholder.textContent = "?";
  placeholder.title = "no picture available";
  placeholder.setAttribute("aria-label", "no picture available");
  const image = document.createElement("img");
  image.className = "picture";
  image.alt = iconPath;
  image.hidden = true;
  wrapper.append(placeholder, image);
  if (iconPath === "") {
    return wrapper;
  }
  requestPicture(assetURL(iconPath)).then((objectURL) => {
    if (objectURL === null) {
      return;
    }
    image.src = objectURL;
    image.hidden = false;
    placeholder.hidden = true;
  });
  return wrapper;
}
