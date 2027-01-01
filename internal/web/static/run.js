moor.behaviour('ask-answer', (form) => {
  const swapsRefusal = (status) => htmx.config.responseHandling.some((h) => h.error && h.swap && new RegExp('^' + h.code + '$').test(String(status)));
  const input = form.querySelector('input');
  const status = form.querySelector('[role=status]');
  const staleOf = (body) => { try { return JSON.parse(body).stale || ''; } catch { return ''; } };
  const refusal = async (res) => {
    if (!swapsRefusal(res.status)) return '';
    const body = (await res.text().catch(() => '')).trim();
    const type = res.headers.get('Content-Type') || '';
    return (res.status === 409 && staleOf(body)) || (type.startsWith('text/plain') ? body : '');
  };
  const answer = async (text) => {
    if (!text.trim()) return;
    status.textContent = '';
    const pressed = [...form.querySelectorAll('button')].filter((b) => !b.disabled);
    pressed.forEach((b) => { b.disabled = true; });
    const res = await fetch(form.dataset.answerTo, {
      method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ answer: text }),
    }).catch(() => null);
    pressed.forEach((b) => { b.disabled = false; });
    if (res && res.ok) {
      input.value = '';
      const got = await res.json().catch(() => ({}));
      status.textContent = got.delivery === 'due' && got.undelivered ? got.undelivered : 'Sent.';
      document.dispatchEvent(new CustomEvent('moor:sent'));
      return;
    }
    const detail = { status: res ? res.status : 0, text: res ? await refusal(res) : '' };
    document.dispatchEvent(new CustomEvent('moor:failed', { detail }));
  };
  form.addEventListener('submit', (e) => {
    e.preventDefault();
    answer(input.value);
  });
  form.addEventListener('click', (e) => {
    const b = e.target instanceof Element && e.target.closest('button[data-answer]');
    if (b) answer(b.dataset.answer);
  });
});

moor.behaviour('enter-sends', (form) => {
  form.addEventListener('keydown', (e) => {
    if (e.key !== 'Enter' || e.shiftKey || e.isComposing || e.defaultPrevented || !(e.target instanceof HTMLTextAreaElement)) return;
    e.preventDefault();
    form.requestSubmit();
  });
});

// Enter in the Run menu's pull request link presses Start; Enter anywhere else in the menu does nothing.
moor.behaviour('enter-starts', (menu) => {
  menu.addEventListener('keydown', (e) => {
    if (e.key !== 'Enter' || e.isComposing || e.target.id !== 'runinput') return;
    e.preventDefault();
    menu.querySelector('[hx-post]').click();
  });
});

// The conversation opens at its end and stays there as items arrive, unless the reader scrolled up.
moor.behaviour('stays-at-end', (root) => {
  let pinned = true;
  const scrollers = () => [root, root.querySelector('.os-conversation')].filter(Boolean);
  const atEnd = (el) => el.scrollHeight - el.scrollTop - el.clientHeight < 48;
  const toEnd = () => {
    if (!pinned) return;
    scrollers().forEach((el) => { if (el.scrollHeight > el.clientHeight) el.scrollTop = el.scrollHeight; });
  };
  root.addEventListener('scroll', (e) => {
    if (scrollers().includes(e.target) && e.target.scrollHeight > e.target.clientHeight) pinned = atEnd(e.target);
  }, true);
  const arrivals = new MutationObserver(toEnd);
  arrivals.observe(root, { childList: true, subtree: true, characterData: true });
  addEventListener('load', toEnd);
  toEnd();
  return () => {
    arrivals.disconnect();
    removeEventListener('load', toEnd);
  };
});

// The stage's tabs and a narrow page's panes switch here, without a page load. Every pane is on the page; a redraw
// draws the tab the page opened on, so the one picked, kept in history.state, is put back after each. The address is the
// link's own, so a reload, a link and back and forward open the same one. moor:tab, which bubbles from the element to the
// document, tells the terminals and the screen a pane was shown or hidden.
moor.behaviour('run-tabs', (run) => {
  const grid = () => run.querySelector('.mo-run-grid');
  const first = grid();
  if (!first) return undefined;
  const served = { tab: first.dataset.tab, pane: first.dataset.pane, output: first.dataset.picked };
  const shown = () => ({ ...served, ...history.state });
  const keep = (next, href) => history.replaceState({ ...history.state, ...next }, '', href);
  keep(served);
  const paneOf = (tab) => run.querySelector('.mo-run-pane[data-part="' + tab + '"]');
  const link = (sel) => run.querySelector(sel);
  const mark = (a, on) => {
    if (on) {
      a.setAttribute('aria-current', 'page');
      a.setAttribute('aria-selected', 'true');
    } else {
      a.removeAttribute('aria-current');
      a.removeAttribute('aria-selected');
    }
  };
  const markRows = (cur) => {
    run.querySelectorAll('a.os-list-row[data-output]').forEach((a) => mark(a, cur.tab === 'result' && a.dataset.output === cur.output));
  };
  markRows(served);
  const apply = () => {
    const g = grid();
    if (!g) return;
    const cur = shown();
    if (!paneOf(cur.tab)) {
      const pane = paneOf(g.dataset.tab) || g.querySelector('.mo-run-pane');
      cur.tab = pane ? pane.dataset.part : 'activity';
      const onTab = location.pathname !== link('.mo-run-switch a[data-pane]')?.pathname;
      keep(cur, onTab ? link('.mo-run-tabs a[data-tab="' + cur.tab + '"]')?.href : undefined);
    }
    const outputs = [...g.querySelectorAll('.mo-stage[data-output]')];
    if (outputs.length && !outputs.some((o) => o.dataset.output === cur.output)) keep({ output: (cur.output = '') });
    g.dataset.tab = cur.tab;
    g.dataset.pane = cur.pane;
    run.querySelectorAll('.mo-run-pane').forEach((p) => { p.hidden = p.dataset.part !== cur.tab; });
    run.querySelectorAll('[data-tab-only]').forEach((e) => { e.hidden = e.dataset.tabOnly !== cur.tab; });
    run.querySelectorAll('.mo-run-stage [data-output]').forEach((e) => { e.hidden = e.dataset.output !== cur.output || (e.dataset.tabOnly || cur.tab) !== cur.tab; });
    markRows(cur);
    run.querySelectorAll('[data-tab-not]').forEach((e) => { e.hidden = e.dataset.tabNot === cur.tab; });
    run.querySelectorAll('.mo-run-switch a[data-pane]').forEach((a) => mark(a, cur.pane === 'chat'));
    run.querySelectorAll('.mo-run-switch a[data-tab]').forEach((a) => mark(a, cur.pane !== 'chat' && a.dataset.tab === cur.tab));
    run.querySelectorAll('.mo-run-tabs a[data-tab]').forEach((a) => mark(a, a.dataset.tab === cur.tab));
    run.dispatchEvent(new CustomEvent('moor:tab', { bubbles: true, detail: { tab: cur.tab, pane: cur.pane } }));
  };
  run.addEventListener('click', (e) => {
    const a = e.target instanceof Element && e.target.closest('.mo-run-tabs a[data-tab], .mo-run-switch a, a.os-list-row[data-tab]');
    if (!a || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    const cur = shown();
    const next = a.dataset.pane === 'chat' ? { ...cur, pane: 'chat' } : { tab: a.dataset.tab, pane: 'stage', output: a.dataset.output ?? cur.output };
    if (!paneOf(next.tab)) return;
    e.preventDefault();
    if (next.tab === cur.tab && next.pane === cur.pane && next.output === cur.output) return;
    const picked = next.pane === 'stage' && next.tab === 'result' && next.output && link('a.os-list-row[data-output="' + CSS.escape(next.output) + '"]');
    history.pushState({ ...history.state, ...next, htmx: false }, '', (picked || a).href);
    apply();
  });
  run.addEventListener('htmx:afterSwap', apply);
  addEventListener('popstate', apply);
  return () => removeEventListener('popstate', apply);
});
