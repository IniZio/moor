import { Terminal } from '@xterm/xterm';
import { FitAddon } from '@xterm/addon-fit';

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
  let ws = null;
  let wait = 1000;
  let leaving = false;
  function connect() {
    const q = new URLSearchParams({ box, cols: term.cols, rows: term.rows });
    const s = new WebSocket((location.protocol === 'https:' ? 'wss://' : 'ws://') + location.host + '/api/tasks/' + el.dataset.task + '/box-shell?' + q);
    s.binaryType = 'arraybuffer';
    ws = s;
    let ended = '';
    let again = false;
    let open = false;
    s.onmessage = (e) => {
      if (e.data instanceof ArrayBuffer) {
        if (!open) {
          open = true;
          wait = 1000;
          show('Connected to Box ' + box + '. Leaving this tab ends the shell.');
        }
        term.write(new Uint8Array(e.data));
        return;
      }
      const m = JSON.parse(e.data);
      if (m.reconnecting) again = true;
      else ended = [m.ended, m.detail].filter(Boolean).join('. ');
    };
    s.onclose = (e) => {
      if (ws !== s || leaving || !el.isConnected) return;
      ws = null;
      if (again || (!ended && e.code === 1006)) {
        show('Reconnecting to Box ' + box + '…');
        if (open) term.write('\r\n');
        setTimeout(connect, wait);
        wait = Math.min(wait * 2, 2000);
        return;
      }
      show('Not connected: ' + (ended || 'the connection closed').replace(/\.$/, '') + '.');
    };
  }
  addEventListener('pagehide', () => {
    leaving = true;
    if (ws) ws.close();
  });
  const send = (b) => {
    if (ws && ws.readyState === WebSocket.OPEN) ws.send(b);
  };
  const enc = new TextEncoder();
  term.onData((d) => send(enc.encode(d)));
  term.onBinary((d) => send(Uint8Array.from(d, (c) => c.charCodeAt(0))));
  term.onResize(({ cols, rows }) => send(JSON.stringify({ cols, rows })));
  new ResizeObserver(() => fit.fit()).observe(el);
  connect();
  term.focus();
}
