// Behavioral tests for the Brief tab and its card actions, over the testkit
// harness.
"use strict";

const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const { test } = require("node:test");
const { pathToFileURL } = require("node:url");
const { loadExtension, startServer } = require("./testkit.cjs");

class MarkdownString {
  constructor() { this.value = ""; }
  appendText(t) { this.value += t; return this; }
  appendMarkdown(t) { this.value += t; return this; }
}

const notes = {
  "Garden.md": "# Garden\n\nPlanting notes about tomatoes and the [[Soil]] they need.\n",
  "Soil.md": "# Soil\n\nCompost, drainage and what [[Garden]] beds want.\n",
  "Older.md": "# Older\n\nA note nobody has looked at in a long while.\n",
};

test("the Brief tab chooses today's cards and an open is counted", { timeout: 90_000 }, async (t) => {
  const { client } = await startServer(t, notes);
  const ext = loadExtension({}, {}, { MarkdownString });
  ext.setClient(client);

  const items = await ext.loadBrief();
  const cards = items.filter((i) => i.card);
  assert.ok(cards.length > 0, "the editor chooses today's Brief itself");
  assert.equal(cards[0].command.command, "brainnotes.openBriefCard");
  assert.ok(cards[0].tooltip.value.includes(cards[0].card.source.relPath), "the tooltip says where the note is");

  const before = (await client.sendRequest("bn/brief", {})).opens7d;
  await ext.openBriefCard(cards[0]);
  // The open is recorded without waiting; ask until it lands.
  let after = before;
  for (let i = 0; i < 50 && after === before; i++) {
    await new Promise((r) => setTimeout(r, 50));
    after = (await client.sendRequest("bn/brief", {})).opens7d;
  }
  assert.equal(after, before + 1);
});

test("a thought about a connection becomes a note citing both", { timeout: 90_000 }, async (t) => {
  const { vault, client } = await startServer(t, notes);
  const inputs = [];
  const window = {
    async showInputBox(options) {
      inputs.push(options);
      return inputs.length === 1 ? "Soil decides the garden. More later." : options.value;
    },
    async showTextDocument() {},
    async showInformationMessage() { return "Create"; },
  };
  const workspace = { async openTextDocument(o) { return o; } };
  const ext = loadExtension(window, workspace, { MarkdownString });
  ext.setClient(client);
  const ref = (rel, title) => ({ uri: pathToFileURL(path.join(vault, rel)).href, title, relPath: rel });

  await ext.connectionThought({ card: { source: ref("Garden.md", "Garden"), candidate: ref("Soil.md", "Soil") } });

  assert.equal(inputs[1].value, "Soil decides the garden", "the title is suggested from the first sentence");
  const text = fs.readFileSync(path.join(vault, "Soil decides the garden.md"), "utf8");
  assert.match(text, /Soil decides the garden\. More later\./);
  assert.match(text, /\[\[Garden\|Garden\]\]|\[\[Garden\]\]/);
  assert.match(text, /\[\[Soil\|Soil\]\]|\[\[Soil\]\]/);
});
