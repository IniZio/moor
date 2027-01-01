moor.behaviour('editor', () => {
  if (document.querySelector('script[src="/static/editor-cm.js"]')) return;
  const s = document.createElement('script');
  s.src = '/static/editor-cm.js';
  document.head.append(s);
});
