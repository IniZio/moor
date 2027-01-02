// Records each add and remove of the terminal elements and the last htmx stream messages, for the fail dump.
(function () {
  if (window.__termLogOn) return;
  window.__termLogOn = true;
  var K = '__termLog', L = '__sseLog';
  var load = function (k) { try { return JSON.parse(sessionStorage.getItem(k) || '[]'); } catch (e) { return []; } };
  var termLog = load(K), sseLog = load(L);
  window.__termLog = termLog;
  window.__sseLog = sseLog;
  var save = function () { try { sessionStorage.setItem(K, JSON.stringify(termLog.slice(-60))); sessionStorage.setItem(L, JSON.stringify(sseLog.slice(-5))); } catch (e) {} };
  var sel = '#term, [id^=boxterm-], .xterm';
  var hit = function (n) {
    if (n.nodeType !== 1) return [];
    var all = n.matches(sel) ? [n] : [];
    return all.concat([].slice.call(n.querySelectorAll(sel)));
  };
  var note = function (what, n, parent, stack) {
    termLog.push({ t: Date.now(), what: what, el: (n.id || n.className || n.tagName) + '', parent: parent ? parent.id || parent.tagName : '', stack: stack });
    if (termLog.length > 60) termLog.shift();
    save();
  };
  var wrap = function (proto, name, nodeOf) {
    var d = Object.getOwnPropertyDescriptor(proto, name);
    if (!d || !(d.value instanceof Function)) return;
    var orig = d.value;
    proto[name] = function () {
      var n = nodeOf(this, arguments);
      if (n && n.nodeType === 1) hit(n).forEach(function (e) { note('by ' + name, e, e.parentNode, new Error().stack); });
      return orig.apply(this, arguments);
    };
  };
  wrap(Node.prototype, 'removeChild', function (_, a) { return a[0]; });
  wrap(Node.prototype, 'replaceChild', function (_, a) { return a[1]; });
  wrap(Element.prototype, 'remove', function (t) { return t; });
  wrap(Element.prototype, 'replaceWith', function (t) { return t; });
  ['innerHTML', 'outerHTML'].forEach(function (name) {
    var d = Object.getOwnPropertyDescriptor(Element.prototype, name);
    if (!d || !d.set) return;
    Object.defineProperty(Element.prototype, name, { configurable: true, enumerable: d.enumerable, get: d.get, set: function (v) {
      if (name === 'outerHTML') hit(this).forEach(function (e) { note('by outerHTML', e, e.parentNode, new Error().stack); });
      else hit(this).slice(this.matches(sel) ? 1 : 0).forEach(function (e) { note('by innerHTML', e, e.parentNode, new Error().stack); });
      return d.set.call(this, v);
    } });
  });
  new MutationObserver(function (muts) {
    var stack = new Error().stack;
    muts.forEach(function (m) {
      m.addedNodes.forEach(function (n) { hit(n).forEach(function (e) { note('add', e, m.target, stack); }); });
      m.removedNodes.forEach(function (n) { hit(n).forEach(function (e) { note('remove', e, m.target, stack); }); });
    });
  }).observe(document, { childList: true, subtree: true });
  var seen = function (ev) {
    var d = ev.detail || {};
    var data = d.data || d.message || (d.serverResponse) || '';
    sseLog.push({ t: Date.now(), type: ev.type, target: ev.target && (ev.target.id || ev.target.tagName), data: String(data).slice(0, 200) });
    if (sseLog.length > 5) sseLog.shift();
    save();
  };
  window.addEventListener('error', function (ev) {
    if (ev.target && ev.target.tagName === 'SCRIPT') note('script lost', ev.target, null, ev.target.src);
  }, true);
  document.addEventListener('htmx:sseBeforeMessage', seen, true);
  document.addEventListener('htmx:beforeSwap', seen, true);
})();
