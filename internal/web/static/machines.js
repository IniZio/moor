(() => {
  // A refresh of the rows waits while a row's menu or question is open, so it does not close it under the pointer. The
  // element's hx-trigger asks it through this.busy.
  moor.behaviour('holds-refresh', (rows) => {
    Object.defineProperty(rows, 'busy', {
      configurable: true,
      get: () => rows.querySelector('details[open], .confirm, :popover-open, input:focus') !== null,
    });
    return () => delete rows.busy;
  });

  moor.behaviour('copy', (button) => {
    button.addEventListener('click', () => {
      const source = document.getElementById(button.dataset.copy);
      const done = (word) => {
        if (button.classList.contains('os-icon-button')) button.setAttribute('aria-label', word);
        else button.textContent = word;
      };
      if (navigator.clipboard) {
        navigator.clipboard.writeText(source.textContent).then(() => done(button.dataset.copied));
        return;
      }
      const range = document.createRange();
      range.selectNodeContents(source);
      getSelection().removeAllRanges();
      getSelection().addRange(range);
      done(button.dataset.selected);
    });
  });

  moor.behaviour('dialog', (dialog) => {
    dialog.addEventListener('close', () => {
      if (dialog.hasAttribute('data-remove-on-close')) dialog.remove();
      else if (dialog.hasAttribute('data-keep') && dialog.isConnected) dialog.querySelector('[data-keep-button]')?.click();
    });
    if (!dialog.open) dialog.showModal();
  });

  moor.behaviour('close-when-joined', (dialog) => {
    const joined = () => {
      const row = document.getElementById(dialog.dataset.machine);
      if (dialog.open && row && row.dataset.state !== 'joining') dialog.close();
    };
    document.addEventListener('htmx:afterSettle', joined);
    const stop = () => document.removeEventListener('htmx:afterSettle', joined);
    dialog.addEventListener('close', stop);
    return stop;
  });

  // A menu is a details element, and its summary is what carries the behaviour.
  moor.behaviour('menu', (summary) => {
    const menu = summary.closest('details');
    const away = (e) => {
      if (!menu.contains(e.target)) menu.open = false;
    };
    document.addEventListener('click', away);
    return () => document.removeEventListener('click', away);
  });
})();
