(() => {
  const sentence = (tpl, status, text) => {
    if (text) return text;
    if (status === 401) return tpl.dataset.signedOut;
    if (!status) return tpl.dataset.noAnswer;
    return tpl.dataset.failed.replace('{status}', status);
  };
  const show = (status, text) => {
    const tpl = document.getElementById('failed-change');
    const notes = document.getElementById('notes');
    if (!tpl || !notes) return;
    const toast = document.importNode(tpl.content, true);
    toast.querySelector('[data-failed-text]').textContent = sentence(tpl, status, text);
    const signIn = toast.querySelector('[data-failed-signin]');
    if (status === 401) signIn.href = location.pathname + location.search;
    else signIn.remove();
    notes.replaceWith(toast);
  };
  const changes = (detail) => (detail.requestConfig?.verb || 'get') !== 'get';
  // htmx has decided it will not swap an error response; a network error and a timeout have no response.
  document.addEventListener('htmx:beforeSwap', (e) => {
    if (e.detail.isError && !e.detail.shouldSwap && changes(e.detail)) show(e.detail.xhr.status);
  });
  for (const name of ['htmx:sendError', 'htmx:timeout']) {
    document.addEventListener(name, (e) => { if (changes(e.detail)) show(0); });
  }
  document.addEventListener('moor:failed', (e) => show(e.detail.status, e.detail.text));
  document.addEventListener('moor:sent', () => {
    document.querySelector('#notes [data-failed-text]')?.closest('.os-toast').querySelector('.os-toast-close').click();
  });
})();
