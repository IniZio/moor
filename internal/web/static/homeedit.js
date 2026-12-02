(() => {
  const doc = document.getElementById('fdoc');
  if (!doc) return;
  const rebase = (text) => {
    const host = document.querySelector('.cm-host');
    if (host && host.rebase) host.rebase(text);
  };
  document.addEventListener('click', (e) => {
    const form = document.getElementById('editform');
    if (e.target.closest('[data-retry-pr]')) {
      document.getElementById('saveto').value = 'pr';
      htmx.trigger(form, 'submit');
    } else if (e.target.closest('[data-use-newer]')) {
      const text = document.getElementById('newer').textContent;
      doc.value = text;
      rebase(text);
      document.getElementById('edmsg').replaceChildren();
    }
  });
  document.body.addEventListener('htmx:afterRequest', (e) => {
    if (e.detail.elt.id === 'editform' && e.detail.successful && document.getElementById('saveto').value === 'main') rebase();
  });
})();
