import { Terminal } from '@xterm/xterm';
import { FitAddon } from '@xterm/addon-fit';

// The Boxes this page opened a shell in. A Box that closed and came back gets no shell of its own accord: picking it
// opens a fresh one.
const opened = new Set();
let status = '';
const show = (text) => {
  status = text;
  const k = document.getElementById('boxkeys');
  if (k) k.textContent = text;
};

function scan() {
  const el = document.querySelector('[data-boxterm]');
  if (!el || el.dataset.started) return;
  el.dataset.started = 'true';
  const box = el.dataset.box;
  if (opened.has(box)) {
    el.firstElementChild.textContent = 'Box ' + box + ' is running again. Pick it above to open a new shell.';
    return;
  }
  opened.add(box);
  start(el, box);
}

scan();
document.addEventListener('htmx:afterSwap', () => {
  scan();
  if (status) show(status);
});

function start(el, box) {
  el.textContent = '';
  const term = new Terminal({
    scrollback: 10000, fontFamily: 'JBMono, monospace', fontSize: 12, cursorBlink: true,
    theme: { background: '#171411', foreground: '#efeae2' },
  });
  const fit = new FitAddon();
  term.loadAddon(fit);
  term.open(el);
  fit.fit();
  const q = new URLSearchParams({ box, cols: term.cols, rows: term.rows });
  const ws = new WebSocket((location.protocol === 'https:' ? 'wss://' : 'ws://') + location.host + '/api/tasks/' + el.dataset.task + '/box-shell?' + q);
  ws.binaryType = 'arraybuffer';
  let ended = 'the connection closed';
  ws.onopen = () => show('Connected to Box ' + box + '. Leaving this tab ends the shell.');
  ws.onmessage = (e) => {
    if (e.data instanceof ArrayBuffer) {
      term.write(new Uint8Array(e.data));
      return;
    }
    const m = JSON.parse(e.data);
    ended = [m.ended, m.detail].filter(Boolean).join('. ');
  };
  ws.onclose = () => show('Not connected: ' + ended + '.');
  addEventListener('pagehide', () => ws.close());
  const send = (b) => {
    if (ws.readyState === WebSocket.OPEN) ws.send(b);
  };
  const enc = new TextEncoder();
  term.onData((d) => send(enc.encode(d)));
  term.onBinary((d) => send(Uint8Array.from(d, (c) => c.charCodeAt(0))));
  term.onResize(({ cols, rows }) => send(JSON.stringify({ cols, rows })));
  new ResizeObserver(() => fit.fit()).observe(el);
  term.focus();
}
