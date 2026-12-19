(() => {
  const marked = '[data-busy-on-submit]';
  const pressed = (detail) => {
    const submitter = (detail.triggeringEvent ?? detail.requestConfig?.triggeringEvent)?.submitter;
    if (submitter) return submitter.matches(marked) ? submitter : null;
    const elt = detail.elt;
    if (elt.matches?.(marked)) return elt;
    return elt instanceof HTMLFormElement ? elt.querySelector('[type=submit]' + marked) : null;
  };
  const glyph = () => {
    const svg = document.createElementNS('http://www.w3.org/2000/svg', 'svg');
    svg.setAttribute('class', 'os-icon os-button-glyph');
    svg.setAttribute('aria-hidden', 'true');
    svg.setAttribute('data-glyph', 'status-run');
    const use = document.createElementNS('http://www.w3.org/2000/svg', 'use');
    use.setAttribute('href', '/static/os/icons.svg#status-run');
    svg.append(use);
    return svg;
  };
  const sentBy = new WeakMap();
  document.addEventListener('htmx:confirm', (e) => {
    if (pressed(e.detail)?.getAttribute('aria-busy') === 'true') e.preventDefault();
  });
  document.addEventListener('htmx:beforeRequest', (e) => {
    const button = pressed(e.detail);
    if (!button) return;
    button.setAttribute('aria-busy', 'true');
    button.setAttribute('aria-disabled', 'true');
    button.append(glyph());
    sentBy.set(e.detail.xhr, button);
  });
  document.addEventListener('htmx:afterRequest', (e) => {
    const button = sentBy.get(e.detail.xhr);
    if (!button) return;
    sentBy.delete(e.detail.xhr);
    button.removeAttribute('aria-busy');
    button.removeAttribute('aria-disabled');
    button.querySelector(':scope > .os-button-glyph')?.remove();
  });
})();
