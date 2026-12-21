// The harness the extension's behavioral tests share: production extension.js
// loaded with a stub vscode module, talking to a real `bn lsp` over a
// temporary vault. Set BN_BIN to reuse a built binary; otherwise `go build`.
"use strict";

const { execFileSync, spawn } = require("node:child_process");
const fs = require("node:fs");
const Module = require("node:module");
const os = require("node:os");
const path = require("node:path");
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

// loadExtension loads extension.js (its __test exports) or, given file,
// another module of the extension, against the stub.
function loadExtension(window, workspace, extra = {}, file = "./extension.js") {
  // Settings read as unset unless the test's workspace answers them.
  workspace.getConfiguration ??= () => ({ get: () => undefined });
  workspace.onDidChangeConfiguration ??= () => {};
  const vscode = new Proxy({ window, workspace, Uri: { parse: uri }, ...extra }, { get: (t, k) => (k in t ? t[k] : inert()) });
  const load = Module._load;
  Module._load = function (request, ...rest) {
    if (request === "vscode") return vscode;
    if (request === "vscode-languageclient/node") return { LanguageClient: class {} };
    return load.call(this, request, ...rest);
  };
  try {
    // The extension's own modules reload too, or they would keep an earlier test's stub.
    for (const id of Object.keys(require.cache)) {
      if (path.dirname(id) === __dirname && id.endsWith(".js")) delete require.cache[id];
    }
    const loaded = require(file);
    return loaded.__test || loaded;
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


module.exports = { loadExtension, startServer };
