// Behavioral tests for the inbox commands, over the testkit harness.
"use strict";

const assert = require("node:assert/strict");
const path = require("node:path");
const { test } = require("node:test");
const { pathToFileURL } = require("node:url");
const { loadExtension, startServer } = require("./testkit.cjs");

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
