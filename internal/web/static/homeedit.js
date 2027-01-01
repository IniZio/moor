moor.behaviour('home-edit', (form) => {
  const part = (id) => form.querySelector('#' + id);
  const rebase = (text) => {
    const host = form.querySelector('.cm-host');
    if (host && host.rebase) host.rebase(text);
  };
  form.addEventListener('click', (e) => {
    if (e.target.closest('[data-retry-pr]')) {
      part('saveto').value = 'pr';
      htmx.trigger(form, 'submit');
    } else if (e.target.closest('[data-use-newer]')) {
      const text = part('newer').textContent;
      part('fdoc').value = text;
      rebase(text);
      part('edmsg').replaceChildren();
    }
  });
  form.addEventListener('htmx:afterRequest', (e) => {
    if (e.target === form && e.detail.successful && part('saveto').value === 'main') rebase();
  });
});
