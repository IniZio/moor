(() => {
  const personOwnsOpen = (name, el) => name === 'open' && el instanceof HTMLDetailsElement;
  const personTyped = (name, el) => name === 'value' && (el instanceof HTMLInputElement || el instanceof HTMLTextAreaElement) && el.value !== el.defaultValue;
  const keepsOwnDom = (el) => el instanceof Element && el.id !== '' && el.hasAttribute('data-own-dom');
  Idiomorph.defaults.callbacks.beforeAttributeUpdated = (name, el) => !(personOwnsOpen(name, el) || personTyped(name, el));
  Idiomorph.defaults.callbacks.beforeNodeMorphed = (old) => !keepsOwnDom(old);
  Idiomorph.defaults.callbacks.beforeNodeRemoved = (gone) => {
    if (!(gone instanceof Element)) return;
    [gone, ...gone.querySelectorAll('[data-behaviour]')].filter((el) => el.matches('[data-behaviour]')).forEach((el) => htmx.trigger(el, 'htmx:beforeCleanupElement'));
  };
})();
