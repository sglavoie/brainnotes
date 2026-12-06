// The /triage workspace: file unfiled notes under a hub, and split inbox
// captures into notes. Every write is preview-then-apply: the preview shows
// the exact change and carries a one-use receipt, apply redeems it.
import { newWriteOperationID } from "./write-outcome-check";

interface PreviewText {
  present: boolean;
  text: string;
}

interface PreviewChange {
  kind: string;
  key?: string;
  line?: number;
  old: PreviewText;
  new: PreviewText;
}

interface NotePreview {
  rel_path: string;
  changes?: PreviewChange[];
}

interface HubRef {
  rel_path: string;
  title: string;
  connected?: boolean;
}

interface FilingSuggestion extends HubRef {
  property: string;
  reasons: string[];
}

interface FilingSuggestResponse {
  ok: boolean;
  suggestions: FilingSuggestion[];
  hubs: HubRef[];
  properties: string[];
}

interface WriteResponse {
  ok?: boolean;
  code?: string;
  message?: string;
  preview_id?: string;
  previews?: NotePreview[];
  property?: string;
  affected?: number;
  target?: string;
  journal_id?: string;
}

interface InboxEntry {
  index: number;
  text: string;
  at: string;
  fingerprint: string;
  suggested_title: string;
}

interface InboxEntriesResponse {
  ok: boolean;
  configured: boolean;
  rel_path: string;
  exists: boolean;
  entries: InboxEntry[];
}

const SUGGEST_CONCURRENCY = 4;

const el = <K extends keyof HTMLElementTagNameMap>(
  tag: K,
  attrs: Record<string, string> = {},
  text = "",
): HTMLElementTagNameMap[K] => {
  const node = document.createElement(tag);
  for (const [name, value] of Object.entries(attrs)) {
    node.setAttribute(name, value);
  }
  if (text) {
    node.textContent = text;
  }
  return node;
};

class TriagePage {
  private readonly root: HTMLElement;
  private readonly token: string;
  private readonly status: HTMLElement | null;

  constructor(root: HTMLElement) {
    this.root = root;
    this.token = root.dataset.triageCsrf || "";
    this.status = root.querySelector<HTMLElement>("[data-triage-status]");
  }

  start(): void {
    this.focusRequestedNote();
    void this.loadSuggestions();
    void this.loadInbox();
  }

  // A note page's "File…" link opens /triage?note=<path>: bring that row up.
  private focusRequestedNote(): void {
    const wanted = new URLSearchParams(window.location.search).get("note");
    const row = this.rows().find((candidate) => candidate.dataset.triageNote === wanted);
    if (!row) {
      return;
    }
    row.classList.add("triage-row--requested");
    row.scrollIntoView({ block: "center" });
    row.querySelector<HTMLElement>(".triage-title")?.focus();
  }

  private say(message: string): void {
    if (this.status) {
      this.status.textContent = message;
    }
  }

  private async post(route: string, body: Record<string, unknown>): Promise<WriteResponse> {
    const response = await fetch(route, {
      method: "POST",
      headers: { "Content-Type": "application/json", "X-BN-CSRF": this.token },
      body: JSON.stringify(body),
    });
    let payload: WriteResponse = {};
    try {
      payload = (await response.json()) as WriteResponse;
    } catch {
      payload = { ok: false, message: `Request failed (${response.status}).` };
    }
    if (!response.ok || payload.ok === false) {
      throw new Error(payload.message || `Request failed (${response.status}).`);
    }
    return payload;
  }

  // --- Unfiled notes -------------------------------------------------------

  private rows(): HTMLElement[] {
    return Array.from(this.root.querySelectorAll<HTMLElement>("[data-triage-note]"));
  }

  private async loadSuggestions(): Promise<void> {
    const queue = this.rows();
    const worker = async (): Promise<void> => {
      for (let row = queue.shift(); row; row = queue.shift()) {
        await this.loadRowSuggestions(row);
      }
    };
    await Promise.all(Array.from({ length: SUGGEST_CONCURRENCY }, worker));
  }

  private async loadRowSuggestions(row: HTMLElement): Promise<void> {
    const note = row.dataset.triageNote || "";
    const slot = row.querySelector<HTMLElement>("[data-triage-suggestions]");
    const other = row.querySelector<HTMLSelectElement>("[data-triage-other-hub]");
    if (!slot || !other) {
      return;
    }
    try {
      const response = await fetch(`/api/filing/suggestions?note=${encodeURIComponent(note)}`);
      const payload = (await response.json()) as FilingSuggestResponse;
      if (!response.ok || !payload.ok) {
        throw new Error("suggestions unavailable");
      }
      this.renderChips(row, slot, payload);
      this.renderOtherHubs(row, other, payload);
    } catch {
      slot.replaceChildren(el("span", { class: "triage-muted" }, "Suggestions unavailable"));
    }
  }

  private renderChips(row: HTMLElement, slot: HTMLElement, payload: FilingSuggestResponse): void {
    slot.replaceChildren();
    if (payload.suggestions.length === 0) {
      slot.append(el("span", { class: "triage-muted" }, "No suggestion"));
    }
    for (const hub of payload.suggestions) {
      const chip = el("button", { type: "button", class: "bn-button triage-chip", title: hub.reasons.join("; ") }, hub.title);
      chip.addEventListener("click", () => void this.previewFiling(row, hub.rel_path, hub.property, payload.properties));
      slot.append(chip);
    }
  }

  private renderOtherHubs(row: HTMLElement, other: HTMLSelectElement, payload: FilingSuggestResponse): void {
    for (const hub of payload.hubs) {
      const label = hub.connected ? hub.title : `${hub.title} (not reached from Home)`;
      other.append(el("option", { value: hub.rel_path }, label));
    }
    other.disabled = payload.hubs.length === 0;
    other.addEventListener("change", () => {
      if (other.value) {
        void this.previewFiling(row, other.value, "", payload.properties);
      }
    });
  }

  private async previewFiling(row: HTMLElement, hub: string, property: string, properties: string[]): Promise<void> {
    const box = row.querySelector<HTMLElement>("[data-triage-preview]");
    if (!box) {
      return;
    }
    const note = row.dataset.triageNote || "";
    box.hidden = false;
    box.replaceChildren(el("p", { class: "triage-muted" }, "Preparing the change…"));
    try {
      const preview = await this.post("/api/filing/preview", { note, hub, property });
      box.replaceChildren();
      const chosen = preview.property || property;
      const head = el("div", { class: "triage-preview-head" });
      const label = el("label", { class: "triage-property" }, "Property ");
      const select = el("select", { "data-triage-property": "" });
      for (const name of properties) {
        const option = el("option", { value: name }, name);
        if (name === chosen) {
          option.selected = true;
        }
        select.append(option);
      }
      select.addEventListener("change", () => void this.previewFiling(row, hub, select.value, properties));
      label.append(select);
      head.append(label);
      box.append(head, this.renderPreviews(preview.previews || []));
      if ((preview.affected || 0) === 0) {
        box.append(el("p", { class: "triage-muted" }, "This note already names that hub there."));
      }
      const actions = el("div", { class: "triage-preview-actions" });
      const apply = el("button", { type: "button", class: "bn-button bn-primary", "data-triage-apply": "" }, "Apply");
      const cancel = el("button", { type: "button", class: "bn-button" }, "Cancel");
      cancel.addEventListener("click", () => {
        box.hidden = true;
        box.replaceChildren();
      });
      apply.addEventListener("click", () => void this.applyFiling(row, preview.preview_id || "", apply));
      actions.append(apply, cancel);
      box.append(actions);
      apply.focus();
    } catch (error) {
      box.replaceChildren(el("p", { class: "triage-error", role: "alert" }, (error as Error).message));
    }
  }

  private async applyFiling(row: HTMLElement, previewID: string, button: HTMLButtonElement): Promise<void> {
    button.disabled = true;
    try {
      await this.post("/api/filing/apply", { preview_id: previewID, operation_id: newWriteOperationID() });
      const title = row.querySelector(".triage-title")?.textContent || "Note";
      row.remove();
      this.updateUnfiledCount();
      this.say(`${title} is filed.`);
    } catch (error) {
      button.disabled = false;
      const box = row.querySelector<HTMLElement>("[data-triage-preview]");
      box?.append(el("p", { class: "triage-error", role: "alert" }, (error as Error).message));
    }
  }

  private updateUnfiledCount(): void {
    const remaining = this.rows().length;
    const count = this.root.querySelector<HTMLElement>("[data-triage-unfiled-count]");
    if (count) {
      count.textContent = String(remaining);
    }
    const empty = this.root.querySelector<HTMLElement>("[data-triage-unfiled-empty]");
    if (empty) {
      empty.hidden = remaining > 0;
    }
  }

  // --- Previews -----------------------------------------------------------

  private renderPreviews(previews: NotePreview[]): HTMLElement {
    const list = el("div", { class: "triage-diff" });
    for (const preview of previews) {
      const file = el("div", { class: "triage-diff-file" });
      file.append(el("p", { class: "triage-diff-path" }, preview.rel_path));
      for (const change of preview.changes || []) {
        file.append(this.renderChange(change));
      }
      list.append(file);
    }
    return list;
  }

  private renderChange(change: PreviewChange): HTMLElement {
    const row = el("div", { class: "triage-diff-change" });
    let where = "";
    if (change.kind === "path") {
      where = "new file";
    } else if (change.key) {
      where = change.key;
    } else if (change.line) {
      where = `line ${change.line}`;
    }
    if (where) {
      row.append(el("span", { class: "triage-diff-where" }, where));
    }
    if (change.old.present && change.kind !== "path") {
      row.append(el("pre", { class: "triage-diff-old" }, change.old.text));
    }
    if (change.new.present) {
      row.append(el("pre", { class: "triage-diff-new" }, change.new.text));
    }
    return row;
  }

  // --- Inbox captures -------------------------------------------------------

  private async loadInbox(): Promise<void> {
    const list = this.root.querySelector<HTMLElement>("[data-triage-inbox-list]");
    const empty = this.root.querySelector<HTMLElement>("[data-triage-inbox-empty]");
    const count = this.root.querySelector<HTMLElement>("[data-triage-inbox-count]");
    if (!list || !empty || !count) {
      return;
    }
    try {
      const response = await fetch("/api/inbox/entries");
      const payload = (await response.json()) as InboxEntriesResponse;
      if (!response.ok || !payload.ok) {
        throw new Error("The inbox could not be read.");
      }
      list.replaceChildren();
      count.textContent = String(payload.entries.length);
      empty.hidden = payload.entries.length > 0;
      for (const entry of payload.entries) {
        list.append(this.renderInboxEntry(entry));
      }
    } catch (error) {
      list.replaceChildren(el("li", { class: "triage-error", role: "alert" }, (error as Error).message));
    }
  }

  private renderInboxEntry(entry: InboxEntry): HTMLElement {
    const row = el("li", { class: "triage-row", "data-triage-capture": entry.fingerprint });
    const main = el("div", { class: "triage-row-main" });
    main.append(el("p", { class: "triage-capture-text" }, entry.text));
    if (entry.at && !entry.at.startsWith("0001-")) {
      main.append(el("span", { class: "triage-folder" }, new Date(entry.at).toLocaleString()));
    }
    const actions = el("div", { class: "triage-actions" });
    const promote = el("button", { type: "button", class: "bn-button", "data-triage-promote": "" }, "New note");
    const append = el("button", { type: "button", class: "bn-button", "data-triage-append": "" }, "Append to…");
    actions.append(promote, append);
    const box = el("div", { class: "triage-preview", "data-triage-preview": "" });
    box.hidden = true;
    promote.addEventListener("click", () => this.showPromoteForm(entry, box));
    append.addEventListener("click", () => this.showAppendForm(entry, box));
    row.append(main, actions, box);
    return row;
  }

  private field(label: string, name: string, value = "", placeholder = ""): HTMLLabelElement {
    const wrap = el("label", { class: "triage-field" }, label);
    const input = el("input", { type: "text", name, value, placeholder });
    wrap.append(input);
    return wrap;
  }

  private showPromoteForm(entry: InboxEntry, box: HTMLElement): void {
    const form = el("form", { class: "triage-form" });
    form.append(
      this.field("Title", "title", entry.suggested_title),
      this.field("Folder", "folder", "", "vault root"),
      el("button", { type: "submit", class: "bn-button" }, "Preview"),
    );
    form.addEventListener("submit", (event) => {
      event.preventDefault();
      const data = new FormData(form);
      void this.previewSplit(box, {
        mode: "promote",
        fingerprint: entry.fingerprint,
        title: String(data.get("title") || "").trim(),
        folder: String(data.get("folder") || "").trim(),
      });
    });
    box.hidden = false;
    box.replaceChildren(form);
    form.querySelector("input")?.focus();
  }

  private showAppendForm(entry: InboxEntry, box: HTMLElement): void {
    const form = el("form", { class: "triage-form" });
    form.append(
      this.field("Note", "target", "", "Folder/Note.md"),
      this.field("Under heading", "target_heading", "", "## Heading (optional)"),
      el("button", { type: "submit", class: "bn-button" }, "Preview"),
    );
    form.addEventListener("submit", (event) => {
      event.preventDefault();
      const data = new FormData(form);
      let target = String(data.get("target") || "").trim();
      if (target && !target.toLowerCase().endsWith(".md")) {
        target += ".md";
      }
      void this.previewSplit(box, {
        mode: "append",
        fingerprint: entry.fingerprint,
        target,
        target_heading: String(data.get("target_heading") || "").trim(),
      });
    });
    box.hidden = false;
    box.replaceChildren(form);
    form.querySelector("input")?.focus();
  }

  private async previewSplit(box: HTMLElement, request: Record<string, string>): Promise<void> {
    box.querySelector(".triage-split-preview")?.remove();
    const holder = el("div", { class: "triage-split-preview" });
    box.append(holder);
    try {
      const preview = await this.post("/api/inbox/preview", request);
      holder.append(this.renderPreviews(preview.previews || []));
      const apply = el("button", { type: "button", class: "bn-button bn-primary", "data-triage-apply": "" }, "Apply");
      apply.addEventListener("click", () => void this.applySplit(holder, preview, apply));
      holder.append(apply);
      apply.focus();
    } catch (error) {
      holder.append(el("p", { class: "triage-error", role: "alert" }, (error as Error).message));
    }
  }

  private async applySplit(holder: HTMLElement, preview: WriteResponse, button: HTMLButtonElement): Promise<void> {
    button.disabled = true;
    try {
      await this.post("/api/inbox/apply", { preview_id: preview.preview_id || "", operation_id: newWriteOperationID() });
      this.say(`Moved to ${preview.target || "the note"}.`);
      // Every fingerprint names an inbox revision, so the list is reloaded
      // rather than patched.
      await this.loadInbox();
    } catch (error) {
      button.disabled = false;
      holder.append(el("p", { class: "triage-error", role: "alert" }, (error as Error).message));
    }
  }
}

const root = document.querySelector<HTMLElement>("[data-triage-root]");
if (root && document.documentElement.dataset.readOnly !== "true") {
  new TriagePage(root).start();
}
