// @vitest-environment jsdom

import { afterEach, describe, expect, it, vi } from "vitest";

import { initSinceReview, sinceReviewOpenKey } from "./daily-brief-since-review";
import { jsonResponse, waitForExpect } from "./shared.test-helpers";

const item = (view: string, notes: string[], action = "acknowledge", fingerprint = ""): string => `
  <li data-since-review-view="${view}" data-since-review-fingerprint="${fingerprint}">
    <details><summary>${view} — ${notes.length} new matches</summary>
      <ul>${notes.map((rel) => `<li><a href="/n/${rel}" data-since-review-note="${rel}.md">${rel}</a></li>`).join("")}</ul>
      <button type="button" data-since-review-action="${action}">Act</button>
    </details>
  </li>`;

const mount = (...items: string[]): HTMLElement => {
  document.body.innerHTML = `
    <section data-since-review data-since-review-endpoint="/api/views/watch" data-since-review-csrf="tok">
      <h2 id="since-review-heading" tabindex="-1">Since your last review</h2>
      <ul>${items.join("")}</ul>
      <p data-since-review-message role="status"></p>
    </section>`;
  return document.querySelector<HTMLElement>("[data-since-review]")!;
};

const memoryStorage = (initial: Record<string, string> = {}) => {
  const values = new Map(Object.entries(initial));
  return { getItem: (key: string) => values.get(key) ?? null, setItem: (key: string, value: string) => void values.set(key, value), values };
};

const button = (view: string) => document.querySelector<HTMLButtonElement>(`[data-since-review-view="${view}"] [data-since-review-action]`)!;
const message = () => document.querySelector("[data-since-review-message]")!.textContent || "";

afterEach(() => {
  document.body.innerHTML = "";
});

describe("since your last review", () => {
  it("acknowledges only the shown notes of one view and keeps the others", async () => {
    mount(item("ML", ["a", "b"], "acknowledge", "f1"), item("WIP", ["c"]));
    const bodies: unknown[] = [];
    const fetcher = vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
      bodies.push(JSON.parse(String(init?.body)));
      return jsonResponse({ ok: true, action: "acknowledge", watches: [{ view: "ML", status: "active", new: [] }, { view: "WIP", status: "active", new: [{ rel_path: "c.md" }] }] });
    });
    initSinceReview({ fetch: fetcher, storage: memoryStorage() });

    button("ML").click();
    await waitForExpect(() => expect(document.querySelector('[data-since-review-view="ML"]')).toBeNull());
    expect(bodies).toEqual([{ action: "acknowledge", name: "ML", paths: ["a.md", "b.md"], fingerprint: "f1" }]);
    expect(document.querySelector('[data-since-review-view="WIP"]')).not.toBeNull();
    expect(message()).toBe("Marked “ML” reviewed.");
    expect(document.activeElement?.textContent).toContain("WIP");
  });

  it("says when the list is clear and when newer matches arrived meanwhile", async () => {
    mount(item("ML", ["a"]));
    const fetcher = vi.fn(async () => jsonResponse({ ok: true, watches: [{ view: "ml", status: "active", new: [{ rel_path: "z.md" }] }] }));
    initSinceReview({ fetch: fetcher, storage: null });
    button("ML").click();
    await waitForExpect(() => expect(message()).toContain("1 newer match arrived"));

    mount(item("ML", ["a"]));
    initSinceReview({ fetch: vi.fn(async () => jsonResponse({ ok: true, watches: [{ view: "ML", status: "active", new: [] }] })), storage: null });
    button("ML").click();
    await waitForExpect(() => expect(message()).toContain("You're all caught up."));
    expect(document.activeElement?.id).toBe("since-review-heading");
  });

  it("acknowledges a redefined view without paths and unwatches a missing one", async () => {
    mount(item("Changed", [], "acknowledge", "f2"), item("Gone", [], "unwatch"));
    const bodies: unknown[] = [];
    const fetcher = vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
      bodies.push(JSON.parse(String(init?.body)));
      return jsonResponse({ ok: true, watches: [] });
    });
    initSinceReview({ fetch: fetcher, storage: null });
    button("Changed").click();
    await waitForExpect(() => expect(bodies).toHaveLength(1));
    button("Gone").click();
    await waitForExpect(() => expect(message()).toContain("Stopped watching “Gone”."));
    expect(bodies).toEqual([{ action: "acknowledge", name: "Changed", fingerprint: "f2" }, { action: "unwatch", name: "Gone" }]);
  });

  it("can acknowledge a large list within the request size limit", async () => {
    // The benchmark's 10,000 notes at 112-byte nested paths: over 1 MiB as one array.
    const rels = Array.from({ length: 10_000 }, (_, i) => `area/project/${"x".repeat(80)}/note-${String(i).padStart(5, "0")}`.padEnd(109, "y"));
    mount(item("Big", rels, "acknowledge", "f3"));
    const all = rels.map((rel) => `${rel}.md`);
    expect(new TextEncoder().encode(JSON.stringify(all)).length).toBeGreaterThan(1 << 20);
    const sizes: number[] = [];
    const sent: string[] = [];
    const fetcher = vi.fn(async (_input: RequestInfo | URL, init?: RequestInit) => {
      const body = String(init?.body);
      sizes.push(new TextEncoder().encode(body).length);
      const parsed = JSON.parse(body) as { paths: string[]; fingerprint: string };
      expect(parsed.fingerprint).toBe("f3");
      sent.push(...parsed.paths);
      return jsonResponse({ ok: true, watches: [{ view: "Big", status: "active", new: [{ rel_path: "late.md" }] }] });
    });
    initSinceReview({ fetch: fetcher, storage: null });
    button("Big").click();
    await waitForExpect(() => expect(document.querySelector('[data-since-review-view="Big"]')).toBeNull());
    expect(sizes.length).toBeGreaterThan(1);
    expect(Math.max(...sizes)).toBeLessThan(1 << 20);
    // Exactly the shown notes, so a match that arrived later stays new.
    expect(sent).toEqual(all);
    expect(message()).toContain("1 newer match arrived");
  });

  it("keeps the item and reports a failed request", async () => {
    mount(item("ML", ["a"]));
    initSinceReview({ fetch: vi.fn(async () => jsonResponse({ ok: false, code: "conflict", message: "notes could not be read" }, 409)), storage: null });
    button("ML").click();
    await waitForExpect(() => expect(message()).toContain("could not be read"));
    expect(button("ML").disabled).toBe(false);
  });

  it("restores and remembers which views were expanded", async () => {
    const storage = memoryStorage({ [sinceReviewOpenKey]: JSON.stringify(["WIP"]) });
    mount(item("ML", ["a"]), item("WIP", ["c"]));
    initSinceReview({ fetch: vi.fn(), storage });
    const details = (view: string) => document.querySelector<HTMLDetailsElement>(`[data-since-review-view="${view}"] details`)!;
    expect(details("WIP").open).toBe(true);
    expect(details("ML").open).toBe(false);
    details("ML").open = true;
    await waitForExpect(() => expect(JSON.parse(storage.values.get(sinceReviewOpenKey) || "[]")).toEqual(["ML", "WIP"]));
  });
});
