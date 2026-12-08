"use strict";

const vscode = require("vscode");
const { randomBytes } = require("crypto");

// QuickPick reports the value but cannot report the user's text selection.
function openQueryEditor(context, initial, recent, request, accept) {
  const media = vscode.Uri.joinPath(context.extensionUri, "media");
  const panel = vscode.window.createWebviewPanel("brainnotes.queryEditor", "Edit Query", vscode.ViewColumn.Active,
    { enableScripts: true, localResourceRoots: [media], retainContextWhenHidden: true });
  const web = panel.webview;
  const nonce = randomBytes(16).toString("hex");
  const asset = (name) => web.asWebviewUri(vscode.Uri.joinPath(media, name));
  panel.webview.onDidReceiveMessage(async (message) => {
    const { type, expr, offset, id } = message;
    try {
      if (type === "ready") {
        await web.postMessage({ type: "init", expr: initial, recent });
      } else if (type === "complete" && typeof expr === "string" && Number.isInteger(offset) && offset >= 0 && offset <= expr.length) {
        const result = await request("bn/queryCompletions", { expr, offset });
        await web.postMessage({ type, id, ...result });
      } else if (type === "run" && typeof expr === "string") {
        const result = await request("bn/query", { expr });
        if (!result.valid) {
          await web.postMessage({ type: "error", id, message: result.error.message });
          return;
        }
        await accept(expr);
        panel.dispose();
      }
    } catch (err) {
      await web.postMessage({ type: "error", id, message: err.message });
    }
  });
  web.html = `<!DOCTYPE html>
<html lang="en"><head><meta charset="utf-8">
<meta http-equiv="Content-Security-Policy" content="default-src 'none'; style-src ${web.cspSource}; script-src 'nonce-${nonce}'">
<link rel="stylesheet" href="${asset("query.css")}"><title>Edit Query</title></head>
<body><form><label for="expr">Vault query</label>
<div><input id="expr" type="text" autocomplete="off" spellcheck="false" aria-describedby="error"><button>Run Query</button></div>
</form><p id="error" role="alert"></p><section aria-label="Query suggestions"></section>
<script nonce="${nonce}" src="${asset("query.js")}"></script></body></html>`;
  return panel;
}

module.exports = { openQueryEditor };
