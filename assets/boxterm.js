// The Box well's shells: xterm.js on a websocket, the well's data-shell, to a shell of the person's own in each of its Boxes.
// It picks among the Boxes without a page load and opens a shell in a running Box the first time it shows; its cleanup ends every shell.
import { Terminal } from '@xterm/xterm';
import { FitAddon } from '@xterm/addon-fit';

const asked = () => new URLSearchParams(location.search).get('box') || '';
const sentence = (...parts) => parts.filter(Boolean).map((p) => p.replace(/[.\s]+$/, '')).join('. ') + '.';

// inView scrolls the strip's tab list to show the picked tab whole.
function inView(a) {
  if (!a) return;
  const list = a.closest('nav');
  const l = list.getBoundingClientRect();
  const t = a.getBoundingClientRect();
  if (t.left < l.left) list.scrollLeft -= l.left - t.left;
  else if (t.right > l.right) list.scrollLeft += t.right - l.right;
}

// end closes a shell for good: it opens no more.
function end(s) {
  s.stop = true;
  if (s.ws) s.ws.close();
  s.ro.disconnect();
  s.term.dispose();
}

moor.behaviour('boxterm', (w) => {
  const shells = new Map();
  let picked = asked() || w.dataset.picked || '';
  const bodies = () => [...w.querySelectorAll('[data-box-body]')];

  function status() {
    const again = document.getElementById('boxnew');
    if (!again) return;
    const body = bodies().find((b) => b.dataset.boxBody === picked);
    const s = shells.get(picked);
    const runs = body && body.dataset.runs === 'true';
    const text = s && (runs || !s.ended) ? s.status : body ? body.dataset.why : w.dataset.why;
    document.getElementById('boxsays').textContent = text;
    again.hidden = !(s && s.ended && runs);
  }

  function apply() {
    shells.forEach((s, box) => {
      if (!document.body.contains(s.host)) {
        end(s);
        shells.delete(box);
      }
    });
    const bs = bodies();
    const named = (box) => bs.find((b) => b.dataset.boxBody === box);
    if (!named(picked) && picked !== asked()) picked = w.dataset.picked;
    bs.forEach((b) => { b.hidden = b.dataset.boxBody !== picked; });
    w.querySelectorAll('nav[aria-label=Boxes] a[data-box]').forEach((a) => {
      if (a.dataset.box === picked) {
        a.setAttribute('aria-current', 'page');
        a.setAttribute('aria-selected', 'true');
      } else {
        a.removeAttribute('aria-current');
        a.removeAttribute('aria-selected');
      }
    });
    status();
    const body = named(picked);
    if (w.checkVisibility()) inView(w.querySelector('nav[aria-label=Boxes] a[aria-current]'));
    if (!body || !w.checkVisibility()) return;
    const s = shells.get(picked);
    if (s) s.fit.fit();
    else if (body.dataset.runs === 'true') open(picked);
  }

  function open(box) {
    const host = document.getElementById('boxterm-' + box);
    host.textContent = '';
    host.dataset.open = 'true';
    const term = new Terminal({
      scrollback: 10000, fontFamily: 'JBMono, monospace', fontSize: 12, cursorBlink: true,
      theme: { background: '#171411', foreground: '#efeae2' },
    });
    const fit = new FitAddon();
    term.loadAddon(fit);
    term.open(host);
    fit.fit();
    term.write('\x1b[?25l');
    const ro = new ResizeObserver(() => fit.fit());
    const s = { host, term, fit, ws: null, ro, status: 'Connecting to Box ' + box + '…', ended: false, stop: false };
    shells.set(box, s);
    const say = (text) => {
      s.status = text;
      if (picked === box) status();
    };
    let wait = 1000;
    let opened = false;
    // Keys wait for a shell's first output: typed sooner, the terminal echoes them before the shell takes them, and the
    // shell then echoes them again after its prompt.
    let early = [];
    // connect opens a shell, and again while the portal's link to the runner moves, as a closed connection with no reason
    // given, or a reconnecting notice, tells.
    function connect() {
      if (s.stop) return;
      const q = new URLSearchParams({ box, cols: term.cols, rows: term.rows });
      const ws = new WebSocket((location.protocol === 'https:' ? 'wss://' : 'ws://') + location.host + w.dataset.shell + '?' + q);
      ws.binaryType = 'arraybuffer';
      const openedAt = Date.now();
      ws.onopen = () => say('Starting a shell…');
      s.ws = ws;
      early = [];
      let why = '';
      let moving = false;
      let notYet = false;
      ws.onmessage = (e) => {
        if (e.data instanceof ArrayBuffer) {
          term.write(new Uint8Array(e.data));
          if (early) {
            opened = true;
            wait = 1000;
            term.write('\x1b[?25h');
            say('A shell of your own. It ends when you leave this page.');
            early.forEach((k) => ws.send(k));
            early = null;
          }
          return;
        }
        const m = JSON.parse(e.data);
        if (m.reconnecting) moving = true;
        else {
          why = sentence(m.ended).slice(0, -1);
          notYet = !!m.notYet;
        }
      };
      ws.onclose = (e) => {
        console.warn('box shell websocket closed: code ' + e.code + ', reason "' + e.reason + '", open ' + (Date.now() - openedAt) + ' ms');
        if (s.ws !== ws || s.stop) return;
        term.write('\x1b[?25l');
        if (moving || (!why && e.code === 1006)) {
          say('Reconnecting to Box ' + box + '…');
          if (opened) term.write('\r\n');
          setTimeout(connect, wait);
          wait = Math.min(wait * 2, 2000);
          return;
        }
        if (notYet) {
          say(sentence('Not connected: ' + why));
          setTimeout(connect, 5000);
          return;
        }
        s.ended = true;
        term.options.cursorBlink = false;
        say(sentence('Not connected: ' + (why || 'the connection closed')));
      };
    }
    const send = (k) => {
      if (s.ws && s.ws.readyState === WebSocket.OPEN) s.ws.send(k);
    };
    const key = (k) => {
      if (early) early.push(k);
      else send(k);
    };
    const enc = new TextEncoder();
    term.onData((d) => key(enc.encode(d)));
    term.onBinary((d) => key(Uint8Array.from(d, (c) => c.charCodeAt(0))));
    term.onResize(({ cols, rows }) => send(JSON.stringify({ cols, rows })));
    ro.observe(host);
    connect();
    term.focus();
  }

  function again() {
    const s = shells.get(picked);
    if (!s) return;
    end(s);
    open(picked);
    status();
  }

  const off = new AbortController();
  const on = { signal: off.signal };
  w.addEventListener('click', (e) => {
    if (!(e.target instanceof Element)) return;
    if (e.target.closest('#boxnew')) {
      again();
      return;
    }
    const a = e.target.closest('nav[aria-label=Boxes] a[data-box]');
    if (!a || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    e.preventDefault();
    picked = a.dataset.box;
    history.replaceState(history.state, '', a.href);
    apply();
  }, on);
  addEventListener('popstate', () => {
    if (asked()) picked = asked();
    apply();
  }, on);
  addEventListener('pagehide', () => shells.forEach(end), on);
  document.addEventListener('moor:tab', apply, on);
  document.addEventListener('htmx:afterSwap', apply, on);
  apply();
  return () => {
    off.abort();
    shells.forEach(end);
    shells.clear();
  };
});