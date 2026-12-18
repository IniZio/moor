(() => {
  const answer = async (form, text) => {
    const run = document.getElementById('run');
    const status = form.querySelector('[role=status]');
    if (!run || !text.trim()) return;
    form.querySelectorAll('button').forEach((b) => { b.disabled = true; });
    const res = await fetch('/api/tasks/' + run.dataset.task + '/asks/' + form.dataset.ask + '/answer', {
      method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ answer: text }),
    }).catch(() => null);
    form.querySelectorAll('button').forEach((b) => { b.disabled = false; });
    if (res && res.ok) {
      form.querySelector('input').value = '';
      const got = await res.json().catch(() => ({}));
      status.textContent = got.delivery === 'due' && got.undelivered ? got.undelivered : 'Sent.';
      return;
    }
    status.textContent = res ? (await res.text()).trim() || 'The reply was not sent.' : 'The reply was not sent.';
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
  document.addEventListener('keydown', (e) => {
    const menu = e.target instanceof HTMLInputElement && e.key === 'Enter' ? e.target.closest('#runmenu') : null;
    if (!menu) return;
    e.preventDefault();
    const start = menu.querySelector('[hx-post]');
    const first = e.target.type === 'text' && e.target.getAttribute('aria-label') === 'Search repositories' ? menu.querySelector('[role=option]') : null;
    if (!first) { start.click(); return; }
    document.body.addEventListener('htmx:afterSettle', () => start.click(), { once: true });
    first.click();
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
