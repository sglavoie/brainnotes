// Contexts: one working set per project or mode, so the notes for what you
// are doing now sit together in a vertical list. Each context is a small note
// (New Context… creates Contexts/<name>.md); its `context_notes` and
// `context_next` frontmatter (written by the server) say which notes belong
// and what to do next. Finish Context archives the note, and Review Contexts…
// walks through them all. Which context is active, and the editor tabs each
// one had open, are this workspace's own state. Switching saves the tabs to the
// context you leave, asks for its next step, closes them and reopens the
// tabs of the one you enter. Pinned notes ("Always") stay open throughout.
// Dragging rearranges it all: see dropController.
"use strict";

const path = require("path");
const vscode = require("vscode");

const ACTIVE = "brainnotes.activeContext";
const LAYOUTS = "brainnotes.contextLayouts";
const TREE_MIME = "application/vnd.code.tree.brainnotes.contexts";
const URI_LIST = "text/uri-list";

function textTabs() {
  return vscode.window.tabGroups.all.flatMap((g) => g.tabs.filter((t) => t.input instanceof vscode.TabInputText));
}

// layoutOf records each tab's note and column, and which tab each group and
// the window had in front. Split sizes are not in the API, so they are not kept.
function layoutOf(tabs) {
  return tabs.map((t) => ({
    uri: t.input.uri.toString(), column: t.group.viewColumn, active: t.isActive, focused: t.isActive && t.group.isActive,
  }));
}

async function restoreLayout(layout) {
  const show = (t, preserveFocus) => Promise.resolve(vscode.window.showTextDocument(vscode.Uri.parse(t.uri),
    { viewColumn: t.column, preview: false, preserveFocus })).catch(() => undefined); // a note since removed is skipped
  for (const t of layout) await show(t, true);
  for (const t of layout.filter((t) => t.active && !t.focused)) await show(t, true);
  const focused = layout.find((t) => t.focused);
  if (focused) await show(focused, false);
}

// saveDirty saves the tabs' unsaved notes, if the person agrees.
async function saveDirty(tabs) {
  const dirty = tabs.filter((t) => t.isDirty);
  if (dirty.length === 0) return true;
  const save = "Save and Switch";
  const answer = await vscode.window.showWarningMessage(
    `Save ${dirty.length} unsaved note${dirty.length === 1 ? "" : "s"} before switching?`, { modal: true }, save);
  if (answer !== save) return false;
  for (const t of dirty) {
    const doc = vscode.workspace.textDocuments.find((d) => d.uri.toString() === t.input.uri.toString());
    if (!doc || !(await doc.save())) return false;
  }
  return true;
}

// daysSince counts calendar days from a YYYY-MM-DD date to today, in local
// time. Rounding absorbs the hour a clock change adds or removes.
function daysSince(date) {
  const [y, m, d] = date.split("-").map(Number);
  return Math.round((new Date().setHours(0, 0, 0, 0) - new Date(y, m - 1, d)) / 86_400_000);
}

// staleAge is the days since a context's step was last set, when that is
// more than brainnotes.contexts.staleDays (0 turns it off); otherwise 0.
function staleAge(c) {
  const limit = vscode.workspace.getConfiguration("brainnotes").get("contexts.staleDays");
  const age = c.stepSince ? daysSince(c.stepSince) : 0;
  return limit > 0 && age > limit ? age : 0;
}

// LEADING_LINK is one wikilink without a heading at the start of a text, with
// the same boundaries as the server's parser (internal/wikilink/parse.go).
const LEADING_LINK = /^\[\[([^\][|#\r\n]+)(?:\|[^\][\r\n]+)?\]\]/;

// contextCaptures are the inbox entries tagged with a context: those starting
// with a link to it, as Capture to Inbox writes them, aliased or not.
function contextCaptures(entries, title) {
  return entries.filter((e) => LEADING_LINK.exec(e.text)?.[1] === title);
}

// canTagCaptures is whether a link to title survives the capture writer, which
// folds each run of whitespace to one space, and names that note: "[", "]", "|"
// and "#" end or change a link's target. Any other title's captures could link
// to, or count for, a different note.
function canTagCaptures(title) {
  return !/ {2}|[^\S ]|[\u0085\][|#]/.test(title);
}

function registerContexts(context, { NoteView, noteItem, messageItem, groupItem, request, runCommand, loadPinned, activeNoteUri, showCaptures, onFinish }) {
  const state = context.workspaceState;
  const active = () => state.get(ACTIVE);
  let contexts = [];
  let captures; // what fetchCaptures last answered the view
  const status = vscode.window.createStatusBarItem(vscode.StatusBarAlignment.Left, 1);
  status.command = "brainnotes.switchContext";
  context.subscriptions.push(status);

  const current = () => contexts.find((c) => c.hub.uri === active());

  function showStatus() {
    const c = current();
    if (!c) return status.hide();
    const next = c.next && c.next.length > 48 ? `${c.next.slice(0, 47)}…` : c.next;
    status.text = `$(target) ${c.hub.title}${next ? `: ${next}` : ""}`;
    status.tooltip = `Context: ${c.hub.title}${c.next ? `\nNext: ${c.next}` : ""}\nClick to switch context.`;
    status.show();
  }

  async function fetch() {
    ({ contexts } = await request("bn/contexts", {}));
    showStatus();
    return contexts;
  }

  // fetchCaptures answers the inbox entries, or undefined when there is no
  // inbox to read.
  async function fetchCaptures() {
    const inbox = await request("bn/inbox", {}).catch(() => undefined);
    return inbox?.configured ? inbox.entries : undefined;
  }

  function contextItem(c) {
    const isActive = c.hub.uri === active();
    const next = messageItem(c.next || "Set the next step…");
    next.iconPath = new vscode.ThemeIcon("arrow-right");
    next.contextValue = "contextNext";
    next.command = { command: "brainnotes.setContextNext", title: "Set Next Step…", arguments: [{ hub: c.hub }] };
    const tabs = tabItems(c.hub, isActive);
    // A note of the context that is also a tab is listed once, in the
    // context's order, and its × closes the tab as for any other.
    const folder = (rel) => path.posix.dirname(rel) === "." ? "" : path.posix.dirname(rel);
    const notes = c.notes.map((n) => {
      const tab = tabs.find((t) => t.tab.uri === vscode.Uri.parse(n.uri).toString());
      const item = noteItem(n, [folder(n.relPath), tab?.description].filter(Boolean).join(" · "), tab ? "contextNoteTab" : "contextNote");
      item.tab = tab?.tab;
      return item;
    });
    const children = [
      next,
      noteItem(c.hub, "context note", "contextHub"),
      ...notes,
      ...tabs.filter((t) => !notes.some((n) => n.tab === t.tab)),
      ...(c.missing || []).map((m) => messageItem(`${m} (no such note)`)),
      ...trailGroup(c),
    ];
    for (const child of children) child.hub = c.hub;
    const count = `${tabs.length} tab${tabs.length === 1 ? "" : "s"}`;
    const age = staleAge(c);
    const description = `${isActive ? "active · " : ""}${count}${age ? ` · ${age}d` : ""}`;
    const item = groupItem(c.hub.title, description, children, "context");
    const lines = [];
    if (age) lines.push(`The next step has not changed since ${c.stepSince}.`);
    if (captures) {
      const tagged = contextCaptures(captures, c.hub.title).length;
      lines.push(`${tagged} capture${tagged === 1 ? "" : "s"} in the inbox.`);
    }
    if (lines.length > 0) item.tooltip = [c.hub.title, ...lines].join("\n");
    item.collapsibleState = isActive ? vscode.TreeItemCollapsibleState.Expanded : vscode.TreeItemCollapsibleState.Collapsed;
    item.iconPath = new vscode.ThemeIcon(isActive ? "target" : "folder");
    item.hub = c.hub;
    return item;
  }

  // trailGroup holds a context's past steps, if any; the trail's first
  // entry is the current step, listed above.
  function trailGroup(c) {
    const past = c.trail.slice(1).map((entry) => messageItem(entry));
    if (past.length === 0) return [];
    for (const item of past) item.hub = c.hub;
    const group = groupItem("Trail", String(past.length), past, "contextTrail");
    group.collapsibleState = vscode.TreeItemCollapsibleState.Collapsed;
    group.iconPath = new vscode.ThemeIcon("history");
    return [group];
  }

  // tabItems are the tabs a context reopens on return: the open editors
  // for the active one, its saved tabs otherwise.
  function tabItems(hub, isActive) {
    const tabs = isActive ? layoutOf(textTabs()) : state.get(LAYOUTS, {})[hub.uri] || [];
    const columns = new Set(tabs.map((t) => t.column)).size;
    return tabs.map((t) => {
      const uri = vscode.Uri.parse(t.uri);
      const base = path.basename(uri.fsPath);
      const item = noteItem({ uri: t.uri, title: base.endsWith(".md") ? base.slice(0, -3) : base, relPath: vscode.workspace.asRelativePath(uri, false) },
        columns > 1 ? `column ${t.column}` : "", "contextTab");
      item.hub = hub;
      item.tab = t;
      return item;
    });
  }

  // closeTab closes a tab of the active context in the editor, or drops it
  // from another context's saved tabs.
  async function closeTab(item) {
    const { uri, column } = item.tab;
    if (item.hub.uri === active()) {
      const tabs = textTabs().filter((t) => t.input.uri.toString() === uri && t.group.viewColumn === column);
      if (tabs.length > 0) await vscode.window.tabGroups.close(tabs);
      return;
    }
    const layouts = state.get(LAYOUTS, {});
    const kept = (layouts[item.hub.uri] || []).filter((t) => t.uri !== uri || t.column !== column);
    await state.update(LAYOUTS, { ...layouts, [item.hub.uri]: kept });
    view.refresh();
  }

  async function load() {
    const always = await loadPinned();
    for (const item of always) item.always = true;
    const group = groupItem("Always", String(always.length), always, "alwaysGroup");
    group.iconPath = new vscode.ThemeIcon("pinned");
    await fetch();
    captures = await fetchCaptures();
    // In the server's order: the one you dragged, then by title.
    const items = [group, ...contexts.map(contextItem)];
    if (contexts.length === 0) {
      const start = messageItem("New Context…");
      start.newContext = true;
      start.iconPath = new vscode.ThemeIcon("add");
      start.command = { command: "brainnotes.newContext", title: "New Context…" };
      items.push(start);
    }
    return items;
  }

  const view = new NoteView(load);
  // The status bar follows writes even while the view is hidden.
  const refresh = view.refresh.bind(view);
  view.refresh = () => {
    refresh();
    fetch().catch(() => {});
  };
  // The active context's tabs follow the editors; the status bar does not change.
  context.subscriptions.push(vscode.window.tabGroups.onDidChangeTabs(() => refresh()));
  context.subscriptions.push(vscode.workspace.onDidChangeConfiguration((e) => {
    if (e.affectsConfiguration("brainnotes.contexts.staleDays")) refresh();
  }));

  // pickContext offers the contexts, the active one first, then New
  // Context…, which creates one.
  async function pickContext(placeHolder, seed) {
    await fetch();
    const picks = contexts.map((c) => ({
      label: c.hub.title, description: c.hub.uri === active() ? "active" : "", detail: c.next, hub: c.hub,
    })).sort((a, b) => (b.hub.uri === active()) - (a.hub.uri === active()));
    picks.push({ label: "$(add) New Context…", create: true });
    const pick = await vscode.window.showQuickPick(picks, { placeHolder, matchOnDetail: true });
    return pick?.create ? newContext(seed && { uris: [seed.uri] }) : pick?.hub;
  }

  // newContext asks for a name and a first step, creates the context note
  // (holding seed's notes, moved from seed's from or unpin, when given) and
  // answers it as a pick.
  async function newContext(seed) {
    const name = await vscode.window.showInputBox({
      prompt: "Name the context", placeHolder: "Tax return 2026, Work, bn contexts feature…",
    });
    if (!name?.trim()) return undefined;
    const next = await vscode.window.showInputBox({ prompt: `First step for ${name.trim()}`, placeHolder: "What will you do first?" });
    if (next === undefined) return undefined;
    const created = await request("workspace/executeCommand", { command: "bn.contextCreate", arguments: [{ ...seed, name, next }] });
    await fetch();
    return { uri: created.uri, title: name.trim(), seeded: Boolean(seed) };
  }

  // askNext asks for a context's next step and writes it. Confirming the same
  // step is written too: it marks the step current. The answer is whether it was written.
  async function askNext(hub, prompt) {
    const before = contexts.find((c) => c.hub.uri === hub.uri)?.next || "";
    const text = await vscode.window.showInputBox({ prompt, value: before, placeHolder: "What will you do first when you come back?" });
    if (text === undefined || !(text.trim() || before)) return false;
    return runCommand("bn.contextNext", { hub: hub.uri, text });
  }

  // switchContext asks for the next step of the context you leave unless
  // quiet, as from the sidebar's one-click button.
  async function switchContext(item, quiet) {
    const hub = item?.hub || await pickContext("Switch to which context?");
    if (!hub || hub.uri === active()) return;
    const leaving = current();
    if (leaving) {
      // Compared in VS Code's spelling: the server may encode a path differently.
      const keep = new Set((await loadPinned()).map((i) => vscode.Uri.parse(i.note.uri).toString()));
      const tabs = textTabs();
      if (!(await saveDirty(tabs.filter((t) => !keep.has(t.input.uri.toString()))))) return;
      await state.update(LAYOUTS, { ...state.get(LAYOUTS, {}), [leaving.hub.uri]: layoutOf(tabs) });
      if (quiet !== true) await askNext(leaving.hub, `Leaving ${leaving.hub.title}: next step when you come back? (Escape keeps it)`);
      // Tabs opened while answering are closed too; a note edited meanwhile asks VS Code's own question.
      const closing = textTabs().filter((t) => !keep.has(t.input.uri.toString()));
      if (closing.length > 0) await vscode.window.tabGroups.close(closing);
    }
    await state.update(ACTIVE, hub.uri);
    view.refresh();
    const layout = state.get(LAYOUTS, {})[hub.uri];
    await restoreLayout(layout?.length ? layout : [{ uri: hub.uri, focused: true }]);
  }

  // targetNote is the note a command names: an Explorer URI, a view item,
  // or else the active editor's note.
  function targetNote(target) {
    const uri = target instanceof vscode.Uri ? target.toString() : target?.note?.uri || activeNoteUri();
    return uri && { uri, title: target?.note?.title || path.basename(vscode.Uri.parse(uri).fsPath, ".md") };
  }

  async function addToContext(target) {
    const seed = targetNote(target);
    if (!seed) return;
    const hub = await pickContext("Add this note to which context?", seed);
    if (hub && !hub.seeded) await runCommand("bn.contextAdd", { hub: hub.uri, uri: seed.uri });
  }

  // startContext makes the note itself a context: it gets a first step,
  // moves into Contexts/ (so no second note shares its title), and becomes
  // the active context with the note open in front. These are two journaled
  // writes, so undoing it takes two `bn undo`s.
  async function startContext(target) {
    const seed = targetNote(target);
    if (!seed) return;
    const same = (a, b) => vscode.Uri.parse(a).toString() === vscode.Uri.parse(b).toString();
    await fetch();
    const existing = contexts.find((c) => same(c.hub.uri, seed.uri));
    if (existing) return switchContext({ hub: existing.hub });
    const next = await vscode.window.showInputBox({
      prompt: `First step for ${seed.title} (optional)`, placeHolder: "What will you do first? Enter alone skips it.",
    });
    // Only Escape cancels: an empty step still makes the note a context.
    if (next === undefined || !(await runCommand("bn.contextNext", { hub: seed.uri, text: next }))) return;
    const inContexts = vscode.workspace.asRelativePath(vscode.Uri.parse(seed.uri), false).startsWith("Contexts/");
    if (!inContexts && !(await runCommand("bn.moveNote", { uri: seed.uri, folder: "Contexts" }))) return;
    await fetch();
    const hub = contexts.find((c) => c.hub.relPath === `Contexts/${path.basename(vscode.Uri.parse(seed.uri).fsPath)}` || same(c.hub.uri, seed.uri))?.hub;
    if (!hub) return;
    await state.update(LAYOUTS, { ...state.get(LAYOUTS, {}), [hub.uri]: [{ uri: vscode.Uri.parse(hub.uri).toString(), focused: true }] });
    await switchContext({ hub });
  }

  async function setContextNext(item) {
    const hub = item?.hub || current()?.hub || await pickContext("Set the next step of which context?");
    if (hub) await askNext(hub, `Next step for ${hub.title}`);
  }

  // finishContext archives a context's note: its notes stay where they are.
  // The answer is whether it was finished.
  async function finishContext(item) {
    const hub = item?.hub || current()?.hub || await pickContext("Finish which context?");
    if (!hub) return false;
    // Only a note New Context… made is archived; any other note (a hub used
    // as a context) keeps its place and loses just the context properties.
    const own = hub.relPath?.startsWith("Contexts/");
    const finish = "Finish";
    const answer = await vscode.window.showWarningMessage(`Finish ${hub.title}?`, {
      modal: true,
      detail: own
        ? "Its note moves to Archive/ and leaves the list. The notes it lists stay where they are."
        : "Its context_notes and context_next properties are removed; the note itself stays where it is.",
    }, finish);
    if (answer !== finish) return false;
    const done = own
      ? await runCommand("bn.archiveNote", { uri: hub.uri })
      : await runCommand("bn.unsetProperty", { uri: hub.uri, key: "context_notes" }) &&
        await runCommand("bn.unsetProperty", { uri: hub.uri, key: "context_next" });
    if (!done) return false;
    const { [hub.uri]: _, ...layouts } = state.get(LAYOUTS, {});
    await state.update(LAYOUTS, layouts);
    if (active() === hub.uri) await state.update(ACTIVE, undefined);
    onFinish?.(hub);
    view.refresh();
    return true;
  }

  // reviewContext offers one context's actions and answers the one carried
  // out, or undefined on Escape. An update or finish that is called off
  // returns to the same context.
  async function reviewContext(c, title, entries) {
    const days = c.stepSince ? daysSince(c.stepSince) : undefined;
    const age = days === undefined ? "" : days < 1 ? "set today" : `set ${days} day${days === 1 ? "" : "s"} ago`;
    // The past steps are a detail, which hovering shows in full: VS Code has no
    // disabled rows, and draws a separator only when an item follows it.
    const past = c.trail.slice(1).join(" · ");
    const picks = [
      { label: "Update next step…", description: age, detail: c.next || "No next step", action: "update" },
      ...(entries ? [{ label: `Show captures (${contextCaptures(entries, c.hub.title).length})`, description: "ends the review", action: "captures" }] : []),
      { label: "Finish…", action: "finish" },
      { label: "Skip", detail: past && `Trail: ${past}`, action: "skip" },
    ];
    for (;;) {
      // Finishing the context before can move the focus, which must not end the review.
      const pick = await vscode.window.showQuickPick(picks, { title, placeHolder: "Escape ends the review", ignoreFocusOut: true });
      if (!pick) return undefined;
      if (pick.action === "update" && !(await askNext(c.hub, `Next step for ${c.hub.title}`))) continue;
      if (pick.action === "finish" && !(await finishContext({ hub: c.hub }))) continue;
      return pick.action;
    }
  }

  // reviewContexts walks the contexts, the stalest step first, then the rest
  // in the view's order.
  async function reviewContexts() {
    await fetch();
    if (contexts.length === 0) {
      vscode.window.showInformationMessage("There are no contexts to review.");
      return;
    }
    const stale = contexts.filter((c) => staleAge(c)).sort((a, b) => a.stepSince.localeCompare(b.stepSince));
    const queue = [...stale, ...contexts.filter((c) => !stale.includes(c))];
    const entries = await fetchCaptures();
    const actions = [];
    for (const [i, c] of queue.entries()) {
      const action = await reviewContext(c, `Review ${i + 1} of ${queue.length}: ${c.hub.title}`, entries);
      if (action) actions.push(action);
      if (!action || action === "captures") break;
    }
    const count = (action) => actions.filter((a) => a === action).length;
    // Not awaited: it settles only once the message is dismissed.
    vscode.window.showInformationMessage(
      `Reviewed ${actions.length} of ${queue.length} context${queue.length === 1 ? "" : "s"}: ${count("update")} updated, ${count("finish")} finished.`);
    if (actions.at(-1) === "captures") await showCaptures(queue[actions.length - 1].hub);
  }

  const commands = {
    "brainnotes.switchContext": switchContext,
    "brainnotes.switchContextNow": (item) => switchContext(item, true),
    "brainnotes.newContext": async () => {
      const hub = await newContext();
      if (hub) await switchContext({ hub });
    },
    "brainnotes.finishContext": finishContext,
    "brainnotes.reviewContexts": reviewContexts,
    "brainnotes.startContext": startContext,
    "brainnotes.addToContext": addToContext,
    "brainnotes.removeFromContext": (item) => runCommand("bn.contextRemove", { hub: item.hub.uri, uri: item.note.uri }),
    "brainnotes.setContextNext": setContextNext,
    "brainnotes.closeContextTab": closeTab,
    "brainnotes.showContextCaptures": (item) => showCaptures(item.hub),
  };
  for (const [name, fn] of Object.entries(commands)) {
    context.subscriptions.push(vscode.commands.registerCommand(name, async (...args) => {
      try {
        await fn(...args);
      } catch (err) {
        vscode.window.showErrorMessage(`Brain Notes: ${err.message}`);
      }
    }));
  }

  // activeHub is the active context's note. When the server cannot answer,
  // the last list read still names it; if that does not either, this throws
  // rather than answer that no context is active.
  async function activeHub() {
    let failure;
    await fetch().catch((err) => { failure = err; });
    const hub = current()?.hub;
    if (failure && active() && !hub) throw failure;
    return hub;
  }

  // todayItem is the active context and its next step, for the top of Today.
  async function todayItem() {
    await fetch().catch(() => {});
    const c = current();
    if (!c) return undefined;
    const item = messageItem(c.next || "Set the next step…");
    item.description = c.hub.title;
    item.iconPath = new vscode.ThemeIcon("target");
    item.tooltip = "Your active context. Select to set its next step.";
    item.command = { command: "brainnotes.setContextNext", title: "Set Next Step…", arguments: [{ hub: c.hub }] };
    return item;
  }

  // sourceOf is where a dragged note leaves: its context, or the pinned
  // list. A context's own note, or a note from elsewhere, leaves nothing.
  const member = (item) => item?.contextValue === "contextNote" || item?.contextValue === "contextNoteTab";
  const sourceOf = (item) => member(item) ? { from: item.hub.uri } : item.always ? { unpin: true } : {};

  // openIn opens notes dropped into a context as its tabs: in the editor for
  // the active one, at the end of its saved tabs for another.
  async function openIn(hub, uris) {
    if (hub === active()) return restoreLayout(uris.map((uri) => ({ uri })));
    const layouts = state.get(LAYOUTS, {});
    const saved = layouts[hub]?.length ? layouts[hub] : [{ uri: vscode.Uri.parse(hub).toString(), focused: true }];
    const added = uris.map((u) => vscode.Uri.parse(u).toString()).filter((u) => !saved.some((t) => t.uri === u));
    await state.update(LAYOUTS, { ...layouts, [hub]: [...saved, ...added.map((uri) => ({ uri, column: 1 }))] });
  }

  // dropNotes moves notes, grouped by where they come from, to the target:
  // a context (before a note of it), the Always group, or empty space,
  // which starts a new context holding them. Each group is one write.
  async function dropNotes(groups, target) {
    if (!target || target.newContext) {
      const [first, ...rest] = groups;
      const hub = await newContext({ uris: first.uris, ...first.source });
      if (!hub) return;
      view.refresh();
      const placed = [...first.uris];
      for (const g of rest) if (await runCommand("bn.contextPlace", { uris: g.uris, hub: hub.uri, ...g.source })) placed.push(...g.uris);
      await openIn(hub.uri, placed);
      return;
    }
    const dest = target.always || target.contextValue === "alwaysGroup" ? { pin: true }
      : target.hub ? { hub: target.hub.uri, before: member(target) ? target.note.uri : undefined }
      : undefined;
    for (const g of dest ? groups : []) {
      if (g.source.unpin && dest.pin) continue;
      let before = dest.before;
      if (g.source.from === dest.hub && before) {
        // Within one context, a note dropped further down lands after the target.
        const order = contexts.find((c) => c.hub.uri === dest.hub)?.notes.map((n) => n.uri) || [];
        if (g.uris.includes(before)) continue;
        const at = order.indexOf(before);
        if (g.uris.every((u) => order.indexOf(u) < at)) before = order.slice(at + 1).find((u) => !g.uris.includes(u));
      }
      const placed = await runCommand("bn.contextPlace", { uris: g.uris, ...dest, before, ...g.source });
      // A reorder within one context opens nothing.
      if (placed && dest.hub && g.source.from !== dest.hub) await openIn(dest.hub, g.uris);
    }
  }

  // dropContexts reorders the contexts: before the one dropped on, or after it
  // when dragged down; at the top on Always and at the end on empty space.
  async function dropContexts(dragged, target) {
    const order = contexts.map((c) => c.hub.uri);
    const moving = dragged.map((i) => i.hub.uri);
    const rest = order.filter((u) => !moving.includes(u));
    let at = rest.length;
    if (target?.always || target?.contextValue === "alwaysGroup") at = 0;
    else if (target?.hub && !moving.includes(target.hub.uri)) {
      at = rest.indexOf(target.hub.uri);
      if (moving.every((u) => order.indexOf(u) < order.indexOf(target.hub.uri))) at += 1;
    } else if (target?.hub) return;
    rest.splice(at, 0, ...moving);
    if (rest.join() !== order.join()) await runCommand("bn.contextOrder", { hubs: rest });
  }

  const dropController = {
    dragMimeTypes: [URI_LIST],
    dropMimeTypes: [TREE_MIME, URI_LIST],
    handleDrag(items, data) {
      data.set(TREE_MIME, new vscode.DataTransferItem(items));
      const uris = items.filter((i) => i.note).map((i) => i.note.uri);
      if (uris.length > 0) data.set(URI_LIST, new vscode.DataTransferItem(uris.join("\r\n")));
    },
    async handleDrop(target, data) {
      try {
        const own = data.get(TREE_MIME)?.value;
        if (own?.length && own.every((i) => i.contextValue === "context")) return await dropContexts(own, target);
        const groups = new Map();
        if (own?.length) {
          for (const item of own.filter((i) => i.note)) {
            const source = sourceOf(item);
            const key = JSON.stringify(source);
            if (!groups.has(key)) groups.set(key, { source, uris: [] });
            groups.get(key).uris.push(item.note.uri);
          }
        } else {
          // Editor tabs, Explorer files and the other Brain Notes views.
          const text = await data.get(URI_LIST)?.asString();
          const uris = (text || "").split(/\r?\n/).filter((u) => u && !u.startsWith("#") && vscode.Uri.parse(u).fsPath.endsWith(".md"));
          if (uris.length > 0) groups.set("", { source: {}, uris });
        }
        if (groups.size > 0) await dropNotes([...groups.values()], target);
      } catch (err) {
        vscode.window.showErrorMessage(`Brain Notes: ${err.message}`);
      }
    },
  };

  context.subscriptions.push(vscode.window.createTreeView("brainnotes.contexts", {
    treeDataProvider: view, dragAndDropController: dropController, canSelectMany: true,
  }));
  return { view, todayItem, switchContext, activeHub };
}

module.exports = { registerContexts, contextCaptures, canTagCaptures, layoutOf, restoreLayout };
