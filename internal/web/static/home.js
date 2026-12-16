(() => {
  const nod = 1200;
  let timer = 0;
  document.addEventListener('htmx:afterRequest', (e) => {
    if (e.detail.pathInfo.requestPath !== '/api/tasks' || e.detail.requestConfig.verb !== 'post' || !e.detail.successful) return;
    if (matchMedia('(prefers-reduced-motion: reduce)').matches) return;
    const mark = document.getElementById('home-mark');
    if (!mark) return;
    mark.setAttribute('data-nod', '');
    clearTimeout(timer);
    timer = setTimeout(() => mark.removeAttribute('data-nod'), nod);
  });
})();
