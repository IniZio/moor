(() => {
  const open = new Set();
  document.addEventListener('toggle', (e) => {
    const step = e.target;
    if (step instanceof HTMLDetailsElement && step.id) {
      if (step.open) open.add(step.id);
      else open.delete(step.id);
    }
  }, true);
  document.addEventListener('htmx:afterSwap', () => {
    open.forEach((id) => {
      const step = document.getElementById(id);
      if (step && !step.open) step.open = true;
    });
  });
})();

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
