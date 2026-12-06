// Browser regression for the published read-only profile. Its fixture serves
// the peer vault through external activity state, so using the Brief may write
// beside the vault but no request can mutate the vault itself.

import { readFileSync } from "node:fs";
import { join } from "node:path";

import { expect, gitRead, gitStatus, manifest, test } from "./fixture.js";

test("the read-only Brief browses notes while every document-write door stays closed", async ({
  page,
  request,
}) => {
  const beforeHead = gitRead(manifest.peerVault, "rev-parse", "HEAD").trim();
  expect(gitStatus(manifest.peerVault), "the read-only vault did not start clean").toBe("");

  const response = await page.goto("/");
  expect(response.status()).toBe(200);
  await expect(page.locator("[data-brief-root]")).toBeVisible();
  await expect(page.locator(".brief-ai").first()).toBeHidden();
  expect(await page.evaluate(() => document.documentElement.dataset.readOnly)).toBe("true");
  await expect(page.locator("[data-capture-launch], [data-capture-dialog]")).toHaveCount(0);
  const peek = await request.get("/api/note/peek?key=Alpha");
  expect(peek.status()).toBe(200);
  expect((await peek.json()).excerpt).toContain("Alpha body");
  await expect(page.getByRole("link", { name: "Settings", exact: true })).toHaveCount(0);

  const open = page.locator("[data-brief-action-open]").first();
  await expect(open).toBeVisible();
  await expect(open).toHaveText("Read note");
  await open.click();
  await expect(page).toHaveURL(/\/n\//);
  await expect(page.locator("[data-source-editor-launch]")).toBeHidden();
  await expect(page.locator(".passage-tools")).toHaveCount(0);
  await expect(page.locator(".frontmatter-editor, .frontmatter-add")).toHaveCount(0);

  await page.addInitScript(() => {
    Object.defineProperty(navigator, "clipboard", { value: undefined, configurable: true });
  });
  await page.goto("/library?q=Reading");
  await page.setViewportSize({ width: 390, height: 844 });
  await page.getByRole("button", { name: "Select displayed", exact: true }).click();
  const count = page.locator("[data-overview-selected-count]");
  await expect(count).toBeVisible();
  await expect(count).toHaveText("1 selected");
  await page.getByRole("button", { name: "Copy wikilinks", exact: true }).click();
  await expect(page.locator("[data-copy-fallback]")).toHaveValue("[[Reading]]");
  await expect(page.locator("[data-overview-bulk]")).toBeHidden();
  await expect(page.locator("[data-pin-button]")).toBeHidden();
  await page.getByRole("button", { name: "Clear selection", exact: true }).click();
  await expect(count).toHaveText("0 selected");
  await expect(page.locator("[data-overview-copy-wikilinks]")).toBeHidden();
  expect(await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth)).toBe(true);

  await page.goto("/library?q=unwritten-replica-note");
  await expect(page.locator("[data-overview-empty-help]")).toBeVisible();
  await expect(page.locator("[data-empty-create-note]")).toHaveCount(0);

  const editor = await request.get("/edit?key=Alpha");
  expect(editor.status()).toBe(403);
  const write = await request.post("/api/source/save", {
    form: {
      key: "Alpha",
      content: "forbidden",
      revision: "forbidden",
      save_id: "read-only-forbidden",
      token: "forbidden",
    },
  });
  expect(write.status()).toBe(403);
  expect(await write.text()).toContain("read-only replica");

  const activity = JSON.parse(
    readFileSync(join(manifest.readOnlyState, ".bnotes", "brief.json"), "utf8"),
  );
  expect(activity.opens.length, "the Brief open was not recorded outside the vault").toBeGreaterThan(
    0,
  );
  expect(gitRead(manifest.peerVault, "rev-parse", "HEAD").trim()).toBe(beforeHead);
  expect(gitStatus(manifest.peerVault), "read-only browsing changed the served vault").toBe("");
});

test("replica connection and reference previews offer only reading actions", async ({ page }) => {
  const before = gitRead(manifest.peerVault, "rev-parse", "HEAD").trim();
  await page.goto("/n/Alpha");
  await page.locator("[data-switcher-launch]").click();
  await expect(page.locator("#switcher-results")).not.toContainText("Create a note");
  await expect(page.locator("#switcher-results")).not.toContainText("Capture a thought");
  await page.locator("#switcher-input").fill("An unwritten idea");
  await expect(page.locator(".command-switcher [role=status]")).toContainText("No matches");
  await expect(page.locator("#switcher-results [role=option]")).toHaveCount(1);
  await expect(page.getByRole("option", { name: /^Search in Library/ })).toHaveAttribute("aria-selected", "true");
  await page.keyboard.press("Escape");
  await page.locator('[data-related-card="beta"] .connection-launch').click();
  await expect(page.locator(".connection-note h3")).toHaveCount(2);
  await expect(page.locator(".connection-draft")).toHaveCount(0);
  await page.keyboard.press("Escape");
  const link = page.locator('[data-note-body] a[href^="/n/beta"]').first();
  await link.focus();
  await link.press("Alt+ArrowDown");
  await page.getByRole("button", { name: "Keep beside this note" }).click();
  await expect(page.locator(".reference-content")).toContainText("Beta");
  expect(gitRead(manifest.peerVault, "rev-parse", "HEAD").trim()).toBe(before);
  expect(gitStatus(manifest.peerVault)).toBe("");
});


test("read-only keyboard navigation leaves absent writing controls inert", async ({ page }) => {
  await page.goto("/n/Alpha");
  await expect(page.locator("[data-note-body]")).toBeVisible();
  await page.keyboard.press("e");
  await page.keyboard.press("g");
  await page.keyboard.press("t");
  await expect(page).toHaveURL(/\/n\/Alpha$/);
  await expect(page.locator("[data-source-editor-launch]")).toHaveCount(0);
  await page.keyboard.press("g");
  await page.keyboard.press("l");
  await expect(page).toHaveURL(/\/library$/);
  await page.keyboard.press("?");
  await expect(page.getByRole("dialog", { name: "Keyboard shortcuts" })).toBeVisible();
});

test("the read-only replica refuses Triage and its write routes", async ({ page, request }) => {
  for (const route of ["/triage", "/api/inbox/entries", "/api/filing/suggestions?note=Alpha.md"]) {
    const response = await request.get(route);
    expect(response.status(), route).toBe(403);
  }
  for (const route of ["/api/filing/preview", "/api/filing/apply", "/api/inbox/preview", "/api/inbox/apply"]) {
    const response = await request.post(route, { data: {} });
    expect(response.status(), route).toBe(403);
  }
  await page.goto("/");
  await expect(page.getByRole("link", { name: "Triage", exact: true })).toHaveCount(0);
  expect(gitStatus(manifest.peerVault)).toBe("");
});
