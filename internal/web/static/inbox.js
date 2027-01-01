moor.behaviour('inbox', (el) => {
  const rows = () => [...el.querySelectorAll('#inbox-list a[data-row]')];
  const inField = (t) => t instanceof Element && t.closest('input, textarea, select, [contenteditable="true"], [role="dialog"], [role="menu"]');
  let shown = '';
  const mark = () => {
    const detail = el.querySelector('#inbox-detail');
    if (detail) el.toggleAttribute('data-open', detail.hasAttribute('data-open'));
    const scroll = el.querySelector('#inbox-detail .os-list-detail-body');
    const item = scroll ? scroll.dataset.item : '';
    for (const r of rows()) {
      if (new URL(r.href).searchParams.get('item') === item) r.setAttribute('aria-current', 'true');
      else r.removeAttribute('aria-current');
    }
    if (scroll && item !== shown) scroll.scrollTop = scroll.scrollHeight;
    shown = item;
  };
  const keys = (e) => {
    if (!el.querySelector('#inbox-list') || e.metaKey || e.ctrlKey || e.altKey || e.defaultPrevented || inField(e.target)) return;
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
    const button = key && el.querySelector('#inbox-detail [data-key="' + key + '"]');
    if (button) {
      e.preventDefault();
      button.click();
    }
  };
  mark();
  const settled = (e) => (e.target.contains(el) || el.contains(e.target)) && mark();
  document.addEventListener('htmx:afterSettle', settled);
  document.addEventListener('keydown', keys);
  return () => {
    document.removeEventListener('htmx:afterSettle', settled);
    document.removeEventListener('keydown', keys);
  };
});
