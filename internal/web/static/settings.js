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

  // Set and Replace the value turn a key's row into the field that takes the value; Cancel turns it back.
  const editKey = (target) => {
    const row = target.closest('tr');
    const on = target.matches('[data-key-edit]');
    row.toggleAttribute('data-editing', on);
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
