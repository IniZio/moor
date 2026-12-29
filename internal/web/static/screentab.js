// The Screen tab frames the portal's viewer in the body of the picked Box while the tab shows and the Box runs. The
// frame is sandboxed with no origin, so this page answers its asks for a signed address, a fresh one each time.
(() => {
  const well = () => document.getElementById('screenwell');
  const asked = () => new URLSearchParams(location.search).get('box') || '';
  let picked = asked() || (well() || { dataset: {} }).dataset.picked || '';
  const frames = new Map();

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
    document.getElementById('screensays').textContent = body ? body.dataset.why : w.dataset.why;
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
      const r = await fetch('/api/tasks/' + well().dataset.task + '/box-screen/address?' + new URLSearchParams({ box }), { method: 'POST', headers: { Accept: 'application/json' } });
      if (r.ok) return { address: (await r.json()).address };
      return { ended: r.status === 403 ? (await r.text()).trim() : 'the screen cannot be reached' };
    } catch {
      return {};
    }
  }

  addEventListener('message', async (e) => {
    const entry = [...frames].find(([, f]) => f.contentWindow === e.source);
    if (!entry || !e.data || e.data.screen !== 'address') return;
    e.source.postMessage(await addressOf(entry[0]), '*');
  });

  document.addEventListener('click', (e) => {
    if (!(e.target instanceof Element)) return;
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
