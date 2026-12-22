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
    tabGroups: { onDidChangeTabs() {}, get all() { return groups; }, async close(tabs) { closed.push(...tabs.map((x) => x.input.uri.toString())); groups = []; } },
    async showQuickPick(picks) { const label = answers.shift(); return picks.find((p) => p.label === label); },
    async showInputBox(options) { prompts.push(options); return answers.shift(); },
    async showTextDocument(uri, options) { shown.push({ uri: uri.toString(), column: options.viewColumn, focus: !options.preserveFocus }); },
    createStatusBarItem() { return { show() {}, hide() {} }; },
    createTreeView() { return {}; },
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

  // The sidebar's switch button switches without asking for a next step.
  const { contexts } = await client.sendRequest("bn/contexts", {});
  const asked = prompts.length;
  await registered["brainnotes.switchContextNow"]({ hub: contexts.find((c) => c.hub.title === "Garden").hub });
  assert.equal(prompts.length, asked);
  assert.equal(store.get("brainnotes.activeContext"), contexts.find((c) => c.hub.title === "Garden").hub.uri);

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

test("dragging in Contexts moves notes, pins, unpins, reorders and starts contexts", { timeout: 90_000 }, async (t) => {
  const { vault, client } = await startServer(t, {
    ...notes,
    "Loose.md": "# Loose\n",
    "Pinned.md": "---\npinned: 1\n---\n\nKept.\n",
    "Contexts/Work.md": "---\ncontext_notes: [\"[[Filed]]\", \"[[Soil]]\"]\ncontext_next: plan\n---\n",
    "Contexts/Garden.md": "---\ncontext_notes: []\ncontext_next: dig\n---\n",
  });
  const uriOf = (rel) => pathToFileURL(path.join(vault, rel)).href;
  const read = (rel) => fs.readFileSync(path.join(vault, rel), "utf8");
  const answers = [];
  const opened = [];
  const store = new Map();
  let tree;
  const window = {
    tabGroups: { all: [], onDidChangeTabs() {} },
    createStatusBarItem() { return { show() {}, hide() {} }; },
    createTreeView(_id, options) { tree = options; return {}; },
    async showInputBox() { return answers.shift(); },
    async showTextDocument(uri) { opened.push(uri.toString()); },
    showErrorMessage(message) { throw new Error(message); },
  };
  class DataTransferItem { constructor(value) { this.value = value; } async asString() { return this.value; } }
  const commands = { registerCommand() {} };
  const { registerContexts } = loadExtension(window, { asRelativePath: (u) => path.relative(vault, u.fsPath) }, { Uri, DataTransferItem, commands }, "./contexts.js");
  const runCommand = async (command, arg) => { await client.sendRequest("workspace/executeCommand", { command, arguments: [arg] }); return true; };
  const pinned = async () => {
    const notes = await client.sendRequest("bn/pinned", {});
    return notes.map((note) => ({ note, contextValue: "pinnedNote" }));
  };
  const ctx = registerContexts({ subscriptions: [], workspaceState: { get: (k, d) => store.get(k) ?? d, update: async (k, v) => store.set(k, v) } }, {
    NoteView: class { constructor(load) { this.load = load; } refresh() {} },
    noteItem: (note, description, contextValue) => ({ note, description, contextValue }), messageItem: (text) => ({ text }),
    groupItem: (label, _d, children, contextValue) => ({ label, children, contextValue }),
    request: (m, p) => client.sendRequest(m, p), runCommand, loadPinned: pinned, activeNoteUri: () => undefined,
  });
  // tree() is the view as shown: Always, then each context, by title.
  const view = async () => {
    const [always, ...contexts] = await ctx.view.load();
    const byTitle = Object.fromEntries(contexts.map((c) => [c.label, c]));
    // A note of the context is listed once: as a note, or as its tab.
    const member = (i) => i.contextValue === "contextNote" || i.contextValue === "contextNoteTab";
    const note = (c, title) => byTitle[c].children.find((i) => member(i) && i.note.title === title);
    const listed = Object.fromEntries(contexts.map((c) => [c.label, c.children.filter(member).map((i) => i.note.title)]));
    return { always, byTitle, note, listed, order: contexts.map((c) => c.label) };
  };
  const drag = async (items, target) => {
    const data = new Map();
    tree.dragAndDropController.handleDrag(items, { set: (k, v) => data.set(k, v) });
    await tree.dragAndDropController.handleDrop(target, { get: (k) => data.get(k) });
  };

  const saved = (rel) => (store.get("brainnotes.contextLayouts") || {})[uriOf(rel)]?.map((t) => t.uri.slice(uriOf("").length + 1));
  let v = await view();
  assert.deepEqual(v.listed, { Garden: [], Work: ["Filed", "Soil"] });
  // A note shows its folder, not its file name.
  assert.deepEqual(v.byTitle.Work.children.filter((i) => i.contextValue === "contextNote").map((i) => i.description), ["", ""]);
  // Down within a context: Filed lands after Soil.
  await drag([v.note("Work", "Filed")], v.note("Work", "Soil"));
  v = await view();
  assert.deepEqual(v.listed.Work, ["Soil", "Filed"]);
  // A reorder within a context opens nothing.
  assert.equal(saved("Contexts/Work.md"), undefined);
  // Onto another context: a move, and a tab it reopens, listed once as that tab.
  await drag([v.note("Work", "Soil")], v.byTitle.Garden);
  v = await view();
  assert.deepEqual(v.listed, { Garden: ["Soil"], Work: ["Filed"] });
  assert.deepEqual(saved("Contexts/Garden.md"), ["Contexts/Garden.md", "Soil.md"]);
  assert.equal(v.note("Garden", "Soil").contextValue, "contextNoteTab");
  // Into the active context: the note opens in the editor.
  store.set("brainnotes.activeContext", v.byTitle.Work.children[0].hub.uri);
  await drag([v.note("Garden", "Soil")], v.byTitle.Work);
  assert.deepEqual(opened, [uriOf("Soil.md")]);
  v = await view();
  await drag([v.note("Work", "Soil")], v.byTitle.Garden);
  store.delete("brainnotes.activeContext");
  v = await view();
  assert.deepEqual(v.listed, { Garden: ["Soil"], Work: ["Filed"] });
  // Onto Always: pinned and out of Work.
  await drag([v.note("Work", "Filed")], v.always);
  v = await view();
  assert.deepEqual(v.listed.Work, []);
  assert.match(read("Filed.md"), /^---\npinned: 2(\.0)?\n---\n/);
  // Out of Always onto a note: unpinned and in front of it.
  const kept = v.always.children.find((i) => i.note.title === "Pinned");
  await drag([kept], v.note("Garden", "Soil"));
  v = await view();
  assert.deepEqual(v.listed.Garden, ["Pinned", "Soil"]);
  assert.doesNotMatch(read("Pinned.md"), /pinned/);
  // An editor tab (a file URI) is added and leaves nothing.
  await tree.dragAndDropController.handleDrop(v.byTitle.Work, { get: (k) => k === "text/uri-list" ? new DataTransferItem(uriOf("Loose.md")) : undefined });
  v = await view();
  assert.deepEqual(v.listed.Work, ["Loose"]);
  // Contexts reorder: Work onto Always goes to the top, and stays there.
  await drag([v.byTitle.Work], v.always);
  v = await view();
  assert.deepEqual(v.order, ["Work", "Garden"]);
  assert.match(read("Contexts/Contexts.md"), /contexts:\n {2}- '\[\[Work\]\]'\n {2}- '\[\[Garden\]\]'/);
  // Several notes onto empty space start a new context holding them.
  answers.push("Errands", "go");
  await drag([v.note("Garden", "Pinned"), v.note("Garden", "Soil")], undefined);
  v = await view();
  assert.deepEqual(v.listed, { Work: ["Loose"], Garden: [], Errands: ["Pinned", "Soil"] });
  assert.deepEqual(saved("Contexts/Errands.md"), ["Contexts/Errands.md", "Pinned.md", "Soil.md"]);
  assert.deepEqual(v.order, ["Work", "Garden", "Errands"]);
});

test("each context lists the tabs it reopens, and × closes one", { timeout: 90_000 }, async (t) => {
  const { vault, client } = await startServer(t, {
    ...notes,
    "Contexts/Work.md": "---\ncontext_notes: []\ncontext_next: plan\n---\n",
    "Contexts/Garden.md": "---\ncontext_notes: []\ncontext_next: dig\n---\n",
  });
  const uriOf = (rel) => pathToFileURL(path.join(vault, rel)).href;
  const tab = (rel, column) => ({ input: new TabInputText(Uri.parse(uriOf(rel))), isActive: true, isDirty: false, group: { viewColumn: column, isActive: true } });
  let groups = [{ tabs: [tab("Filed.md", 1)] }];
  const closed = [];
  let onTabs;
  const window = {
    tabGroups: { get all() { return groups; }, onDidChangeTabs(fn) { onTabs = fn; }, async close(tabs) { closed.push(...tabs.map((x) => x.input.uri.toString())); } },
    createStatusBarItem() { return { show() {}, hide() {} }; },
    createTreeView() { return {}; },
    showErrorMessage(message) { throw new Error(message); },
  };
  const registered = {};
  const commands = { registerCommand: (name, fn) => { registered[name] = fn; } };
  const workspace = { asRelativePath: (u) => path.relative(vault, u.fsPath) };
  const { registerContexts } = loadExtension(window, workspace, { Uri, TabInputText, commands }, "./contexts.js");
  const { contexts } = await client.sendRequest("bn/contexts", {});
  const hub = (title) => contexts.find((c) => c.hub.title === title).hub.uri;
  const store = new Map([
    ["brainnotes.activeContext", hub("Work")],
    ["brainnotes.contextLayouts", { [hub("Garden")]: [{ uri: uriOf("Filed.md"), column: 1 }, { uri: uriOf("Soil.md"), column: 2 }] }],
  ]);
  let refreshed = 0;
  const ctx = registerContexts({ subscriptions: [], workspaceState: { get: (k, d) => store.get(k) ?? d, update: async (k, v) => store.set(k, v) } }, {
    NoteView: class { constructor(load) { this.load = load; } refresh() { refreshed++; } },
    noteItem: (note, description, contextValue) => ({ note, description, contextValue }), messageItem: (text) => ({ text }),
    groupItem: (label, description, children, contextValue) => ({ label, description, children, contextValue }),
    request: (m, p) => client.sendRequest(m, p), runCommand: async () => true, loadPinned: async () => [], activeNoteUri: () => undefined,
  });
  const tabsOf = async (title) => {
    const contextItem = (await ctx.view.load()).find((i) => i.label === title);
    return contextItem.children.filter((i) => i.contextValue === "contextTab");
  };
  const countOf = async (title) => (await ctx.view.load()).find((i) => i.label === title).description;

  // The active context shows the open editors; another its saved tabs, with columns when several.
  assert.deepEqual((await tabsOf("Work")).map((i) => [i.note.title, i.description]), [["Filed", ""]]);
  const garden = await tabsOf("Garden");
  assert.deepEqual(garden.map((i) => [i.note.title, i.description]), [["Filed", "column 1"], ["Soil", "column 2"]]);
  assert.equal(await countOf("Work"), "active · 1 tab");
  assert.equal(await countOf("Garden"), "2 tabs");

  // × on a saved tab drops it from that context only.
  await registered["brainnotes.closeContextTab"](garden[1]);
  assert.deepEqual(store.get("brainnotes.contextLayouts")[hub("Garden")], [{ uri: uriOf("Filed.md"), column: 1 }]);
  assert.equal(closed.length, 0);

  // × on the active context's tab closes the editor, and tab changes refresh the view.
  await registered["brainnotes.closeContextTab"]((await tabsOf("Work"))[0]);
  assert.deepEqual(closed, [uriOf("Filed.md")]);
  const before = refreshed;
  onTabs();
  assert.equal(refreshed, before + 1);

  // A context with nothing open lists no tabs.
  groups = [];
  assert.deepEqual(await tabsOf("Work"), []);
  assert.equal(await countOf("Work"), "active · 0 tabs");
});

const daysAgo = (n) => {
  const d = new Date();
  d.setDate(d.getDate() - n);
  return [d.getFullYear(), d.getMonth() + 1, d.getDate()].map((x) => String(x).padStart(2, "0")).join("-");
};

test("a context shows its past steps, and its age once the step is stale", { timeout: 90_000 }, async (t) => {
  const seeded = (step, days) => `---\ncontext_next: ${step}\ncontext_trail: ["${daysAgo(days)}: ${step}"]\n---\n`;
  const { client } = await startServer(t, {
    "Contexts/Old.md": seeded("dig", 16),
    "Contexts/Edge.md": seeded("wait", 14),
    "Contexts/Fresh.md": seeded("plan", 0),
  });
  let staleDays = 14;
  let onConfig;
  const answers = [];
  const window = {
    tabGroups: { all: [], onDidChangeTabs() {} },
    async showInputBox() { return answers.shift(); },
    createStatusBarItem() { return { show() {}, hide() {} }; },
    createTreeView() { return {}; },
    showErrorMessage(message) { throw new Error(message); },
  };
  const workspace = {
    getConfiguration: () => ({ get: (key) => (key === "contexts.staleDays" ? staleDays : undefined) }),
    onDidChangeConfiguration(fn) { onConfig = fn; },
  };
  const registered = {};
  const commands = { registerCommand: (name, fn) => { registered[name] = fn; } };
  const TreeItemCollapsibleState = { None: 0, Collapsed: 1, Expanded: 2 };
  const { registerContexts } = loadExtension(window, workspace, { Uri, TabInputText, TreeItemCollapsibleState, commands }, "./contexts.js");
  let refreshed = 0;
  const ctx = registerContexts({ subscriptions: [], workspaceState: { get: (_k, d) => d, update: async () => {} } }, {
    NoteView: class { constructor(load) { this.load = load; } refresh() { refreshed++; } },
    noteItem: (note) => ({ note }), messageItem: (text) => ({ text }),
    groupItem: (label, description, children, contextValue) => ({ label, description, children, contextValue }),
    request: (m, p) => client.sendRequest(m, p),
    runCommand: async (command, arg) => { await client.sendRequest("workspace/executeCommand", { command, arguments: [arg] }); return true; },
    loadPinned: async () => [], activeNoteUri: () => undefined,
  });
  const item = async (title) => (await ctx.view.load()).find((i) => i.label === title);
  const trail = async (title) => (await item(title)).children.find((i) => i.label === "Trail");
  const setStep = async (title, text) => {
    answers.push(text);
    await registered["brainnotes.setContextNext"](await item(title));
  };

  // Only a step older than the setting is marked; exactly that old is not.
  const old = await item("Old");
  assert.equal(old.description, "0 tabs · 16d");
  assert.ok(old.tooltip.includes(daysAgo(16)));
  for (const title of ["Edge", "Fresh"]) {
    assert.equal((await item(title)).description, "0 tabs");
    assert.equal((await item(title)).tooltip, `${title}\n0 captures in the inbox.`);
  }

  // Changing the setting re-renders; another setting does not. 0 marks nothing.
  staleDays = 0;
  onConfig({ affectsConfiguration: (key) => key === "brainnotes.path" });
  assert.equal(refreshed, 0);
  onConfig({ affectsConfiguration: (key) => key === "brainnotes.contexts.staleDays" });
  assert.equal(refreshed, 1);
  assert.equal((await item("Old")).description, "0 tabs");
  staleDays = 14;

  // Confirming the same step clears the marker without growing the trail.
  await setStep("Old", "dig");
  assert.equal((await item("Old")).description, "0 tabs");
  assert.equal(await trail("Old"), undefined, "no past steps, no group");

  // Each new step moves the one before it into the trail, newest first.
  await setStep("Fresh", "draft");
  await setStep("Fresh", "review");
  const group = await trail("Fresh");
  assert.equal(group.collapsibleState, TreeItemCollapsibleState.Collapsed);
  assert.deepEqual(group.children.map((i) => i.text), [`${daysAgo(0)}: draft`, `${daysAgo(0)}: plan`]);
  assert.ok(group.children.every((i) => i.command === undefined && i.contextValue === undefined));
});

test("captures are tagged with the active context, and Triage can show only those", { timeout: 90_000 }, async (t) => {
  const { vault, client } = await startServer(t, {
    "brainnotes.toml": "[capture]\ninbox_note = \"Inbox.md\"\nheading = \"## Captures\"\n",
    "Inbox.md": "## Captures\n\n- [[Work|the job]] aliased\n- [[Workshop]] another note\n- see [[Work]] later\n",
    "Contexts/Work.md": "---\ncontext_notes: []\ncontext_next: plan\n---\n",
    "Contexts/Garden.md": "---\ncontext_notes: []\ncontext_next: dig\n---\n",
    "Contexts/Tax return.md": "---\ncontext_notes: []\n---\n",
    "Contexts/Tax  return.md": "---\ncontext_notes: []\n---\n",
    "Contexts/Work#Plan.md": "---\ncontext_notes: []\n---\n",
    "Contexts/[draft.md": "---\ncontext_notes: []\n---\n",
    "Contexts/Work]] [[Garden.md": "---\ncontext_notes: []\n---\n",
  });
  const prompts = [];
  const answers = [];
  const trees = {};
  const errors = [];
  const window = {
    activeTextEditor: undefined,
    tabGroups: { all: [], onDidChangeTabs() {} },
    async showInputBox(options) { prompts.push(options.prompt); return answers.shift(); },
    async showWarningMessage() { return "Finish"; },
    onDidChangeActiveTextEditor() {},
    onDidChangeWindowState() {},
    createStatusBarItem() { return { show() {}, hide() {} }; },
    createTreeView(id, options) { trees[id] = options.treeDataProvider; return {}; },
    showErrorMessage(message) { errors.push(message); },
  };
  class EventEmitter {
    constructor() { this.listeners = []; this.event = (fn) => { this.listeners.push(fn); }; }
    fire(value) { for (const fn of this.listeners) fn(value); }
  }
  class TreeItem { constructor(label, state) { this.label = label; this.collapsibleState = state; } }
  const registered = {};
  const executed = [];
  const commands = {
    registerCommand: (name, fn) => { registered[name] = fn; },
    async executeCommand(name, ...args) { executed.push(name); return registered[name]?.(...args); },
  };
  const workspace = { textDocuments: [], registerTextDocumentContentProvider() {}, onDidSaveTextDocument() {}, onDidCloseTextDocument() {} };
  const ext = loadExtension(window, workspace, { Uri, TabInputText, EventEmitter, TreeItem, commands });
  let lookupFails = true;
  ext.setClient({
    isRunning: () => true,
    async sendRequest(method, params) {
      if (lookupFails && method === "bn/contexts") throw new Error("lookup failed");
      return client.sendRequest(method, params);
    },
  });
  const { contexts } = await client.sendRequest("bn/contexts", {});
  const hub = (title) => contexts.find((c) => c.hub.title === title).hub;
  const store = new Map([["brainnotes.vault.tab", "Library"]]);
  await ext.registerViews({ subscriptions: [], workspaceState: { get: (k, d) => store.get(k) ?? d, update: async (k, v) => store.set(k, v) } });

  const captured = () => fs.readFileSync(path.join(vault, "Inbox.md"), "utf8");
  const capture = async (text) => { answers.push(text); await ext.captureSelection(); };
  const inbox = async () => (await trees["brainnotes.vault"].getChildren()).find((g) => g.label === "Inbox");
  const rows = async () => (await inbox()).groupChildren.map((i) => i.label);
  const contextItem = async (title) => (await trees["brainnotes.contexts"].getChildren()).find((i) => i.label === title);

  // No active context: the text goes in as typed, even when the contexts cannot be read.
  await capture("loose idea");
  assert.equal(prompts.at(-1), "Capture to the inbox");
  assert.match(captured(), /^- (\S+ \S+ )?loose idea$/m);

  // An active context that was never read and cannot be: refused before asking for text.
  store.set("brainnotes.activeContext", hub("Work").uri);
  const untouched = captured();
  await ext.captureSelection();
  assert.equal(captured(), untouched);
  assert.equal(prompts.length, 1);
  assert.equal(errors.length, 1);
  assert.match(errors.pop(), /nothing was captured.*lookup failed/);
  lookupFails = false;

  // Once read, typed text and a selection are tagged; a blank selection writes nothing.
  await capture("call Ana");
  assert.equal(prompts.at(-1), "Capture to the inbox, tagged Work");
  assert.match(captured(), /^- (\S+ \S+ )?\[\[Work\]\] call Ana$/m);
  let selected = "two\nlines";
  window.activeTextEditor = { selection: { isEmpty: false }, document: { getText: () => selected } };
  lookupFails = true; // the last list read still names the context
  await ext.captureSelection();
  lookupFails = false;
  assert.match(captured(), /\[\[Work\]\] two lines$/m);
  const before = captured();
  selected = " \n";
  await ext.captureSelection();
  assert.equal(captured(), before);
  assert.deepEqual(errors.splice(0), ["Brain Notes: nothing to capture"]);

  assert.equal((await contextItem("Work")).tooltip, "Work\n3 captures in the inbox.");
  assert.equal((await contextItem("Garden")).tooltip, "Garden\n0 captures in the inbox.");

  // "Tax  return" would be saved as "Tax return", and the others link to another note: refused before anything is sent.
  selected = "call bank";
  for (const title of ["Tax  return", "Work#Plan", "[draft", "Work]] [[Garden"]) {
    store.set("brainnotes.activeContext", hub(title).uri);
    await ext.captureSelection();
    assert.equal(captured(), before);
    assert.equal(errors.length, 1);
    assert.match(errors[0], /nothing was captured/);
    assert.ok(errors.pop().includes(`“${title}”`), title);
  }

  // A capture starting with a link of its own counts only for the active context.
  store.set("brainnotes.activeContext", hub("Work").uri);
  selected = "[[Garden]] call bank";
  await ext.captureSelection();
  assert.match(captured(), /\[\[Work\]\] \[\[Garden\]\] call bank$/m);
  for (const [title, count] of [["Work", 4], ["Garden", 0], ["Work]] [[Garden", 0]]) {
    assert.equal((await contextItem(title)).tooltip, `${title}\n${count} captures in the inbox.`);
    await registered["brainnotes.showContextCaptures"](await contextItem(title));
    assert.equal((await rows()).includes("[[Work]] [[Garden]] call bank"), title === "Work", title);
  }
  await registered["brainnotes.showAllCaptures"]();
  fs.writeFileSync(path.join(vault, "Inbox.md"), before);

  selected = "call bank";
  store.set("brainnotes.activeContext", hub("Tax return").uri);
  await ext.captureSelection();
  assert.match(captured(), /^- (\S+ \S+ )?\[\[Tax return\]\] call bank$/m);
  for (const [title, count, listed] of [["Tax return", "1 capture", ["[[Tax return]] call bank"]], ["Tax  return", "0 captures", []]]) {
    assert.equal((await contextItem(title)).tooltip, `${title}\n${count} in the inbox.`);
    await registered["brainnotes.showContextCaptures"](await contextItem(title));
    const [first, ...others] = await rows();
    assert.equal(first, `Captures for ${title} — select to show all`);
    assert.deepEqual(others.filter((label) => label.startsWith("[[")), listed);
  }
  await registered["brainnotes.showAllCaptures"]();

  // The context menu selects Triage, reveals it and lists only that context's captures.
  await registered["brainnotes.showContextCaptures"](await contextItem("Work"));
  assert.equal(store.get("brainnotes.vault.tab"), "Triage");
  assert.equal(executed.at(-1), "brainnotes.vault.focus");
  const header = "Captures for Work — select to show all";
  const shown = await rows();
  assert.equal(shown[0], header);
  assert.deepEqual(shown.slice(1).sort(), ["[[Work]] call Ana", "[[Work]] two lines", "[[Work|the job]] aliased"]);
  assert.equal((await inbox()).description, "3", "the first row is not counted");

  // Selecting the first row shows everything again.
  await commands.executeCommand((await inbox()).groupChildren[0].command.command);
  assert.equal((await rows()).length, 7);

  // An empty or missing inbox keeps that row, so a later unrelated capture is not hidden.
  const inboxFile = path.join(vault, "Inbox.md");
  const full = captured();
  for (const [message, empty] of [
    ["No captures under ## Captures.", () => fs.writeFileSync(inboxFile, "## Captures\n")],
    ["The inbox note does not exist yet.", () => fs.rmSync(inboxFile)],
  ]) {
    empty();
    await registered["brainnotes.showContextCaptures"](await contextItem("Work"));
    const group = await inbox();
    assert.deepEqual(group.groupChildren.map((i) => i.label), [header, message]);
    assert.equal(group.description, "0");
    await commands.executeCommand(group.groupChildren[0].command.command);
    assert.deepEqual(await rows(), [message]);
    fs.writeFileSync(inboxFile, "## Captures\n\n- unrelated idea\n");
    assert.deepEqual(await rows(), ["unrelated idea"]);
  }
  fs.writeFileSync(inboxFile, full);

  // Finishing another context keeps the filter; finishing its own clears it.
  await registered["brainnotes.showContextCaptures"](await contextItem("Work"));
  await registered["brainnotes.finishContext"](await contextItem("Garden"));
  assert.equal((await rows())[0], header);
  await registered["brainnotes.finishContext"](await contextItem("Work"));
  assert.equal((await rows()).length, 7);
  assert.deepEqual(errors, []);
});

test("only titles whose link survives the capture writer can tag captures", () => {
  const { canTagCaptures } = loadExtension({}, {}, {}, "./contexts.js");
  for (const title of ["Work", "Tax return 2026", "Été"]) assert.ok(canTagCaptures(title), title);
  for (const title of ["Tax  return", "Tax\u00a0return", "Tax\u0085return", "Work|home", "Work]] home", "Work]", "C#", "Work#Plan", "[draft", "Work]] [[Garden"]) {
    assert.ok(!canTagCaptures(title), title);
  }
});

test("a capture counts for a context only by one whole leading link to it", () => {
  const { contextCaptures } = loadExtension({}, {}, {}, "./contexts.js");
  const counts = (text, title) => contextCaptures([{ text }], title).length === 1;
  for (const text of ["[[Work]] call", "[[Work|job]] call", "[[Work]] [[Garden]] call"]) {
    assert.ok(counts(text, "Work"), text);
    for (const title of ["Garden", "Work]] [[Garden", "Work|job"]) assert.ok(!counts(text, title), `${title}: ${text}`);
  }
  for (const text of ["see [[Work]]", "[[Workshop]] call", "[[Work#Plan]] call", "[[Work| [[Garden]] call"]) assert.ok(!counts(text, "Work"), text);
  assert.ok(!counts("[[Work#Plan]] call", "Work#Plan"));
  assert.ok(!counts("[[[draft]] call", "[draft"));
});

test("Review Contexts… walks the contexts, stale ones first", { timeout: 90_000 }, async (t) => {
  const seeded = (step, days, past = "") => `---\ncontext_next: ${step}\ncontext_trail: ["${daysAgo(days)}: ${step}"${past}]\n---\n`;
  const files = {
    "brainnotes.toml": "[capture]\ninbox_note = \"Inbox.md\"\nheading = \"## Captures\"\n",
    "Inbox.md": "## Captures\n\n- [[Old]] call Ana\n- loose idea\n",
    "Contexts/Alpha.md": seeded("plan", 0),
    "Contexts/Beta.md": seeded("wait", 1),
    "Contexts/Old.md": seeded("dig", 20),
    "Contexts/Older.md": seeded("weed", 30, `, "${daysAgo(40)}: rake", "${daysAgo(50)}: dig"`),
  };
  const { vault, client } = await startServer(t, files);
  const read = (rel) => fs.readFileSync(path.join(vault, rel), "utf8");
  const picks = []; // queued action labels; undefined is Escape
  const inputs = [];
  const confirms = [];
  const offered = [];
  const messages = [];
  const shown = [];
  const window = {
    tabGroups: { all: [], onDidChangeTabs() {} },
    async showQuickPick(items, options) {
      offered.push({ title: options.title, items });
      assert.ok(picks.length > 0, `unexpected pick: ${options.title}`);
      const label = picks.shift();
      if (label === undefined) return undefined;
      const pick = items.find((i) => i.label === label);
      assert.ok(pick, `no ${label} in ${options.title}`);
      return pick;
    },
    async showInputBox() { return inputs.shift(); },
    async showWarningMessage() { return confirms.shift(); },
    showInformationMessage(message) { messages.push(message); return new Promise(() => {}); }, // never dismissed
    createStatusBarItem() { return { show() {}, hide() {} }; },
    createTreeView() { return {}; },
    showErrorMessage(message) { throw new Error(message); },
  };
  const workspace = { getConfiguration: () => ({ get: (key) => (key === "contexts.staleDays" ? 14 : undefined) }) };
  const registered = {};
  const commands = { registerCommand: (name, fn) => { registered[name] = fn; } };
  const { registerContexts } = loadExtension(window, workspace, { Uri, TabInputText, commands }, "./contexts.js");
  registerContexts({ subscriptions: [], workspaceState: { get: (_k, d) => d, update: async () => {} } }, {
    NoteView: class { refresh() {} },
    noteItem: (note) => ({ note }), messageItem: (text) => ({ text }), groupItem: (label) => ({ label }),
    request: (m, p) => client.sendRequest(m, p),
    runCommand: async (command, arg) => { await client.sendRequest("workspace/executeCommand", { command, arguments: [arg] }); return true; },
    loadPinned: async () => [], activeNoteUri: () => undefined, showCaptures: async (hub) => { shown.push(hub.title); },
  });
  const review = async (...actions) => {
    offered.length = 0;
    messages.length = 0;
    picks.push(...actions);
    await registered["brainnotes.reviewContexts"]();
    assert.equal(picks.length, 0, "every queued action was used");
    return offered.map((o) => o.title);
  };
  const contextFiles = Object.keys(files).filter((rel) => rel.startsWith("Contexts/"));

  // Stale ones come first, the oldest step first, then the view's order. Skipping writes nothing.
  assert.deepEqual(await review("Skip", "Skip", "Skip", "Skip"),
    ["Review 1 of 4: Older", "Review 2 of 4: Old", "Review 3 of 4: Alpha", "Review 4 of 4: Beta"]);
  assert.deepEqual(messages, ["Reviewed 4 of 4 contexts: 0 updated, 0 finished."]);
  for (const rel of contextFiles) assert.equal(read(rel), files[rel]);
  const [older, old, alpha, beta] = offered.map((o) => o.items);
  assert.deepEqual(older.map((i) => i.label), ["Update next step…", "Show captures (0)", "Finish…", "Skip"]);
  // The past steps are shown, newest first, without being choices.
  assert.equal(older[3].detail, `Trail: ${daysAgo(40)}: rake · ${daysAgo(50)}: dig`);
  assert.ok(!alpha[3].detail, "no past steps, no trail");
  assert.deepEqual([older, alpha, beta].map((i) => [i[0].detail, i[0].description]),
    [["weed", "set 30 days ago"], ["plan", "set today"], ["wait", "set 1 day ago"]]);
  assert.equal(old[1].label, "Show captures (1)");

  // Escape on the actions stops there.
  assert.deepEqual(await review("Skip", undefined), ["Review 1 of 4: Older", "Review 2 of 4: Old"]);
  assert.deepEqual(messages, ["Reviewed 1 of 4 contexts: 0 updated, 0 finished."]);

  // Escape in the step prompt and a declined finish return to the same context. An update is recorded in the trail; a finish archives the note.
  inputs.push(undefined, "prune");
  confirms.push(undefined, "Finish");
  assert.deepEqual(
    await review("Update next step…", "Update next step…", "Finish…", "Finish…", "Skip", "Skip"),
    [...Array(2).fill("Review 1 of 4: Older"), ...Array(2).fill("Review 2 of 4: Old"), "Review 3 of 4: Alpha", "Review 4 of 4: Beta"]);
  assert.deepEqual(messages, ["Reviewed 4 of 4 contexts: 1 updated, 1 finished."]);
  const { contexts } = await client.sendRequest("bn/contexts", {});
  assert.deepEqual(contexts.map((c) => c.hub.title), ["Alpha", "Beta", "Older"]);
  assert.deepEqual(contexts[2].trail, [`${daysAgo(0)}: prune`, `${daysAgo(30)}: weed`, `${daysAgo(40)}: rake`, `${daysAgo(50)}: dig`]);
  assert.ok(!fs.existsSync(path.join(vault, "Contexts/Old.md")) && fs.existsSync(path.join(vault, "Archive/Contexts/Old.md")), "archived");

  // The updated context is no longer stale. Showing captures ends the review.
  assert.deepEqual(await review("Show captures (0)"), ["Review 1 of 3: Alpha"]);
  assert.deepEqual(shown, ["Alpha"]);
  assert.deepEqual(messages, ["Reviewed 1 of 3 contexts: 0 updated, 0 finished."]);

  // With no contexts left it says so and stops.
  for (const c of contexts) await client.sendRequest("workspace/executeCommand", { command: "bn.archiveNote", arguments: [{ uri: c.hub.uri }] });
  assert.deepEqual(await review(), []);
  assert.deepEqual(messages, ["There are no contexts to review."]);
});
