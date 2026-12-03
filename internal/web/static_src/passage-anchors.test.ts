// @vitest-environment jsdom
import { expect, it } from 'vitest';
import { anchorPassage, passageIndex, passageSource } from './passage-anchors';

const body = (html: string): HTMLElement => {
  document.body.innerHTML = `<div data-note-body>${html}</div>`;
  return document.querySelector('[data-note-body]')!;
};

it('anchors across inline formatting, Unicode and paragraphs without selecting controls', () => {
  const root = body('<p data-source-line="1">A caf<em>é</em> and a thought.</p><p data-source-line="3">Another paragraph.</p><div class="note-section-copy">Copy section link</div>');
  const index = passageIndex(root);
  expect(anchorPassage(index, 'A cafe\u0301 and a thought.\n\nAnother paragraph.')).toBe(root.querySelectorAll('p')[1]);
  expect(anchorPassage(index, 'Copy section link')).toBeNull();
});

it('keeps a thought attached when earlier paragraphs change, but never guesses after deletion or duplication', () => {
  const root = body('<p data-source-line="1">New introduction.</p><p data-source-line="8">The quoted idea.</p>');
  expect(anchorPassage(passageIndex(root), 'The quoted idea.')).toBe(root.querySelectorAll('p')[1]);
  root.insertAdjacentHTML('beforeend', '<p data-source-line="12">The quoted idea.</p>');
  expect(anchorPassage(passageIndex(root), 'The quoted idea.')).toBeNull();
  expect(anchorPassage(passageIndex(root), 'The deleted idea.')).toBeNull();
});

it('does not confuse an existing annotation or a partial overlapping repeat with the source', () => {
  const root = body('<p data-source-line="1">aaaa</p><details class="passage-annotation-group">A saved thought</details>');
  expect(anchorPassage(passageIndex(root), 'aaa')).toBeNull();
  expect(anchorPassage(passageIndex(root), 'A saved thought')).toBeNull();
});

const embedPage = (): HTMLElement => {
  document.body.innerHTML = `<h1 class="reading-title">Host</h1><div data-note-body data-note-key="host" data-note-revision="r-host">
    <p data-source-line="1">Host words.</p>
    <section class="note-embed" data-embed-key="leaf" data-embed-revision="r-leaf"><header class="note-embed-header"><a class="note-embed-title" href="/n/leaf">Leaf</a></header>
      <div class="note-embed-body"><p>Leaf words.</p>
        <section class="note-embed" data-embed-key="inner" data-embed-revision="r-inner"><header class="note-embed-header"><a class="note-embed-title" href="/n/inner">Inner</a></header><div class="note-embed-body"><p>Inner words.</p></div></section>
      </div></section>
    <p data-source-line="5">More host.</p></div>`;
  return document.querySelector('[data-note-body]')!;
};

const rangeOver = (from: Node, to: Node = from): Range => {
  const range = document.createRange();
  range.setStart(from.firstChild!, 0);
  range.setEnd(to.firstChild!, to.firstChild!.textContent!.length);
  return range;
};

it('credits a selection inside an embed to the embedded note, and the page otherwise', () => {
  const root = embedPage();
  const [host, leaf, inner, more] = root.querySelectorAll('p');
  expect(passageSource(root, rangeOver(host))).toEqual({ key: 'host', revision: 'r-host', title: 'Host' });
  expect(passageSource(root, rangeOver(leaf))).toEqual({ key: 'leaf', revision: 'r-leaf', title: 'Leaf' });
  expect(passageSource(root, rangeOver(inner))).toEqual({ key: 'inner', revision: 'r-inner', title: 'Inner' });
  expect(passageSource(root, rangeOver(host, leaf))).toBeNull();
  expect(passageSource(root, rangeOver(host, more))).toBeNull();
  expect(passageSource(root, rangeOver(leaf, inner))).toBeNull();
  expect(passageSource(root, rangeOver(root.querySelector('.note-embed-title')!))).toBeNull();
});

it('never anchors a page thought inside an embedded note', () => {
  const root = embedPage();
  expect(anchorPassage(passageIndex(root), 'Leaf words.')).toBeNull();
  expect(anchorPassage(passageIndex(root), 'More host.')).toBe(root.querySelectorAll('p')[3]);
});
