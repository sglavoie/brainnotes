// Watched saved views in the browser: watch a view from the Library, add a
// note that starts matching it, find it in the Daily Brief's "Since your last
// review" section, visit it and come back, then mark the view reviewed.
//
// The saved view is created and deleted through the views API, the note through
// the source-create route, so the vault's history stays clean. Review state
// lives in .bnotes/watches.json, which is machine-local (see fixture.js).

import AxeBuilder from "@axe-core/playwright";

import { expect, gitStatus, manifest, test } from "./fixture.js";

const VIEW = "WV Tide";
const QUERY = "folder:WV";
const NOTE = "WV/WV Tidal pools.md";

const tokenFor = async (page) => {
  await page.goto("/pinned");
  return page.locator("[data-pinned-root]").getAttribute("data-pinned-csrf");
};

const postJSON = async (page, token, route, data) => {
  const response = await page.request.post(route, { data: { token, ...data }, headers: { "X-BN-CSRF": token } });
  expect(response.ok(), `${route}: ${await response.text()}`).toBe(true);
  return response.json();
};

const changeView = async (page, token, body) => {
  const { preview_id: previewID } = await postJSON(page, token, "/api/views/preview", body);
  await postJSON(page, token, "/api/views/apply", { preview_id: previewID });
};

test.describe.configure({ mode: "serial" });

test.beforeAll(async ({ browser }) => {
  const page = await browser.newPage();
  const token = await tokenFor(page);
  await changeView(page, token, {
    op: "upsert",
    name: VIEW,
    view: { query: QUERY, sort: "", relative_to: "", limit: 0, description: "Tidal research" },
  });
  await page.close();
});

test.afterAll(async ({ browser }) => {
  const page = await browser.newPage();
  const token = await tokenFor(page);
  const watches = await (await page.request.get("/api/views/watches")).json();
  if (watches.watches.some((watch) => watch.view === VIEW)) {
    await postJSON(page, token, "/api/views/watch", { action: "unwatch", name: VIEW });
  }
  await changeView(page, token, { op: "delete", name: VIEW });
  await page.close();
  await expect.poll(() => gitStatus(manifest.localVault), { message: "the spec left the local vault dirty" }).toBe("");
  expect(gitStatus(manifest.localVault), "the spec left the local vault dirty").toBe("");
});

test("a watched view surfaces new matches in the Daily Brief until they are reviewed", async ({ page }) => {
  // Watch from the Library while it shows the saved view, using the keyboard.
  await page.goto(`/library?expr=${encodeURIComponent(QUERY)}`);
  await page.locator(".library-search-menu > summary").click();
  const toggle = page.getByRole("button", { name: `Watch “${VIEW}”`, exact: true });
  await expect(toggle).toHaveAttribute("aria-pressed", "false");
  await toggle.focus();
  await page.keyboard.press("Space");
  await expect(toggle).toHaveAttribute("aria-pressed", "true");
  await expect(page.locator("[data-saved-views-watch-status]")).toContainText("will appear in your Daily Brief");

  // Watching takes a baseline: nothing is new yet, so the brief stays quiet.
  await page.goto("/");
  // Serving the brief writes .bnotes/brief.json under the Git safety lock; let it
  // finish before the next write, as isolation.spec.js does.
  await page.waitForLoadState("networkidle");
  await expect(page.locator("[data-brief-root]")).toBeVisible();
  await expect(page.locator("[data-since-review]")).toHaveCount(0);

  // Edit the vault: a note enters the view.
  const token = await page.locator("[data-brief-root]").getAttribute("data-brief-csrf");
  const form = { token, rel_path: NOTE, content: "---\ntitle: WV Tidal pools\n---\nNotes on tidal pools.\n", save_id: `wv-${Date.now()}` };
  const created = await page.request.post("/api/source/create", { form, headers: { "X-BN-CSRF": token } });
  expect(created.ok(), await created.text()).toBe(true);

  await page.reload();
  await page.waitForLoadState("networkidle");
  const section = page.getByRole("region", { name: "Since your last review" });
  const item = section.locator(`[data-since-review-view="${VIEW}"]`);
  const summary = item.locator("summary");
  await expect(summary).toHaveText(`${VIEW} — 1 new match`);

  // Expand with the keyboard, visit the note, and come back to the open list.
  await summary.focus();
  await page.keyboard.press("Enter");
  const link = item.getByRole("link", { name: "WV Tidal pools", exact: true });
  await expect(link).toBeVisible();
  await expect(item.getByRole("link", { name: "Open view" })).toHaveAttribute("href", `/library?${new URLSearchParams({ expr: QUERY, saved_view: VIEW })}`);
  const axe = await new AxeBuilder({ page }).include("[data-since-review]").analyze();
  expect(axe.violations).toEqual([]);
  await link.click();
  await page.waitForURL((url) => url.pathname !== "/");
  await page.goBack();
  await page.waitForLoadState("networkidle");
  await expect(link).toBeVisible();

  // Reopening the brief acknowledged nothing; marking it reviewed does.
  await page.reload();
  await page.waitForLoadState("networkidle");
  await expect(link).toBeVisible();
  await item.getByRole("button", { name: `Mark reviewed: ${VIEW}` }).click();
  await expect(section.locator("[data-since-review-message]")).toHaveText(`Marked “${VIEW}” reviewed. You're all caught up.`);
  await expect(section.getByRole("heading", { name: "Since your last review" })).toBeFocused();
  await page.reload();
  await page.waitForLoadState("networkidle");
  await expect(page.locator("[data-brief-root]")).toBeVisible();
  await expect(page.locator("[data-since-review]")).toHaveCount(0);
});
