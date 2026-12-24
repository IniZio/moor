(() => {
  // A person's own commit: a press, a form sent, a switch turned. A check that runs while a person types stays quiet.
  const committed = new Set(['click', 'submit', 'change']);
  const sentence = (tpl, status, text) => {
    if (text) return text;
    if (status === 401) return tpl.dataset.signedOut;
    if (!status) return tpl.dataset.noAnswer;
    return (status < 500 ? tpl.dataset.refused : tpl.dataset.failed).replace('{status}', status);
  };
  const show = (status, text) => {
    const tpl = document.getElementById('failed-change');
    const notes = document.getElementById('notes');
    if (!tpl || !notes) return;
    const kept = tpl.content.firstElementChild;
    const toast = kept.querySelector('.os-toast').cloneNode(true);
    toast.querySelector('[data-failed-text]').textContent = sentence(tpl, status, text);
    const signIn = toast.querySelector('[data-failed-signin]');
    if (status === 401) signIn.href = '/signin/start?return=' + encodeURIComponent(location.pathname + location.search);
    else signIn.remove();
    notes.dataset.timeout = kept.dataset.timeout;
    notes.replaceChildren(toast);
  };
  document.addEventListener('htmx:beforeRequest', (e) => {
    const { xhr, requestConfig: c } = e.detail;
    if (c.verb === 'get' || !committed.has(c.triggeringEvent?.type)) return;
    const before = document.getElementById('notes');
    let aborted = false;
    xhr.addEventListener('abort', () => { aborted = true; });
    // loadend follows htmx's own load handler, which has swapped the response and its out-of-band toast by then.
    xhr.addEventListener('loadend', () => {
      if (aborted) return;
      if (!xhr.status) return show(0);
      const notes = document.getElementById('notes');
      const toasted = notes !== before && notes?.querySelector('.os-toast');
      if (xhr.status >= 400 && !toasted) show(xhr.status);
    });
  });
  // A page that Back puts back carries the toast it showed when it was left; that toast is old news.
  document.addEventListener('htmx:historyRestore', () => document.getElementById('notes')?.replaceChildren());
  document.addEventListener('moor:failed', (e) => show(e.detail.status, e.detail.text));
  document.addEventListener('moor:sent', () => {
    document.querySelector('#notes [data-failed-text]')?.closest('.os-toast').querySelector('.os-toast-close').click();
  });
})();
