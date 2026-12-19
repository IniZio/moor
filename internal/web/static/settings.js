// Settings. General and Network show the save bar once a row changes and say what changed; History opens the changes
// of a version in place.
(() => {
  const changes = (form) => {
    const out = [];
    for (const el of form.elements) {
      const what = el.dataset.what;
      if (!what) continue;
      if (el.type === 'checkbox') {
        if (el.checked !== el.defaultChecked) out.push((el.checked ? 'added ' : 'removed ') + what);
      } else if (el.tagName === 'SELECT') {
        const was = [...el.options].find((o) => o.defaultSelected) || el.options[0];
        const now = el.selectedOptions[0];
        if (now && now !== was) out.push(what + ', ' + was.text + ' to ' + now.text);
      } else if (el.value.trim() !== '') {
        out.push('added ' + what + ' ' + el.value.trim());
      }
    }
    return out;
  };

  const show = (form) => {
    const bar = form.querySelector('[data-savebar]');
    if (!bar) return;
    const list = changes(form);
    bar.hidden = list.length === 0;
    const head = list.length === 1 ? '1 change: ' : list.length + ' changes: ';
    bar.querySelector('[data-savebar-message]').textContent = head + list.join('; ');
  };

  const formOf = (el) => el.closest && el.closest('form[data-savebar-form]');

  const addBranch = (form) => {
    const input = form.elements.newbranch;
    const name = input.value.trim();
    if (!name) {
      input.focus();
      return;
    }
    const chip = document.getElementById('chiptpl').content.firstElementChild.cloneNode(true);
    chip.title = name;
    chip.querySelector('.os-tag-text').textContent = name;
    chip.querySelector('.os-tag-remove').setAttribute('aria-label', 'Remove ' + name);
    const box = chip.querySelector('input');
    box.value = name;
    box.dataset.what = 'branch ' + name;
    box.checked = true;
    form.querySelector('.mo-st-chips').append(chip);
    input.value = '';
  };

  const editKey = (target) => {
    const row = target.closest('tr');
    const on = target.matches('[data-key-edit]');
    row.toggleAttribute('data-editing', on);
    // On a phone the value being typed and its note take lines of their own; at rest they go back to short metas.
    for (const cell of row.querySelectorAll('td.mo-st-value[data-part], td.mo-st-by[data-part]')) {
      cell.dataset.rest ??= cell.dataset.part;
      cell.dataset.part = on ? 'line' : cell.dataset.rest;
      if (on) cell.removeAttribute('data-align');
      else if (cell.dataset.rest === 'meta' && cell.matches('.mo-st-by')) cell.dataset.align = 'end';
    }
    const input = row.querySelector('.mo-st-editing input');
    if (on) {
      input?.focus();
    } else if (input) {
      input.value = '';
      row.querySelector('[data-key-edit]')?.focus();
    }
  };

  const toggleDiff = (button) => {
    const rows = document.getElementById(button.getAttribute('aria-controls'));
    const open = rows.hidden;
    rows.hidden = !open;
    button.closest('tr').toggleAttribute('data-open', open);
    button.setAttribute('aria-expanded', String(open));
    button.textContent = open ? 'Hide changes' : 'Show changes';
  };

  for (const type of ['input', 'change']) {
    document.addEventListener(type, (e) => {
      const form = formOf(e.target);
      if (form) show(form);
    });
  }
  document.addEventListener('reset', (e) => {
    const form = formOf(e.target);
    if (!form) return;
    setTimeout(() => {
      const row = document.getElementById('addhostrow');
      if (row) row.hidden = true;
      show(form);
    });
  });
  document.addEventListener('click', (e) => {
    const target = e.target.closest('[data-untick], [data-add-branch], [data-diff-toggle], [data-key-edit], [data-key-cancel]');
    if (!target) return;
    if (target.matches('[data-key-edit], [data-key-cancel]')) {
      editKey(target);
      return;
    }
    if (target.matches('[data-diff-toggle]')) {
      toggleDiff(target);
      return;
    }
    const form = formOf(target);
    if (!form) return;
    if (target.matches('[data-add-branch]')) {
      addBranch(form);
    } else {
      target.closest('tr, .mo-st-chip').querySelector('input[type=checkbox]').checked = false;
      target.closest('[popover]')?.hidePopover();
    }
    show(form);
  });

  // The Repositories section: rows that open in place, controls that reveal or hide a form row, a filter over a list,
  // and what a form does once its write took.
  document.addEventListener('click', (e) => {
    const toggle = e.target.closest('[data-row-toggle]');
    if (toggle) {
      const open = toggle.getAttribute('aria-expanded') !== 'true';
      toggle.setAttribute('aria-expanded', String(open));
      toggle.closest('tr').toggleAttribute('data-open', open);
      document.getElementById(toggle.getAttribute('aria-controls')).hidden = !open;
      return;
    }
    const reveal = e.target.closest('[data-reveal]');
    if (reveal) {
      const row = document.getElementById(reveal.dataset.reveal);
      row.hidden = false;
      row.querySelector('input')?.focus();
      reveal.closest('[popover]')?.hidePopover();
      return;
    }
    const hide = e.target.closest('[data-hide-row]');
    if (hide) hide.closest('tr').hidden = true;
  });
  document.addEventListener('input', (e) => {
    const input = e.target.closest('[data-filter]');
    if (!input) return;
    const q = input.value.trim().toLowerCase();
    for (const row of document.querySelectorAll(input.dataset.filter + ' [data-name]')) row.hidden = !row.dataset.name.includes(q);
  });
  document.addEventListener('htmx:configRequest', (e) => {
    const form = e.detail.elt.closest?.('[data-base]');
    if (form) e.detail.path = form.dataset.base + encodeURIComponent(form.elements.name.value.trim());
  });
  document.addEventListener('htmx:afterRequest', (e) => {
    const after = e.detail.elt.closest?.('[data-after-ok]')?.dataset.afterOk;
    if (!after || !e.detail.successful) return;
    if (after === 'close') e.detail.elt.closest('dialog')?.close();
    else if (after === 'reload') htmx.ajax('GET', location.pathname, { target: '#main', select: '#main', swap: 'outerHTML' });
    else if (after.startsWith('go:')) location.assign(after.slice(3));
  });

  // On a phone the section list is a strip that scrolls sideways; it opens on the current section, centred.
  const centreCurrent = () => {
    const nav = document.querySelector('.mo-set-nav');
    const cur = nav?.querySelector('[aria-current="page"]');
    if (!cur || nav.scrollWidth <= nav.clientWidth) return;
    const navBox = nav.getBoundingClientRect();
    const curBox = cur.getBoundingClientRect();
    nav.scrollLeft += curBox.left + curBox.width / 2 - (navBox.left + navBox.width / 2);
  };
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', centreCurrent);
  else centreCurrent();
  document.addEventListener('htmx:afterSettle', centreCurrent);
})();
