(() => {
  let asked = false;
  const need = (root) => {
    if (asked || !root.querySelector || !root.querySelector('.cm-host')) return;
    asked = true;
    const s = document.createElement('script');
    s.src = '/static/editor-cm.js';
    document.head.append(s);
  };
  document.addEventListener('htmx:load', (e) => need(e.target));
  document.addEventListener('DOMContentLoaded', () => need(document));
})();
