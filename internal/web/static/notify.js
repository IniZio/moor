(() => {
	const box = document.getElementById('push'), note = document.getElementById('pushnote');
	if (!box) return;
	if (!('serviceWorker' in navigator && 'PushManager' in window && 'Notification' in window)) {
		note.textContent = 'This browser cannot show notifications.';
		return;
	}
	const bytes = (s) => Uint8Array.from(atob(s.replace(/-/g, '+').replace(/_/g, '/')), (c) => c.charCodeAt(0));
	const tell = (method, sub) => fetch('/api/push/subscription', { method, headers: { 'Content-Type': 'application/json' }, body: JSON.stringify(sub) });
	const register = () => navigator.serviceWorker.register('/static/sw.js', { scope: '/' });
	async function on() {
		if ((await Notification.requestPermission()) !== 'granted') throw new Error('The browser did not allow notifications.');
		const reg = await register();
		await navigator.serviceWorker.ready;
		const { key } = await (await fetch('/api/push/key')).json();
		const sub = await reg.pushManager.subscribe({ userVisibleOnly: true, applicationServerKey: bytes(key) });
		if (!(await tell('POST', sub.toJSON())).ok) throw new Error('The portal did not keep the subscription.');
	}
	async function off() {
		const sub = await (await register()).pushManager.getSubscription();
		if (sub) {
			if (!(await tell('DELETE', sub.toJSON())).ok) throw new Error('The portal did not remove the subscription.');
			await sub.unsubscribe();
		}
	}
	register().then((reg) => reg.pushManager.getSubscription()).then((sub) => {
		box.checked = !!sub && Notification.permission === 'granted';
		box.disabled = false;
	});
	box.addEventListener('change', async () => {
		box.disabled = true;
		note.textContent = '';
		try {
			await (box.checked ? on() : off());
		} catch (e) {
			box.checked = !box.checked;
			note.textContent = e.message;
		}
		box.disabled = false;
	});
})();
