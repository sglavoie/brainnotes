import type { SavedViewSummary } from "./api-types";
import { savedViewIsCurrent } from "./saved-views-current";
import { savedViewsEvent, savedViewsRequestEvent, savedViewsUpdateEvent, type FetchLike } from "./saved-views-model";
import { postViewWatch } from "./saved-views-requests";
import { setStatusText } from "./status";

export type SavedViewWatchHandle = { sync: (views: SavedViewSummary[]) => void };

/**
 * Wires the Library's watch toggle. It appears only while the page shows a
 * saved view exactly, and is a pressed/unpressed button whose name stays the
 * same, so a screen reader announces the state change rather than a new control.
 */
export const initSavedViewWatch = (
  fetcher: FetchLike = (input, init) => fetch(input, init)
): SavedViewWatchHandle | null => {
  const root = document.querySelector<HTMLElement>("[data-saved-views-watch]");
  const button = root?.querySelector<HTMLButtonElement>("[data-saved-views-watch-toggle]");
  if (!root || !button) return null;
  const status = root.querySelector<HTMLElement>("[data-saved-views-watch-status]");
  const token = root.dataset.savedViewsCsrf || "";
  let views: SavedViewSummary[] = [];
  let current: SavedViewSummary | null = null;

  const sync = (next: SavedViewSummary[]): void => {
    views = next;
    const url = new URL(window.location.href);
    const found = views.find((view) => savedViewIsCurrent(view, url)) || null;
    if (found?.name !== current?.name) setStatusText(status, "");
    current = found;
    root.hidden = !current;
    if (!current) return;
    button.textContent = `Watch “${current.name}”`;
    button.setAttribute("aria-pressed", current.watched ? "true" : "false");
  };

  button.addEventListener("click", () => {
    const view = current;
    if (!view || button.disabled) return;
    const watching = !view.watched;
    button.disabled = true;
    setStatusText(status, watching ? "Watching…" : "Stopping the watch…", "is-loading");
    void postViewWatch(fetcher, token, { action: watching ? "watch" : "unwatch", name: view.name }).then((outcome) => {
      button.disabled = false;
      if (!outcome.ok) {
        setStatusText(status, outcome.message, "is-error");
        return;
      }
      const watched = new Set(outcome.watches.map((watch) => watch.view.toLowerCase()));
      const updated = views.map((entry) => ({ ...entry, watched: watched.has(entry.name.toLowerCase()) }));
      // The nav re-renders and republishes, which syncs this button too.
      window.dispatchEvent(new CustomEvent(savedViewsUpdateEvent, { detail: updated }));
      sync(updated);
      setStatusText(status, watching
        ? `Watching “${view.name}”. Notes that start matching it will appear in your Daily Brief.`
        : `Stopped watching “${view.name}”.`, "is-success");
    });
  });

  window.addEventListener(savedViewsEvent, (event) => sync((event as CustomEvent<SavedViewSummary[]>).detail));
  window.dispatchEvent(new CustomEvent(savedViewsRequestEvent));
  return { sync };
};
