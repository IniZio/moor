(() => {
  const nod = 1200;
  let timer = 0;
  document.addEventListener('htmx:afterRequest', (e) => {
    if (e.detail.pathInfo.requestPath !== '/api/tasks' || e.detail.requestConfig.verb !== 'post' || !e.detail.successful) return;
    if (matchMedia('(prefers-reduced-motion: reduce)').matches) return;
    const mark = document.getElementById('home-mark');
    if (!mark) return;
    mark.setAttribute('data-nod', '');
    clearTimeout(timer);
    timer = setTimeout(() => mark.removeAttribute('data-nod'), nod);
  });
})();

(() => {
  if (document.documentElement.hasAttribute('data-sf-wired')) return;
  document.documentElement.setAttribute('data-sf-wired', '');
  const STOP = new Set(['and', 'or', 'the', 'a', 'an', 'of', 'to', 'in', 'on', 'for', 'with', 'then', 'that', 'by', 'if', 'so', 'but']);
  const DAYS = { weekdays: 'every weekday', every: 'every day', mon: 'every Monday', tue: 'every Tuesday', wed: 'every Wednesday', thu: 'every Thursday', fri: 'every Friday', sat: 'every Saturday', sun: 'every Sunday' };
  const TIME = /^([01]\d|2[0-3]):[0-5]\d$/;
  // The name is the first words of the prompt until a person types one of their own.
  let typed = false;

  const nameFrom = (prompt) => {
    const words = prompt.trim().split(/\s+/).filter(Boolean).slice(0, 6);
    while (words.length > 4 && STOP.has(words[words.length - 1].toLowerCase().replace(/[^a-z]/g, ''))) words.pop();
    const text = words.join(' ').replace(/[\s.,;:!?…–—-]+$/, '');
    return text.charAt(0).toUpperCase() + text.slice(1);
  };
  const form = () => document.getElementById('newtask');
  const field = (name) => form()?.elements.namedItem(name);
  const text = (id, value) => { const el = document.getElementById(id); if (el && el.textContent !== value) el.textContent = value; };

  // The line says so as soon as the picked agent needs a key the person has not stored.
  function keyWarn(agent, key) {
    const note = document.getElementById('sfnote');
    const shown = note?.querySelector('.mo-key-warn');
    const want = key + ' ' + agent;
    if (!note || shown?.dataset.for === want) return;
    const warn = document.getElementById('sf-keywarn')?.content.firstElementChild?.cloneNode(true);
    if (!warn) return;
    warn.dataset.for = want;
    warn.querySelector('[data-need]').textContent = agent + (agent === key ? ' needs your own key.' : ' needs your own ' + key + ' key.');
    warn.querySelector('[data-set]').href = '/settings/keys?set=' + encodeURIComponent(key);
    note.replaceChildren(warn);
  }

  function sync() {
    const f = form();
    if (!f) return;
    const prompt = f.elements.namedItem('prompt');
    const empty = !prompt.value.trim();
    const agent = f.elements.namedItem('harness');
    const forge = f.elements.namedItem('forge');
    if (agent && forge) {
      const pick = agent.selectedOptions[0];
      const a = pick?.textContent ?? '';
      const o = forge.selectedOptions[0];
      const key = pick?.dataset.key ?? '';
      // A refused start shows its own line under the box, so the note goes back to the normal one.
      if (key && !document.querySelector('#savelive .mo-key-refused')) keyWarn(a, key);
      else text('sfnote', a + ', ' + o?.dataset.note + '. Never merges.');
    }
    const name = f.elements.namedItem('name');
    if (!name) return;
    const zone = Intl.DateTimeFormat().resolvedOptions().timeZone;
    if (zone) { f.elements.namedItem('timezone').value = zone; text('sf-tz', zone); }
    if (!typed) name.value = nameFrom(prompt.value).slice(0, 80);
    name.disabled = empty;
    const starts = f.elements.namedItem('starts').value;
    const time = f.elements.namedItem('time');
    const timeOk = starts !== 'schedule' || TIME.test(time.value.trim());
    // A refusal from the server stays as the sentence, with its field marked, until the next edit.
    const refused = document.getElementById('sf-sum')?.hasAttribute('data-bad') ? document.getElementById('sf-sum').dataset.field : '';
    name.setAttribute('aria-invalid', String(refused === 'name'));
    time.setAttribute('aria-invalid', String(!timeOk || refused === 'time'));
    f.elements.namedItem('days').setAttribute('aria-invalid', String(refused === 'days'));
    const repo = (f.elements.namedItem('repository')?.value ?? '').replace(/^[^/]+\//, '');
    const when = starts === 'pr' ? 'Starts on every pull request to ' + repo + '.'
      : starts === 'hand' ? 'Starts only when someone runs it.'
      : 'Starts ' + DAYS[f.elements.namedItem('days').value] + ' at ' + time.value.trim() + ' on ' + repo + '.';
    const why = empty ? 'Type a prompt to save it.' : !name.value.trim() ? 'Give the saved task a name.' : !timeOk ? 'Type the time as 24-hour HH:MM, such as 09:00.' : '';
    if (!document.getElementById('sf-sum')?.hasAttribute('data-bad')) text('sf-sum', why && empty ? why : 'Saves "' + name.value.trim() + '". ' + when + ' Nothing runs now.');
    const save = document.getElementById('sf-save');
    save.disabled = !!why;
    if (why) save.title = why; else save.removeAttribute('title');
  }

  const unrefuse = () => document.getElementById('sf-sum')?.removeAttribute('data-bad');
  const panel = () => document.getElementById('sfpanel');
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

  document.addEventListener('click', (e) => {
    const t = e.target instanceof Element ? e.target : null;
    if (t?.closest('.mo-sf-more')) open(panel()?.hidden !== false, true);
    else if (t?.closest('#sf-close')) { typed = false; open(false, true); }
  });
  document.addEventListener('input', (e) => {
    if (!(e.target instanceof Element) || !e.target.closest('#newtask')) return;
    if (e.target.matches('[name=name]')) typed = true;
    unrefuse();
    sync();
  });
  document.addEventListener('change', (e) => {
    if (!(e.target instanceof Element) || !e.target.closest('#newtask')) return;
    if (e.target.matches('[name=harness]')) document.querySelector('#savelive .mo-key-refused')?.remove();
    unrefuse();
    sync();
  });
  document.addEventListener('keydown', (e) => {
    if (!(e.target instanceof Element) || !e.target.closest('#newtask')) return;
    if (e.key === 'Escape' && !panel()?.hidden && !e.defaultPrevented && !document.querySelector('#rpick .mo-pick-list')) {
      e.preventDefault();
      typed = false;
      open(false, true);
    } else if (e.key === 'Enter' && e.target.matches('[name=name]') && !e.isComposing) {
      // Enter in Name saves; it never starts a task.
      e.preventDefault();
      const save = document.getElementById('sf-save');
      if (!save.disabled) save.click();
    }
  });
  const path = (e) => e.detail.pathInfo?.requestPath ?? '';
  document.addEventListener('htmx:afterRequest', (e) => {
    if (e.detail.requestConfig.verb !== 'post') return;
    // A refused save swaps in its reason and is not a failed request, so the status says it: only a 200 saved.
    if (path(e) === '/api/task-specs' && e.detail.xhr.status !== 200) {
      const sum = document.getElementById('sf-sum');
      const bad = { name: '#sf-name', time: '[name=time]', days: '[name=days]' }[sum?.dataset.field ?? ''];
      if (bad) form().querySelector(bad)?.focus();
      return;
    }
    if (!e.detail.successful) return;
    if (path(e) === '/api/task-specs') {
      // Saved: the box is clear, the panel closes and the focus is on More options.
      form().elements.namedItem('prompt').value = '';
      typed = false;
      open(false, true);
      sync();
    } else if (/^\/api\/task-specs\/[^/]+\/run$/.test(path(e))) {
      const live = document.getElementById('savelive');
      const state = live?.querySelector('#sf-state');
      if (state) state.textContent = 'running now';
      const link = live?.querySelector('a');
      e.detail.elt.remove();
      link?.focus();
    }
  });
  // A started task replaces the box, and a picked repository the sentence's; both leave the words in step.
  for (const ev of ['htmx:oobAfterSwap', 'htmx:afterSwap']) document.addEventListener(ev, () => { typed = typed && !!field('name')?.value; sync(); });
  document.addEventListener('DOMContentLoaded', sync);
  sync();
})();
