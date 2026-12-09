"use strict";

const vscode = require("vscode");
const { previewLines } = require("./properties");

function selectedUris(clicked, selection) {
  const notes = selection?.length ? selection : [clicked];
  if (notes.some((uri) => uri?.scheme !== "file" || !/\.md$/i.test(uri.path))) {
    throw new Error("Select Markdown files in the vault.");
  }
  return notes.map((uri) => uri.toString());
}

function scopedPropertyCommands({ expression, request, runCommand, previewDialog, vaultRoot }) {
  async function results() {
    const result = await request("bn/query", { expr: expression() });
    if (!result.valid) throw new Error(result.error.message);
    return result.matches.map((n) => n.uri);
  }

  async function bulk(uris, unset = false) {
    if (!uris.length) return vscode.window.showInformationMessage("No notes in this selection.");
    let op = "unset";
    if (!unset) {
      const choice = await vscode.window.showQuickPick([
        { label: "Assign value", op: "set" }, { label: "Add list element", op: "add" },
        { label: "Remove list element", op: "remove" },
      ], { title: "Set Property" });
      if (!choice) return;
      op = choice.op;
    }
    const key = await vscode.window.showInputBox({ prompt: "Property name" });
    if (!key) return;
    const value = unset ? undefined : await vscode.window.showInputBox({ prompt: `Value for ${key}` });
    if (!unset && value === undefined) return;
    const preview = await request("bn/bulkPreview", { uris, op, key, value });
    await previewDialog(`Apply changes to ${key}?`, previewLines(preview),
      preview.receipt && (() => runCommand("bn.bulkApply", { receipt: preview.receipt })));
  }

  async function replace(scope) {
    const key = await vscode.window.showInputBox({ prompt: "Property name" });
    if (!key) return;
    const from = await vscode.window.showInputBox({ prompt: `Current value of ${key}` });
    if (from === undefined) return;
    const to = await vscode.window.showInputBox({ prompt: "Replacement value" });
    if (to === undefined) return;
    const preview = await request("bn/replacePreview", { key, from, to, ...scope });
    if (!preview.changed) return vscode.window.showInformationMessage("No matching property values to replace.");
    await previewDialog(`Replace values of ${key}?`, preview.text.split("\n"),
      () => runCommand("bn.replaceValues", { receipt: preview.receipt }));
  }

  async function replacePropertyValue() {
    const scope = await vscode.window.showQuickPick(["Whole vault", "Current query results", "Folder…"],
      { title: "Replace Property Value…", placeHolder: "Choose the notes to search" });
    if (scope === "Whole vault") return replace({});
    if (scope === "Current query results") return replace({ expr: expression() });
    if (scope !== "Folder…") return;
    const folder = await vscode.window.showOpenDialog({
      canSelectFiles: false, canSelectFolders: true, canSelectMany: false, defaultUri: vscode.Uri.file(vaultRoot()),
      openLabel: "Select folder",
    });
    if (folder?.length) return replace({ uris: await request("bn/folderNotes", { uri: folder[0].toString() }) });
  }

  return {
    setResultsProperty: async () => bulk(await results()),
    unsetResultsProperty: async () => bulk(await results(), true),
    replaceResultsValue: () => replace({ expr: expression() }),
    setSelectedProperty: (...args) => bulk(selectedUris(...args)),
    unsetSelectedProperty: (...args) => bulk(selectedUris(...args), true),
    replaceSelectedValue: (...args) => replace({ uris: selectedUris(...args) }),
    replacePropertyValue,
  };
}

module.exports = { scopedPropertyCommands };
