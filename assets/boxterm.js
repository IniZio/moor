import { Terminal } from '@xterm/xterm';
import { FitAddon } from '@xterm/addon-fit';

const shells = new Map();
const asked = () => new URLSearchParams(location.search).get('box') || '';
let picked = asked() || (document.getElementById('boxwell') || { dataset: {} }).dataset.picked || '';

const sentence = (...parts) => parts.filter(Boolean).map((p) => p.replace(/[.\s]+$/, '')).join('. ') + '.';
const well = () => document.getElementById('boxwell');
const bodies = () => [...document.querySelectorAll('[data-box-body]')];

function status() {
  const again = document.getElementById('boxnew');
  if (!again) return;
  const body = bodies().find((b) => b.dataset.boxBody === picked);
  const s = shells.get(picked);
  const runs = body && body.dataset.runs === 'true';
  const text = s && (runs || !s.ended) ? s.status : body ? body.dataset.why : well().dataset.why;
  document.getElementById('boxkeys').textContent = text;
  document.getElementById('boxline').textContent = text;
  again.hidden = !(s && s.ended && runs);
}

function apply() {
  shells.forEach((s, box) => {
    if (!document.body.contains(s.host)) {
      s.ws.close();
      shells.delete(box);
    }
  });
  const w = well();
  if (!w) return;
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
  const q = new URLSearchParams({ box, cols: term.cols, rows: term.rows });
  const ws = new WebSocket((location.protocol === 'https:' ? 'wss://' : 'ws://') + location.host + '/api/tasks/' + well().dataset.task + '/box-shell?' + q);
  const ro = new ResizeObserver(() => fit.fit());
  const s = { host, term, fit, ws, ro, status: 'Connecting to Box ' + box + '.', ended: false };
  shells.set(box, s);
  const say = (text) => {
    s.status = text;
    if (picked === box) status();
  };
  ws.binaryType = 'arraybuffer';
  let why = 'the connection closed';
  ws.onopen = () => {
    term.write('\x1b[?25h');
    say('Connected to Box ' + box + '. The shell ends when you leave this page.');
  };
  ws.onmessage = (e) => {
    if (e.data instanceof ArrayBuffer) {
      term.write(new Uint8Array(e.data));
      return;
    }
    const m = JSON.parse(e.data);
    why = sentence(m.ended, m.detail).slice(0, -1);
  };
  ws.onclose = () => {
    s.ended = true;
    term.options.cursorBlink = false;
    term.write('\x1b[?25l');
    say(sentence('Not connected: ' + why));
  };
  const send = (b) => {
    if (ws.readyState === WebSocket.OPEN) ws.send(b);
  };
  const enc = new TextEncoder();
  term.onData((d) => send(enc.encode(d)));
  term.onBinary((d) => send(Uint8Array.from(d, (c) => c.charCodeAt(0))));
  term.onResize(({ cols, rows }) => send(JSON.stringify({ cols, rows })));
  ro.observe(host);
  term.focus();
}

function again() {
  const s = shells.get(picked);
  if (!s) return;
  s.ws.onclose = null;
  s.ws.close();
  s.ro.disconnect();
  s.term.dispose();
  open(picked);
  status();
}

document.addEventListener('click', (e) => {
  if (!(e.target instanceof Element)) return;
  if (e.target.closest('#boxnew')) {
    again();
    return;
  }
  const a = e.target.closest('#boxwell nav[aria-label=Boxes] a[data-box]');
  if (!a || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
  e.preventDefault();
  picked = a.dataset.box;
  history.replaceState(null, '', a.href);
  apply();
});
addEventListener('popstate', () => {
  if (asked()) picked = asked();
  apply();
});
addEventListener('pagehide', () => shells.forEach((s) => s.ws.close()));
document.addEventListener('moor:tab', apply);
document.addEventListener('htmx:afterSwap', apply);
apply();
