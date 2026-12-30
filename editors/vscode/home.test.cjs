// Behavioral tests for the Home list's next-step actions, over the testkit
// harness.
"use strict";

const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { test } = require("node:test");
const { pathToFileURL } = require("node:url");
const { loadExtension, startServer } = require("./testkit.cjs");

class TreeItem {
  constructor(label) { this.label = label; }
}

test("a Home row shows its next step, takes a new one and completes", { timeout: 90_000 }, async (t) => {
  const { vault, client } = await startServer(t, {
    "brainnotes.toml": '[home]\nnote = "Home.md"\n[frontmatter.properties.status]\ntype = "string"\nallowed = ["Backlog", "Completed"]\n',
    "Home.md": "# Home\n\n## Next\n\n```bn-query\nhas:next\n```\n",
    "Alpha.md": "---\nstatus: Backlog\nnext: Read [[Home]]\n---\nBody\n",
  });
  let offered;
  let answer = "Call the bank";
  const window = {
    showInputBox: async (options) => { offered = options.value; return answer; },
    setStatusBarMessage() {},
    showErrorMessage: (message) => assert.fail(message),
  };
  const ext = loadExtension(window, { textDocuments: [] }, { TreeItem, TreeItemCollapsibleState: {} });
  ext.setClient(client);
  const row = async () => (await ext.loadHome()).find((i) => i.label === "Next").children[0];

  const item = await row();
  assert.equal(item.description, "→ Read Home");
  await ext.nextStep(item);
  assert.equal(offered, "Read [[Home]]", "the prompt offers the step as written");
  assert.equal((await row()).description, "→ Call the bank");

  answer = undefined;
  await ext.nextStep(await row());
  assert.equal((await row()).description, "→ Call the bank", "dismissing the prompt keeps the step");

  await ext.completeNote(await row());
  assert.equal(fs.readFileSync(path.join(vault, "Alpha.md"), "utf8"), "---\nstatus: Completed\n---\nBody\n");
});

test("the preview hides Home's frontmatter and keeps every other note's", { timeout: 90_000 }, async (t) => {
  const { vault, client } = await startServer(t, {
    "brainnotes.toml": '[home]\nnote = "Home.md"\n',
    "Home.md": "---\npinned: 1\n---\n# Home\n",
    "Alpha.md": "---\nstatus: x\n---\nBody\n",
  });
  let refreshed;
  const ext = loadExtension({}, { textDocuments: [] }, { commands: { executeCommand: () => refreshed() } });
  client.isRunning = () => true;
  ext.setClient(client);
  const core = [];
  const rules = { fence: () => "" };
  const md = { inline: { ruler: { before() {} } }, core: { ruler: { push: (_name, rule) => core.push(rule) } }, renderer: { rules } };
  ext.extendMarkdownIt(md);
  rules.front_matter = () => "<table>"; // VS Code adds its rule after the plugins

  const render = (name) => {
    const state = { env: {}, tokens: [{ type: "front_matter" }] };
    core.forEach((rule) => rule(state));
    const env = { currentDocument: { toString: () => pathToFileURL(path.join(vault, name)).href } };
    return rules[state.tokens[0].type](state.tokens, 0, {}, env, { rules });
  };
  for (const [name, want] of [["Home.md", ""], ["Alpha.md", "<table>"]]) {
    const answered = new Promise((resolve) => { refreshed = resolve; });
    render(name); // asks the server; the answer refreshes the preview
    await answered;
    assert.equal(render(name), want, name);
  }
});
