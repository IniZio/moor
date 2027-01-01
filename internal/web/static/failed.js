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
    if (status === 401) {
      const back = new URL(signIn.getAttribute('href'), location.href);
      back.searchParams.set('return', location.pathname + location.search);
      signIn.href = back.pathname + back.search;
    } else signIn.remove();
    notes.dataset.timeout = kept.dataset.timeout;
    notes.replaceChildren(toast);
  };
  document.addEventListener('htmx:beforeRequest', (e) => {
    const { xhr, requestConfig: c } = e.detail;
    if (c.verb === 'get' || !committed.has(c.triggeringEvent?.type)) return;
    xhr.addEventListener('load', () => {
      if (xhr.status >= 400 && !xhr.getResponseHeader('Moor-Answered')) show(xhr.status);
    });
    xhr.addEventListener('error', () => show(0));
    xhr.addEventListener('timeout', () => show(0));
  });
  document.addEventListener('htmx:historyRestore', () => document.getElementById('notes')?.replaceChildren());
  document.addEventListener('moor:failed', (e) => show(e.detail.status, e.detail.text));
  document.addEventListener('moor:sent', () => {
    document.querySelector('#notes [data-failed-text]')?.closest('.os-toast').querySelector('.os-toast-close').click();
  });
})();
