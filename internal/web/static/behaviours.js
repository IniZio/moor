(() => {
  const registry = new Map();
  const bound = new WeakMap();
  const scan = (root) => {
    for (const el of [root, ...root.querySelectorAll('[data-behaviour]')]) {
      for (const name of (el.dataset?.behaviour || '').split(/\s+/)) {
        const fn = registry.get(name);
        const seen = bound.get(el) || bound.set(el, new Map()).get(el);
        if (fn && !seen.has(name)) seen.set(name, fn(el));
      }
    }
  };
  window.moor = window.moor || {};
  moor.behaviour = (name, fn) => {
    registry.set(name, fn);
    scan(document);
  };
  htmx.onLoad(scan);
  document.addEventListener('htmx:beforeCleanupElement', (e) => {
    for (const cleanup of bound.get(e.target)?.values() || []) cleanup?.();
    bound.delete(e.target);
  });
})();
