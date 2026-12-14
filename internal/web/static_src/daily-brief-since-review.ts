import type { ViewWatchAction, ViewWatchRequest, ViewWatchReview } from "./api";
import type { FetchLike } from "./daily-brief-model";
import { postViewWatch, type ViewWatchOutcome } from "./saved-views-requests";
import { setStatusText } from "./status";

type OpenStore = Pick<Storage, "getItem" | "setItem"> | null;
export type SinceReviewDeps = { fetch?: FetchLike; storage?: OpenStore };

// Which views were expanded survives a visit to a note and the way back, so a
// reader returns to the list they were working through.
export const sinceReviewOpenKey = "bn.since-review.open";

const sessionStore = (): OpenStore => {
  try {
    return window.sessionStorage;
  } catch {
    return null;
  }
};

const items = (root: HTMLElement): HTMLElement[] =>
  Array.from(root.querySelectorAll<HTMLElement>("[data-since-review-view]"));

const viewName = (item: HTMLElement): string => item.dataset.sinceReviewView || "";

const readOpen = (storage: OpenStore): string[] => {
  try {
    const parsed: unknown = JSON.parse(storage?.getItem(sinceReviewOpenKey) || "[]");
    return Array.isArray(parsed) ? parsed.filter((name): name is string => typeof name === "string") : [];
  } catch {
    return [];
  }
};

const saveOpen = (root: HTMLElement, storage: OpenStore): void => {
  const open = items(root).filter((item) => item.querySelector("details")?.open).map(viewName);
  try {
    storage?.setItem(sinceReviewOpenKey, JSON.stringify(open));
  } catch {
    /* Private browsing can refuse storage; expansion is only a convenience. */
  }
};

const restoreOpen = (root: HTMLElement, storage: OpenStore): void => {
  const open = new Set(readOpen(storage));
  for (const item of items(root)) {
    const details = item.querySelector("details");
    if (details && open.has(viewName(item))) details.open = true;
  }
};

const plural = (count: number, one: string, many: string): string => (count === 1 ? one : many);

// doneMessage reports one finished action. A match that reached the view after
// the page loaded was not shown, so it stays new and is named here.
export const doneMessage = (action: ViewWatchAction, name: string, watches: ViewWatchReview[], remaining: number): string => {
  if (action === "unwatch") return `Stopped watching “${name}”.${remaining ? "" : " You're all caught up."}`;
  const later = watches.find((watch) => watch.view.toLowerCase() === name.toLowerCase())?.new.length || 0;
  if (later) {
    return `Marked “${name}” reviewed. ${later} newer ${plural(later, "match", "matches")} arrived since this page loaded; reload to see ${plural(later, "it", "them")}.`;
  }
  return `Marked “${name}” reviewed.${remaining ? "" : " You're all caught up."}`;
};

/**
 * Wires the Daily Brief's "Since your last review" section: remembers which
 * views are expanded, and acknowledges or unwatches one view at a time. An
 * acknowledgement sends the notes on screen, so a match that arrived after the
 * page loaded stays new for the next review. A list too large for one request
 * is acknowledged in batches that each fit the server's body limit.
 */
export const initSinceReview = (deps: SinceReviewDeps = {}): void => {
  const root = document.querySelector<HTMLElement>("[data-since-review]");
  if (!root) return;
  const storage = deps.storage === undefined ? sessionStore() : deps.storage;
  restoreOpen(root, storage);
  // toggle does not bubble; capture sees every disclosure in the section.
  root.addEventListener("toggle", () => saveOpen(root, storage), true);
  const ctx: ActionContext = {
    root,
    storage,
    fetcher: deps.fetch || ((input, init) => fetch(input, init)),
    message: root.querySelector<HTMLElement>("[data-since-review-message]"),
  };
  root.addEventListener("click", (event) => {
    const button = event.target instanceof Element ? event.target.closest<HTMLButtonElement>("[data-since-review-action]") : null;
    const item = button?.closest<HTMLElement>("[data-since-review-view]");
    if (button && item && !button.disabled) void act(ctx, button, item);
  });
};

// The server refuses a request body over 1 MiB; half of that for paths leaves
// ample room for the token, name and fingerprint around them.
export const watchPathBudget = 512 * 1024;

// chunkPaths splits paths into batches whose JSON stays within budget bytes.
// Acknowledging a subset only adds to the baseline, so batches compose.
export const chunkPaths = (paths: string[], budget = watchPathBudget): string[][] => {
  const encoder = new TextEncoder();
  const chunks: string[][] = [];
  let chunk: string[] = [];
  let size = 0;
  for (const path of paths) {
    const bytes = encoder.encode(JSON.stringify(path)).length + 1;
    if (chunk.length && size + bytes > budget) {
      chunks.push(chunk);
      chunk = [];
      size = 0;
    }
    chunk.push(path);
    size += bytes;
  }
  if (chunk.length) chunks.push(chunk);
  return chunks;
};

// watchRequests sends the notes on screen, in as many requests as the size
// limit needs, each with the definition they were rendered from, so the server
// refuses the acknowledgement once the query has changed.
const watchRequests = (action: ViewWatchAction, name: string, item: HTMLElement): ViewWatchRequest[] => {
  const paths = Array.from(item.querySelectorAll<HTMLElement>("[data-since-review-note]"), (link) => link.dataset.sinceReviewNote || "");
  const fingerprint = item.dataset.sinceReviewFingerprint || "";
  const base = { action, name, ...(fingerprint ? { fingerprint } : {}) };
  if (!paths.length || action !== "acknowledge") return [{ ...base, ...(paths.length ? { paths } : {}) }];
  return chunkPaths(paths).map((chunk) => ({ ...base, paths: chunk }));
};

// send posts each request in turn and stops at the first failure; batches
// already accepted stay acknowledged and a retry resends them harmlessly.
const send = async (ctx: ActionContext, requests: ViewWatchRequest[], pending: string): Promise<ViewWatchOutcome> => {
  const endpoint = ctx.root.dataset.sinceReviewEndpoint || undefined;
  let outcome: ViewWatchOutcome = { ok: true, watches: [] };
  for (const [index, request] of requests.entries()) {
    if (requests.length > 1) setStatusText(ctx.message, `${pending} (${index + 1} of ${requests.length})`, "is-loading");
    outcome = await postViewWatch(ctx.fetcher, ctx.root.dataset.sinceReviewCsrf || "", request, endpoint);
    if (!outcome.ok) return outcome;
  }
  return outcome;
};

type ActionContext = { root: HTMLElement; storage: OpenStore; fetcher: FetchLike; message: HTMLElement | null };

const act = async (ctx: ActionContext, button: HTMLButtonElement, item: HTMLElement): Promise<void> => {
  const { root, message } = ctx;
  const name = viewName(item);
  const action = button.dataset.sinceReviewAction as ViewWatchAction;
  button.disabled = true;
  const pending = action === "unwatch" ? `Stopping the watch on “${name}”…` : `Marking “${name}” reviewed…`;
  setStatusText(message, pending, "is-loading");
  const outcome = await send(ctx, watchRequests(action, name, item), pending);
  if (!outcome.ok) {
    button.disabled = false;
    setStatusText(message, outcome.message, "is-error");
    return;
  }
  const all = items(root);
  const index = all.indexOf(item);
  const following = all[index + 1] || all[index - 1];
  item.remove();
  saveOpen(root, ctx.storage);
  setStatusText(message, doneMessage(action, name, outcome.watches, items(root).length), "is-success");
  // Keep keyboard focus in the list instead of dropping it on the body.
  (following?.querySelector<HTMLElement>("summary") || root.querySelector<HTMLElement>("#since-review-heading"))?.focus();
};
