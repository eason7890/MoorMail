// 最小 Service Worker：离线兜底 + 静态资源缓存
// 用 registration.scope 动态计算子路径（BASE_PATH）基准，避免写死根路径导致 /mail 下失效。
const CACHE = "moormail-v1";
let BASE = (self.registration && self.registration.scope) || "/";
if (!BASE.endsWith("/")) BASE += "/";
const ASSETS = [BASE, BASE + "assets/app.js", BASE + "assets/style.css", BASE + "icon-192.png", BASE + "manifest.webmanifest"];
self.addEventListener("install", (e) => { e.waitUntil(caches.open(CACHE).then((c) => c.addAll(ASSETS).catch(() => {}))); self.skipWaiting(); });
self.addEventListener("activate", (e) => { e.waitUntil(self.clients.claim()); });
self.addEventListener("fetch", (e) => {
  const req = e.request;
  if (req.method !== "GET") return;
  const url = new URL(req.url);
  if (url.origin !== self.location.origin) return;
  if (url.pathname.indexOf("/api/") >= 0) return;
  e.respondWith(fetch(req).catch(() => caches.match(req).then((r) => r || caches.match(BASE))));
});
