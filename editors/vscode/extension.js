// Brain Notes for VS Code: a thin client for `bn lsp`. Every feature comes from
// the language server. This file starts it, follows the notifications it sends
// after a write (so the editor shows the renamed, created or removed note),
// implements the few commands that open an editor view rather than write (the
// Note tabs, the file-under-hub picker, the undo, relink and synthesis
// confirmations, the attachment file picker), draws the Related, Unlinked
// Mentions, Unfiled, Brief, Saved Views, Home, Pinned, Backlinks and Daily Fixes
// views from the server's bn/* (Contexts lives in contexts.js)
// requests, and shows the vault's write status in the status bar. Writes always go back to the server
// through workspace/executeCommand, so bn journals them.
"use strict";

const { scopedPropertyCommands } = require("./scopedProperties");
const { registerProperties, registerPreviewDialog } = require("./properties");
const { registerContexts, contextCaptures, canTagCaptures } = require("./contexts");
const fs = require("fs");
const { openQueryEditor } = require("./queryEditor");
const path = require("path");
const vscode = require("vscode");
const { LanguageClient } = require("vscode-languageclient/node");

let client;
const views = [];
let statusItem;
let extensionUri;
let graphPanel;
let previewDialog;
let lastNoteColumn = vscode.ViewColumn.One;
let contexts;
let captureFilter; // the context (its note) whose captures Triage shows, or undefined for all

// noteEventsFeature tells the server this client follows bn/noteRenamed,
// bn/noteCreated and bn/noteRemoved itself, so it does not also send
// window/showDocument and open each note twice.
const noteEventsFeature = {
  fillClientCapabilities(capabilities) {
    capabilities.experimental = { ...(capabilities.experimental || {}), bnNoteEvents: true };
  },
  initialize() {},
  getState() {
    return { kind: "static" };
  },
  dispose() {},
};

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
    middleware: {
      workspace: {
        async didChangeWatchedFile(event, next) {
          await next(event);
          if (/\/brainnotes(?:\.local)?\.toml$/.test(event.uri)) refreshViews();
        },
      },
      // Code actions and lenses run their commands through here: save what the
      // server names, then send the command again.
      executeCommand: async (command, args) => {
        try {
          const result = await withSaveRetry(() => client.sendRequest("workspace/executeCommand", { command, arguments: args }));
          refreshViews();
          return result;
        } catch (err) {
          vscode.window.showErrorMessage(`Brain Notes: ${err.message}`);
        }
      },
      provideRenameEdits: (document, position, newName, token, next) =>
        withSaveRetry(() => next(document, position, newName, token)),
    },
    initializationOptions: { linkSuggestions: vscode.workspace.getConfiguration("brainnotes").get("linkSuggestions") },
    synchronize: {
      // Sync the section so the notification also carries an explicit false.
      configurationSection: "brainnotes",
      // Notes and configuration changed outside the editor: by the CLI, by sync,
      // by the browser. The server reloads its snapshot on these events.
      fileEvents: vscode.workspace.createFileSystemWatcher("**/*.{md,toml}"),
    },
  };
}

// withSaveRetry runs a write. When the server refuses it because open notes
// have unsaved changes (error data code "unsaved"), it saves the notes the
// refusal names and runs the write once more: the write happens on disk, so
// the saved text is what it must see.
async function withSaveRetry(send) {
  try {
    return await send();
  } catch (err) {
    const uris = err?.data?.code === "unsaved" ? err.data.uris || [] : [];
    if (uris.length === 0) {
      throw err;
    }
    const wanted = new Set(uris.map((u) => vscode.Uri.parse(u).toString()));
    const docs = vscode.workspace.textDocuments.filter((d) => wanted.has(d.uri.toString()));
    const saved = await Promise.all(docs.map((d) => d.save()));
    if (docs.length !== wanted.size || saved.includes(false)) {
      throw err;
    }
    return await send();
  }
}

// runCommand asks the server to make a write, reporting a refusal.
async function runCommand(command, arg) {
  try {
    await withSaveRetry(() => client.sendRequest("workspace/executeCommand", { command, arguments: [arg] }));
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

async function onNoteRemoved({ uri }) {
  await closeTabsFor(uri);
  refreshViews();
}

// --- Commands the code lenses name ------------------------------------------

function toRange(r) {
  return new vscode.Range(r.start.line, r.start.character, r.end.line, r.end.character);
}

async function showTab(view, name) {
  await vscode.commands.executeCommand(`brainnotes.${view}.tab.${name}`);
  await vscode.commands.executeCommand(`brainnotes.${view}.focus`);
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

// pinNote pins the active note or, from the Always group, a note picked from
// the vault (the active one first, pinned ones left out).
async function pinNote(group) {
  const uri = group?.contextValue === "alwaysGroup" ? await pickNoteToPin(group) : activeNoteUri();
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
  if (entry) {
    await undoEntry(entry.id);
  }
}

// undoEntry shows what restoring one journal entry changes, then restores it.
async function undoEntry(id) {
  const preview = await client.sendRequest("bn/undoPreview", { entryId: id });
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

function selectionRange(editor) {
  const s = editor.selection;
  return { start: { line: s.start.line, character: s.start.character }, end: { line: s.end.line, character: s.end.character } };
}

// captureSelection captures the selection, or typed text, to the inbox. While a
// context is active the entry starts with a link to it, which tags it.
async function captureSelection() {
  const editor = vscode.window.activeTextEditor;
  const selected = editor && !editor.selection.isEmpty ? editor.document.getText(editor.selection) : "";
  let hub;
  try {
    hub = await contexts?.activeHub();
  } catch (err) {
    vscode.window.showErrorMessage("Brain Notes: nothing was captured. A context is active, but its name could not be read " +
      `to tag the capture: ${err.message}. Try again.`);
    return;
  }
  if (hub && !canTagCaptures(hub.title)) {
    vscode.window.showErrorMessage(`Brain Notes: nothing was captured. Captures cannot be tagged with the context “${hub.title}”: ` +
      "its title has repeated or special spaces, “[”, “]”, “|” or “#”. Rename its note or switch context, then capture again.");
    return;
  }
  const prompt = `Capture to the inbox${hub ? `, tagged ${hub.title}` : ""}`;
  const text = selected || (await vscode.window.showInputBox({ prompt }));
  if (text) {
    // Blank text goes untagged, so the server still refuses it.
    await runCommand("bn.capture", { text: hub && text.trim() ? `[[${hub.title}]] ${text}` : text });
  }
}

// linkSelection turns the selected text into a link to a picked note,
// through the same journaled writer as linking an unlinked mention.
async function linkSelection() {
  const editor = vscode.window.activeTextEditor;
  const text = editor && !editor.selection.isEmpty ? editor.document.getText(editor.selection) : "";
  if (!text || text.includes("\n")) {
    vscode.window.showInformationMessage("Brain Notes: select the text to link first, on one line.");
    return;
  }
  const { matches } = await client.sendRequest("bn/query", { expr: "", all: true });
  const self = editor.document.uri.toString();
  const notes = matches.filter((n) => vscode.Uri.parse(n.uri).toString() !== self);
  const shared = new Set(notes.map((n) => n.title).filter((t, i, all) => all.indexOf(t) !== i));
  const needle = text.toLowerCase();
  const rank = (n) => (n.title.toLowerCase() === needle ? 0 : n.title.toLowerCase().includes(needle) ? 1 : 2);
  const pick = await vscode.window.showQuickPick(
    notes.sort((a, b) => rank(a) - rank(b)).map((n) => ({ label: n.title, description: n.relPath, note: n })),
    { placeHolder: `Link “${text}” to which note?`, matchOnDescription: true },
  );
  if (!pick) {
    return;
  }
  // A shared title is named by its vault path, as [[ completion does.
  const target = shared.has(pick.note.title) ? pick.note.relPath.replace(/\.md$/i, "") : pick.note.title;
  const link = target === text ? `[[${target}]]` : `[[${target}|${text}]]`;
  const s = editor.selection;
  await runCommand("bn.linkMention", {
    uri: editor.document.uri.toString(), text, link,
    range: { start: { line: s.start.line, character: s.start.character }, end: { line: s.end.line, character: s.end.character } },
  });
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

// today opens today's daily note, creating it from its template first.
async function today() {
  await runCommand("bn.today", {});
}

async function pickNoteToPin(group) {
  const pinned = new Set(group.children.map((c) => c.note && vscode.Uri.parse(c.note.uri).toString()));
  const active = activeNoteUri();
  const { matches } = await client.sendRequest("bn/query", { expr: "", all: true });
  const notes = matches.filter((n) => !pinned.has(vscode.Uri.parse(n.uri).toString()))
    .sort((a, b) => (vscode.Uri.parse(b.uri).toString() === active) - (vscode.Uri.parse(a.uri).toString() === active));
  const pick = await vscode.window.showQuickPick(notes.map((n) => ({ label: n.title, description: n.relPath, uri: n.uri })),
    { placeHolder: "Pin which note to Always?", matchOnDescription: true });
  return pick?.uri;
}

// unpinNote unpins the right-clicked pinned note, or else the active one.
async function unpinNote(item) {
  const uri = item?.note?.uri || activeNoteUri();
  if (uri) {
    await runCommand("bn.unpinNote", { uri });
  }
}

async function unsetProperty() {
  const uri = activeNoteUri();
  if (!uri) {
    return;
  }
  const key = await vscode.window.showInputBox({ prompt: "Remove which property?" });
  if (key) {
    await runCommand("bn.unsetProperty", { uri, key });
  }
}

// removeNote moves the active note to Trash/ after a confirmation; bn undo
// restores it.
async function removeNote() {
  const uri = activeNoteUri();
  if (!uri) {
    return;
  }
  const rel = vscode.workspace.asRelativePath(vscode.Uri.parse(uri), false);
  const choice = await vscode.window.showWarningMessage(
    `Move ${rel} to Trash/?`,
    { modal: true, detail: "Links to it are left as they are. Brain Notes: Undo a Change… restores it." },
    "Move to Trash",
  );
  if (choice === "Move to Trash") {
    await runCommand("bn.removeNote", { uri });
  }
}

// archiveNote moves the active note to Archive/ after a confirmation. Every
// bn view skips Archive/, so restoring it means moving the file back out.
async function archiveNote() {
  const uri = activeNoteUri();
  if (!uri) {
    return;
  }
  const rel = vscode.workspace.asRelativePath(vscode.Uri.parse(uri), false);
  const choice = await vscode.window.showWarningMessage(
    `Archive ${rel}?`,
    {
      modal: true,
      detail: "It moves to Archive/ and disappears from search, the graph, links and completion. Links to it are left as they are. Move the file back out of Archive/ to restore it.",
    },
    "Archive",
  );
  if (choice === "Archive") {
    await runCommand("bn.archiveNote", { uri });
  }
}

// relinkVault shows what `bn relink` would rewrite across the vault and
// applies exactly that preview.
async function relinkVault() {
  const preview = await client.sendRequest("bn/relinkPreview", {});
  if (preview.files === 0) {
    vscode.window.showInformationMessage(
      `Brain Notes: no broken link has a safe rewrite${preview.skipped ? ` (${preview.skipped} need a manual fix)` : ""}.`,
    );
    return;
  }
  const choice = await vscode.window.showWarningMessage(
    `Relink ${preview.files} note(s)?`,
    { modal: true, detail: preview.text },
    "Relink",
  );
  if (choice === "Relink") {
    await runCommand("bn.relinkVault", { preview: preview.text });
  }
}

// attachFile files bytes into the vault and puts a reference to them at
// position, in one journaled save of the note.
async function attachFile(document, position, filename, bytes) {
  const result = await withSaveRetry(() => client.sendRequest("workspace/executeCommand", {
    command: "bn.addAttachment",
    arguments: [{
      uri: document.uri.toString(),
      position: { line: position.line, character: position.character },
      filename,
      data: Buffer.from(bytes).toString("base64"),
    }],
  }));
  return result.relPath;
}

// insertAttachment files a chosen file into the vault and puts a reference
// to it at the caret, in one journaled save of the note.
async function insertAttachment() {
  const editor = vscode.window.activeTextEditor;
  if (!editor || editor.document.languageId !== "markdown") {
    return;
  }
  const picked = await vscode.window.showOpenDialog({ canSelectMany: false, openLabel: "Attach" });
  if (!picked || picked.length === 0) {
    return;
  }
  const bytes = await vscode.workspace.fs.readFile(picked[0]);
  try {
    const relPath = await attachFile(editor.document, editor.selection.active, picked[0].path.split("/").pop(), bytes);
    vscode.window.showInformationMessage(`Brain Notes: attached ${relPath}`);
  } catch (err) {
    vscode.window.showErrorMessage(`Brain Notes: ${err.message}`);
  }
}

// --- Paste and drop ----------------------------------------------------------

function vaultRoot() {
  return vscode.workspace.getConfiguration("brainnotes").get("vault") || vscode.workspace.workspaceFolders?.[0]?.uri.fsPath;
}

function insideVault(uri) {
  const root = vaultRoot();
  if (!root || !uri || uri.scheme !== "file") {
    return false;
  }
  const rel = path.relative(root, uri.fsPath);
  return rel !== "" && !rel.startsWith("..") && !path.isAbsolute(rel);
}

// attachableFiles lists the pasted or dropped files bn should file: those from
// outside the vault, such as a screenshot on the clipboard or a file dragged in
// from the desktop. A vault file keeps VS Code's own link.
function attachableFiles(dataTransfer) {
  const files = [];
  dataTransfer.forEach((item) => {
    const file = item.asFile();
    if (file && !insideVault(file.uri)) {
      files.push(file);
    }
  });
  return files;
}

// AttachmentEdits offers "Attach with Brain Notes" on paste and drop. The
// write happens when the edit is applied (resolve), not when it is offered,
// and it is bn's own: the inserted text is empty, the server writes the
// reference and the file together, and the editor reloads the saved note.
class AttachmentEdits {
  constructor(kind, make) {
    this.kind = kind;
    this.make = make;
  }

  // The bytes are read here: VS Code drops the data transfer once the
  // provider returns, so resolve can no longer read it.
  async offer(document, position, dataTransfer) {
    const found = attachableFiles(dataTransfer);
    if (found.length === 0 || !client || !client.isRunning()) {
      return undefined;
    }
    const files = await Promise.all(found.map(async (file) => ({ name: file.name, bytes: await file.data() })));
    const edit = this.make(files.length === 1 ? `Attach ${files[0].name} with Brain Notes` : `Attach ${files.length} files with Brain Notes`);
    edit.attachment = { document, position, files };
    return edit;
  }

  async provideDocumentPasteEdits(document, ranges, dataTransfer) {
    const edit = await this.offer(document, ranges[0].start, dataTransfer);
    return edit ? [edit] : undefined;
  }

  provideDocumentDropEdits(document, position, dataTransfer) {
    return this.offer(document, position, dataTransfer);
  }

  resolveDocumentPasteEdit(edit) {
    return this.attach(edit);
  }

  resolveDocumentDropEdit(edit) {
    return this.attach(edit);
  }

  async attach(edit) {
    const { document, position, files } = edit.attachment;
    const attached = [];
    try {
      // Each file goes in at the same caret, so the last goes first and the
      // references read in the order given.
      for (const file of [...files].reverse()) {
        attached.unshift(await attachFile(document, position, file.name, file.bytes));
      }
      vscode.window.setStatusBarMessage(`Brain Notes: attached ${attached.join(", ")}`, 5000);
    } catch (err) {
      vscode.window.showErrorMessage(`Brain Notes: ${err.message}`);
    }
    return edit;
  }
}

function registerAttachmentEdits(context) {
  const kind = vscode.DocumentDropOrPasteEditKind.Empty.append("bn", "attachment");
  const selector = { scheme: "file", language: "markdown" };
  context.subscriptions.push(
    vscode.languages.registerDocumentPasteEditProvider(selector,
      new AttachmentEdits(kind, (title) => new vscode.DocumentPasteEdit("", title, kind)),
      { providedPasteEditKinds: [kind], pasteMimeTypes: ["files", "image/*"] }),
    vscode.languages.registerDocumentDropEditProvider(selector,
      new AttachmentEdits(kind, (title) => new vscode.DocumentDropEdit("", title, kind)),
      { providedDropEditKinds: [kind], dropMimeTypes: ["files"] }),
  );
}

// synthesize drafts a new note from the active note and related notes the
// user picks, shows the exact note it would create, and creates that note.
async function synthesize() {
  const editor = vscode.window.activeTextEditor;
  const anchor = activeNoteUri();
  if (!anchor) {
    return;
  }
  const related = await client.sendRequest("bn/related", { textDocument: { uri: anchor } });
  const supporters = await vscode.window.showQuickPick(
    related.notes.map((n) => ({ label: n.title, description: n.relPath, detail: n.reasons.slice(0, 2).join(", "), uri: n.uri })),
    { canPickMany: true, placeHolder: "Draw on which related notes? (the active note is always the first source)" },
  );
  if (!supporters) {
    return;
  }
  const title = await vscode.window.showInputBox({ prompt: "Title of the synthesis note" });
  if (!title) {
    return;
  }
  const selected = editor && !editor.selection.isEmpty ? editor.document.getText(editor.selection) : "";
  const draft = selected || (await vscode.window.showInputBox({ prompt: "Draft (select text first to use it as the draft)" }));
  if (!draft) {
    return;
  }
  await createSynthesis({ title, draft, sources: [anchor, ...supporters.map((s) => s.uri)] });
}

// createSynthesis shows the exact note a synthesis would create beside the
// editor and creates it once confirmed; the server then opens it.
async function createSynthesis(args) {
  let preview;
  try {
    preview = await client.sendRequest("bn/synthesisPreview", args);
  } catch (err) {
    vscode.window.showErrorMessage(`Brain Notes: ${err.message}`);
    return;
  }
  const doc = await vscode.workspace.openTextDocument({ language: "markdown", content: preview.markdown });
  await vscode.window.showTextDocument(doc, { preview: true, viewColumn: vscode.ViewColumn.Beside });
  const choice = await vscode.window.showInformationMessage(`Create ${preview.relPath} as shown?`, { modal: true }, "Create");
  if (choice === "Create") {
    await runCommand("bn.createSynthesis", { ...args, receipt: preview.receipt });
  }
}

// --- Markdown preview -------------------------------------------------------
//
// A markdown-it plugin that shows wikilinks, embeds and query blocks in VS
// Code's built-in preview as the browser shows them. markdown-it renders
// synchronously, so it reads bn/preview from a cache keyed by document URI
// and version: a render that finds the cache stale asks the server and
// renders what it has, and the answer refreshes the preview once.

const previews = new Map();
const previewRequests = new Set();

function previewData(env) {
  const uri = env?.currentDocument?.toString();
  if (!uri || !client || !client.isRunning()) {
    return undefined;
  }
  const version = vscode.workspace.textDocuments.find((d) => d.uri.toString() === uri)?.version ?? -1;
  const entry = previews.get(uri);
  if (!entry || entry.version !== version) {
    fetchPreview(uri, version);
  }
  return entry?.data;
}

function fetchPreview(uri, version) {
  const key = `${uri}@${version}`;
  if (previewRequests.has(key)) {
    return;
  }
  previewRequests.add(key);
  client.sendRequest("bn/preview", { uri })
    .then((data) => {
      const old = previews.get(uri);
      previews.set(uri, { version, data });
      if (!old || JSON.stringify(old.data) !== JSON.stringify(data)) {
        vscode.commands.executeCommand("markdown.preview.refresh");
      }
    }, () => {})
    .finally(() => previewRequests.delete(key));
}

// forgetPreviews drops every cached answer, so an embed of a note saved
// elsewhere shows its new text.
function forgetPreviews() {
  if (previews.size > 0) {
    previews.clear();
    vscode.commands.executeCommand("markdown.preview.refresh");
  }
}

function escapeHtml(text) {
  return String(text).replace(/[&<>"']/g, (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c]);
}

const imageTarget = /\.(png|jpe?g|gif|svg|webp|avif|bmp)$/i;

// wikilinkRule reads `[[...]]` and `![[...]]` into one bn_wikilink token.
function wikilinkRule(state, silent) {
  const src = state.src;
  const embed = src.charCodeAt(state.pos) === 0x21;
  const open = embed ? state.pos + 1 : state.pos;
  if (!src.startsWith("[[", open)) {
    return false;
  }
  const close = src.indexOf("]]", open + 2);
  const inner = close < 0 ? "" : src.slice(open + 2, close);
  if (!inner.trim() || /[[\]\n]/.test(inner)) {
    return false;
  }
  if (!silent) {
    const raw = `[[${inner}]]`;
    const token = state.push("bn_wikilink", "", 0);
    token.meta = { raw, inner, embed };
  }
  state.pos = close + 2;
  return true;
}

function linkText(inner) {
  const pipe = inner.search(/\\?\|/);
  return (pipe >= 0 ? inner.slice(inner.indexOf("|", pipe) + 1) : inner).trim();
}

function renderWikilink(meta, reason) {
  const text = escapeHtml(linkText(meta.inner));
  const link = meta.link;
  if (!link) {
    return `<span class="bn-link bn-pending">${text}</span>`;
  }
  if (link.kind === "media" && meta.embed && imageTarget.test(link.href)) {
    return `<img src="${escapeHtml(link.href)}" alt="${text}">`;
  }
  if (link.kind === "note" || link.kind === "media") {
    const title = reason ? ` title="${escapeHtml(`Embed shows as a link: ${reason}`)}"` : "";
    return `<a class="bn-link" href="${escapeHtml(link.href)}"${title}>${text}</a>`;
  }
  const why = link.kind === "ambiguous" ? "Several notes share this name" : "No note has this name";
  return `<span class="bn-link bn-${link.kind}" title="${why}">${text}</span>`;
}

// VS Code tokenizes without the document (env.currentDocument is unset) and
// caches the tokens per version, so parsing only marks bn syntax; renderers
// read bn/preview through the render env, which names the document.

// embedParagraph is the bn_embeds token a paragraph holding only block embeds
// becomes, or undefined for any other paragraph.
function embedParagraph(state, inline, at) {
  const children = inline.children || [];
  const onlyEmbeds = children.some((t) => t.type === "bn_wikilink") && children.every((t) =>
    (t.type === "bn_wikilink" && t.meta.embed) ||
    t.type === "softbreak" || (t.type === "text" && t.content.trim() === ""));
  if (!onlyEmbeds) {
    return undefined;
  }
  const t = new state.Token("bn_embeds", "", 0);
  t.block = true;
  t.map = at;
  t.children = children;
  return t;
}

// renderEmbeds shows each embed's text in a bn-embed block, or its link when
// the browser would show one; a paragraph with an embed bn/preview did not
// describe renders as a plain paragraph.
function renderEmbeds(md, token, options, env) {
  const data = previewData(env);
  const embeds = token.children.filter((t) => t.type === "bn_wikilink");
  if (!data || !embeds.every((t) => data.embeds[t.meta.raw])) {
    return `<p>${md.renderer.renderInline(token.children, options, env)}</p>\n`;
  }
  const seen = (env.bnSeen ||= {});
  let out = "";
  for (const t of embeds) {
    const index = seen[t.meta.raw] || 0;
    seen[t.meta.raw] = index + 1;
    const e = data.embeds[t.meta.raw][index];
    const meta = { ...t.meta, link: data.links?.[t.meta.raw] };
    if (!e || !e.markdown) {
      out += `<p>${renderWikilink(meta, e?.reason || "")}</p>\n`;
      continue;
    }
    // Its lines are the embedded note's, not this one's, and its own embeds and queries stay plain.
    const nested = { ...env, bnNested: true, bnSeen: {} };
    const tokens = md.parse(e.markdown, nested);
    tokens.forEach((n) => { n.map = null; });
    out += `<div class="bn-embed"><div class="bn-embed-title"><a href="${escapeHtml(e.href)}">${escapeHtml(e.title)}</a></div>\n`;
    out += md.renderer.render(tokens, options, nested);
    out += "</div>\n";
  }
  return out;
}

// bnTokens numbers the top-level query blocks, in the order bn/preview lists
// them, folds embed-only paragraphs into bn_embeds tokens, and marks the
// frontmatter. VS Code installs its front_matter renderer after this plugin,
// so replacing that rule would not last; a token of our own does.
function bnTokens() {
  return (state) => {
    if (state.env.bnNested) {
      return;
    }
    let query = 0;
    const out = [];
    const tokens = state.tokens;
    for (let i = 0; i < tokens.length; i++) {
      const t = tokens[i];
      if (t.type === "front_matter") {
        t.type = "bn_front_matter";
      }
      if (t.type === "fence" && t.info.trim().split(/\s+/)[0] === "bn-query" && t.level === 0) {
        t.meta = { ...t.meta, bnQuery: query++ };
      }
      if (t.type === "paragraph_open" && tokens[i + 1]?.type === "inline" && tokens[i + 2]?.type === "paragraph_close") {
        const replaced = embedParagraph(state, tokens[i + 1], t.map);
        if (replaced) {
          out.push(replaced);
          i += 2;
          continue;
        }
      }
      out.push(t);
    }
    state.tokens = out;
  };
}

function renderQuery(q) {
  if (q.error) {
    return `<div class="bn-query bn-query-error">${escapeHtml(q.error)}</div>\n`;
  }
  if (q.notes.length === 0) {
    return `<div class="bn-query"><em>No notes match.</em></div>\n`;
  }
  const items = q.notes.map((n) => `<li><a class="bn-link" href="${escapeHtml(n.href)}">${escapeHtml(n.title)}</a>${n.next ? ` <span class="bn-query-next">→ ${escapeHtml(n.next)}</span>` : ""}</li>`);
  const more = q.total > q.notes.length ? `<p class="bn-query-more">and ${q.total - q.notes.length} more</p>` : "";
  return `<div class="bn-query"><ul>${items.join("")}</ul>${more}</div>\n`;
}

function extendMarkdownIt(md) {
  md.inline.ruler.before("link", "bn_wikilink", wikilinkRule);
  md.core.ruler.push("bn_tokens", bnTokens());
  md.renderer.rules.bn_wikilink = (tokens, idx, _options, env) => {
    const meta = tokens[idx].meta;
    return renderWikilink({ ...meta, link: previewData(env)?.links?.[meta.raw] }, "");
  };
  md.renderer.rules.bn_embeds = (tokens, idx, options, env) => renderEmbeds(md, tokens[idx], options, env);
  // Home is read as a page, so its frontmatter stays out of the preview.
  md.renderer.rules.bn_front_matter = (tokens, idx, options, env, self) =>
    previewData(env)?.home ? "" : self.rules.front_matter(tokens, idx, options, env, self);
  const fence = md.renderer.rules.fence;
  md.renderer.rules.fence = (tokens, idx, options, env, self) => {
    const i = tokens[idx].meta?.bnQuery;
    const q = i === undefined || env.bnNested ? undefined : previewData(env)?.queries?.[i];
    return q ? renderQuery(q) : fence(tokens, idx, options, env, self);
  };
  return md;
}

// --- Local graph ------------------------------------------------------------

// showGraph opens the Local Graph beside the editor: the active note and the
// notes within two links of it (bn/neighbourhood). It follows the active note.
async function showGraph() {
  if (graphPanel) {
    graphPanel.reveal(vscode.ViewColumn.Beside, true);
  } else {
    const media = vscode.Uri.joinPath(extensionUri, "media");
    graphPanel = vscode.window.createWebviewPanel("brainnotes.graph", "Local Graph",
      { viewColumn: vscode.ViewColumn.Beside, preserveFocus: true },
      { enableScripts: true, localResourceRoots: [media] });
    graphPanel.webview.html = graphHtml(graphPanel.webview, media);
    graphPanel.onDidDispose(() => { graphPanel = undefined; });
    graphPanel.webview.onDidReceiveMessage((m) => {
      if (m.open) {
        vscode.window.showTextDocument(vscode.Uri.parse(m.open), { viewColumn: lastNoteColumn });
      } else if (m.ready) {
        refreshGraph();
      }
    });
  }
  await refreshGraph();
}

async function refreshGraph() {
  const uri = activeNoteUri();
  if (!graphPanel || !uri || !client || !client.isRunning()) {
    return; // focus on the graph itself leaves no active editor: keep the last graph
  }
  try {
    const graph = await client.sendRequest("bn/neighbourhood", { uri });
    graphPanel?.webview.postMessage({ graph });
  } catch (err) {
    vscode.window.setStatusBarMessage(`Brain Notes: ${err.message}`, 5000);
  }
}

function graphHtml(webview, media) {
  const nonce = Array.from({ length: 32 }, () => Math.floor(Math.random() * 36).toString(36)).join("");
  const script = webview.asWebviewUri(vscode.Uri.joinPath(media, "graph.js"));
  const style = webview.asWebviewUri(vscode.Uri.joinPath(media, "graph.css"));
  return `<!DOCTYPE html>
<html lang="en">
<head>
<meta charset="UTF-8">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src ${webview.cspSource}; script-src 'nonce-${nonce}';">
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<link rel="stylesheet" href="${style}">
<title>Local Graph</title>
</head>
<body>
<p id="status" role="status">Loading…</p>
<svg id="graph" aria-label="Notes linked to the active note"></svg>
<script nonce="${nonce}" src="${script}"></script>
</body>
</html>`;
}

// --- Status bar --------------------------------------------------------------

async function refreshStatus() {
  if (!statusItem || !client || !client.isRunning()) {
    return;
  }
  try {
    const status = await client.sendRequest("bn/status", {});
    await vscode.commands.executeCommand("setContext", "brainnotes.vaultWritable", status.writable);
    const icon = !status.writable ? "$(lock)" : status.checkpoint ? "$(debug-pause)" : status.sync.needsPerson ? "$(warning)" : "$(notebook)";
    statusItem.text = `${icon} bn`;
    statusItem.tooltip = [status.summary, ...status.sync.problems || []].join("\n");
    statusItem.backgroundColor = !status.writable || status.sync.needsPerson
      ? new vscode.ThemeColor("statusBarItem.warningBackground")
      : undefined;
    statusItem.show();
  } catch (err) {
    statusItem.text = "$(error) bn";
    statusItem.tooltip = err.message;
    statusItem.show();
  }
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

  async getChildren(parent) {
    if (parent) {
      return parent.children || [];
    }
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

function dailyNoteItem(today) {
  if (!today) {
    return messageItem("Create a daily template to use today's note.");
  }
  const item = messageItem("Today's note");
  item.resourceUri = vscode.Uri.parse(today.uri);
  item.tooltip = item.resourceUri.fsPath;
  if (today.exists) {
    item.command = { command: "vscode.open", title: "Open", arguments: [item.resourceUri] };
  } else if (today.refused) {
    item.description = today.refused;
  } else {
    item.description = "Create from daily template";
    item.command = { command: "brainnotes.today", title: "Create today's note" };
  }
  return item;
}

async function loadToday() {
  const { today, touched, openLoops, inbox } = await client.sendRequest("bn/todayPanel", {});
  const focus = await contexts?.todayItem();
  const items = [
    ...(focus ? [focus] : []),
    dailyNoteItem(today),
    groupItem("Touched today", String(touched.length),
      touched.map((n) => noteItem(n, n.journaled ? "Journaled" : n.relPath))),
    groupItem("Open loops", `${openLoops.notes.length} / ${openLoops.maxWip}`,
      openLoops.configured ? openLoops.notes.map((n) => noteItem(n, n.relPath))
        : [messageItem("Set [cockpit] wip_statuses to track open loops.")]),
  ];
  if (inbox) {
    const item = messageItem(`Inbox (${inbox.count})`);
    item.command = { command: "brainnotes.showTriage", title: "Show Triage" };
    items.push(item);
  }
  return items;
}

async function loadBrief() {
  const result = await client.sendRequest("bn/brief", {});
  const items = result.cards.map((card) => {
    const label = card.candidate ? `${card.source.title} ↔ ${card.candidate.title}` : card.source.title;
    const item = noteItem({ ...card.source, title: label }, card.slot, card.pair ? "briefConnectCard" : "briefCard");
    item.tooltip = briefTooltip(card);
    item.command = { command: "brainnotes.openBriefCard", title: "Open", arguments: [item] };
    item.card = card;
    return item;
  });
  for (const slot of result.unavailable || []) {
    const item = messageItem(slot.message);
    item.description = slot.slot;
    items.push(item);
  }
  if (result.message) {
    items.push(messageItem(result.message));
  }
  return items.length > 0 ? items : [messageItem("No Brief for today.")];
}

// briefTooltip answers "Why this note?" as the browser's card does: the
// reason, where the note is, and what ranked it.
function briefTooltip(card) {
  const tip = new vscode.MarkdownString();
  tip.appendText(card.explanation || "");
  const where = card.candidate ? `${card.source.relPath} ↔ ${card.candidate.relPath}` : card.source.relPath;
  tip.appendMarkdown("\n\n");
  tip.appendText(where);
  const why = [card.relationship, card.bridge && `via ${card.bridge}`, ...(card.reasons || [])].filter(Boolean);
  if (why.length > 0) {
    tip.appendMarkdown("\n\n");
    tip.appendText(why.join(" · "));
  }
  if (card.excerpt) {
    tip.appendMarkdown("\n\n---\n\n");
    tip.appendText(card.excerpt);
  }
  return tip;
}

// exploreConnection opens a Connect card's two notes side by side, each at
// its passage about the connection. Like the browser's explorer it records
// no open.
async function exploreConnection(item) {
  const [source, candidate] = item.card.pair;
  await vscode.window.showTextDocument(vscode.Uri.parse(source.uri), { selection: toRange(source.range), viewColumn: vscode.ViewColumn.One });
  await vscode.window.showTextDocument(vscode.Uri.parse(candidate.uri), { selection: toRange(candidate.range), viewColumn: vscode.ViewColumn.Two });
}

// connectionThought writes a thought about a Connect card's two notes as a
// new note citing both, through the synthesis preview: thought first, then a
// title suggested from its first sentence. The note opens to keep writing.
async function connectionThought(item) {
  const { source, candidate } = item.card;
  const draft = await vscode.window.showInputBox({ prompt: `Your thought about ${source.title} ↔ ${candidate.title}` });
  if (!draft) {
    return;
  }
  const suggested = draft.split(/(?<=[.!?])\s/)[0].replace(/[.!?]$/, "").slice(0, 80);
  const title = await vscode.window.showInputBox({ prompt: "Title of the new note", value: suggested });
  if (!title) {
    return;
  }
  await createSynthesis({ title, draft, sources: [source.uri, candidate.uri] });
}

// openBriefCard opens the card's note (Continue at the passage it quotes)
// and records the open for the Brief's activity, as the browser does. The
// record is best-effort: a vault that refuses writes still opens the note.
async function openBriefCard(item) {
  const open = item.card.open;
  await vscode.commands.executeCommand("vscode.open", vscode.Uri.parse(open.uri), { selection: toRange(open.range) });
  client.sendRequest("workspace/executeCommand", { command: "bn.briefOpen", arguments: [{ id: item.card.id }] }).catch(() => {});
}

function groupItem(label, description, children, contextValue) {
  const item = new vscode.TreeItem(label, children.length > 0
    ? vscode.TreeItemCollapsibleState.Expanded
    : vscode.TreeItemCollapsibleState.None);
  item.description = description;
  item.contextValue = contextValue || "group";
  item.children = children;
  return item;
}

function openAt(uri, range) {
  return { command: "vscode.open", title: "Open", arguments: [vscode.Uri.parse(uri), { selection: toRange(range) }] };
}

// loadHome lists Home, the inbox, and each query block in Home with its
// matches, as the note page shows them.
async function loadHome() {
  const result = await client.sendRequest("bn/home", {});
  const items = [];
  if (result.home) {
    items.push(noteItem(result.home, "Home", "homeNote"));
  }
  if (result.inbox) {
    items.push(noteItem(result.inbox, "Inbox", "inboxNote"));
  }
  if (!result.active) {
    items.push(messageItem(result.message));
  }
  for (const section of result.sections) {
    const children = section.error
      ? [messageItem(section.error)]
      : section.notes.map((n) => noteItem(n, n.detail ? `→ ${n.detail}` : n.relPath, "homeSectionNote"));
    const shown = section.notes.length < section.total ? `${section.notes.length} of ${section.total}` : `${section.total}`;
    const item = groupItem(section.title, section.error ? "error" : shown, children, "homeSection");
    item.command = openAt(result.home.uri, { start: { line: section.line, character: 0 }, end: { line: section.line, character: 0 } });
    items.push(item);
  }
  return items;
}

async function loadPinned() {
  const notes = await client.sendRequest("bn/pinned", {});
  return notes.map((n) => noteItem(n, n.detail, "pinnedNote"));
}

// loadBacklinks groups the links to the active note by the note they sit
// in, each shown with its line.
async function loadBacklinks() {
  const uri = activeNoteUri();
  if (!uri) {
    return [messageItem("Open a note to see its backlinks.")];
  }
  const links = await client.sendRequest("bn/backlinks", { uri });
  const byNote = new Map();
  for (const link of links) {
    if (!byNote.has(link.uri)) {
      byNote.set(link.uri, { note: link, lines: [] });
    }
    const line = new vscode.TreeItem(link.line.trim(), vscode.TreeItemCollapsibleState.None);
    line.tooltip = link.line;
    line.command = openAt(link.uri, link.range);
    line.contextValue = "backlinkLine";
    byNote.get(link.uri).lines.push(line);
  }
  return [...byNote.values()].map(({ note, lines }) => {
    const item = groupItem(note.title, note.relPath, lines, "backlinkNote");
    item.resourceUri = vscode.Uri.parse(note.uri);
    item.command = { command: "vscode.open", title: "Open", arguments: [vscode.Uri.parse(note.uri)] };
    return item;
  });
}

// loadFixes lists the Daily Fixes tasks; each expands to the notes it names,
// and Fix… offers its actions.
async function loadFixes() {
  const tasks = await client.sendRequest("bn/fixes", {});
  return tasks.map((t) => {
    const item = groupItem(t.summary, t.kind, t.notes.map((n) => noteItem(n, n.detail, "fixNote")), "fixTask");
    item.collapsibleState = vscode.TreeItemCollapsibleState.Collapsed;
    item.task = t;
    return item;
  });
}

async function fixTask(item) {
  const task = item?.task;
  if (!task) {
    return;
  }
  const pick = await vscode.window.showQuickPick(task.actions.map((a) => ({ label: a.title, action: a.action })), { placeHolder: task.summary });
  if (pick) {
    await runCommand("bn.cockpitTask", { taskId: task.taskId, action: pick.action });
  }
}

// loadTasks lists every unchecked task in the vault, grouped by note.
async function loadTasks() {
  const notes = await client.sendRequest("bn/tasks", {});
  return notes.map((note, i) => collapsedAfterFirst(i, groupItem(note.title, String(note.tasks.length), note.tasks.map((task) => {
    const item = new vscode.TreeItem(task.text || "(empty task)", vscode.TreeItemCollapsibleState.None);
    item.description = `line ${task.line + 1}`;
    item.tooltip = note.relPath;
    item.contextValue = "openTask";
    item.command = openAt(note.uri, { start: { line: task.line, character: 0 }, end: { line: task.line, character: 0 } });
    item.taskArgs = { uri: note.uri, line: task.line, done: true };
    return item;
  }))));
}

// A vault can hold hundreds of open tasks; only the latest note starts open.
function collapsedAfterFirst(i, item) {
  if (i > 0) {
    item.collapsibleState = vscode.TreeItemCollapsibleState.Collapsed;
  }
  return item;
}

async function tickTask(item) {
  if (item?.taskArgs) {
    await runCommand("bn.toggleTask", item.taskArgs);
  }
}

// nextStep asks for the step after a listed note's current one and saves it.
async function nextStep(item) {
  const text = await vscode.window.showInputBox({ prompt: `Next step of ${item.note.title}`, value: item.note.next || "" });
  if (text?.trim()) {
    await runCommand("bn.nextStep", { uri: item.note.uri, text });
  }
}

// completeNote marks a listed note finished, which takes it off the lists.
async function completeNote(item) {
  if (await runCommand("bn.completeNote", { uri: item.note.uri })) {
    vscode.window.setStatusBarMessage(`Completed ${item.note.title}. Brain Notes: Undo brings it back.`, 8000);
  }
}

// filterCaptures makes Triage's inbox show one context's captures, or all of
// them when hub is undefined.
function filterCaptures(hub) {
  captureFilter = hub;
  refreshViews();
}

async function showContextCaptures(hub) {
  filterCaptures(hub);
  await showTab("vault", "Triage");
}

// loadInbox lists the capture inbox's entries, or those of the context being
// filtered on; New Note… and Append to Note… act on them.
async function loadInbox() {
  const inbox = await client.sendRequest("bn/inbox", {});
  if (!inbox.configured) {
    return [messageItem("Set [capture] inbox_note and heading to triage captures.")];
  }
  const header = [];
  if (captureFilter) {
    const all = messageItem(`Captures for ${captureFilter.title} — select to show all`);
    all.iconPath = new vscode.ThemeIcon("filter");
    all.command = { command: "brainnotes.showAllCaptures", title: "Show All Captures" };
    header.push(all);
  }
  if (!inbox.exists) {
    return [...header, messageItem("The inbox note does not exist yet.")];
  }
  if (inbox.entries.length === 0) {
    return [...header, messageItem(`No captures under ${inbox.heading}.`)];
  }
  const entries = captureFilter ? contextCaptures(inbox.entries, captureFilter.title) : inbox.entries;
  return [...header, ...entries.map((entry) => {
    const item = new vscode.TreeItem(entry.text.split("\n")[0], vscode.TreeItemCollapsibleState.None);
    item.description = entry.capturedAt ? new Date(entry.capturedAt).toLocaleString() : "";
    item.tooltip = entry.text;
    item.contextValue = "inboxEntry";
    item.command = openAt(inbox.uri, { start: { line: entry.line, character: 0 }, end: { line: entry.line, character: 0 } });
    item.entry = entry;
    item.inboxUri = inbox.uri;
    return item;
  })];
}

function previewText(v) {
  return v.present ? v.text : "(absent)";
}

function inboxPreviewLines(preview) {
  return preview.notes.flatMap((n) => n.changes.map((c) => {
    const where = c.kind === "body" ? `line ${c.line}` : c.kind === "path" ? "path" : c.key;
    return `${n.rel_path}  ${where}: ${previewText(c.old)} → ${previewText(c.new)}`;
  }));
}

// inboxSplit previews an inbox split, confirms it and applies its receipt.
// It returns the apply result with the preview, or nothing when cancelled or
// refused. A stale entry refreshes the views so the user picks it again.
async function inboxSplit(title, params) {
  try {
    const preview = await client.sendRequest("bn/inboxPreview", params);
    let result;
    await previewDialog(title, inboxPreviewLines(preview), async () => {
      result = await withSaveRetry(() => client.sendRequest("workspace/executeCommand",
        { command: "bn.inboxApply", arguments: [{ receipt: preview.receipt }] }));
    });
    if (result) {
      refreshViews();
      return { ...result, preview };
    }
  } catch (err) {
    if (err?.data?.code === "preview_stale") {
      refreshViews();
      vscode.window.showWarningMessage("Brain Notes: The inbox changed; pick the entry again.");
    } else {
      vscode.window.showErrorMessage(`Brain Notes: ${err.message}`);
    }
  }
  return undefined;
}

async function inboxPromote(item) {
  const entry = item?.entry;
  if (!entry) {
    return;
  }
  const title = await vscode.window.showInputBox({ prompt: "Title of the new note", value: entry.suggestedTitle });
  if (!title) {
    return;
  }
  const folder = await vscode.window.showInputBox({ prompt: "Create in which folder? (vault-relative, empty for the root)" });
  if (folder === undefined) {
    return;
  }
  const result = await inboxSplit(`Move this capture into a new note “${title}”?`,
    { mode: "promote", fingerprint: entry.fingerprint, title, folder });
  if (!result) {
    return;
  }
  await vscode.window.showTextDocument(vscode.Uri.parse(result.uri), { preview: false });
  const { active } = await client.sendRequest("bn/unfiled", {});
  if (active && await vscode.window.showInformationMessage(`File “${title}” under a hub?`, "Yes", "Not now") === "Yes") {
    await fileNote(result.uri);
  }
}

// headingPicks lists the target's headings the append writer can address: it
// finds a section by level and title, so only the first of repeated headings
// and only titled ones are offered.
async function headingPicks(uri) {
  await vscode.workspace.openTextDocument(uri);
  const symbols = await client.sendRequest("textDocument/documentSymbol", { textDocument: { uri: uri.toString() } });
  const seen = new Set();
  const picks = [];
  const walk = (list) => {
    for (const s of list || []) {
      const title = s.name.trim();
      const key = `${s.detail} ${title.normalize("NFC").toLowerCase()}`;
      if (/^#{1,6}$/.test(s.detail || "") && title && !seen.has(key)) {
        seen.add(key);
        picks.push({ label: `${s.detail} ${title}`, heading: `${s.detail} ${title}` });
      }
      walk(s.children);
    }
  };
  walk(symbols);
  return picks;
}

// bodyOffset is the number of lines a note's frontmatter takes before its body.
function bodyOffset(text) {
  const lines = text.replace(/^﻿/, "").split("\n");
  const delim = (l) => /^---[ \t]*\r?$/.test(l);
  const end = delim(lines[0]) ? lines.findIndex((l, i) => i > 0 && delim(l)) : -1;
  return end < 0 ? 0 : end + 1;
}

// reloadedText returns the saved text of uri once its open document shows it:
// the heading pick opened the target, and a selection set before the reload
// from disk would shift with the inserted lines.
async function reloadedText(uri) {
  const disk = fs.readFileSync(uri.fsPath, "utf8");
  const doc = await vscode.workspace.openTextDocument(uri);
  if (doc.getText() !== disk) {
    await new Promise((resolve) => {
      const done = () => {
        clearTimeout(timer);
        sub.dispose();
        resolve();
      };
      const timer = setTimeout(done, 3000);
      const sub = vscode.workspace.onDidChangeTextDocument((e) => {
        if (e.document === doc && doc.getText() === disk) done();
      });
    });
  }
  return disk;
}

async function inboxAppend(item) {
  const entry = item?.entry;
  if (!entry) {
    return;
  }
  const { matches } = await client.sendRequest("bn/query", { expr: "", all: true });
  const note = await vscode.window.showQuickPick(
    matches.filter((n) => n.uri !== item.inboxUri).map((n) => ({ label: n.title, description: n.relPath, note: n })),
    { placeHolder: "Append this capture to which note?", matchOnDescription: true },
  );
  if (!note) {
    return;
  }
  const uri = vscode.Uri.parse(note.note.uri);
  const heading = await vscode.window.showQuickPick([{ label: "End of note", heading: "" }, ...await headingPicks(uri)],
    { placeHolder: `Append to which part of ${note.label}?` });
  if (!heading) {
    return;
  }
  const result = await inboxSplit(`Append this capture to “${note.label}”${heading.heading ? ` under ${heading.heading}` : ""}?`,
    { mode: "append", fingerprint: entry.fingerprint, target: note.note.uri, targetHeading: heading.heading });
  if (!result) {
    return;
  }
  const target = vscode.Uri.parse(result.uri);
  // The capture is the last body change; a created heading precedes it.
  const bodyLine = result.preview.notes[1].changes.filter((c) => c.kind === "body").pop()?.line || 1;
  const line = bodyOffset(await reloadedText(target)) + bodyLine - 1;
  const at = new vscode.Range(line, 0, line, 0);
  const editor = await vscode.window.showTextDocument(target, { selection: at, preview: false });
  editor.revealRange(at, vscode.TextEditorRevealType.InCenterIfOutsideViewport);
}

// SavedViewsView lists the [[views]] in brainnotes.toml; each expands to the
// notes it selects, run by the CLI.
class SavedViewsView {
  constructor() {
    this.emitter = new vscode.EventEmitter();
    this.onDidChangeTreeData = this.emitter.event;
  }

  refresh() {
    this.emitter.fire();
  }

  getTreeItem(item) {
    return item;
  }

  async getChildren(parent) {
    if (!client || !client.isRunning()) {
      return [messageItem("The language server is not running.")];
    }
    try {
      if (parent) {
        const notes = await client.sendRequest("bn/viewNotes", { name: parent.viewName });
        return notes.length > 0 ? notes.map((n) => noteItem(n, n.relPath, "viewNote")) : [messageItem("No notes match.")];
      }
      const saved = await client.sendRequest("bn/views", {});
      if (saved.length === 0) {
        return [messageItem("No [[views]] in brainnotes.toml.")];
      }
      return saved.map((v) => {
        const broken = v.status !== "ok";
        const item = new vscode.TreeItem(v.name, broken ? vscode.TreeItemCollapsibleState.None : vscode.TreeItemCollapsibleState.Collapsed);
        item.description = broken ? v.error : v.description;
        item.tooltip = v.query;
        item.contextValue = broken ? "brokenView" : "savedView";
        item.viewName = v.name;
        return item;
      });
    } catch (err) {
      return [messageItem(err.message)];
    }
  }
}

// GroupsView shows other providers' top-level items under one counted group
// each; expanding an item asks the provider it came from, so lazy children
// (saved views) still load on demand.
class GroupsView {
  constructor(groups) {
    this.groups = groups;
    this.emitter = new vscode.EventEmitter();
    this.onDidChangeTreeData = this.emitter.event;
    for (const { provider } of groups) {
      provider.onDidChangeTreeData(() => this.emitter.fire());
    }
  }

  getTreeItem(item) {
    return item;
  }

  async getChildren(parent) {
    if (parent?.groupChildren) {
      return parent.groupChildren;
    }
    if (parent) {
      return tagOrigin(await parent.origin.getChildren(parent), parent.origin);
    }
    return Promise.all(this.groups.map(async ({ label, provider, collapsed }) => {
      const children = tagOrigin(await provider.getChildren(), provider);
      const item = groupItem(label, String(children.filter((c) => c.contextValue !== "message").length), []);
      item.collapsibleState = collapsed ? vscode.TreeItemCollapsibleState.Collapsed : vscode.TreeItemCollapsibleState.Expanded;
      item.groupChildren = children;
      return item;
    }));
  }
}

function tagOrigin(items, origin) {
  for (const item of items) {
    item.origin = origin;
  }
  return items;
}

function refreshViews() {
  for (const view of views) {
    view.refresh();
  }
  refreshStatus();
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
  client.registerFeature(noteEventsFeature);
  await client.start();
  client.onNotification("bn/noteRenamed", onNoteRenamed);
  client.onNotification("bn/noteCreated", onNoteCreated);
  client.onNotification("bn/noteRemoved", onNoteRemoved);
  refreshViews();
}

function registerTabbedView(context, id, tabs) {
  const key = `${id}.tab`;
  const saved = context.workspaceState.get(key);
  let active = Object.hasOwn(tabs, saved) ? saved : Object.keys(tabs)[0];
  const changes = new vscode.EventEmitter();
  const view = vscode.window.createTreeView(id, {
    treeDataProvider: {
      onDidChangeTreeData: changes.event,
      getChildren: (parent) => tabs[active].getChildren(parent),
      getTreeItem: (item) => tabs[active].getTreeItem(item),
    },
    // Notes drag out as file URIs, which the Contexts view and editors take.
    dragAndDropController: {
      dragMimeTypes: ["text/uri-list"],
      dropMimeTypes: [],
      handleDrag(items, data) {
        const uris = items.filter((i) => i.note?.uri).map((i) => i.note.uri);
        if (uris.length > 0) data.set("text/uri-list", new vscode.DataTransferItem(uris.join("\r\n")));
      },
    },
    canSelectMany: true,
  });
  context.subscriptions.push(view, changes);
  for (const provider of new Set(Object.values(tabs))) {
    context.subscriptions.push(provider.onDidChangeTreeData((item) => {
      if (tabs[active] === provider) {
        changes.fire(item);
      }
    }));
  }
  for (const name of Object.keys(tabs)) {
    const command = `${key}.${name}`;
    const select = () => {
      if (active === name) {
        return;
      }
      active = name;
      view.description = name;
      changes.fire();
      return Promise.all([
        vscode.commands.executeCommand("setContext", key, name),
        context.workspaceState.update(key, name),
      ]);
    };
    context.subscriptions.push(
      vscode.commands.registerCommand(command, select),
      vscode.commands.registerCommand(`${command}.selected`, select),
    );
  }
  view.description = active;
  return vscode.commands.executeCommand("setContext", key, active);
}

function registerQueryView(context, savedViews, previewDialog) {
  const historyKey = "brainnotes.recentQueries";
  const recents = () => context.workspaceState.get(historyKey, []);
  let base = recents()[0] || "";
  let facets = [];
  let panel;
  const request = (method, params) => client.sendRequest(method, params);
  const expression = () => facets.length ? [base && `(${base})`, ...facets].filter(Boolean).join(" and ") : base;

  function bucket(field, value, count) {
    const atom = /^[a-z0-9_]+$/i.test(value) && !/^(and|or|not)$/i.test(value)
      ? value : `"${value.replace(/["\\]/g, "\\$&")}"`;
    const term = `${field}:${atom}`;
    const selected = facets.includes(term);
    const item = messageItem(value);
    item.description = `(${count})`;
    item.tooltip = `${selected ? "Remove" : "Add"} ${term}`;
    if (selected) item.iconPath = new vscode.ThemeIcon("check");
    item.command = { command: "brainnotes.toggleQueryFacet", title: item.tooltip, arguments: [term] };
    return item;
  }

  const view = new NoteView(async () => {
    const expr = expression();
    const first = messageItem(expr || "Edit Query…");
    first.contextValue = "queryExpression";
    first.command = { command: "brainnotes.editQuery", title: "Edit Query…" };
    const { matches, facets: fields, error } = await request("bn/query", { expr });
    if (error) return [first, messageItem(error.message)];
    const groups = fields.filter((field) => field.values.length).map(({ field, values }) => {
      const item = groupItem(field, "", values.map(({ value, count }) => bucket(field, value, count)));
      item.collapsibleState = vscode.TreeItemCollapsibleState.Collapsed;
      return item;
    });
    return [first, groupItem("Facets", "", groups), groupItem("Results", String(matches.length),
      matches.map((n) => noteItem(n, undefined, "queryResult")), "queryResults")];
  });

  const commands = {
    ...scopedPropertyCommands({ expression, request, runCommand, previewDialog, vaultRoot }),
    editQuery() {
      if (panel) return panel.reveal();
      panel = openQueryEditor(context, expression(), recents(), request, async (expr) => {
        if (expr.trim()) await context.workspaceState.update(historyKey, [expr, ...recents().filter((q) => q !== expr)].slice(0, 10));
        base = expr;
        facets = [];
        view.refresh();
      });
      panel.onDidDispose(() => { panel = undefined; });
    },
    toggleQueryFacet(term) {
      facets = facets.includes(term) ? facets.filter((t) => t !== term) : [...facets, term];
      view.refresh();
    },
    async copyQueryLinks() {
      const result = await request("bn/query", { expr: expression() });
      if (!result.valid) throw new Error(result.error.message);
      await vscode.env.clipboard.writeText(result.matches.map((n) => `[[${n.linkTarget || n.title}]]`).join("\n"));
    },
    async insertQueryBlock() {
      const editor = vscode.window.activeTextEditor;
      if (!editor || editor.document.languageId !== "markdown") throw new Error("Open a Markdown editor to insert the query block.");
      const expr = expression();
      if (!expr.trim()) throw new Error("Enter a query first.");
      const pos = editor.selection.active;
      const line = editor.document.lineAt(pos.line);
      const before = pos.character ? "\n" : "";
      const after = pos.character < line.text.length || pos.line === editor.document.lineCount - 1 ? "\n" : "";
      // At the beginning of a block these field names introduce block options.
      const body = /^\s*(sort|limit|title|view)\s*:/i.test(expr) ? `(${expr})` : expr;
      const block = before + "```bn-query\n" + body + "\n```" + after;
      if (!await editor.edit((edit) => edit.insert(pos, block))) throw new Error("The editor could not insert the block.");
    },
    async saveQueryView() {
      const expr = expression();
      if (!expr.trim()) throw new Error("Enter a query first.");
      const name = await vscode.window.showInputBox({ prompt: "Save query as view", placeHolder: "View name" });
      if (!name?.trim()) return;
      const save = (arg) => withSaveRetry(() => request("workspace/executeCommand", { command: "bn.saveView", arguments: [arg] }));
      try {
        await save({ name, expr });
      } catch (err) {
        if (err.data?.code !== "duplicateView") throw err;
        const choice = await vscode.window.showWarningMessage(`Replace saved view “${name}”?`,
          { modal: true, detail: err.data.diff }, "Replace");
        if (choice !== "Replace") return;
        await save({ name, expr, replace: true, receipt: err.data.receipt });
      }
      savedViews.refresh();
      refreshStatus();
    },
  };
  for (const [name, fn] of Object.entries(commands)) {
    context.subscriptions.push(vscode.commands.registerCommand(`brainnotes.${name}`, async (...args) => {
      try {
        await fn(...args);
      } catch (err) {
        vscode.window.showErrorMessage(`Brain Notes: ${err.message}`);
      }
    }));
  }
  return view;
}

function registerViews(context) {
  const today = new NoteView(loadToday);
  const related = new NoteView(loadRelated);
  const unfiled = new NoteView(loadUnfiled);
  const brief = new NoteView(loadBrief);
  const mentions = new NoteView(loadMentions);
  const savedViews = new SavedViewsView();
  previewDialog = registerPreviewDialog(context);
  const query = registerQueryView(context, savedViews, previewDialog);
  const properties = registerProperties(context, { NoteView, noteItem, request: (method, params) => client.sendRequest(method, params), runCommand, previewDialog });
  const home = new NoteView(loadHome);
  const pinned = new NoteView(loadPinned);
  const backlinks = new NoteView(loadBacklinks);
  const fixes = new NoteView(loadFixes);
  const inbox = new NoteView(loadInbox);
  const tasks = new NoteView(loadTasks);
  const triage = new GroupsView([
    { label: "Inbox", provider: inbox },
    { label: "Unfiled", provider: unfiled },
    { label: "Fixes", provider: fixes, collapsed: true },
  ]);
  const library = new GroupsView([
    { label: "Pinned", provider: pinned },
    { label: "Saved views", provider: savedViews },
  ]);
  contexts = registerContexts(context, {
    NoteView, noteItem, messageItem, groupItem, request: (method, params) => client.sendRequest(method, params),
    runCommand, loadPinned, activeNoteUri, showCaptures: showContextCaptures,
    onFinish: (hub) => {
      if (captureFilter?.uri === hub.uri) filterCaptures(undefined);
    },
  });
  context.subscriptions.push(vscode.commands.registerCommand("brainnotes.showAllCaptures", () => filterCaptures(undefined)));
  views.push(related, unfiled, brief, mentions, savedViews, home, pinned, backlinks, fixes, today, query, properties, inbox, tasks, contexts.view);
  context.subscriptions.push(
    vscode.window.onDidChangeActiveTextEditor((editor) => {
      if (editor?.document.languageId === "markdown" && editor.viewColumn) {
        lastNoteColumn = editor.viewColumn;
      }
      related.refresh();
      mentions.refresh();
      backlinks.refresh();
      refreshGraph();
    }),
    vscode.window.onDidChangeWindowState(({ focused }) => {
      if (focused) today.refresh();
    }),
    vscode.workspace.onDidSaveTextDocument(() => {
      refreshViews();
      forgetPreviews();
      refreshGraph();
    }),
  );
  return Promise.all([
    registerTabbedView(context, "brainnotes.today", { Today: today, Brief: brief, Home: home, Tasks: tasks }),
    registerTabbedView(context, "brainnotes.note", { Backlinks: backlinks, Related: related, Mentions: mentions }),
    registerTabbedView(context, "brainnotes.vault", { Triage: triage, Library: library, Query: query, Properties: properties }),
  ]);
}

async function offerMarkdownSuggestions(context) {
  const folder = vscode.workspace.workspaceFolders?.[0];
  const key = "brainnotes.offeredMarkdownSuggestions";
  if (!folder || context.workspaceState.get(key) || !vscode.workspace.getConfiguration("brainnotes").get("linkSuggestions")) {
    return;
  }
  const scope = { uri: folder.uri, languageId: "markdown" };
  const editor = vscode.workspace.getConfiguration("editor", scope);
  const setting = "quickSuggestions";
  const current = editor.get(setting);
  if (current !== false && current?.other !== false && current?.other !== "off") {
    return;
  }
  await context.workspaceState.update(key, true);
  const enable = "Enable in this workspace";
  const choice = await vscode.window.showInformationMessage("Show note links as you type in Markdown prose?", enable);
  if (choice === enable) {
    const previous = editor.inspect(setting)?.workspaceLanguageValue;
    await editor.update(setting, { ...previous, other: "on" }, vscode.ConfigurationTarget.Workspace, true);
  }
}

async function activate(context) {
  extensionUri = context.extensionUri;
  const commands = {
    "brainnotes.restartServer": async () => {
      if (client) {
        await client.stop();
      }
      await start();
    },
    "brainnotes.showBacklinks": () => showTab("note", "Backlinks"),
    "brainnotes.showRelated": () => showTab("note", "Related"),
    "brainnotes.showTriage": () => showTab("vault", "Triage"),
    "brainnotes.fileNote": fileNote,
    "brainnotes.newNote": newNote,
    "brainnotes.setProperty": setProperty,
    "brainnotes.extractNote": extractNote,
    "brainnotes.pinNote": pinNote,
    "brainnotes.undo": undo,
    "brainnotes.showMentions": () => showTab("note", "Mentions"),
    "brainnotes.openMention": openMention,
    "brainnotes.captureSelection": captureSelection,
    "brainnotes.linkSelection": linkSelection,
    "brainnotes.moveNote": moveNote,
    "brainnotes.collectIntoThread": collectIntoThread,
    "brainnotes.showContext": showContext,
    "brainnotes.searchNotes": searchNotes,
    "brainnotes.today": today,
    "brainnotes.unpinNote": unpinNote,
    "brainnotes.unsetProperty": unsetProperty,
    "brainnotes.removeNote": removeNote,
    "brainnotes.archiveNote": archiveNote,
    "brainnotes.relinkVault": relinkVault,
    "brainnotes.insertAttachment": insertAttachment,
    "brainnotes.synthesize": synthesize,
    "brainnotes.refreshViews": refreshViews,
    "brainnotes.fixTask": fixTask,
    "brainnotes.tickTask": tickTask,
    "brainnotes.nextStep": nextStep,
    "brainnotes.completeNote": completeNote,
    "brainnotes.inboxPromote": inboxPromote,
    "brainnotes.inboxAppend": inboxAppend,
    "brainnotes.showGraph": showGraph,
    "brainnotes.openPreview": (item) => vscode.commands.executeCommand("markdown.showPreviewToSide", vscode.Uri.parse(item.note.uri)),
    "brainnotes.openBriefCard": openBriefCard,
    "brainnotes.briefAnother": (item) => runCommand("bn.briefAnother", { id: item.card.id }),
    "brainnotes.exploreConnection": exploreConnection,
    "brainnotes.connectionThought": connectionThought,
    "brainnotes.relatedUseful": (item) => relatedFeedback(item, "useful"),
    "brainnotes.relatedDismiss": (item) => relatedFeedback(item, "dismissed"),
    "brainnotes.relatedLater": (item) => relatedFeedback(item, "later"),
  };
  for (const [name, fn] of Object.entries(commands)) {
    context.subscriptions.push(vscode.commands.registerCommand(name, fn));
  }
  await registerViews(context);
  registerAttachmentEdits(context);
  statusItem = vscode.window.createStatusBarItem(vscode.StatusBarAlignment.Left, 0);
  statusItem.command = "brainnotes.refreshViews";
  const statusTimer = setInterval(refreshStatus, 60 * 1000);
  context.subscriptions.push(statusItem, { dispose: () => clearInterval(statusTimer) });
  await start();
  offerMarkdownSuggestions(context).catch((err) => vscode.window.showErrorMessage(`Brain Notes: ${err.message}`));
  // The API other extensions (and the in-editor tests) can read: the running
  // client and the views, in the order Related, Unfiled, Brief, Unlinked
  // Mentions, Saved Views, Home, Pinned, Backlinks, Daily Fixes, Today, Query, Properties, Inbox, Tasks, Contexts.
  return { client: () => client, views, extendMarkdownIt };
}

async function deactivate() {
  if (client) {
    await client.stop();
  }
}

// __test lets inbox.test.cjs drive production commands against a real server.
module.exports = { activate, deactivate, __test: { registerViews, captureSelection, inboxAppend, pinNote, loadBrief, openBriefCard, connectionThought, extendMarkdownIt, loadHome, nextStep, completeNote, setClient: (c) => { client = c; } } };
