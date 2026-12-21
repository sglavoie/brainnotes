// Behavioral tests for Contexts: creating one, adding a note, and switching, which saves and restores editor tabs, over the testkit harness.
"use strict";

const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { test } = require("node:test");
const { pathToFileURL, fileURLToPath } = require("node:url");
const { loadExtension, startServer } = require("./testkit.cjs");

const notes = {
  "Filed.md": "# Filed\n\nA plan.\n",
  "Soil.md": "# Soil\n\nCompost.\n",
};

class Uri {
  constructor(value) { this.value = value; this.fsPath = fileURLToPath(value); }
  static parse(value) { return new Uri(value); }
  toString() { return this.value; }
}
class TabInputText { constructor(uri) { this.uri = uri; } }

test("switching contexts saves the tabs you leave and reopens the ones you return to", { timeout: 90_000 }, async (t) => {
  const { vault, client } = await startServer(t, notes);
  const uriOf = (rel) => pathToFileURL(path.join(vault, rel)).href;
  const read = (rel) => fs.readFileSync(path.join(vault, rel), "utf8");

  const answers = []; // queued showQuickPick labels and showInputBox texts
  const shown = [];
  const prompts = [];
  const closed = [];
  let groups = [];
  const window = {
    tabGroups: { get all() { return groups; }, async close(tabs) { closed.push(...tabs.map((x) => x.input.uri.toString())); groups = []; } },
    async showQuickPick(picks) { const label = answers.shift(); return picks.find((p) => p.label === label); },
    async showInputBox(options) { prompts.push(options); return answers.shift(); },
    async showTextDocument(uri, options) { shown.push({ uri: uri.toString(), column: options.viewColumn, focus: !options.preserveFocus }); },
    createStatusBarItem() { return { show() {}, hide() {} }; },
    registerTreeDataProvider() {},
    showErrorMessage(message) { throw new Error(message); },
  };
  const registered = {};
  const commands = { registerCommand: (name, fn) => { registered[name] = fn; } };
  const workspace = { asRelativePath: (u) => path.relative(vault, u.fsPath) };
  const { registerContexts } = loadExtension(window, workspace, { Uri, TabInputText, commands }, "./contexts.js");
  const store = new Map();
  const runCommand = async (command, arg) => { await client.sendRequest("workspace/executeCommand", { command, arguments: [arg] }); return true; };
  const ctx = registerContexts({ subscriptions: [], workspaceState: { get: (k, d) => store.get(k) ?? d, update: async (k, v) => store.set(k, v) } }, {
    NoteView: class { refresh() {} },
    noteItem: (note) => ({ note }), messageItem: (text) => ({ text }), groupItem: (label, d, children) => ({ label, children }),
    request: (m, p) => client.sendRequest(m, p), runCommand, loadPinned: async () => [], activeNoteUri: () => undefined,
  });
  // New Context… from the add picker creates Contexts/Projects.md and adds the note.
  answers.push("$(add) New Context…", "Projects", "draft the plan");
  await registered["brainnotes.addToContext"](Uri.parse(uriOf("Filed.md")));
  const projects = "Contexts/Projects.md";
  assert.match(read(projects), /context_notes: \["\[\[Filed\]\]"\]/, "created holding the note, in one write");
  assert.match(read(projects), /context_next: "?draft the plan"?/);

  // The first switch opens the context note and closes nothing.
  answers.push("Projects");
  await ctx.switchContext();
  assert.deepEqual([...new Set(shown.map((s) => s.uri))], [uriOf(projects)]);
  assert.equal(closed.length, 0);

  // Two tabs open in two columns, then switch to a new context, Garden.
  const tab = (rel, column, isActive, groupActive) => ({ input: new TabInputText(Uri.parse(uriOf(rel))), isActive, isDirty: false, group: { viewColumn: column, isActive: groupActive } });
  groups = [{ tabs: [tab("Filed.md", 1, true, true)] }, { tabs: [tab("Soil.md", 2, true, false)] }];
  shown.length = 0;
  answers.push("$(add) New Context…", "Garden", "water the beds", "write the intro");
  await ctx.switchContext();
  assert.match(read("Contexts/Garden.md"), /context_next: "?water the beds"?/);
  assert.match(read(projects), /context_next: "?write the intro"?/);
  assert.deepEqual(closed, [uriOf("Filed.md"), uriOf("Soil.md")]);
  assert.deepEqual([...new Set(shown.map((s) => s.uri))], [uriOf("Contexts/Garden.md")]);

  // Back to Projects: its two tabs return to their columns, Filed focused last.
  shown.length = 0;
  answers.push("Projects", undefined); // Escape keeps Garden's next step
  await ctx.switchContext();
  assert.deepEqual(shown, [
    { uri: uriOf("Filed.md"), column: 1, focus: false },
    { uri: uriOf("Soil.md"), column: 2, focus: false },
    { uri: uriOf("Soil.md"), column: 2, focus: false },
    { uri: uriOf("Filed.md"), column: 1, focus: true },
  ]);
  assert.match(read("Contexts/Garden.md"), /context_next: "?water the beds"?/);

  // Start a context from a note: the note itself gets the first step and
  // moves into Contexts/, so no second note shares its title.
  groups = [{ tabs: [tab("Soil.md", 1, true, true)] }];
  shown.length = 0;
  answers.push("", undefined); // an empty first step still starts it
  await registered["brainnotes.startContext"](Uri.parse(uriOf("Soil.md")));
  assert.ok(!fs.existsSync(path.join(vault, "Soil.md")), "the note moved");
  assert.match(read("Contexts/Soil.md"), /context_next: ""\n---\n# Soil\n\nCompost\.\n$/);
  assert.deepEqual(shown.at(-1), { uri: uriOf("Contexts/Soil.md"), column: undefined, focus: true });
});

test("the Always group's + pins a picked note, leaving out pinned ones", { timeout: 90_000 }, async (t) => {
  const { vault, client } = await startServer(t, { ...notes, "Pinned.md": "---\npinned: 1\n---\n\nKept.\n" });
  let offered = [];
  const window = {
    activeTextEditor: undefined,
    async showQuickPick(picks) { offered = picks.map((p) => p.label); return picks.find((p) => p.label === "Soil"); },
    showErrorMessage(message) { throw new Error(message); },
  };
  const ext = loadExtension(window, {}, { Uri });
  ext.setClient(client);
  const pinned = { note: { uri: pathToFileURL(path.join(vault, "Pinned.md")).href } };
  await ext.pinNote({ contextValue: "alwaysGroup", children: [pinned] });
  assert.ok(!offered.includes("Pinned") && offered.includes("Filed"), `offered ${offered}`);
  assert.match(fs.readFileSync(path.join(vault, "Soil.md"), "utf8"), /^---\npinned: /);
});
