// The Screen tab frames the portal's viewer in the body of the picked Box while the tab shows and the Box runs. The
// frame is sandboxed with no origin, so this page answers its asks for a signed address, a fresh one each time, of the
// mode the person chose: watch, or steer once they took the screen over. Hiding the tab or closing the page hands it back.
(() => {
  const well = () => document.getElementById('screenwell');
  const asked = () => new URLSearchParams(location.search).get('box') || '';
  let picked = asked() || (well() || { dataset: {} }).dataset.picked || '';
  const frames = new Map();
  let mode = 'watch';

  const bodies = () => [...document.querySelectorAll('[data-screen-body]')];
  const bodyOf = (box) => bodies().find((b) => b.dataset.screenBody === box);

  function apply() {
    const w = well();
    if (w && !bodyOf(picked) && picked !== asked()) picked = w.dataset.picked;
    const body = bodyOf(picked);
    const shown = !!(w && body && body.dataset.runs === 'true' && w.checkVisibility());
    frames.forEach((f, box) => {
      if (box !== picked || !shown || !document.body.contains(f)) {
        f.remove();
        frames.delete(box);
        mode = 'watch';
      }
    });
    if (!w) return;
    bodies().forEach((b) => { b.hidden = b.dataset.screenBody !== picked; });
    w.querySelectorAll('nav[aria-label=Boxes] a[data-box]').forEach((a) => {
      if (a.dataset.box === picked) {
        a.setAttribute('aria-current', 'page');
        a.setAttribute('aria-selected', 'true');
      } else {
        a.removeAttribute('aria-current');
        a.removeAttribute('aria-selected');
      }
    });
    document.getElementById('screensays').textContent = (shown && w.dataset.held) || (body ? body.dataset.why : w.dataset.why);
    const hand = document.getElementById('screenhand');
    if (hand) hand.hidden = !shown;
    if (shown && !frames.has(picked)) open(body, picked);
  }

  // The frame lies beside the host, not in it: each redraw lifts hx-preserve nodes out of the page and back, and where a
  // browser lacks moveBefore, as Safari does, a frame lifted so reloads its viewer, which is a reconnect and a blank screen.
  function open(body, box) {
    const f = document.createElement('iframe');
    f.className = 'mo-screen-frame';
    f.setAttribute('sandbox', 'allow-scripts');
    f.dataset.mounted = '';
    f.title = 'Screen of Box ' + box;
    f.src = '/static/screen.html';
    body.querySelector('.mo-screen-host').after(f);
    frames.set(box, f);
  }

  async function addressOf(box) {
    try {
      const r = await fetch('/api/tasks/' + well().dataset.task + '/box-screen/address?' + new URLSearchParams({ box, mode }), { method: 'POST', headers: { Accept: 'application/json' } });
      if (r.ok) {
        const { address, steer } = await r.json();
        return { address, steer: !!steer };
      }
      if (mode === 'steer') {
        mode = 'watch';
        return addressOf(box);
      }
      return { ended: r.status === 403 ? (await r.text()).trim() : 'the screen cannot be reached' };
    } catch {
      return {};
    }
  }

  addEventListener('message', async (e) => {
    const entry = [...frames].find(([, f]) => f.contentWindow === e.source);
    if (!entry || !e.data) return;
    if (e.data.screen === 'dropped') mode = 'watch';
    if (e.data.screen === 'address') e.source.postMessage(await addressOf(entry[0]), '*');
  });

  function reopen(next) {
    mode = next;
    const f = frames.get(picked);
    if (f) {
      f.remove();
      frames.delete(picked);
    }
    apply();
  }

  document.addEventListener('click', (e) => {
    if (!(e.target instanceof Element)) return;
    const hand = e.target.closest('#screenhand');
    if (hand) {
      reopen(hand.dataset.mode === 'steer' ? 'steer' : 'watch');
      return;
    }
    const a = e.target.closest('#screenwell nav[aria-label=Boxes] a[data-box]');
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
  document.addEventListener('moor:tab', apply);
  document.addEventListener('htmx:afterSwap', apply);
  apply();
})();
