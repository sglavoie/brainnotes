// Brain Notes for VS Code: a thin client for `bn lsp`. Every feature comes from
// the language server. This file starts it, follows the notifications it sends
// after a write (so the editor shows the renamed or created note), implements
// the few commands that open an editor view rather than write (the backlinks
// peek, the file-under-hub picker, the undo confirmation), and draws the
// Related, Unlinked Mentions, Unfiled and Brief views from the server's bn/*
// requests. Writes always go back to the server
// through workspace/executeCommand, so bn journals them.
"use strict";

const fs = require("fs");
const vscode = require("vscode");
const { LanguageClient } = require("vscode-languageclient/node");

let client;
const views = [];

function serverOptions() {
  const config = vscode.workspace.getConfiguration("brainnotes");
  const folder = vscode.workspace.workspaceFolders?.[0]?.uri.fsPath;
  const vault = config.get("vault") || folder;
  const args = vault ? ["--vault", vault, "lsp"] : ["lsp"];
  return { command: config.get("path") || "bn", args, options: { cwd: folder } };
}

function clientOptions() {
  return {
    // brainnotes.toml is included only for completing template names under
    // [new.routes]; the server answers nothing else for it.
    documentSelector: [
      { scheme: "file", language: "markdown" },
      { scheme: "file", pattern: "**/brainnotes.toml" },
    ],
    synchronize: {
      // Notes and configuration changed outside the editor: by the CLI, by sync,
      // by the browser. The server reloads its snapshot on these events.
      fileEvents: vscode.workspace.createFileSystemWatcher("**/*.{md,toml}"),
    },
  };
}

// runCommand asks the server to make a write, reporting a refusal.
async function runCommand(command, arg) {
  try {
    await client.sendRequest("workspace/executeCommand", { command, arguments: [arg] });
    refreshViews();
    return true;
  } catch (err) {
    vscode.window.showErrorMessage(`Brain Notes: ${err.message}`);
    return false;
  }
}

// closeTabsFor closes every tab showing uri. After a rename the old file no
// longer exists, and a tab left on it would offer to recreate it on save.
async function closeTabsFor(uri) {
  const target = vscode.Uri.parse(uri).toString();
  const stale = [];
  for (const group of vscode.window.tabGroups.all) {
    for (const tab of group.tabs) {
      if (tab.input instanceof vscode.TabInputText && tab.input.uri.toString() === target) {
        stale.push(tab);
      }
    }
  }
  if (stale.length > 0) {
    await vscode.window.tabGroups.close(stale);
  }
}

async function onNoteRenamed({ oldUri, newUri }) {
  const old = vscode.Uri.parse(oldUri);
  const wasActive = vscode.window.activeTextEditor?.document.uri.toString() === old.toString();
  if (!fs.existsSync(old.fsPath)) {
    await closeTabsFor(oldUri);
  }
  if (wasActive) {
    await vscode.window.showTextDocument(vscode.Uri.parse(newUri));
  }
  refreshViews();
}

async function onNoteCreated({ uri }) {
  await vscode.window.showTextDocument(vscode.Uri.parse(uri), { preview: false });
  refreshViews();
}

// --- Commands the code lenses name ------------------------------------------

function toRange(r) {
  return new vscode.Range(r.start.line, r.start.character, r.end.line, r.end.character);
}

async function showBacklinks(uri, position, locations) {
  const locs = (locations || []).map((l) => new vscode.Location(vscode.Uri.parse(l.uri), toRange(l.range)));
  await vscode.commands.executeCommand(
    "editor.action.showReferences",
    vscode.Uri.parse(uri),
    new vscode.Position(position?.line || 0, position?.character || 0),
    locs,
  );
}

async function showRelated() {
  await vscode.commands.executeCommand("brainnotes.related.focus");
}

function activeNoteUri() {
  const editor = vscode.window.activeTextEditor;
  return editor && editor.document.languageId === "markdown" ? editor.document.uri.toString() : undefined;
}

// fileNote offers the hubs triage suggests, then every other hub, then the
// hub property, and files the note through bn.fileUnderHub.
async function fileNote(uriOrItem) {
  const uri = typeof uriOrItem === "string" ? uriOrItem : uriOrItem?.note?.uri || activeNoteUri();
  if (!uri) {
    return;
  }
  const answer = await client.sendRequest("bn/filingSuggestions", { textDocument: { uri } });
  const suggested = new Set(answer.suggestions.map((s) => s.rel_path));
  const picks = [
    ...answer.suggestions.map((s) => ({
      label: s.title, description: s.rel_path, detail: s.reasons.join(", "), hub: s.rel_path, property: s.property,
    })),
    ...answer.hubs
      .filter((h) => !suggested.has(h.rel_path))
      .map((h) => ({ label: h.title, description: h.rel_path, detail: h.connected ? "" : "not reached from Home", hub: h.rel_path })),
  ];
  if (picks.length === 0) {
    vscode.window.showInformationMessage("Brain Notes: the vault has no hubs to file under yet.");
    return;
  }
  const hub = await vscode.window.showQuickPick(picks, { placeHolder: "File under which hub?", matchOnDescription: true });
  if (!hub) {
    return;
  }
  let property = hub.property;
  if (!property) {
    property = answer.properties.length === 1
      ? answer.properties[0]
      : await vscode.window.showQuickPick(answer.properties, { placeHolder: `Add [[${hub.label}]] to which property?` });
  }
  if (property) {
    await runCommand("bn.fileUnderHub", { uri, hub: hub.hub, property });
  }
}

// --- Palette commands --------------------------------------------------------

async function newNote() {
  const { templates } = await client.sendRequest("bn/templates", {});
  if (templates.length === 0) {
    vscode.window.showInformationMessage("Brain Notes: no templates found in the templates folder.");
    return;
  }
  const template = await vscode.window.showQuickPick(templates, { placeHolder: "Template" });
  if (!template) {
    return;
  }
  const title = await vscode.window.showInputBox({ prompt: `Title of the new ${template} note` });
  if (title) {
    await runCommand("bn.newNote", { template, title });
  }
}

async function setProperty() {
  const uri = activeNoteUri();
  if (!uri) {
    return;
  }
  const key = await vscode.window.showInputBox({ prompt: "Property" });
  if (!key) {
    return;
  }
  const value = await vscode.window.showInputBox({ prompt: `Value of ${key} (coerced by its declared type)` });
  if (value !== undefined) {
    await runCommand("bn.setProperty", { uri, key, value });
  }
}

async function extractNote() {
  const editor = vscode.window.activeTextEditor;
  if (!editor || editor.selection.isEmpty) {
    vscode.window.showInformationMessage("Brain Notes: select the text to extract first.");
    return;
  }
  const firstLine = editor.document.getText(editor.selection).trim().split("\n")[0].replace(/[[\]#^|/\\:*?"<>]/g, " ");
  const title = await vscode.window.showInputBox({ prompt: "Title of the new note", value: firstLine.slice(0, 60).trim() });
  if (!title) {
    return;
  }
  const form = await vscode.window.showQuickPick(["Leave a link", "Leave an embed"], { placeHolder: "Replace the selection with" });
  if (!form) {
    return;
  }
  const s = editor.selection;
  await runCommand("bn.extractNote", {
    uri: editor.document.uri.toString(),
    range: { start: { line: s.start.line, character: s.start.character }, end: { line: s.end.line, character: s.end.character } },
    title,
    embed: form === "Leave an embed",
  });
}

async function pinNote() {
  const uri = activeNoteUri();
  if (uri) {
    await runCommand("bn.pinNote", { uri });
  }
}

// undo offers the recent journal entries, newest first, shows what restoring
// the chosen one changes (bn/undoPreview, the dry run), and only then asks the
// server to restore that same entry.
async function undo() {
  const history = await client.sendRequest("bn/history", {});
  if (history.length === 0) {
    vscode.window.showInformationMessage("Brain Notes: nothing to undo.");
    return;
  }
  const entry = await vscode.window.showQuickPick(
    history.map((e) => ({
      label: e.command,
      description: new Date(e.timestamp).toLocaleString(),
      detail: e.paths.join(", "),
      id: e.id,
    })),
    { placeHolder: "Undo which change? (most recent first)", matchOnDetail: true },
  );
  if (!entry) {
    return;
  }
  const preview = await client.sendRequest("bn/undoPreview", { entryId: entry.id });
  if (preview.blocked) {
    vscode.window.showWarningMessage(`Brain Notes: ${preview.blocked}`);
    return;
  }
  const lines = preview.changes.map((c) => `${c.path}: ${c.current} → ${c.restored}`);
  const choice = await vscode.window.showWarningMessage(
    `Undo "${preview.command}"?`,
    { modal: true, detail: lines.join("\n") },
    "Undo",
  );
  if (choice === "Undo") {
    await runCommand("bn.undo", { entryId: preview.entryId });
  }
}

// showMentions lists the places other notes name the active note without
// linking to it; picking one opens it on the mention, where a quick fix links it.
async function showMentions() {
  const uri = activeNoteUri();
  if (!uri) {
    return;
  }
  const mentions = await client.sendRequest("bn/mentions", { uri });
  if (mentions.length === 0) {
    vscode.window.showInformationMessage("Brain Notes: no unlinked mentions of this note.");
    return;
  }
  const pick = await vscode.window.showQuickPick(
    mentions.map((m) => ({ label: m.title, detail: m.line.trim(), mention: m })),
    { placeHolder: "Unlinked mentions of this note", matchOnDetail: true },
  );
  if (pick) {
    await openMention(pick.mention);
  }
}

function selectionRange(editor) {
  const s = editor.selection;
  return { start: { line: s.start.line, character: s.start.character }, end: { line: s.end.line, character: s.end.character } };
}

async function captureSelection() {
  const editor = vscode.window.activeTextEditor;
  const selected = editor && !editor.selection.isEmpty ? editor.document.getText(editor.selection) : "";
  const text = selected || (await vscode.window.showInputBox({ prompt: "Capture to the inbox" }));
  if (text) {
    await runCommand("bn.capture", { text });
  }
}

async function moveNote() {
  const uri = activeNoteUri();
  if (!uri) {
    return;
  }
  const folder = await vscode.window.showInputBox({ prompt: "Move to which folder? (vault-relative, empty for the root)" });
  if (folder !== undefined) {
    await runCommand("bn.moveNote", { uri, folder });
  }
}

// collectIntoThread adds the selection to an idea thread as a quoted passage.
async function collectIntoThread() {
  const editor = vscode.window.activeTextEditor;
  if (!editor || editor.selection.isEmpty) {
    vscode.window.showInformationMessage("Brain Notes: select the passage to collect first.");
    return;
  }
  const threads = await client.sendRequest("bn/threads", {});
  if (threads.length === 0) {
    vscode.window.showInformationMessage("Brain Notes: the vault has no idea threads yet.");
    return;
  }
  const thread = await vscode.window.showQuickPick(threads.map((t) => ({ label: t.title, uri: t.uri })), { placeHolder: "Collect into which thread?" });
  if (!thread) {
    return;
  }
  const group = await vscode.window.showQuickPick(["Evidence", "Counterexamples", "Still unclear"], { placeHolder: "As" });
  if (!group) {
    return;
  }
  const commentary = await vscode.window.showInputBox({ prompt: "Commentary (optional)" });
  if (commentary === undefined) {
    return;
  }
  await runCommand("bn.addToThread", {
    uri: editor.document.uri.toString(), range: selectionRange(editor), thread: thread.uri, group, commentary,
  });
}

// showContext opens the research packet `bn context` exports, read only.
async function showContext() {
  const uri = activeNoteUri();
  if (!uri) {
    return;
  }
  try {
    const { markdown } = await client.sendRequest("bn/context", { uri });
    const doc = await vscode.workspace.openTextDocument({ language: "markdown", content: markdown });
    await vscode.window.showTextDocument(doc, { preview: true, viewColumn: vscode.ViewColumn.Beside });
  } catch (err) {
    vscode.window.showErrorMessage(`Brain Notes: ${err.message}`);
  }
}

// searchNotes runs `bn search` over note bodies and opens the chosen match.
async function searchNotes() {
  const query = await vscode.window.showInputBox({ prompt: "Search note text" });
  if (!query) {
    return;
  }
  const hits = await client.sendRequest("bn/search", { query });
  if (hits.length === 0) {
    vscode.window.showInformationMessage(`Brain Notes: no note mentions "${query}".`);
    return;
  }
  const pick = await vscode.window.showQuickPick(
    hits.map((h) => ({ label: h.title, description: `line ${h.line + 1}`, detail: h.text.trim(), hit: h })),
    { placeHolder: `${hits.length} matching line(s)`, matchOnDetail: true },
  );
  if (pick) {
    const position = new vscode.Position(pick.hit.line, 0);
    await vscode.window.showTextDocument(vscode.Uri.parse(pick.hit.uri), { selection: new vscode.Range(position, position) });
  }
}

async function openMention(m) {
  await vscode.window.showTextDocument(vscode.Uri.parse(m.uri), { selection: toRange(m.range) });
}

// --- Views -------------------------------------------------------------------

function noteItem(note, description, contextValue) {
  const item = new vscode.TreeItem(note.title, vscode.TreeItemCollapsibleState.None);
  item.description = description;
  item.tooltip = note.relPath;
  item.resourceUri = vscode.Uri.parse(note.uri);
  item.contextValue = contextValue;
  item.command = { command: "vscode.open", title: "Open", arguments: [vscode.Uri.parse(note.uri)] };
  item.note = note;
  return item;
}

function messageItem(text) {
  const item = new vscode.TreeItem(text, vscode.TreeItemCollapsibleState.None);
  item.contextValue = "message";
  return item;
}

// NoteView is a flat tree filled by one server request.
class NoteView {
  constructor(load) {
    this.load = load;
    this.emitter = new vscode.EventEmitter();
    this.onDidChangeTreeData = this.emitter.event;
  }

  refresh() {
    this.emitter.fire();
  }

  getTreeItem(item) {
    return item;
  }

  async getChildren() {
    if (!client || !client.isRunning()) {
      return [messageItem("The language server is not running.")];
    }
    try {
      const items = await this.load();
      return items.length > 0 ? items : [messageItem("Nothing to show.")];
    } catch (err) {
      return [messageItem(err.message)];
    }
  }
}

async function loadRelated() {
  const uri = activeNoteUri();
  if (!uri) {
    return [messageItem("Open a note to see its related notes.")];
  }
  const result = await client.sendRequest("bn/related", { textDocument: { uri } });
  return result.notes.map((n) => {
    const item = noteItem(n, n.reasons.slice(0, 2).join(", "), "relatedNote");
    item.source = uri;
    return item;
  });
}

async function loadMentions() {
  const uri = activeNoteUri();
  if (!uri) {
    return [messageItem("Open a note to see where it is mentioned.")];
  }
  const mentions = await client.sendRequest("bn/mentions", { uri });
  return mentions.map((m) => {
    const item = new vscode.TreeItem(m.title, vscode.TreeItemCollapsibleState.None);
    item.description = m.line.trim();
    item.tooltip = m.line;
    item.resourceUri = vscode.Uri.parse(m.uri);
    item.contextValue = "mention";
    item.command = { command: "brainnotes.openMention", title: "Open", arguments: [m] };
    return item;
  });
}

async function loadUnfiled() {
  const result = await client.sendRequest("bn/unfiled", {});
  if (!result.active) {
    return [messageItem(result.message)];
  }
  const items = result.unfiled.map((n) => noteItem(n, n.detail, "unfiledNote"));
  for (const hub of result.disconnectedHubs) {
    items.push(noteItem(hub, `hub not reached from Home · ${hub.detail}`, "disconnectedHub"));
  }
  return items;
}

async function loadBrief() {
  const result = await client.sendRequest("bn/brief", {});
  if (result.cards.length === 0) {
    return [messageItem(result.message || "No Brief for today.")];
  }
  return result.cards.map((card) => {
    const label = card.candidate ? `${card.source.title} ↔ ${card.candidate.title}` : card.source.title;
    const item = noteItem({ ...card.source, title: label }, card.slot, "briefCard");
    item.tooltip = [card.explanation, card.excerpt].filter(Boolean).join("\n\n");
    return item;
  });
}

function refreshViews() {
  for (const view of views) {
    view.refresh();
  }
}

async function relatedFeedback(item, state) {
  const arg = { source: item.source, candidate: item.note.uri, state };
  if (state === "later") {
    const until = new Date(Date.now() + 7 * 24 * 3600 * 1000);
    arg.until = until.toISOString().slice(0, 10);
  }
  await runCommand("bn.relatedFeedback", arg);
}

// --- Lifecycle ---------------------------------------------------------------

async function start() {
  client = new LanguageClient("brainnotes", "Brain Notes", serverOptions(), clientOptions());
  await client.start();
  client.onNotification("bn/noteRenamed", onNoteRenamed);
  client.onNotification("bn/noteCreated", onNoteCreated);
  refreshViews();
}

function registerViews(context) {
  const related = new NoteView(loadRelated);
  const unfiled = new NoteView(loadUnfiled);
  const brief = new NoteView(loadBrief);
  const mentions = new NoteView(loadMentions);
  views.push(related, unfiled, brief, mentions);
  context.subscriptions.push(
    vscode.window.registerTreeDataProvider("brainnotes.related", related),
    vscode.window.registerTreeDataProvider("brainnotes.mentions", mentions),
    vscode.window.registerTreeDataProvider("brainnotes.unfiled", unfiled),
    vscode.window.registerTreeDataProvider("brainnotes.brief", brief),
    vscode.window.onDidChangeActiveTextEditor(() => {
      related.refresh();
      mentions.refresh();
    }),
    vscode.workspace.onDidSaveTextDocument(() => refreshViews()),
  );
}

async function activate(context) {
  const commands = {
    "brainnotes.restartServer": async () => {
      if (client) {
        await client.stop();
      }
      await start();
    },
    "brainnotes.showBacklinks": showBacklinks,
    "brainnotes.showRelated": showRelated,
    "brainnotes.fileNote": fileNote,
    "brainnotes.newNote": newNote,
    "brainnotes.setProperty": setProperty,
    "brainnotes.extractNote": extractNote,
    "brainnotes.pinNote": pinNote,
    "brainnotes.undo": undo,
    "brainnotes.showMentions": showMentions,
    "brainnotes.openMention": openMention,
    "brainnotes.captureSelection": captureSelection,
    "brainnotes.moveNote": moveNote,
    "brainnotes.collectIntoThread": collectIntoThread,
    "brainnotes.showContext": showContext,
    "brainnotes.searchNotes": searchNotes,
    "brainnotes.refreshViews": refreshViews,
    "brainnotes.relatedUseful": (item) => relatedFeedback(item, "useful"),
    "brainnotes.relatedDismiss": (item) => relatedFeedback(item, "dismissed"),
    "brainnotes.relatedLater": (item) => relatedFeedback(item, "later"),
  };
  for (const [name, fn] of Object.entries(commands)) {
    context.subscriptions.push(vscode.commands.registerCommand(name, fn));
  }
  registerViews(context);
  await start();
  // The API other extensions (and the in-editor tests) can read: the running
  // client and the views, in the order Related, Unfiled, Brief, Unlinked Mentions.
  return { client: () => client, views };
}

async function deactivate() {
  if (client) {
    await client.stop();
  }
}

module.exports = { activate, deactivate };
