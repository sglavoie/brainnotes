// Home and triage in the browser: a Home note with a live bn-query block, the
// /triage page filing a note under a hub and turning a capture into a note,
// and the graph offering to centre on Home.
//
// The spec turns home.note on for the local vault through the Settings API and
// turns it off again afterwards, so the specs after it see the vault they
// always did. Notes are seeded through the source-create route, never written
// to disk directly, so the vault's history stays clean.

import { existsSync, readFileSync } from "node:fs";
import { join } from "node:path";
import AxeBuilder from "@axe-core/playwright";

import { expect, gitStatus, manifest, test } from "./fixture.js";

const HOME = "HT Home.md";
const HUB = "HT Hub.md";
const LOOSE = "HT/HT Loose.md";
const CAPTURE = "HT capture about tidal pools";

const SEED = {
  [HOME]:
    "---\ntitle: HT Home\n---\n# HT Home\n\n- [[HT Hub]]\n\n```bn-query\nfiled:false and folder:HT\nsort: title\ntitle: Unfiled\n```\n",
  // HT Member names HT Hub in a hub property, which is what makes it a hub.
  [HUB]: "---\ntitle: HT Hub\n---\nTopics worth keeping together.\n",
  "HT Member.md": '---\ntitle: HT Member\ncategories:\n  - "[[HT Hub]]"\n---\nAlready filed.\n',
  [LOOSE]: "---\ntitle: HT Loose\n---\nA loose thought nothing links to yet.\n",
};

const saveID = () => `ht-${Date.now()}-${Math.random().toString(16).slice(2)}`;

const tokenFor = async (page) => {
  await page.goto("/pinned");
  return page.locator("[data-pinned-root]").getAttribute("data-pinned-csrf");
};

const postForm = async (page, token, route, form) => {
  const response = await page.request.post(route, { form: { token, ...form }, headers: { "X-BN-CSRF": token } });
  expect(response.ok(), `${route}: ${await response.text()}`).toBe(true);
  return response.json();
};

const setHomeNote = async (page, token, value) => {
  const body = value
    ? { token, op: "set", key: "home.note", value: { kind: "string", text: value, number: 0, flag: false, items: [] } }
    : { token, op: "unset", key: "home.note" };
  const headers = { "X-BN-CSRF": token };
  const preview = await page.request.post("/api/settings/preview", { data: body, headers });
  expect(preview.ok(), await preview.text()).toBe(true);
  const { preview_id: previewID } = await preview.json();
  const apply = await page.request.post("/api/settings/apply", { data: { token, preview_id: previewID }, headers });
  expect(apply.ok(), await apply.text()).toBe(true);
};

test.describe.configure({ mode: "serial" });

let homePath = "";

test.beforeAll(async ({ browser }) => {
  const page = await browser.newPage();
  const token = await tokenFor(page);
  for (const [relPath, content] of Object.entries(SEED)) {
    const created = await postForm(page, token, "/api/source/create", { rel_path: relPath, content, save_id: saveID() });
    if (relPath === HOME) homePath = created.path;
  }
  await setHomeNote(page, token, HOME);
  await page.close();
});

test.afterAll(async ({ browser }) => {
  const page = await browser.newPage();
  await setHomeNote(page, await tokenFor(page), "");
  await page.close();
  expect(gitStatus(manifest.localVault), "the spec left the local vault dirty").toBe("");
});

test("Home lists its unfiled notes live, and Triage files one under a hub", async ({ page }) => {
  expect(homePath).not.toBe("");
  await page.goto(homePath);
  const block = page.locator("section.query-block");
  await expect(block.locator(".query-block-title")).toHaveText("Unfiled");
  await expect(block.getByRole("link", { name: "HT Loose", exact: true })).toBeVisible();
  await expect(block.getByRole("link", { name: "Open in Library" })).toHaveAttribute("href", /\/library\?expr=/);

  await page.goto("/triage");
  const row = page.locator(`[data-triage-note="${LOOSE}"]`);
  await expect(row).toBeVisible();
  await expect(row).toContainText("A loose thought nothing links to yet.");
  const accessibility = await new AxeBuilder({ page }).include(".triage-main").analyze();
  expect(accessibility.violations).toEqual([]);

  const other = row.locator("[data-triage-other-hub]");
  await expect(other).toBeEnabled();
  await other.selectOption(HUB);
  const preview = row.locator("[data-triage-preview]");
  await expect(preview.locator("[data-triage-property]")).toHaveValue("categories");
  await expect(preview.locator(".triage-diff-new")).toContainText("[[HT Hub]]");
  expect(readFileSync(join(manifest.localVault, LOOSE), "utf8"), "the preview wrote").not.toContain("HT Hub");

  await preview.locator("[data-triage-apply]").click();
  await expect(row).toHaveCount(0);
  await expect(page.locator("[data-triage-status]")).toHaveText("HT Loose is filed.");
  const filed = readFileSync(join(manifest.localVault, LOOSE), "utf8");
  expect(filed).toContain("[[HT Hub]]");
  expect(filed).toContain("A loose thought nothing links to yet.\n");
  expect(gitStatus(manifest.localVault)).toBe("");

  await page.goto(homePath);
  await expect(page.locator("section.query-block").getByRole("link", { name: "HT Loose", exact: true })).toHaveCount(0);
});

test("an inbox capture becomes its own note from Triage", async ({ page }) => {
  const token = await tokenFor(page);
  await postForm(page, token, "/api/capture", { text: CAPTURE, capture_id: saveID() });

  await page.goto("/triage");
  const row = page.locator("[data-triage-capture]").filter({ hasText: CAPTURE });
  await expect(row).toHaveCount(1);
  await row.getByRole("button", { name: "New note" }).click();
  const title = row.getByLabel("Title");
  await expect(title).toHaveValue(CAPTURE);
  await title.fill("HT Promoted");
  await row.getByRole("button", { name: "Preview" }).click();
  await expect(row.locator(".triage-diff-path").first()).toBeVisible();
  await row.locator("[data-triage-apply]").click();
  await expect(page.locator("[data-triage-status]")).toHaveText("Moved to HT Promoted.md.");
  await expect(page.locator("[data-triage-capture]").filter({ hasText: CAPTURE })).toHaveCount(0);

  const promoted = join(manifest.localVault, "HT Promoted.md");
  expect(existsSync(promoted)).toBe(true);
  const note = readFileSync(promoted, "utf8");
  expect(note).toMatch(/^created: \d{4}-\d{2}-\d{2} \d{2}:\d{2}$/m);
  expect(note).toMatch(/^title: HT Promoted$/m);
  expect(note.endsWith(`\n---\n${CAPTURE}\n`), "the body is the capture verbatim").toBe(true);
  expect(readFileSync(join(manifest.localVault, manifest.inboxNote), "utf8")).not.toContain(CAPTURE);
  expect(gitStatus(manifest.localVault)).toBe("");
});

test("the graph offers to centre on Home", async ({ page }) => {
  await page.goto("/graph");
  // The viewport controls live in Refine graph › Graph layout.
  await page.locator(".graph-refine-options > summary").click();
  const layout = page.locator(".graph-layout-options");
  if ((await layout.getAttribute("open")) === null) await layout.locator("summary").click();
  const centre = page.getByRole("button", { name: "Centre on Home" });
  await expect(centre).toBeVisible();
  await centre.click();
  await expect(centre).toBeVisible();
});

test("Home is the landing page and leads the navigation", async ({ page }) => {
  await page.goto("/");
  await expect(page).toHaveURL(new RegExp(`${homePath}$`));
  await expect(page.locator(".reading-title")).toHaveText("HT Home");
  const homeLink = page.locator(".desktop-workspace-nav a[data-nav-home]");
  await expect(homeLink).toHaveAttribute("aria-current", "page");
  await page.locator(".desktop-workspace-nav").getByRole("link", { name: "Brief", exact: true }).click();
  await expect(page).toHaveURL(/\/brief$/);
  await expect(page.locator("[data-brief-root]")).toBeVisible();
  await page.locator(".desktop-workspace-nav a[data-nav-home]").click();
  await expect(page).toHaveURL(new RegExp(`${homePath}$`));
});
