// An embedded note's prose belongs to that note, so a thought saved on this page
// never anchors inside an embed.
const excluded = '.note-section-copy, .note-code-copy, [data-passage-annotation], .passage-annotation-group, .note-embed, script, style';
const blockTags = /^(P|LI|BLOCKQUOTE|H[1-6]|PRE|TR|DIV)$/;
const normalize = (value: string): string => value.normalize('NFC').replace(/\s+/gu, ' ').trim();

// Index visible prose once, preserving inline joins and block boundaries. Each
// character points to its source block; controls and saved thoughts aren't prose.
export const passageIndex = (body: HTMLElement): { text: string; blocks: HTMLElement[] } => {
  let text = '';
  const blocks: HTMLElement[] = [];
  const append = (value: string, block: HTMLElement): void => {
    for (const char of value.normalize('NFC')) {
      const space = /\s/u.test(char);
      if (space && (!text || text.endsWith(' '))) continue;
      const next = space ? ' ' : char;
      text += next;
      for (let i = 0; i < next.length; i++) blocks.push(block);
    }
  };
  const visit = (node: Node, block: HTMLElement): void => {
    if (node instanceof HTMLElement) {
      if (node.matches(excluded)) return;
      if (node.matches('[data-source-line]')) block = node;
      if (blockTags.test(node.tagName) || node.tagName === 'BR') append(' ', block);
      for (const child of node.childNodes) visit(child, block);
      if (blockTags.test(node.tagName)) append(' ', block);
    } else if (node.nodeType === Node.TEXT_NODE) append(node.textContent || '', block);
  };
  visit(body, body);
  return { text, blocks };
};

export const anchorPassage = (index: ReturnType<typeof passageIndex>, quote: string): HTMLElement | null => {
  const wanted = normalize(quote);
  if (!wanted) return null;
  const start = index.text.indexOf(wanted);
  if (start < 0 || index.text.indexOf(wanted, start + 1) >= 0) return null;
  return index.blocks[start + wanted.length - 1] || null;
};

export type PassageSource = { key: string; revision: string; title: string };

// The note a selection quotes: the page's own note, or the embedded note whose
// body holds both ends. A selection that spans an embed boundary mixes sources
// and has none, so no thought can credit one note with another's words.
const embedOf = (body: HTMLElement, node: Node): HTMLElement | null => {
  const element = node instanceof HTMLElement ? node : node.parentElement;
  const embed = element?.closest<HTMLElement>('.note-embed') || null;
  return embed && body.contains(embed) ? embed : null;
};

const embedSource = (embed: HTMLElement, range: Range): PassageSource | null => {
  if (!embed.querySelector('.note-embed-body')?.contains(range.startContainer)) return null;
  const key = embed.dataset.embedKey || '';
  const title = embed.querySelector('.note-embed-title')?.textContent || key;
  return key ? { key, revision: embed.dataset.embedRevision || '', title } : null;
};

const pageSource = (body: HTMLElement): PassageSource | null => {
  const key = body.dataset.noteKey || '';
  const title = document.querySelector('.reading-title')?.textContent || key;
  return key ? { key, revision: body.dataset.noteRevision || '', title } : null;
};

export const passageSource = (body: HTMLElement, range: Range): PassageSource | null => {
  const start = embedOf(body, range.startContainer);
  if (start !== embedOf(body, range.endContainer)) return null;
  const container = start || body;
  if ([...container.querySelectorAll('.note-embed')].some((embed) => range.intersectsNode(embed))) return null;
  return start ? embedSource(start, range) : pageSource(body);
};
