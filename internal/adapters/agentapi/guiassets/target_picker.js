"use strict";

import { openPlayerPicker } from "./components/player_picker.js";
import { mountServerPicker } from "./components/server_picker.js";

// BR9: the one target picker the Logout and Reset counters cards share. The
// four scopes are one player, the players selected on the page (or chosen
// here), one server, and every server.
const scopes = [
  { value: "one", label: "One player" },
  { value: "selected", label: "Selected players" },
  { value: "server", label: "Server" },
  { value: "all", label: "All servers" },
];

export function createTargetPicker(host, options) {
  const settings = options || {};
  const identifierPrefix = settings.idPrefix || "target";
  const selectedPlayers = typeof settings.selectedPlayers === "function" ? settings.selectedPlayers : null;

  const fieldset = document.createElement("fieldset");
  fieldset.className = "mb-3";
  const legend = document.createElement("legend");
  legend.className = "form-label";
  legend.textContent = "Target";
  const select = document.createElement("select");
  select.className = "form-select";
  select.id = identifierPrefix + "-scope";
  for (const scope of scopes) {
    const option = document.createElement("option");
    option.value = scope.value;
    option.textContent = scope.label;
    select.append(option);
  }
  const panel = document.createElement("div");
  panel.className = "mt-2";
  fieldset.append(legend, select, panel);
  host.append(fieldset);

  const state = { player: null, players: [], serverPicker: null };

  function notify() {
    if (typeof settings.onChange === "function") {
      settings.onChange(value());
    }
  }

  function renderPanel() {
    panel.replaceChildren();
    state.serverPicker = null;
    if (select.value === "one") {
      renderOnePlayer();
    } else if (select.value === "selected") {
      renderSelectedPlayers();
    } else if (select.value === "server") {
      renderServer();
    } else {
      panel.append(hintParagraph("Every player on every server."));
    }
    notify();
  }

  function renderOnePlayer() {
    const button = actionButton("Choose player", identifierPrefix + "-choose-one");
    const summary = hintParagraph(state.player === null ? "No player chosen." : playerText(state.player));
    button.addEventListener("click", async () => {
      const players = await openPlayerPicker({ title: "Choose one player", single: true });
      if (players === null || players.length !== 1) {
        return;
      }
      state.player = players[0];
      summary.textContent = playerText(state.player);
      notify();
    });
    panel.append(button, summary);
  }

  function renderSelectedPlayers() {
    if (selectedPlayers !== null) {
      const players = selectedPlayers() || [];
      panel.append(hintParagraph(players.length === 0 ? "No players are selected in the table above." : players.length + " player(s) selected in the table above."));
      return;
    }
    const button = actionButton("Choose players", identifierPrefix + "-choose-selected");
    const summary = hintParagraph(state.players.length === 0 ? "No players chosen." : state.players.length + " player(s) chosen.");
    button.addEventListener("click", async () => {
      const players = await openPlayerPicker({ title: "Choose players" });
      if (players === null) {
        return;
      }
      state.players = players;
      summary.textContent = state.players.length + " player(s) chosen.";
      notify();
    });
    panel.append(button, summary);
  }

  function renderServer() {
    const serverHost = document.createElement("div");
    panel.append(serverHost);
    state.serverPicker = mountServerPicker(serverHost, {
      includeGlobal: false,
      multiple: false,
      idPrefix: identifierPrefix + "-server",
      onChange: notify,
    });
  }

  function value() {
    if (select.value === "one") {
      if (state.player === null) {
        return { error: "Choose a player first." };
      }
      return { kind: "players", players: [state.player], label: playerText(state.player) };
    }
    if (select.value === "selected") {
      const players = selectedPlayers !== null ? selectedPlayers() || [] : state.players;
      if (players.length === 0) {
        return { error: "Select at least one player first." };
      }
      return { kind: "players", players, label: players.length + " player(s)" };
    }
    if (select.value === "server") {
      if (state.serverPicker === null) {
        return { error: "The server list has not loaded yet." };
      }
      const server = state.serverPicker.value();
      if (server.global || server.server_ids.length === 0) {
        return { error: "Select a server first." };
      }
      return { kind: "server", serverID: server.server_ids[0], label: "server #" + server.server_ids[0] };
    }
    return { kind: "all", label: "every player on every server" };
  }

  function reset() {
    state.player = null;
    state.players = [];
  }

  select.addEventListener("change", () => {
    reset();
    renderPanel();
  });
  renderPanel();

  // refresh updates the selected-players count after the page's table
  // selection changed; it never rebuilds another scope's controls.
  function refresh() {
    if (select.value !== "selected" || selectedPlayers === null) {
      return;
    }
    panel.replaceChildren();
    renderSelectedPlayers();
  }

  return { value, refresh };
}

function actionButton(label, identifier) {
  const button = document.createElement("button");
  button.type = "button";
  button.className = "btn btn-outline-secondary btn-sm";
  button.id = identifier;
  button.textContent = label;
  return button;
}

function hintParagraph(text) {
  const paragraph = document.createElement("p");
  paragraph.className = "hint mb-0";
  paragraph.textContent = text;
  return paragraph;
}

function playerText(player) {
  const name = typeof player.name === "string" && player.name !== "" ? player.name : "unknown player";
  return name + " (#" + player.player_id + ")";
}
