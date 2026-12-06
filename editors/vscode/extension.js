// Brain Notes for VS Code: a thin client for `bn lsp`. Every feature comes from
// the language server; this file only starts it and follows the two
// notifications it sends after a write, so the editor shows the renamed or
// created note.
"use strict";

const fs = require("fs");
const vscode = require("vscode");
const { LanguageClient } = require("vscode-languageclient/node");

let client;

function serverOptions() {
  const config = vscode.workspace.getConfiguration("brainnotes");
  const folder = vscode.workspace.workspaceFolders?.[0]?.uri.fsPath;
  const vault = config.get("vault") || folder;
  const args = vault ? ["--vault", vault, "lsp"] : ["lsp"];
  return { command: config.get("path") || "bn", args, options: { cwd: folder } };
}

function clientOptions() {
  return {
    documentSelector: [{ scheme: "file", language: "markdown" }],
    synchronize: {
      // Notes and configuration changed outside the editor: by the CLI, by sync,
      // by the browser. The server reloads its snapshot on these events.
      fileEvents: vscode.workspace.createFileSystemWatcher("**/*.{md,toml}"),
    },
  };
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
}

async function onNoteCreated({ uri }) {
  await vscode.window.showTextDocument(vscode.Uri.parse(uri), { preview: false });
}

async function start() {
  client = new LanguageClient("brainnotes", "Brain Notes", serverOptions(), clientOptions());
  await client.start();
  client.onNotification("bn/noteRenamed", onNoteRenamed);
  client.onNotification("bn/noteCreated", onNoteCreated);
}

async function activate(context) {
  context.subscriptions.push(
    vscode.commands.registerCommand("brainnotes.restartServer", async () => {
      if (client) {
        await client.stop();
      }
      await start();
    }),
  );
  await start();
}

async function deactivate() {
  if (client) {
    await client.stop();
  }
}

module.exports = { activate, deactivate };
