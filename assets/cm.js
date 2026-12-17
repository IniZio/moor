import { Decoration, EditorView, GutterMarker, drawSelection, keymap, lineNumberMarkers, lineNumbers } from '@codemirror/view';
import { Compartment, EditorState, RangeSet, StateEffect, StateField } from '@codemirror/state';
import { HighlightStyle, indentUnit, syntaxHighlighting } from '@codemirror/language';
import { defaultKeymap, history, historyKeymap, indentWithTab } from '@codemirror/commands';
import { yaml } from '@codemirror/lang-yaml';
import { autocompletion } from '@codemirror/autocomplete';
import { yamlSchema } from 'codemirror-json-schema/yaml';
import { tags } from '@lezer/highlight';

const setBad = StateEffect.define();

class BadLine extends GutterMarker {
  elementClass = 'cm-bad-line';
}
const bad = new BadLine();
const badLine = Decoration.line({ class: 'cm-bad' });

const badLines = StateField.define({
  create: () => ({ marks: RangeSet.empty, lines: Decoration.none }),
  update(v, tr) {
    for (const e of tr.effects) {
      if (e.is(setBad)) {
        const doc = tr.state.doc;
        const starts = e.value.filter((n) => n >= 1 && n <= doc.lines).map((n) => doc.line(n).from);
        return { marks: RangeSet.of(starts.map((at) => bad.range(at))), lines: Decoration.set(starts.map((at) => badLine.range(at))) };
      }
    }
    return { marks: v.marks.map(tr.changes), lines: v.lines.map(tr.changes) };
  },
  provide: (f) => [lineNumberMarkers.from(f, (v) => v.marks), EditorView.decorations.from(f, (v) => v.lines)],
});

const setBase = StateEffect.define();

class NewLine extends GutterMarker {
  elementClass = 'cm-new-line';
}
const fresh = new NewLine();
const freshLine = Decoration.line({ class: 'cm-new' });

const newLines = StateField.define({
  create: () => ({ base: null, marks: RangeSet.empty, lines: Decoration.none }),
  update(v, tr) {
    let base = v.base;
    for (const e of tr.effects) if (e.is(setBase)) base = e.value;
    if (!base || (base === v.base && !tr.docChanged)) return { base, marks: v.marks, lines: v.lines };
    const starts = [];
    for (let n = 1; n <= tr.state.doc.lines; n++) {
      const line = tr.state.doc.line(n);
      if (!base.has(line.text)) starts.push(line.from);
    }
    return { base, marks: RangeSet.of(starts.map((at) => fresh.range(at))), lines: Decoration.set(starts.map((at) => freshLine.range(at))) };
  },
  provide: (f) => [lineNumberMarkers.from(f, (v) => v.marks), EditorView.decorations.from(f, (v) => v.lines)],
});

const hints = new Compartment();

async function hint(view, url) {
  if (!url) return;
  try {
    const res = await fetch(url);
    if (!res.ok) return;
    view.dispatch({ effects: hints.reconfigure(yamlSchema(await res.json())) });
  } catch (_) {
  }
}

const quiet = HighlightStyle.define([{ tag: tags.comment, color: 'var(--faint)' }]);

function open(host) {
  const field = document.getElementById(host.dataset.field || 'doc');
  const view = new EditorView({
    doc: field.value.replace(/\n$/, ''),
    parent: host,
    extensions: [
      lineNumbers(),
      history(),
      drawSelection(),
      indentUnit.of('  '),
      keymap.of([...defaultKeymap, ...historyKeymap, indentWithTab]),
      yaml(),
      syntaxHighlighting(quiet),
      badLines,
      newLines,
      EditorState.readOnly.of('readonly' in host.dataset),
      EditorView.editable.of(!('readonly' in host.dataset)),
      autocompletion(),
      hints.of([]),
      EditorView.updateListener.of((u) => {
        if (!u.docChanged) return;
        field.value = u.state.doc.toString() + '\n';
        field.dispatchEvent(new Event('input', { bubbles: true }));
      }),
    ],
  });
  host.view = view;
  host.rebase = (text) => {
    const same = text === undefined;
    view.dispatch({
      changes: same ? undefined : { from: 0, to: view.state.doc.length, insert: text.replace(/\n$/, '') },
      effects: setBase.of(new Set((same ? field.value : text).split('\n'))),
    });
  };
  if ('diff' in host.dataset) host.rebase();
  hint(view, host.dataset.schema);
}

// markLines marks the lines the problem list names. Once a check or a refused save asks for it, the first of them
// scrolls into view; the quiet check that follows typing leaves the view where the person is.
function markLines(reveal) {
  const errs = document.getElementById('errs');
  const host = document.querySelector('.cm-host');
  if (!errs || !host || !host.view) return;
  const lines = (errs.dataset.lines || '').split(',').filter(Boolean).map(Number);
  const doc = host.view.state.doc;
  const first = lines.find((n) => n >= 1 && n <= doc.lines);
  host.view.dispatch({ effects: [setBad.of(lines), ...(reveal && first ? [EditorView.scrollIntoView(doc.line(first).from, { y: 'center' })] : [])] });
}

function start(root) {
  root.querySelectorAll('.cm-host').forEach((h) => { if (!h.view) open(h); });
  markLines();
}

document.addEventListener('htmx:load', (e) => start(e.target));
document.addEventListener('htmx:afterSettle', (e) => markLines(e.detail?.requestConfig?.elt?.id !== 'doc'));
start(document);
