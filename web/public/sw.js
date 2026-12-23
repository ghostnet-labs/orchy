// Shows orchy's notifications on another device, and opens the room a tapped one is
// about. It keeps no copy of the page: what is on screen is always orchyd's.
// A new version takes over at once: there is nothing here an open page relies on.
self.addEventListener("install", () => self.skipWaiting());
self.addEventListener("activate", (e) => e.waitUntil(self.clients.claim()));
self.addEventListener("push", (e) => {
  const x = e.data?.json() ?? {};
  e.waitUntil((async () => {
    await self.navigator.setAppBadge?.(x.waiting ?? 0).catch(() => {});
    // One per room at a time, and each new one alerts again.
    await self.registration.showNotification(x.title ?? "orchy", { body: x.body, tag: x.room ?? "", renotify: !!x.room, icon: "/icon-192.png", data: { room: x.room } });
    for (const c of await self.clients.matchAll({ type: "window", includeUncontrolled: true })) c.postMessage("notified");
  })());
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
