// iamhero service worker (HERO-235). Its only job is Web Push: show the
// notification and open the task when it is clicked. It has no fetch handler
// and caches nothing, so it can never serve a stale page.

// safePath returns url when it is a same-origin path ("/t/HERO-1"), else "/".
// The payload comes from our own server, but a notification click navigates
// the browser, so anything that is not a plain absolute path is refused:
// "//evil.example", "/\evil.example", "https://...", "javascript:...".
function safePath(url) {
  if (typeof url !== 'string' || url.length > 300) return '/';
  if (url[0] !== '/' || url[1] === '/' || url[1] === '\\') return '/';
  if (/[\u0000-\u001f\\]/.test(url)) return '/';
  return url;
}

self.addEventListener('install', () => self.skipWaiting());
self.addEventListener('activate', (e) => e.waitUntil(self.clients.claim()));

self.addEventListener('push', (e) => {
  let d = {};
  try { d = e.data ? e.data.json() : {}; } catch (_) { d = {}; }
  const title = typeof d.title === 'string' && d.title ? d.title.slice(0, 120) : 'iamhero';
  const body = typeof d.body === 'string' ? d.body.slice(0, 200) : '';
  const tag = typeof d.tag === 'string' ? d.tag.slice(0, 80) : 'iamhero';
  e.waitUntil(self.registration.showNotification(title, {
    body,
    tag,
    // renotify: a run that waits again replaces its older notification and alerts again.
    renotify: true,
    icon: '/web-app-manifest-192x192.png',
    badge: '/favicon-96x96.png',
    data: { url: safePath(d.url) },
  }));
});

self.addEventListener('notificationclick', (e) => {
  e.notification.close();
  const url = safePath(e.notification.data && e.notification.data.url);
  e.waitUntil(self.clients.matchAll({ type: 'window', includeUncontrolled: true }).then((cs) => {
    for (const c of cs) {
      if (new URL(c.url).origin === self.location.origin && 'focus' in c) {
        return c.focus().then((w) => (w && 'navigate' in w ? w.navigate(url) : w));
      }
    }
    return self.clients.openWindow(url);
  }));
});
