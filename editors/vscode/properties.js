"use strict";

const vscode = require("vscode");

const kinds = ["string", "wikilink", "date", "datetime", "int", "float", "bool"];
const typed = ({ kind, text }) => ({ kind, text });
const pick = (items, title) => vscode.window.showQuickPick(items, { title });

async function definitionFor(key, previous = {}) {
  const first = previous.items || previous.type || "string";
  const type = await pick([first, ...kinds.filter((k) => k !== first)], `Type for ${key}`);
  if (!type) return;
  const list = await pick(previous.type === "list" ? ["List", "Scalar"] : ["Scalar", "List"], "Value shape");
  if (!list) return;
  const required = await pick(previous.required ? ["Required", "Optional"] : ["Optional", "Required"], "Presence");
  if (!required) return;
  const allowed = await vscode.window.showInputBox({
    prompt: "Allowed values as a JSON array of strings, or leave empty for any value",
    value: previous.allowed?.length ? JSON.stringify(previous.allowed) : "",
    validateInput(text) {
      if (!text.trim()) return;
      try {
        const values = JSON.parse(text);
        if (Array.isArray(values) && values.every((v) => typeof v === "string")) return;
      } catch {}
      return 'Use an array such as ["draft", "done"].';
    },
  });
  if (allowed === undefined) return;
  return { type: list === "List" ? "list" : type, items: list === "List" ? type : "",
    required: required === "Required", allowed: allowed.trim() ? JSON.parse(allowed) : [] };
}

async function replacement(item, merge, request) {
  const key = item.property.key;
  let values;
  if (merge) {
    const buckets = await request("bn/propertyDetail", { key });
    const choices = buckets.filter((b) => b.value.supported).map(({ value, count }) => ({
      label: value.text || '""', description: `${value.kind} · ${count}`, value,
    }));
    const selection = await vscode.window.showQuickPick(choices, {
      title: "Merge Values into…", placeHolder: "Select two or more source values", canPickMany: true,
    });
    if (!selection) return;
    if (selection.length < 2) throw new Error("Select at least two values to merge.");
    values = selection.map((v) => typed(v.value));
  } else {
    values = [typed(item.value)];
  }
  const types = [...new Set(values.map((v) => v.kind))];
  const kind = types.length === 1 ? types[0] : await pick(types, "Target value type");
  if (!kind) return;
  const text = await vscode.window.showInputBox({ prompt: `New ${kind} value for ${key}`, value: merge ? "" : values[0].text });
  if (text === undefined) return;
  return { action: merge ? "merge-values" : "rename-value", key, from: merge ? values : values[0], to: { kind, text } };
}

function previewLines(preview) {
  const value = (v) => v.present ? v.text : "(absent)";
  const lines = preview.notes.flatMap((n) => n.changes.map((c) =>
    `${n.rel_path}  ${c.key}: ${value(c.old)} → ${value(c.new)}`));
  if (preview.diff?.length) lines.push("brainnotes.toml", ...preview.diff.map((d) => `${d.Kind} ${d.Text}`));
  for (const b of preview.blockers || []) lines.push([b.rel_path, b.detail].filter(Boolean).join("  "));
  return lines;
}

function registerPreviewDialog(context) {
  const documents = new Map();
  let sequence = 0;
  const scheme = "brainnotes-property-preview";
  context.subscriptions.push(
    vscode.workspace.registerTextDocumentContentProvider(scheme, { provideTextDocumentContent: (uri) => documents.get(uri.toString()) }),
    vscode.workspace.onDidCloseTextDocument((doc) => documents.delete(doc.uri.toString())),
  );

  return async (title, lines, apply) => {
    if (!lines.length) return vscode.window.showInformationMessage("No changes to apply.");
    const summary = lines.slice(0, 5);
    if (summary.length < lines.length) summary.push(`… ${lines.length - summary.length} more lines`);
    const actions = apply ? ["Apply", "Show all"] : ["Show all"];
    let choice = await vscode.window.showWarningMessage(title, { modal: true, detail: summary.join("\n") }, ...actions);
    if (choice === "Show all") {
      const uri = vscode.Uri.from({ scheme, path: `/Property preview ${++sequence}` });
      documents.set(uri.toString(), lines.join("\n"));
      await vscode.window.showTextDocument(await vscode.workspace.openTextDocument(uri), { preview: false });
      if (!apply) return;
      choice = await vscode.window.showInformationMessage(title, "Apply", "Cancel");
    }
    if (choice === "Apply") await apply();
  };
}

function registerProperties(context, { NoteView, noteItem, request, runCommand, previewDialog }) {
  async function confirm(title, params, schema = false) {
    if (!params) return;
    const preview = await request(schema ? "bn/schemaPreview" : "bn/propertyPreview", params);
    await previewDialog(title, previewLines(preview), preview.receipt &&
      (() => runCommand(schema ? "bn.schemaApply" : "bn.propertyApply", { receipt: preview.receipt })));
  }

  const view = new NoteView(async () => (await request("bn/properties", {})).map((property) => {
    const item = new vscode.TreeItem(property.key, vscode.TreeItemCollapsibleState.Collapsed);
    item.description = `(${property.count})`;
    item.tooltip = [property.definition?.type, ...(property.kinds || [])].filter(Boolean).join(" · ");
    item.property = property;
    item.contextValue = property.definition ? "declaredProperty" : "propertyKey";
    return item;
  }));
  const children = view.getChildren.bind(view);
  view.getChildren = async (parent) => {
    if (!parent?.property || parent.value) return children(parent);
    try {
      const buckets = await request("bn/propertyDetail", { key: parent.property.key });
      return buckets.map(({ value, count, notes }) => {
        const item = new vscode.TreeItem(value.text || '""', vscode.TreeItemCollapsibleState.Collapsed);
        item.description = `(${count}) · ${value.kind}`;
        item.value = value;
        item.property = parent.property;
        item.contextValue = value.supported ? "propertyValue" : "unsupportedPropertyValue";
        item.children = notes.map((n) => noteItem(n, n.relPath));
        return item;
      });
    } catch (err) { return [new vscode.TreeItem(err.message)]; }
  };

  const actions = {
    async renameValue(item) { await confirm("Rename value?", await replacement(item, false, request)); },
    async mergeValues(item) { await confirm("Merge values?", await replacement(item, true, request)); },
    async renameKey(item) {
      const key = item.property.key;
      const to = await vscode.window.showInputBox({ prompt: "New property name", value: key });
      if (to && to !== key) await confirm("Rename property?", { key, action: "rename-key", to });
    },
    async editDefinition(item) {
      const { key, definition } = item.property;
      const next = await definitionFor(key, definition);
      if (next) await confirm("Save property definition?", { key, definition: next }, true);
    },
    async removeDefinition(item) {
      await confirm("Remove property definition?", { key: item.property.key, delete: true }, true);
    },
  };
  for (const [name, action] of Object.entries(actions)) {
    context.subscriptions.push(vscode.commands.registerCommand(`brainnotes.${name}`, async (item) => {
      try { await action(item); }
      catch (err) { vscode.window.showErrorMessage(`Brain Notes: ${err.message}`); }
    }));
  }
  return view;
}

module.exports = { registerProperties, registerPreviewDialog, previewLines };
