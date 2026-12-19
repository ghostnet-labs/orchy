// Shows orchy's notifications on the phone, and opens the room a tapped one is
// about. It keeps no copy of the page: what is on screen is always orchyd's.
self.addEventListener("push", (e) => {
  const x = e.data?.json() ?? {};
  e.waitUntil(self.registration.showNotification(x.title ?? "orchy", { body: x.body, tag: x.room, icon: "/icon-192.png", data: { room: x.room } }));
});
self.addEventListener("notificationclick", (e) => {
  e.notification.close();
  const url = e.notification.data?.room ? `/?room=${encodeURIComponent(e.notification.data.room)}` : "/";
  e.waitUntil((async () => {
    const open = (await self.clients.matchAll({ type: "window", includeUncontrolled: true }))[0];
    if (!open) return self.clients.openWindow(url);
    await open.focus();
    return open.navigate(url);
  })());
});
