(() => {
  const staleOf = (body) => { try { return JSON.parse(body).stale || ''; } catch { return ''; } };
  const refusal = async (res) => {
    if (![403, 409, 422].includes(res.status)) return '';
    const body = (await res.text().catch(() => '')).trim();
    const type = res.headers.get('Content-Type') || '';
    return (res.status === 409 && staleOf(body)) || (type.startsWith('text/plain') ? body : '');
  };
  const answer = async (form, text) => {
    const run = document.getElementById('run');
    const status = form.querySelector('[role=status]');
    if (!run || !text.trim()) return;
    status.textContent = '';
    const pressed = [...form.querySelectorAll('button')].filter((b) => !b.disabled);
    pressed.forEach((b) => { b.disabled = true; });
    const res = await fetch('/api/tasks/' + run.dataset.task + '/asks/' + form.dataset.ask + '/answer', {
      method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ answer: text }),
    }).catch(() => null);
    pressed.forEach((b) => { b.disabled = false; });
    if (res && res.ok) {
      form.querySelector('input').value = '';
      const got = await res.json().catch(() => ({}));
      status.textContent = got.delivery === 'due' && got.undelivered ? got.undelivered : 'Sent.';
      document.dispatchEvent(new CustomEvent('moor:sent'));
      return;
    }
    const detail = { status: res ? res.status : 0, text: res ? await refusal(res) : '' };
    document.dispatchEvent(new CustomEvent('moor:failed', { detail }));
  };
  document.addEventListener('submit', (e) => {
    const form = e.target;
    if (!(form instanceof HTMLFormElement) || !form.classList.contains('reply')) return;
    e.preventDefault();
    answer(form, form.querySelector('input').value);
  });
  document.addEventListener('click', (e) => {
    const b = e.target instanceof Element && e.target.closest('button[data-answer]');
    if (!b) return;
    const form = b.closest('.abody').querySelector('form.reply');
    if (form) answer(form, b.dataset.answer);
  });
})();

(() => {
  document.addEventListener('keydown', (e) => {
    const t = e.target;
    if (e.key !== 'Enter' || e.shiftKey || e.isComposing || e.defaultPrevented) return;
    if (!(t instanceof HTMLTextAreaElement) || t.form?.id !== 'msg') return;
    e.preventDefault();
    t.form.requestSubmit();
  });
})();

(() => {
  // Enter in the Run menu's pull request link presses Start; Enter anywhere else in the menu does nothing.
  document.addEventListener('keydown', (e) => {
    if (e.key !== 'Enter' || e.isComposing || e.target.id !== 'runinput') return;
    e.preventDefault();
    e.target.closest('#runmenu').querySelector('[hx-post]').click();
  });
})();

(() => {
  // The conversation opens at its end and stays there as items arrive, unless the reader scrolled up.
  let pinned = true;
  const scrollers = () => {
    const root = document.getElementById('run-scroll');
    return root ? [root, root.querySelector('.os-conversation')].filter(Boolean) : [];
  };
  const atEnd = (el) => el.scrollHeight - el.scrollTop - el.clientHeight < 48;
  const toEnd = () => {
    if (!pinned) return;
    scrollers().forEach((el) => { if (el.scrollHeight > el.clientHeight) el.scrollTop = el.scrollHeight; });
  };
  document.addEventListener('scroll', (e) => {
    if (scrollers().includes(e.target) && e.target.scrollHeight > e.target.clientHeight) pinned = atEnd(e.target);
  }, true);
  document.addEventListener('htmx:afterSettle', toEnd);
  document.addEventListener('htmx:sseMessage', () => setTimeout(toEnd, 0));
  window.addEventListener('load', toEnd);
  document.addEventListener('DOMContentLoaded', toEnd);
})();

(() => {
  // The stage's tabs and a narrow page's panes switch here, without a page load. Every pane is on the page; a redraw
  // draws the tab the page opened on, so the one picked here is put back after each. The address follows the tab, so
  // a reload, a link and back and forward open the same one. moor:tab tells the terminals a pane was shown.
  const run = document.getElementById('run');
  if (!run) return;
  const base = '/tasks/' + run.dataset.task;
  const grid = () => run.querySelector('.mo-run-grid');
  const first = grid();
  let cur = { tab: first ? first.dataset.tab : 'agent', pane: first ? first.dataset.pane : 'chat', output: first ? first.dataset.picked : '' };
  const has = (tab) => run.querySelector('.mo-run-pane[data-part="' + tab + '"]') !== null;
  const at = (url) => {
    if (url.origin !== location.origin) return null;
    if (url.pathname === base) return { tab: cur.tab, pane: 'chat', output: cur.output };
    const m = url.pathname.slice(base.length).match(/^\/(agent|box|activity|result|setup|review|answer)$/);
    const tab = m && (['setup', 'review', 'answer'].includes(m[1]) ? 'activity' : m[1]);
    return url.pathname.startsWith(base + '/') && tab ? { tab, pane: 'stage', output: tab === 'result' ? url.searchParams.get('output') || '' : cur.output } : null;
  };
  const mark = (a, on) => {
    if (on) {
      a.setAttribute('aria-current', 'page');
      a.setAttribute('aria-selected', 'true');
    } else {
      a.removeAttribute('aria-current');
      a.removeAttribute('aria-selected');
    }
  };
  const markRows = () => {
    run.querySelectorAll('a.os-list-row[data-output]').forEach((a) => mark(a, cur.tab === 'result' && a.dataset.output === cur.output));
  };
  markRows();
  const apply = () => {
    const g = grid();
    if (!g) return;
    if (!has(cur.tab)) {
      const pane = has(g.dataset.tab) ? g.querySelector('.mo-run-pane[data-part="' + g.dataset.tab + '"]') : g.querySelector('.mo-run-pane');
      cur.tab = pane ? pane.dataset.part : 'activity';
      if (location.pathname !== base) history.replaceState(null, '', base + '/' + cur.tab);
    }
    const outputs = [...g.querySelectorAll('.mo-stage[data-output]')];
    if (outputs.length && !outputs.some((o) => o.dataset.output === cur.output)) cur.output = '';
    g.dataset.tab = cur.tab;
    g.dataset.pane = cur.pane;
    run.querySelectorAll('.mo-run-pane').forEach((p) => { p.hidden = p.dataset.part !== cur.tab; });
    run.querySelectorAll('[data-tab-only]').forEach((e) => { e.hidden = e.dataset.tabOnly !== cur.tab; });
    run.querySelectorAll('.mo-run-stage [data-output]').forEach((e) => { e.hidden = e.dataset.output !== cur.output || (e.dataset.tabOnly || cur.tab) !== cur.tab; });
    markRows();
    run.querySelectorAll('[data-tab-not]').forEach((e) => { e.hidden = e.dataset.tabNot === cur.tab; });
    run.querySelectorAll('.mo-run-switch a[data-pane]').forEach((a) => mark(a, cur.pane === 'chat'));
    run.querySelectorAll('.mo-run-switch a[data-tab]').forEach((a) => mark(a, cur.pane !== 'chat' && a.dataset.tab === cur.tab));
    run.querySelectorAll('.mo-run-tabs a[data-tab]').forEach((a) => mark(a, a.dataset.tab === cur.tab));
    document.dispatchEvent(new CustomEvent('moor:tab', { detail: { tab: cur.tab, pane: cur.pane } }));
  };
  run.addEventListener('click', (e) => {
    const a = e.target instanceof Element && e.target.closest('.mo-run-tabs a[data-tab], .mo-run-switch a, a.os-list-row[data-output]');
    if (!a || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    const next = at(new URL(a.href));
    if (!next) return;
    e.preventDefault();
    if (a.dataset.tab === 'result') next.output = cur.output;
    if (next.tab === cur.tab && next.pane === cur.pane && next.output === cur.output) return;
    cur = next;
    const query = next.pane === 'stage' && next.tab === 'result' && next.output ? '?output=' + encodeURIComponent(next.output) : '';
    history.pushState(null, '', base + (next.pane === 'stage' ? '/' + next.tab : '') + query);
    apply();
  });
  addEventListener('popstate', () => {
    const next = at(new URL(location.href));
    if (!next) return;
    cur = next;
    apply();
  });
  document.addEventListener('htmx:afterSwap', (e) => { if (run.contains(e.target)) apply(); });
})();
