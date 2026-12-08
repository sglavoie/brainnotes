import { readFileSync } from "node:fs";
import { join } from "node:path";

import { expect, gitStatus, manifest, test } from "./fixture.js";
import { caretToEnd, openEditor, phraseFor } from "./editor-helpers.js";
import AxeBuilder from "@axe-core/playwright";

const NOTE = "Alpha.md";

// The responsive layout, which is the one part of this page that is entirely
// CSS. jsdom parses the stylesheet and applies nothing, so "below 960px the two
// columns become two tabs" can only be asserted where something lays out.
const PANE_EDIT = '[data-source-pane="edit"]';
const PANE_PREVIEW = '[data-source-pane="preview"]';

test("Split shows both panes side by side on a wide window", async ({ page }) => {
  await openEditor(page);
  await page.getByLabel("Writing layout").selectOption("split");

  await expect(page.locator(PANE_EDIT)).toBeVisible();
  await expect(page.locator(PANE_PREVIEW)).toBeVisible();
  // Tabs that chose between two panes both already on screen would be a control
  // with nothing to do.
  await expect(page.locator('[data-source-tab="edit"]')).toBeHidden();
});

test("hidden preview waits for reveal and Split refreshes after a resize", async ({ page }) => {
  const requests = [];
  page.on("request", request => { if (request.url().includes("/api/source/preview")) requests.push(request); });
  await openEditor(page);
  await expect(page.locator(PANE_PREVIEW)).toBeHidden();
  expect(requests).toHaveLength(0);
  const phrase = phraseFor("deferred preview");
  await caretToEnd(page);
  await page.keyboard.insertText(`\n\n${phrase}\n`);
  await page.getByLabel("Writing layout").selectOption("split");
  await expect(page.locator("[data-source-preview]")).toContainText(phrase);
  await page.setViewportSize({ width: 700, height: 900 });
  await expect(page.locator(PANE_PREVIEW)).toBeHidden();
  await caretToEnd(page);
  await page.keyboard.insertText("Latest draft after resize.");
  await page.setViewportSize({ width: 1280, height: 720 });
  await expect(page.locator(PANE_PREVIEW)).toBeVisible();
  await expect(page.locator("[data-source-preview]")).toContainText("Latest draft after resize.");
  await expect(page.locator("[data-source-save]")).toBeEnabled();
  expect(readFileSync(join(manifest.localVault, NOTE), "utf8")).not.toContain(phrase);
});

test.describe("on a narrow window", () => {
  test.use({ viewport: { width: 700, height: 900 } });

  test("the two panes become two tabs", async ({ page }) => {
    await openEditor(page);

    const editTab = page.locator('[data-source-tab="edit"]');
    const previewTab = page.locator('[data-source-tab="preview"]');
    await expect(editTab).toBeVisible();
    await expect(page.locator(PANE_EDIT)).toBeVisible();
    await expect(page.locator(PANE_PREVIEW)).toBeHidden();

    await previewTab.click();
    await expect(page.locator(PANE_PREVIEW)).toBeVisible();
    await expect(page.locator(PANE_EDIT)).toBeHidden();
    // Choosing the pane flushes a render, so what arrives is the server's own
    // HTML for the note now in the editor.
    await expect(page.locator("[data-source-preview]")).toContainText("Alpha body");

    await editTab.click();
    await expect(page.locator(PANE_EDIT)).toBeVisible();
    await expect(page.locator(PANE_PREVIEW)).toBeHidden();

    expect(gitStatus(manifest.localVault), "switching panes wrote to the vault").toBe("");
  });
});

test("Retry preview recovers the current draft and returns keyboard focus", async ({ page }) => {
  await openEditor(page);
  await page.getByLabel("Writing layout").selectOption("split");
  const preview = page.locator("[data-source-preview]");
  await expect(preview).toContainText("Alpha body");
  await page.route("**/api/source/preview", route => route.fulfill({ status: 503, body: "Offline" }));
  const phrase = phraseFor("preview retry");
  await caretToEnd(page);
  await page.keyboard.insertText(`\n\n${phrase}\n`);
  const retry = page.getByRole("button", { name: "Retry preview", exact: true });
  await expect(retry).toBeVisible();
  await expect(page.locator("[data-source-preview-status]")).toContainText("previous preview is outdated");
  await page.unroute("**/api/source/preview");
  await retry.focus();
  await page.keyboard.press("Enter");
  await expect(retry).toBeHidden();
  await expect(preview).toContainText(phrase);
  await expect(page.locator('[data-source-pane="preview"]')).toBeFocused();
  await expect(page.locator("[data-source-save]")).toBeEnabled();
  expect(readFileSync(join(manifest.localVault, NOTE), "utf8")).not.toContain(phrase);
});

// Note embeds render through the same pipeline as a saved note, so the preview
// is where a writer first sees one: the embedded note in a framed block that
// names its source, a section embed showing only its section, and a long embed
// folded until asked. Nothing here saves.
test("preview shows note embeds in place, folds long ones, and stays accessible", async ({ page }) => {
  await openEditor(page);
  await page.getByLabel("Writing layout").selectOption("split");
  await caretToEnd(page);
  // The attachment journeys edit Beta. Unrelated keeps its seeded body across the suite.
  await page.keyboard.insertText("\n\n![[Unrelated]]\n\n![[Writing#Sketches]]\n\n![[Reading]]\n\n![[Nowhere to be found]]\n");

  const preview = page.locator("[data-source-preview]");
  const embeds = preview.locator(".note-embed");
  await expect(embeds).toHaveCount(3);

  const wholeNote = embeds.nth(0);
  await expect(wholeNote.locator(".note-embed-title")).toHaveText("Unrelated");
  await expect(wholeNote.locator(".note-embed-body")).toHaveText("Nobody under test writes this.");

  const sketches = embeds.nth(1);
  await expect(sketches.locator(".note-embed-title")).toHaveText("Writing");
  await expect(sketches.locator(".note-embed-heading")).toHaveText("Sketches");
  await expect(sketches.locator(".note-embed-body")).toContainText("seasonal change");
  await expect(sketches.locator(".note-embed-body")).not.toContainText("morning trail");

  const reading = embeds.nth(2);
  const body = reading.locator(".note-embed-body");
  const folded = (await body.boundingBox()).height;
  await reading.getByText(/Show all \d+ lines/).click();
  await expect(reading.getByText("Show less")).toBeVisible();
  expect((await body.boundingBox()).height).toBeGreaterThan(folded * 2);

  await expect(preview.locator(".note-embed-unavailable")).toContainText("No note by this name");

  const audit = await new AxeBuilder({ page }).include("[data-source-preview]").withTags(["wcag2a", "wcag2aa", "wcag21aa"]).analyze();
  expect(audit.violations).toEqual([]);
  expect(readFileSync(join(manifest.localVault, NOTE), "utf8")).not.toContain("![[Unrelated]]");
});
