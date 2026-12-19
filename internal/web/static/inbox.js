(() => {
  const rows = () => [...document.querySelectorAll('#inbox-list a[data-row]')];
  const inField = (t) => t instanceof Element && t.closest('input, textarea, select, [contenteditable="true"], [role="dialog"], [role="menu"]');
  let shown = '';
  const mark = () => {
    const detail = document.getElementById('inbox-detail');
    if (detail) detail.parentElement.toggleAttribute('data-open', detail.hasAttribute('data-open'));
    const scroll = document.querySelector('#inbox-detail .os-list-detail-body');
    const item = scroll ? scroll.dataset.item : '';
    for (const r of rows()) {
      if (r.getAttribute('href') === '/inbox?item=' + item) r.setAttribute('aria-current', 'true');
      else r.removeAttribute('aria-current');
    }
    if (scroll && item !== shown) scroll.scrollTop = scroll.scrollHeight;
    shown = item;
  };
  mark();
  document.addEventListener('htmx:afterSettle', mark);
  document.addEventListener('keydown', (e) => {
    if (!document.getElementById('inbox-list') || e.metaKey || e.ctrlKey || e.altKey || e.defaultPrevented || inField(e.target)) return;
    const all = rows();
    const at = all.findIndex((r) => r.hasAttribute('aria-current'));
    const step = e.key === 'j' || e.key === 'ArrowDown' ? 1 : e.key === 'k' || e.key === 'ArrowUp' ? -1 : 0;
    if (step) {
      const next = all[at < 0 ? 0 : at + step];
      if (!next) return;
      e.preventDefault();
      next.click();
      next.focus();
      return;
    }
    let key = '';
    if (e.shiftKey && e.key === 'S') key = 'stop';
    else if (!e.shiftKey && (e.key === 'e' || e.key === 'Backspace')) key = 'done';
    const button = key && document.querySelector('#inbox-detail [data-key="' + key + '"]');
    if (button) {
      e.preventDefault();
      button.click();
    }
  });
})();
