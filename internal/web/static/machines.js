(() => {
  // A refresh of the rows waits while a row's menu or question is open, so it does not close it under the pointer.
  window.rowsBusy = () => document.querySelector('#mrows details[open], #mrows .confirm, #mrows [popover]:popover-open, #mrows input:focus, #rrows details[open], #rrows :popover-open, #repo :popover-open') !== null;

  const copy = (button) => {
    const text = document.getElementById(button.dataset.copy).textContent;
    const done = (word) => {
      if (button.classList.contains('os-icon-button')) button.setAttribute('aria-label', word);
      else button.textContent = word;
    };
    if (navigator.clipboard) {
      navigator.clipboard.writeText(text).then(() => done('Copied'));
      return;
    }
    const range = document.createRange();
    range.selectNodeContents(document.getElementById(button.dataset.copy));
    getSelection().removeAllRanges();
    getSelection().addRange(range);
    done('Selected');
  };

  const showDialogs = (root) => {
    for (const d of root.querySelectorAll('dialog[data-autoshow]:not([open])')) {
      d.removeAttribute('data-autoshow');
      d.showModal();
    }
  };
  document.addEventListener('close', (e) => {
    const d = e.target;
    if (!(d instanceof HTMLDialogElement)) return;
    if (d.id === 'joindlg') d.remove();
    else if (d.hasAttribute('data-keep') && d.isConnected) d.querySelector('[data-keep-button]')?.click();
  }, true);
  document.addEventListener('htmx:afterSettle', (e) => {
    showDialogs(e.target instanceof Element ? e.target : document);
    const join = document.getElementById('joindlg');
    const row = join && document.getElementById(join.dataset.machine);
    if (join?.open && row && row.dataset.state !== 'joining') join.close();
  });

  document.addEventListener('click', (e) => {
    const button = e.target.closest('[data-copy]');
    if (button) {
      copy(button);
      return;
    }
    document.querySelectorAll('details.menu[open]').forEach((d) => {
      if (!d.contains(e.target)) d.open = false;
    });
  });
})();
