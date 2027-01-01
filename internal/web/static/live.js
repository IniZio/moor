(() => {
  // Every sse-connect stream on every page. The server says alive at least every 15s, so an open stream that has
  // been quiet for longer was cut without a word, by a sleep or a network change, and EventSource never notices.
  const quiet = 40000;
  const heard = new Map();
  let told = false;
  const sentence = () => document.getElementById('failed-change')?.dataset.liveStopped;
  const stopped = () => {
    if (told) return;
    told = true;
    document.dispatchEvent(new CustomEvent('moor:failed', { detail: { text: sentence() } }));
  };
  const resumed = () => {
    told = false;
    const text = [...document.querySelectorAll('#notes [data-failed-text]')].find((el) => el.textContent === sentence());
    text?.closest('.os-toast').querySelector('.os-toast-close').click();
  };
  const reopen = (source) => {
    heard.delete(source);
    source.close();
    source.onerror?.(new Event('error'));
  };
  const left = new Set();
  const sweep = (limit) => {
    const now = Date.now();
    for (const [source, at] of heard) {
      if (source.readyState === EventSource.CLOSED) heard.delete(source);
      else if (now - at <= limit) continue;
      else if (source.readyState === EventSource.OPEN) reopen(source);
      else {
        heard.delete(source);
        stopped();
      }
    }
  };
  const create = htmx.createEventSource;
  htmx.createEventSource = (url) => {
    const source = create(url);
    const hear = () => heard.set(source, Date.now());
    hear();
    source.addEventListener('alive', hear);
    source.addEventListener('open', () => {
      hear();
      resumed();
    });
    return source;
  };
  document.addEventListener('htmx:sseError', (e) => {
    const { source } = e.detail;
    if (source.readyState !== EventSource.CLOSED || !heard.has(source)) return;
    heard.delete(source);
    stopped();
  });
  document.addEventListener('htmx:sseClose', (e) => {
    heard.delete(e.detail.source);
    told = false;
  });
  setInterval(() => sweep(quiet), 5000);
  document.addEventListener('visibilitychange', () => document.visibilityState === 'visible' && sweep(20000));
  window.addEventListener('online', () => sweep(0));
  window.addEventListener('pagehide', () => {
    for (const source of heard.keys()) {
      left.add(source);
      source.close();
    }
    heard.clear();
  });
  window.addEventListener('pageshow', (e) => {
    if (e.persisted) [...left].forEach(reopen);
    left.clear();
  });
})();
