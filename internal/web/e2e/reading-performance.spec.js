import { test, expect } from "./fixture.js";

test("reading page stays within its transfer budget", async ({ page, context }, testInfo) => {
  const session = await context.newCDPSession(page);
  await session.send("Performance.enable");
  const navigationStart = Date.now();
  await page.goto("/n/Reading.md");
  await expect(page.locator("[data-note-body]")).toBeVisible();
  const coldNavigationMilliseconds = Date.now() - navigationStart;
  expect(coldNavigationMilliseconds).toBeLessThan(6000);
  // Layout can be visible one frame before Chromium publishes the paint timestamp.
  await page.waitForFunction(() => performance.getEntriesByName("first-contentful-paint").length > 0);
  const { resources, navigationBytes, firstContentfulPaintMilliseconds } = await page.evaluate(() => {
    const resources = performance.getEntriesByType("resource")
      .map((entry) => ({
        path: new URL(entry.name).pathname,
        type: entry.initiatorType,
        bytes: entry.encodedBodySize,
        duration: entry.duration,
      }));
    return {
      resources,
      navigationBytes: performance.getEntriesByType("navigation")[0]?.encodedBodySize ?? 0,
      firstContentfulPaintMilliseconds: performance.getEntriesByName("first-contentful-paint")[0]?.startTime ?? null,
    };
  });
  const scripts = resources.filter((entry) => entry.type === "script");
  const stylesheets = resources.filter((entry) => entry.type === "link" && entry.path.endsWith(".css"));
  const totalTransferBytes = navigationBytes + resources.reduce((total, entry) => total + entry.bytes, 0);
  const { metrics } = await session.send("Performance.getMetrics");
  const measurement = { navigationBytes, resources, totalTransferBytes, firstContentfulPaintMilliseconds, coldNavigationMilliseconds,
    scriptDurationSeconds: metrics.find((metric) => metric.name === "ScriptDuration")?.value };
  await testInfo.attach("reading-performance", { body: JSON.stringify(measurement, null, 2), contentType: "application/json" });
  console.log(JSON.stringify(measurement));
  expect(scripts[0].bytes).toBeGreaterThan(0);
  expect(scripts[0].bytes).toBeLessThan(121_000);
  expect(scripts.map((entry) => entry.path)).toEqual(["/static/app.js"]);
  expect(stylesheets.map((entry) => entry.path)).toEqual(["/static/app.css"]);
  expect(stylesheets[0].bytes).toBeGreaterThan(0);
  // Shared typography, capture receipts and passage feedback add about 7.5 KB.
  // Allow 370 KB of assets while retaining the 400 KB whole-page ceiling and
  // the same paint/interaction limits; page-specific work stays lazy-loaded.
  expect(stylesheets[0].bytes).toBeLessThan(249_000);
  expect(scripts[0].bytes + stylesheets[0].bytes).toBeLessThan(370_000);
  expect(navigationBytes).toBeGreaterThan(0);
  expect(totalTransferBytes).toBeLessThan(400_000);
  expect(firstContentfulPaintMilliseconds).not.toBeNull();
  expect(firstContentfulPaintMilliseconds).toBeLessThan(1500);
});

test("reading and search stay responsive with a slow CPU and connection", async ({ page, context }, testInfo) => {
  const session = await context.newCDPSession(page);
  await session.send("Emulation.setCPUThrottlingRate", { rate: 4 });
  await session.send("Network.enable");
  await session.send("Network.emulateNetworkConditions", {
    offline: false, latency: 100, downloadThroughput: 200_000, uploadThroughput: 100_000,
  });
  await page.addInitScript(() => {
    window.readingLongTasks = [];
    new PerformanceObserver((list) => {
      window.readingLongTasks.push(...list.getEntries().map((entry) => entry.duration));
    }).observe({ type: "longtask", buffered: true });
  });
  const navigationStart = Date.now();
  await page.goto("/n/Reading.md");
  await expect(page.locator("[data-note-body]")).toBeVisible();
  const coldNavigationMilliseconds = Date.now() - navigationStart;
  expect(coldNavigationMilliseconds).toBeLessThan(5000);
  // The body has layout before a throttled CPU records the paint entry, so wait
  // for the entry; its startTime, not the wait, is what the budget measures.
  await page.waitForFunction(() => performance.getEntriesByName("first-contentful-paint").length > 0)
    .catch(() => {});
  const firstContentfulPaintMilliseconds = await page.evaluate(() =>
    performance.getEntriesByName("first-contentful-paint")[0]?.startTime ?? null);
  expect(firstContentfulPaintMilliseconds).not.toBeNull();
  // Paint is when the reading page first feels responsive; waiting for the
  // document to finish is a separate budget and can hide a blank first screen.
  expect(firstContentfulPaintMilliseconds).toBeLessThan(3500);
  await page.keyboard.press("/");
  const search = page.locator("#search-input");
  const started = Date.now();
  await search.fill("Reading");
  await expect(page.locator(".search-result-title").first()).toHaveText("Reading");
  const searchMilliseconds = Date.now() - started;
  const longTasks = await page.evaluate(() => window.readingLongTasks);
  const measurement = { coldNavigationMilliseconds, firstContentfulPaintMilliseconds, searchMilliseconds, longTasks };
  await testInfo.attach("throttled-reading", { body: JSON.stringify(measurement), contentType: "application/json" });
  console.log(JSON.stringify(measurement));
  // Broad ceilings catch an unusable page without turning machine speed into
  // a benchmark contest. The artifact retains the actual measurements.
  expect(searchMilliseconds).toBeLessThan(3000);
  expect(Math.max(0, ...longTasks)).toBeLessThan(1000);
});
