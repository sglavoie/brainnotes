// Behavioral tests for the inbox commands: they load the production
// extension.js with a stub vscode module and talk to a real `bn lsp` over a
// temporary vault. Set BN_BIN to reuse a built binary; otherwise `go build`.
"use strict";

const assert = require("node:assert/strict");
const { execFileSync, spawn } = require("node:child_process");
const fs = require("node:fs");
const Module = require("node:module");
const os = require("node:os");
const path = require("node:path");
const { test } = require("node:test");
const { pathToFileURL, fileURLToPath } = require("node:url");
const rpc = require("vscode-jsonrpc/node");

const repo = path.resolve(__dirname, "../..");

function uri(value) {
  return { scheme: "file", fsPath: fileURLToPath(value), toString: () => value };
}

// Unknown members resolve to inert proxies so module-level code loads. They
// are not thenables, so awaiting one does not hang.
function inert() {
  return new Proxy(function () {}, {
    get: (_t, k) => (k === "then" ? undefined : k === Symbol.toPrimitive ? () => "" : inert()),
    apply: () => inert(),
  });
}

function loadExtension(window, workspace) {
  const vscode = new Proxy({ window, workspace, Uri: { parse: uri } }, { get: (t, k) => (k in t ? t[k] : inert()) });
  const load = Module._load;
  Module._load = function (request, ...rest) {
    if (request === "vscode") return vscode;
    if (request === "vscode-languageclient/node") return { LanguageClient: class {} };
    return load.call(this, request, ...rest);
  };
  try {
    delete require.cache[require.resolve("./extension.js")];
    return require("./extension.js").__test;
  } finally {
    Module._load = load;
  }
}

async function startServer(t, files) {
  const tmp = fs.mkdtempSync(path.join(os.tmpdir(), "bn-inbox-test-"));
  t.after(() => fs.rmSync(tmp, { recursive: true, force: true }));
  const vault = path.join(tmp, "vault");
  for (const [rel, text] of Object.entries({ "brainnotes.toml": "", ...files })) {
    fs.mkdirSync(path.dirname(path.join(vault, rel)), { recursive: true });
    fs.writeFileSync(path.join(vault, rel), text);
  }
  let bin = process.env.BN_BIN;
  if (!bin) {
    bin = path.join(tmp, "bn");
    execFileSync("go", ["build", "-o", bin, "./cmd/bn"], { cwd: repo, stdio: "inherit" });
  }
  const child = spawn(bin, ["--vault", vault, "lsp"], { cwd: vault, env: { ...process.env, BNOTES_VAULT: vault }, stdio: ["pipe", "pipe", "inherit"] });
  const conn = rpc.createMessageConnection(new rpc.StreamMessageReader(child.stdout), new rpc.StreamMessageWriter(child.stdin));
  conn.listen();
  const exited = new Promise((resolve) => child.once("exit", resolve));
  t.after(async () => {
    await conn.sendRequest("shutdown");
    await conn.sendNotification("exit");
    await exited;
    conn.dispose();
  });
  await conn.sendRequest("initialize", { processId: process.pid, rootUri: pathToFileURL(vault).href, capabilities: {} });
  await conn.sendNotification("initialized", {});
  return { vault, client: { sendRequest: (method, params) => conn.sendRequest(method, params) } };
}

test("append picker shows paths for duplicate titles", { timeout: 90_000 }, async (t) => {
  const { vault, client } = await startServer(t, {
    "A/Review.md": "# Review\n",
    "B/Review.md": "# Review\n",
    "Inbox.md": "## Captures\n\n- a stray thought\n",
  });
  const picks = [];
  const opened = [];
  const window = {
    async showQuickPick(items, options) {
      picks.push({ items, options });
      if (picks.length > 1) return undefined; // stop at the heading step
      // VS Code's filter with matchOnDescription: the typed text must match.
      const typed = "B/";
      const shown = items.filter((i) => i.label.includes(typed) || (options.matchOnDescription && i.description?.includes(typed)));
      assert.equal(shown.length, 1, "typing a folder filters duplicate titles to one row");
      return shown[0];
    },
  };
  const workspace = { async openTextDocument(u) { opened.push(u.toString()); } };
  const ext = loadExtension(window, workspace);
  ext.setClient(client);

  await ext.inboxAppend({ entry: { fingerprint: "unused" }, inboxUri: pathToFileURL(path.join(vault, "Inbox.md")).href });

  const rows = picks[0].items.filter((i) => i.label === "Review").map((i) => i.description).sort();
  assert.deepEqual(rows, ["A/Review.md", "B/Review.md"]);
  assert.ok(!picks[0].items.some((i) => i.description === "Inbox.md"), "the inbox itself is not offered");
  assert.deepEqual(opened, [pathToFileURL(path.join(vault, "B/Review.md")).href], "the picked row targets B/Review.md");
});

test("append picker reaches targets beyond the first 500", { timeout: 90_000 }, async (t) => {
  const files = { "Inbox.md": "## Captures\n\n- a stray thought\n" };
  for (let i = 0; i < 600; i++) files[`Notes/${String(i).padStart(3, "0")}.md`] = `# Note ${i}\n`;
  files["Zz/Last.md"] = "# Last\n"; // sorts after every other note
  const { vault, client } = await startServer(t, files);
  const picks = [];
  const opened = [];
  const window = {
    async showQuickPick(items, options) {
      picks.push({ items, options });
      if (picks.length > 1) return undefined; // stop at the heading step
      return items.find((i) => i.description === "Zz/Last.md");
    },
  };
  const workspace = { async openTextDocument(u) { opened.push(u.toString()); } };
  const ext = loadExtension(window, workspace);
  ext.setClient(client);

  await ext.inboxAppend({ entry: { fingerprint: "unused" }, inboxUri: pathToFileURL(path.join(vault, "Inbox.md")).href });

  assert.equal(picks[0].items.length, 601, "every note but the inbox is offered");
  assert.ok(!picks[0].items.some((i) => i.description === "Inbox.md"), "the inbox itself is not offered");
  assert.deepEqual(opened, [pathToFileURL(path.join(vault, "Zz/Last.md")).href], "the picked row targets Zz/Last.md");
});
