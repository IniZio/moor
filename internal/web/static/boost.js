(() => {
  const build = () => document.querySelector('meta[name=moor-build]')?.content;
  const takes = (html) => {
    const doc = new DOMParser().parseFromString(html || '', 'text/html');
    return !!doc.querySelector('.os-app-shell') && doc.querySelector('meta[name=moor-build]')?.content === build();
  };
  document.addEventListener('htmx:beforeSwap', (e) => {
    const d = e.detail;
    if (!d.boosted) return;
    if (d.isError || !takes(d.serverResponse)) {
      d.shouldSwap = false;
      location.assign(d.xhr.responseURL || d.pathInfo.finalRequestPath);
      return;
    }
    d.target = document.querySelector('.os-app-shell');
    d.selectOverride = '.os-app-shell';
    d.swapOverride = 'outerHTML';
  });
  document.addEventListener('htmx:sendError', (e) => {
    if (e.detail.requestConfig?.boosted) location.assign(e.detail.pathInfo.finalRequestPath);
  });

  // Back and Forward: a page the frame cannot take reloads in full, so does a failed request.
  document.addEventListener('htmx:historyCacheMiss', (e) => e.detail.xhr.addEventListener('error', () => location.reload()));
  document.addEventListener('htmx:historyCacheMissLoadError', () => location.reload());
  document.addEventListener('htmx:historyCacheMissLoad', (e) => {
    if (takes(e.detail.response)) return;
    e.detail.historyElt = document.createElement('div');
    location.reload();
  });

  // The page's scrollers, the pane and each scrolled element with an id, by address.
  const scrolls = new Map();
  const scrolled = () => [...document.querySelectorAll('.os-app-shell-main, .os-app-shell-main *')].filter((el) => el.scrollTop > 0);
  const key = (el) => (el.id ? '#' + CSS.escape(el.id) : [el.localName, ...[...el.classList].map(CSS.escape)].join('.'));
  document.addEventListener('htmx:beforeHistorySave', (e) => {
    scrolls.set(e.detail.path, scrolled().map((el) => [key(el), el.scrollTop]));
  });
  document.addEventListener('htmx:historyRestore', (e) => {
    for (const [sel, top] of scrolls.get(e.detail.path) || []) {
      const el = document.querySelector(sel);
      if (el) el.scrollTop = top;
    }
  });
})();
