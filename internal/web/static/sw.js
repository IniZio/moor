self.addEventListener('push', (e) => {
	const m = e.data ? e.data.json() : {};
	e.waitUntil(self.registration.showNotification(m.title || 'moor', { body: m.body || '', data: { url: m.url || '/tasks' }, tag: m.url }));
});
self.addEventListener('notificationclick', (e) => {
	e.notification.close();
	e.waitUntil(clients.openWindow(e.notification.data.url));
});
