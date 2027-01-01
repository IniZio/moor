// The Screen tab frames the portal's viewer in the body of the picked Box while the tab shows and the Box runs. The
// frame is sandboxed with no origin, so this page answers its asks for a signed address, a fresh one each time, of the
// mode the person chose: watch, or steer once they took the screen over. Hiding the tab or closing the page hands it back.
moor.behaviour('screen-tab', (well) => {
  const asked = () => new URLSearchParams(location.search).get('box') || '';
  let picked = asked() || well.dataset.picked;
  const frames = new Map();
  let mode = 'watch';

  const bodies = () => [...well.querySelectorAll('[data-screen-body]')];
  const bodyOf = (box) => bodies().find((b) => b.dataset.screenBody === box);

  function apply() {
    if (!bodyOf(picked) && picked !== asked()) picked = well.dataset.picked;
    const body = bodyOf(picked);
    const shown = !!(body && body.dataset.runs === 'true' && well.checkVisibility());
    frames.forEach((f, box) => {
      if (box !== picked || !shown || !well.contains(f)) {
        f.remove();
        frames.delete(box);
        mode = 'watch';
      }
    });
    bodies().forEach((b) => { b.hidden = b.dataset.screenBody !== picked; });
    well.querySelectorAll('nav[aria-label=Boxes] a[data-box]').forEach((a) => {
      if (a.dataset.box === picked) {
        a.setAttribute('aria-current', 'page');
        a.setAttribute('aria-selected', 'true');
      } else {
        a.removeAttribute('aria-current');
        a.removeAttribute('aria-selected');
      }
    });
    well.querySelector('#screensays').textContent = (shown && well.dataset.held) || (body ? body.dataset.why : well.dataset.why);
    const hand = well.querySelector('#screenhand');
    if (hand) hand.hidden = !shown;
    if (shown && !frames.has(picked)) open(body, picked);
  }

  function open(body, box) {
    const f = document.createElement('iframe');
    f.className = 'mo-screen-frame';
    f.setAttribute('sandbox', 'allow-scripts');
    f.title = 'Screen of Box ' + box;
    f.src = '/static/screen.html';
    body.querySelector('.mo-screen-host').replaceChildren(f);
    frames.set(box, f);
  }

  async function addressOf(box) {
    try {
      const r = await fetch(well.dataset.address + '?' + new URLSearchParams({ box, mode }), { method: 'POST', headers: { Accept: 'application/json' } });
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

  const asks = async (e) => {
    const entry = [...frames].find(([, f]) => f.contentWindow === e.source);
    if (!entry || !e.data) return;
    if (e.data.screen === 'dropped') mode = 'watch';
    if (e.data.screen === 'address') e.source.postMessage(await addressOf(entry[0]), '*');
  };

  // The portal answers by the rows, so a stale button neither takes again what the person holds nor hands back nothing.
  let passing = '';
  async function pass(next) {
    if (passing === next || (next === mode && frames.has(picked))) return;
    passing = next;
    try {
      const saw = next === 'steer' ? 'take' : 'back';
      const r = await fetch(well.dataset.hand + '?' + new URLSearchParams({ saw }), { method: 'POST', headers: { Accept: 'application/json' } }).catch(() => null);
      if (!r || !r.ok || (await r.json()).act) reopen(next);
    } finally {
      passing = '';
    }
  }

  function reopen(next) {
    mode = next;
    const f = frames.get(picked);
    if (f) {
      f.remove();
      frames.delete(picked);
    }
    apply();
  }

  well.addEventListener('click', (e) => {
    if (!(e.target instanceof Element)) return;
    const hand = e.target.closest('#screenhand');
    if (hand) {
      pass(hand.dataset.mode === 'steer' ? 'steer' : 'watch');
      return;
    }
    const a = e.target.closest('nav[aria-label=Boxes] a[data-box]');
    if (!a || e.button !== 0 || e.metaKey || e.ctrlKey || e.shiftKey || e.altKey) return;
    e.preventDefault();
    picked = a.dataset.box;
    history.replaceState(history.state, '', a.href);
    apply();
  });
  const back = () => {
    if (asked()) picked = asked();
    apply();
  };
  // The tab switch and the page's redraws happen on an element around this one, so they reach it at the document.
  addEventListener('message', asks);
  addEventListener('popstate', back);
  document.addEventListener('moor:tab', apply);
  document.addEventListener('htmx:afterSwap', apply);
  apply();
  return () => {
    frames.forEach((f) => f.remove());
    frames.clear();
    removeEventListener('message', asks);
    removeEventListener('popstate', back);
    document.removeEventListener('moor:tab', apply);
    document.removeEventListener('htmx:afterSwap', apply);
  };
});
