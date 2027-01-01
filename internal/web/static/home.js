// The line after a save: Run now turns it to running once the server says a task started.
moor.behaviour('saved-line', (line) => {
  line.addEventListener('task-started', (e) => {
    const state = line.querySelector('#sf-state');
    state.textContent = state.dataset.running;
    e.target.remove();
    line.querySelector('a')?.focus();
  });
});

// The start box: the run's line under the prompt and the save panel's sentence, both worded by the server in data-lines.
moor.behaviour('start-box', (box) => {
  const STOP = new Set(['and', 'or', 'the', 'a', 'an', 'of', 'to', 'in', 'on', 'for', 'with', 'then', 'that', 'by', 'if', 'so', 'but']);
  const lines = JSON.parse(box.dataset.lines);
  const clock = new RegExp('^(?:' + lines.time + ')$');
  const fill = (line, values) => line.replace(/\{(\w+)\}/g, (_, key) => values[key]);
  // The name is the first words of the prompt until a person types one of their own.
  let typed = false;

  const nameFrom = (prompt) => {
    const words = prompt.trim().split(/\s+/).filter(Boolean).slice(0, 6);
    while (words.length > 4 && STOP.has(words[words.length - 1].toLowerCase().replace(/[^a-z]/g, ''))) words.pop();
    const text = words.join(' ').replace(/[\s.,;:!?…–—-]+$/, '');
    return text.charAt(0).toUpperCase() + text.slice(1);
  };
  const form = () => box.querySelector('#newtask');
  const field = (name) => form()?.elements.namedItem(name);
  const text = (id, value) => { const el = box.querySelector('#' + id); if (el && el.textContent !== value) el.textContent = value; };

  // The line says so as soon as the picked agent needs a key the person has not stored.
  function keyWarn(pick) {
    const note = box.querySelector('#sfnote');
    const shown = note?.querySelector('.mo-key-warn');
    if (!note || shown?.dataset.for === pick.dataset.need) return;
    const warn = box.querySelector('#sf-keywarn')?.content.firstElementChild?.cloneNode(true);
    if (!warn) return;
    warn.dataset.for = pick.dataset.need;
    warn.querySelector('[data-need]').textContent = pick.dataset.need;
    warn.querySelector('[data-set]').href = pick.dataset.set;
    note.replaceChildren(warn);
  }

  function syncNote(f) {
    const agent = f.elements.namedItem('harness');
    const forge = f.elements.namedItem('forge');
    if (!agent || !forge) return;
    const pick = agent.selectedOptions[0];
    if (pick?.dataset.key && !box.querySelector('#savelive .mo-key-refused')) keyWarn(pick);
    else text('sfnote', fill(lines.note, { agent: pick?.textContent ?? '', clause: forge.selectedOptions[0]?.dataset.note }));
  }

  function syncSave(f, name) {
    const prompt = f.elements.namedItem('prompt');
    const empty = !prompt.value.trim();
    const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
    if (zone) { f.elements.namedItem('timezone').value = zone; text('sf-tz', zone); }
    if (!typed) name.value = nameFrom(prompt.value).slice(0, 80);
    name.disabled = empty;
    const starts = f.elements.namedItem('starts').value;
    const days = f.elements.namedItem('days');
    const time = f.elements.namedItem('time');
    const timeOk = starts !== 'schedule' || clock.test(time.value.trim());
    // A refusal from the server stays as the sentence, with its field marked, until the next edit.
    const sum = box.querySelector('#sf-sum');
    const refused = sum?.hasAttribute('data-bad') ? sum.dataset.field : '';
    name.setAttribute('aria-invalid', String(refused === 'name'));
    time.setAttribute('aria-invalid', String(!timeOk || refused === 'time'));
    days.setAttribute('aria-invalid', String(refused === 'days'));
    const when = fill(lines.starts[starts], { repo: f.elements.namedItem('repository')?.dataset.path ?? '', days: lines.days[days.value], time: time.value.trim() });
    const saves = f.elements.namedItem('forge')?.selectedOptions[0]?.dataset.saves;
    const why = empty ? lines.empty : !name.value.trim() ? lines.blank : !timeOk ? lines.badTime : '';
    if (!sum?.hasAttribute('data-bad')) text('sf-sum', why && empty ? why : fill(saves ? lines.savesWith : lines.saves, { name: name.value.trim(), saves, when }));
    const save = box.querySelector('#sf-save');
    save.disabled = !!why;
    if (why) save.title = why; else save.removeAttribute('title');
  }

  function sync() {
    const f = form();
    if (!f) return;
    syncNote(f);
    const name = f.elements.namedItem('name');
    if (name) syncSave(f, name);
  }

  const unrefuse = () => box.querySelector('#sf-sum')?.removeAttribute('data-bad');
  const panel = () => box.querySelector('#sfpanel');
  const more = () => form()?.querySelector('.mo-sf-more');
  function open(on, focus) {
    const p = panel(), m = more();
    if (!p || !m) return;
    p.hidden = !on;
    m.setAttribute('aria-expanded', String(on));
    if (on) {
      sync();
      const name = field('name');
      if (focus && name && !name.disabled) { name.focus(); name.select(); }
    } else if (focus) m.focus();
  }

  const inForm = (e) => e.target instanceof Element && e.target.closest('#newtask');
  box.addEventListener('click', (e) => {
    const t = e.target instanceof Element ? e.target : null;
    if (t?.closest('.mo-sf-more')) open(panel()?.hidden !== false, true);
    else if (t?.closest('#sf-close')) { typed = false; open(false, true); }
  });
  box.addEventListener('input', (e) => {
    if (!inForm(e)) return;
    if (e.target.matches('[name=name]')) typed = true;
    unrefuse();
    sync();
  });
  box.addEventListener('change', (e) => {
    if (!inForm(e)) return;
    if (e.target.matches('[name=harness]')) box.querySelector('#savelive .mo-key-refused')?.remove();
    unrefuse();
    sync();
  });
  box.addEventListener('keydown', (e) => {
    if (!inForm(e)) return;
    if (e.key === 'Escape' && !panel()?.hidden && !e.defaultPrevented && !box.querySelector('#rpop:popover-open')) {
      e.preventDefault();
      typed = false;
      open(false, true);
    } else if (e.key === 'Enter' && e.target.matches('[name=name]') && !e.isComposing) {
      // Enter in Name saves; it never starts a task.
      e.preventDefault();
      const save = box.querySelector('#sf-save');
      if (!save.disabled) save.click();
    }
  });
  // Saved: the box is clear, the panel closes and the focus is on More options. A refused save swaps in its reason and
  // the script puts the person on the field it names.
  box.addEventListener('task-saved', () => {
    field('prompt').value = '';
    typed = false;
    open(false, true);
    sync();
  });
  box.addEventListener('save-refused', (e) => field(e.detail.field)?.focus());
  // A started task replaces the box, and a picked repository the sentence's; both leave the words in step.
  for (const ev of ['htmx:oobAfterSwap', 'htmx:afterSwap']) box.addEventListener(ev, () => { typed = typed && !!field('name')?.value; sync(); });
  sync();
});
