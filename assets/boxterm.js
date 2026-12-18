import { Terminal } from '@xterm/xterm';
import { FitAddon } from '@xterm/addon-fit';

const el = document.getElementById('boxterm');
if (el) start(el);

function start(el) {
  el.textContent = '';
  const term = new Terminal({
    scrollback: 10000, fontFamily: 'JBMono, monospace', fontSize: 12, cursorBlink: true,
    theme: { background: '#171411', foreground: '#efeae2' },
  });
  const fit = new FitAddon();
  term.loadAddon(fit);
  term.open(el);
  fit.fit();
  let status = '';
  const show = (text) => {
    status = text;
    const k = document.getElementById('boxkeys');
    if (k) k.textContent = text;
  };
  document.addEventListener('htmx:afterSwap', () => show(status));
  const q = new URLSearchParams({ cols: term.cols, rows: term.rows });
  const ws = new WebSocket((location.protocol === 'https:' ? 'wss://' : 'ws://') + location.host + '/api/tasks/' + el.dataset.task + '/box-shell?' + q);
  ws.binaryType = 'arraybuffer';
  let ended = 'the connection closed';
  ws.onopen = () => show('Connected. Leaving this tab ends the shell.');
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
