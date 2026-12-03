import { trackPassagePosition } from "./passage-position";
import { collectInThread } from "./thread-loader";
import { startConnectionWriting } from "./thought-writing-loader";
import { notePathForKey } from "./filters";
import { passageSource, type PassageSource } from "./passage-anchors";

// Keep the selected words in memory while focus moves to the writing dialog.
// Only a confirmed ordinary note creation writes anything to the vault.
export const initPassageThought = (body: HTMLElement): void => {
  const key = body.dataset.noteKey;
  if (!key || document.documentElement.dataset.readOnly === "true") return;
  const toolbar = document.createElement("div");
  toolbar.className = "passage-tools";
  toolbar.hidden = true;
  const button = document.createElement("button");
  button.type = "button"; button.className = "bn-button bn-primary";
  button.textContent = "Write a thought";
  const hint = document.createElement("span"); hint.textContent = "Quote and source included";
  const collect = document.createElement("button"); collect.type = "button"; collect.className = "bn-button"; collect.textContent = "Add to thread";
  toolbar.append(button, collect, hint); document.body.append(toolbar);
  let passage = "";
  let range: Range | undefined;
  let source: PassageSource | null = null;
  const position = trackPassagePosition(toolbar, () => range);
  const update = (): void => {
    const selection = window.getSelection();
    if (!selection?.rangeCount || selection.isCollapsed) {
      if (!toolbar.contains(document.activeElement)) toolbar.hidden = true;
      return;
    }
    const selected = selection.getRangeAt(0);
    if ([...body.querySelectorAll('.passage-annotation-group')].some((group) => selected.intersectsNode(group))) {
      toolbar.hidden = true; return;
    }
    const text = selection.toString().trim();
    source = quotable(body, selected, text) ? passageSource(body, selected) : null;
    if (!source) { toolbar.hidden = true; return; }
    passage = text; range = selected.cloneRange(); toolbar.hidden = false; position();
  };
  collect.addEventListener("click", () => {
    toolbar.hidden = true;
    if (!source) return;
    void collectInThread({ source: source.key, quote: passage, revision: source.revision, returnTo: body });
  });
  document.addEventListener("selectionchange", update);
  update();
  // Keyboard users can reach the same action without tabbing through the rest
  // of a long note; touch users retain the native selection handles and menu.
  body.addEventListener("keydown", (event) => {
    if (event.altKey && event.key === "Enter" && !toolbar.hidden) { event.preventDefault(); button.click(); }
  });
  button.addEventListener("click", () => {
    if (!passage || !range || !source) return;
    toolbar.hidden = true;
    openPassageThought(body, source, passage, range.cloneRange());
  });
};

const quotable = (body: HTMLElement, selected: Range, text: string): boolean =>
  body.contains(selected.startContainer) && body.contains(selected.endContainer) && !!text && text.length <= 8000;

const noteBody = document.querySelector<HTMLElement>("[data-note-body]");
if (noteBody) initPassageThought(noteBody);

const openPassageThought = (body: HTMLElement, from: PassageSource, passage: string, range: Range): void => {
  const key = from.key;
  const dialog = document.createElement("dialog");
  dialog.className = "connection-explorer passage-thought";
  dialog.setAttribute("aria-labelledby", "passage-thought-title");
  const header = document.createElement("header");
  const heading = document.createElement("h2"); heading.id = "passage-thought-title"; heading.textContent = "Follow this thought";
  const close = document.createElement("button"); close.type = "button"; close.className = "bn-button"; close.textContent = "Return to reading";
  close.addEventListener("click", () => dialog.close()); header.append(heading, close);
  const quote = document.createElement("blockquote"); quote.className = "thought-source-quote"; quote.textContent = passage;
  const source = document.createElement("p"); source.className = "connection-explanation";
  const link = document.createElement("a"); link.className = "thought-source-link"; link.href = notePathForKey(key);
  link.textContent = from.title;
  source.append("From ", link);
  const host = document.createElement("section"); host.className = "connection-writing";
  dialog.append(header, source, quote, host);
  const controller = new AbortController();
  const scroll = { x: window.scrollX, y: window.scrollY };
  dialog.addEventListener("close", () => {
    controller.abort(); dialog.remove(); body.focus({ preventScroll: true });
    // addRange attaches its argument by reference. Keep our saved range out of
    // the live selection, where the next click could collapse it in place.
    window.getSelection()?.removeAllRanges(); window.getSelection()?.addRange(range.cloneRange());
    window.scrollTo(scroll.x, scroll.y);
  });
  document.body.append(dialog); dialog.showModal();
  startConnectionWriting({ host, sources: [key], signal: controller.signal, passage });
};
