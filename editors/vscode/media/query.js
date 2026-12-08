"use strict";

const host = acquireVsCodeApi();
const input = document.querySelector("input");
const suggestions = document.querySelector("section");
const error = document.querySelector("#error");
let recent = [];
let id = 0;
let previous;
let running = false;

function showItems(items, start, end) {
  suggestions.replaceChildren(...items.map(({ label, insert }) => {
    const button = document.createElement("button");
    button.type = "button";
    button.textContent = label;
    button.onclick = () => {
      input.setRangeText(insert, start, end, "end");
      input.focus();
      update();
    };
    return button;
  }));
}

function update() {
  if (running) return;
  const expr = input.value;
  const offset = input.selectionStart;
  if (previous?.expr === expr && previous.offset === offset) return;
  previous = { expr, offset };
  id++;
  error.textContent = "";
  input.removeAttribute("aria-invalid");
  suggestions.replaceChildren();
  if (expr) {
    host.postMessage({ type: "complete", expr, offset, id });
  } else {
    showItems(recent.map((value) => ({ label: value, insert: value })), 0, 0);
  }
}

input.addEventListener("input", update);
input.addEventListener("selectionchange", update);
input.addEventListener("keydown", (event) => {
  if (event.key === "ArrowDown" && suggestions.firstElementChild) {
    event.preventDefault();
    suggestions.firstElementChild.focus();
  }
});
document.querySelector("form").onsubmit = (event) => {
  event.preventDefault();
  if (running) return;
  running = true;
  input.readOnly = true;
  suggestions.replaceChildren();
  host.postMessage({ type: "run", expr: input.value, id: ++id });
};
window.addEventListener("message", ({ data }) => {
  if (data.type === "init") {
    recent = data.recent;
    input.value = data.expr;
    input.focus();
    input.select();
    update();
  } else if (data.id === id && data.type === "complete") {
    showItems(data.items, data.replace.start, data.replace.end);
  } else if (data.id === id && data.type === "error") {
    running = false;
    input.readOnly = false;
    error.textContent = data.message;
    input.setAttribute("aria-invalid", "true");
    input.focus();
  }
});
host.postMessage({ type: "ready" });
