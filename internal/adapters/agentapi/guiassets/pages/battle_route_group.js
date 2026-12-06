"use strict";

export const battleRouteServer = "server";
export const battleRouteClient = "client";
export const battleRouteCustom = "custom";

// battleRouteGroup reports the one switch value for the given modes: server
// when every switchable mode is SERVER, client when every one is CLIENT, and
// custom otherwise (including AUTO, a mixed document and an empty set).
export function battleRouteGroup(modes) {
  const switchable = modes.filter((mode) => mode.simulation === "SERVER" && mode.client_capable === true);
  if (switchable.length === 0) {
    return battleRouteCustom;
  }
  if (switchable.every((mode) => mode.configured === "SERVER")) {
    return battleRouteServer;
  }
  if (switchable.every((mode) => mode.configured === "CLIENT")) {
    return battleRouteClient;
  }
  return battleRouteCustom;
}