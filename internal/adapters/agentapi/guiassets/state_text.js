"use strict";

// BR6: the command bus reports internal states; the operator sees a word.
const stateWords = {
  ACCEPTED: "Accepted",
  APPLIED: "Done",
  REFUSED: "Refused",
  FAILED: "Failed",
  DONE: "Done",
  RUNNING: "Running",
  READY: "Ready",
  PREPARING: "Preparing references",
  TIMED_OUT: "Timed out",
  PUBLISH: "Published",
  WITHDRAW: "Withdrawn",
};

export function stateText(state) {
  if (typeof state !== "string" || state === "") {
    return "unknown";
  }
  return stateWords[state] || state;
}
