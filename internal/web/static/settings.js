// Settings. General and Network show the save bar once a row changes and say what changed; History opens the changes
// of a version in place; a key row opens its field.
(() => {
  const fill = (pattern, parts) => pattern.replace(/\{(\w+)\}/g, (_, key) => parts[key]);

  moor.behaviour('savebar', (form) => {
    const bar = form.querySelector('[data-savebar]');
    const note = bar.querySelector('[data-savebar-message]');
    const words = note.dataset;
    const changes = () => {
      const out = [];
      for (const el of form.elements) {
        const what = el.dataset.what;
        if (!what) continue;
        if (el.type === 'checkbox') {
          if (el.checked !== el.defaultChecked) out.push(fill(el.checked ? words.added : words.removed, { what }));
        } else if (el.tagName === 'SELECT') {
          const was = [...el.options].find((o) => o.defaultSelected) || el.options[0];
          const now = el.selectedOptions[0];
          if (now && now !== was) out.push(fill(words.changed, { what, was: was.text, now: now.text }));
        } else if (el.value.trim() !== '') {
          out.push(fill(words.added, { what: what + ' ' + el.value.trim() }));
        }
      }
      return out;
    };

    const show = () => {
      const list = changes();
      bar.hidden = list.length === 0;
      note.textContent = fill(list.length === 1 ? words.one : words.many, { n: list.length, list: list.join('; ') });
    };

    const addBranch = () => {
      const input = form.elements.newbranch;
      const name = input.value.trim();
      if (!name) {
        input.focus();
        return;
      }
      const template = form.querySelector('#chiptpl');
      const chip = template.content.firstElementChild.cloneNode(true);
      const slot = template.dataset.slot;
      for (const node of [chip, ...chip.querySelectorAll('*')]) {
        for (const attr of node.attributes) attr.value = attr.value.replaceAll(slot, name);
        for (const child of node.childNodes) if (child.nodeType === Node.TEXT_NODE) child.data = child.data.replaceAll(slot, name);
      }
      chip.querySelector('input').checked = true;
      form.querySelector('.mo-st-chips').append(chip);
      input.value = '';
    };

    for (const type of ['input', 'change']) form.addEventListener(type, show);
    form.addEventListener('reset', () => {
      setTimeout(() => {
        const row = form.querySelector('#addhostrow');
        if (row) row.hidden = true;
        show();
      });
    });
    form.addEventListener('click', (e) => {
      const target = e.target.closest('[data-untick], [data-add-branch]');
      if (!target) return;
      if (target.matches('[data-add-branch]')) {
        addBranch();
      } else {
        target.closest('tr, .mo-st-chip').querySelector('input[type=checkbox]').checked = false;
        target.closest('[popover]')?.hidePopover();
      }
      show();
    });
  });

  moor.behaviour('key-row', (row) => {
    const editKey = (target) => {
      const on = target.matches('[data-key-edit]');
      row.toggleAttribute('data-editing', on);
      for (const cell of row.querySelectorAll('td.mo-st-use[data-part], td.mo-st-value[data-part], td.mo-st-by[data-part]')) {
        cell.dataset.rest ??= cell.dataset.part;
        cell.dataset.part = on ? (cell.matches('.mo-st-use') ? 'meta' : 'line') : cell.dataset.rest;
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

    row.addEventListener('click', (e) => {
      const target = e.target.closest('[data-key-edit], [data-key-cancel]');
      if (target) editKey(target);
    });
    if (row.hasAttribute('data-edit-now')) row.querySelectorAll('[data-key-edit]').forEach(editKey);
  });

  moor.behaviour('diff-toggle', (button) => {
    button.addEventListener('click', () => {
      const rows = document.getElementById(button.getAttribute('aria-controls'));
      const open = rows.hidden;
      rows.hidden = !open;
      const row = button.closest('tr');
      row.toggleAttribute('data-open', open);
      for (const each of row.querySelectorAll('[data-diff-toggle]')) {
        each.setAttribute('aria-expanded', String(open));
        each.textContent = open ? each.dataset.whenOpen : each.dataset.whenClosed;
      }
    });
  });

  // On a phone the section list is a strip that scrolls sideways; it opens on the current section, centred.
  moor.behaviour('centre-current', (nav) => {
    const centre = () => {
      const cur = nav.querySelector('[aria-current="page"]');
      if (!cur || nav.scrollWidth <= nav.clientWidth) return;
      const navBox = nav.getBoundingClientRect();
      const curBox = cur.getBoundingClientRect();
      nav.scrollLeft += curBox.left + curBox.width / 2 - (navBox.left + navBox.width / 2);
    };
    centre();
    document.addEventListener('htmx:afterSettle', centre);
    return () => document.removeEventListener('htmx:afterSettle', centre);
  });

  // The Repositories section: rows that open in place, a filter over a list, and what a form does once its write took.
  document.addEventListener('click', (e) => {
    const toggle = e.target.closest('[data-row-toggle]');
    if (toggle) {
      const open = toggle.getAttribute('aria-expanded') !== 'true';
      toggle.setAttribute('aria-expanded', String(open));
      toggle.closest('tr').toggleAttribute('data-open', open);
      document.getElementById(toggle.getAttribute('aria-controls')).hidden = !open;
    }
  });
  document.addEventListener('input', (e) => {
    const input = e.target.closest('[data-filter]');
    if (!input) return;
    const q = input.value.trim().toLowerCase();
    for (const row of document.querySelectorAll(input.dataset.filter + ' [data-name]')) row.hidden = !row.dataset.name.includes(q);
  });
  document.addEventListener('htmx:afterRequest', (e) => {
    const after = e.detail.elt.closest?.('[data-after-ok]')?.dataset.afterOk;
    if (!after || !e.detail.successful) return;
    if (after === 'close') e.detail.elt.closest('dialog')?.close();
    else if (after === 'reload') htmx.ajax('GET', location.pathname, { target: '#main', select: '#main', swap: 'outerHTML' });
    else if (after.startsWith('go:')) location.assign(after.slice(3));
  });
})();
