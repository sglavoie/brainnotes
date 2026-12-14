// @vitest-environment jsdom

import { afterEach, describe, expect, it, vi } from "vitest";

import { normalizeSavedViewsResponse } from "./api-views";
import { initSavedViews } from "./saved-views";
import { savedViewHref, savedViewsRequestEvent } from "./saved-views-model";
import { initSavedViewWatch } from "./saved-views-watch";
import { jsonResponse, mountNav, setLocation, viewsPayload, waitForExpect } from "./saved-views.test-helpers";

const mountWatch = (): HTMLButtonElement => {
  mountNav();
  document.body.insertAdjacentHTML("beforeend", `
    <div data-saved-views-watch data-saved-views-csrf="tok" hidden>
      <button type="button" data-saved-views-watch-toggle aria-pressed="false">Watch view</button>
      <p data-saved-views-watch-status role="status"></p>
    </div>`);
  return document.querySelector<HTMLButtonElement>("[data-saved-views-watch-toggle]")!;
};

const watchesPayload = (names: string[]) => ({ ok: true, action: "watch", watches: names.map((view) => ({ view, status: "active", new: [] })) });

afterEach(() => {
  document.body.innerHTML = "";
});

describe("saved view watch toggle", () => {
  it("stays hidden unless the page shows a saved view exactly", async () => {
    setLocation("/library?expr=tag%3Aother");
    mountWatch();
    initSavedViews({ fetch: vi.fn(async () => jsonResponse(viewsPayload())) });
    initSavedViewWatch(vi.fn());
    await waitForExpect(() => expect(document.querySelectorAll("a[data-saved-view]")).toHaveLength(2));
    expect(document.querySelector<HTMLElement>("[data-saved-views-watch]")!.hidden).toBe(true);
  });

  it("watches and unwatches the current view, reflecting state in the button and nav", async () => {
    setLocation("/library?expr=tag%3Afocus+and+not+folder%3AArchive&sort=-modified");
    const button = mountWatch();
    const bodies: unknown[] = [];
    const fetcher = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input) === "/api/views") return jsonResponse(viewsPayload());
      const body = JSON.parse(String(init?.body)) as { action: string };
      bodies.push(body);
      expect(new Headers(init?.headers).get("X-BN-CSRF")).toBe("tok");
      return jsonResponse(watchesPayload(body.action === "watch" ? ["Focus"] : []));
    });
    initSavedViews({ fetch: fetcher });
    initSavedViewWatch(fetcher);

    await waitForExpect(() => expect(button.closest<HTMLElement>("[data-saved-views-watch]")!.hidden).toBe(false));
    expect(button.textContent).toBe("Watch “Focus”");
    expect(button.getAttribute("aria-pressed")).toBe("false");

    button.click();
    await waitForExpect(() => expect(button.getAttribute("aria-pressed")).toBe("true"));
    expect(bodies[0]).toEqual({ action: "watch", name: "Focus" });
    expect(document.querySelector("[data-saved-views-watch-status]")!.textContent).toContain("Daily Brief");
    expect(document.querySelector('a[data-saved-view="Focus"]')!.hasAttribute("data-saved-view-watched")).toBe(true);

    button.click();
    await waitForExpect(() => expect(button.getAttribute("aria-pressed")).toBe("false"));
    expect(bodies[1]).toEqual({ action: "unwatch", name: "Focus" });
    expect(document.querySelector('a[data-saved-view="Focus"]')!.hasAttribute("data-saved-view-watched")).toBe(false);
  });

  it("keeps the state and reports a refused watch", async () => {
    setLocation("/library?expr=tag%3Afocus+and+not+folder%3AArchive&sort=-modified");
    const button = mountWatch();
    const fetcher = vi.fn(async (input: RequestInfo | URL) => String(input) === "/api/views"
      ? jsonResponse(viewsPayload())
      : jsonResponse({ ok: false, code: "conflict", message: "2 notes could not be read" }, 409));
    initSavedViews({ fetch: fetcher });
    initSavedViewWatch(fetcher);
    await waitForExpect(() => expect(button.textContent).toBe("Watch “Focus”"));
    button.click();
    await waitForExpect(() => expect(document.querySelector("[data-saved-views-watch-status]")!.textContent).toContain("could not be read"));
    expect(button.getAttribute("aria-pressed")).toBe("false");
    expect(button.disabled).toBe(false);
  });

  it("reads the watched flag from the views list", () => {
    const payload = viewsPayload();
    (payload.views[0] as Record<string, unknown>).watched = true;
    const views = normalizeSavedViewsResponse(payload).views;
    expect(views[0].watched).toBe(true);
    expect(views[1]).not.toHaveProperty("watched");
  });
});

describe("saved view watch identity", () => {
  it("targets both named views when their query shapes are identical", async () => {
    const payload = viewsPayload();
    payload.views.splice(1, 0, { ...payload.views[0], name: "Focus Twin", description: "" });
    const [focus, twin] = normalizeSavedViewsResponse(payload).views;
    let watched: string[] = [];
    const bodies: { action: string; name: string }[] = [];
    const fetcher = vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input) === "/api/views") return jsonResponse(payload);
      const body = JSON.parse(String(init?.body)) as { action: string; name: string };
      bodies.push(body);
      watched = body.action === "watch" ? [...watched, body.name] : watched.filter((name) => name !== body.name);
      return jsonResponse(watchesPayload(watched));
    });
    const open = async (href: string, label: string): Promise<void> => {
      setLocation(href);
      window.dispatchEvent(new CustomEvent(savedViewsRequestEvent));
      await waitForExpect(() => expect(button.textContent).toBe(label));
    };
    const isWatched = (name: string) => document.querySelector(`a[data-saved-view="${name}"]`)!.hasAttribute("data-saved-view-watched");
    const toggle = async (pressed: string): Promise<void> => {
      button.click();
      await waitForExpect(() => expect(button.getAttribute("aria-pressed")).toBe(pressed));
    };

    setLocation(savedViewHref(twin, "/library"));
    const button = mountWatch();
    initSavedViews({ fetch: fetcher });
    initSavedViewWatch(fetcher);
    await waitForExpect(() => expect(button.textContent).toBe("Watch “Focus Twin”"));
    expect(document.querySelector('a[aria-current="true"]')!.getAttribute("data-saved-view")).toBe("Focus Twin");

    await toggle("true");
    expect(bodies.at(-1)).toEqual({ action: "watch", name: "Focus Twin" });
    expect(document.querySelector("[data-saved-views-watch-status]")!.textContent).toContain("“Focus Twin”");
    expect([isWatched("Focus"), isWatched("Focus Twin")]).toEqual([false, true]);

    await open(savedViewHref(focus, "/library"), "Watch “Focus”");
    expect(button.getAttribute("aria-pressed")).toBe("false");
    await toggle("true");
    expect(bodies.at(-1)).toEqual({ action: "watch", name: "Focus" });
    expect([isWatched("Focus"), isWatched("Focus Twin")]).toEqual([true, true]);

    await toggle("false");
    expect(bodies.at(-1)).toEqual({ action: "unwatch", name: "Focus" });
    expect([isWatched("Focus"), isWatched("Focus Twin")]).toEqual([false, true]);

    await open(savedViewHref(twin, "/library"), "Watch “Focus Twin”");
    expect(button.getAttribute("aria-pressed")).toBe("true");
    await toggle("false");
    expect(bodies.at(-1)).toEqual({ action: "unwatch", name: "Focus Twin" });
    expect([isWatched("Focus"), isWatched("Focus Twin")]).toEqual([false, false]);

    // The Brief's Open view link (savedViewLibraryHref in Go) sorts its keys.
    await open("/library?expr=tag%3Afocus+and+not+folder%3AArchive&saved_view=Focus+Twin&sort=-modified", "Watch “Focus Twin”");
    await toggle("true");
    expect(bodies.at(-1)).toEqual({ action: "watch", name: "Focus Twin" });
  });
});
