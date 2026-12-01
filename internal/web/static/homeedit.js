(() => {
  const doc = document.getElementById('fdoc');
  const gutter = document.getElementById('fgutter');
  if (!doc || !gutter) return;
  let orig = new Set(doc.value.split('\n'));
  const draw = () => {
    gutter.replaceChildren(...doc.value.split('\n').map((line, i) => {
      const d = document.createElement('div');
      d.textContent = i + 1;
      if (!orig.has(line)) d.className = 'new';
      return d;
    }));
    gutter.scrollTop = doc.scrollTop;
  };
  doc.addEventListener('input', draw);
  doc.addEventListener('scroll', () => { gutter.scrollTop = doc.scrollTop; });
  document.addEventListener('click', (e) => {
    const form = document.getElementById('editform');
    if (e.target.closest('[data-retry-pr]')) {
      document.getElementById('saveto').value = 'pr';
      htmx.trigger(form, 'submit');
    } else if (e.target.closest('[data-use-newer]')) {
      doc.value = document.getElementById('newer').textContent;
      orig = new Set(doc.value.split('\n'));
      document.getElementById('edmsg').replaceChildren();
      draw();
    }
  });
  document.body.addEventListener('htmx:afterRequest', (e) => {
    if (e.detail.elt.id === 'editform' && e.detail.successful && document.getElementById('saveto').value === 'main') {
      orig = new Set(doc.value.split('\n'));
      draw();
    }
  });
  draw();
})();
