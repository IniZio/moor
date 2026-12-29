// The Screen tab's viewer, framed in a sandbox with no origin and no session. Each time it connects it asks the task page
// for a fresh signed address of the Box's screen, and shows the portal's sentence when the screen does not open.
import RFB from '@novnc/novnc';

const screen = document.getElementById('screen');
const says = document.getElementById('says');
Object.assign(document.documentElement.style, { height: '100%', background: '#171411' });
Object.assign(document.body.style, { margin: '0', height: '100%', overflow: 'hidden', font: '12px/19px ui-monospace, monospace', color: '#efeae2' });
Object.assign(screen.style, { position: 'absolute', inset: '0' });
Object.assign(says.style, { position: 'absolute', left: '14px', top: '12px', margin: '0' });

const sentence = (text) => String(text).replace(/[.\s]+$/, '') + '.';
let rfb = null;
let wait = 1000;

const say = (text) => {
  says.textContent = text;
  says.hidden = !text;
};

function ask() {
  parent.postMessage({ screen: 'address' }, '*');
}

function again() {
  say('Reconnecting…');
  setTimeout(ask, wait);
  wait = Math.min(wait * 2, 10000);
}

addEventListener('message', (e) => {
  if (e.source !== parent || rfb) return;
  const { address, ended } = e.data || {};
  if (address) connect(String(address));
  else if (ended) say(sentence('Not connected: ' + ended));
  else again();
});

function connect(path) {
  const ws = new WebSocket((location.protocol === 'https:' ? 'wss://' : 'ws://') + location.host + path);
  ws.binaryType = 'arraybuffer';
  let notice = null;
  ws.onmessage = (e) => {
    if (e.data instanceof ArrayBuffer) return;
    const m = JSON.parse(e.data);
    if (m.ready) watch(ws);
    else notice = m;
  };
  ws.onclose = () => {
    if (notice && notice.ended) {
      say(sentence('Not connected: ' + notice.ended));
      if (notice.notYet) setTimeout(ask, 5000);
      return;
    }
    again();
  };
}

function watch(ws) {
  ws.onmessage = ws.onclose = null;
  rfb = new RFB(screen, ws, { shared: true });
  rfb.viewOnly = true;
  rfb.scaleViewport = true;
  rfb.background = '#171411';
  rfb.addEventListener('connect', () => {
    wait = 1000;
    say('');
  });
  rfb.addEventListener('disconnect', () => {
    rfb = null;
    screen.replaceChildren();
    again();
  });
}

ask();
