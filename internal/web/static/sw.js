// The Lounge's service worker: it shows notifications (Web Push) and opens
// the conversation when one is clicked. It caches nothing: the Lounge needs
// the server anyway.
"use strict";

self.addEventListener("install", () => self.skipWaiting());
self.addEventListener("activate", (e) => e.waitUntil(self.clients.claim()));

self.addEventListener("push", (e) => {
  let d = {};
  try { d = e.data ? e.data.json() : {}; } catch { d = { body: e.data?.text() || "" }; }
  e.waitUntil((async () => {
    // Already looking at that conversation: no need.
    const wins = await self.clients.matchAll({ type: "window", includeUncontrolled: true });
    const looking = wins.some((w) => w.focused && w.visibilityState === "visible" && d.conv && decodeURIComponent(new URL(w.url).hash.slice(1)) === d.conv);
    if (looking) return;
    await self.registration.showNotification(d.title || "Lounge", {
      body: d.body || "", tag: d.tag || d.conv || "lounge", renotify: true,
      icon: "/static/icon-192.png", badge: "/static/badge-96.png",
      data: { url: d.url || "/" },
    });
  })());
});

self.addEventListener("notificationclick", (e) => {
  e.notification.close();
  const url = new URL(e.notification.data?.url || "/", self.location.origin).href;
  e.waitUntil((async () => {
    const wins = await self.clients.matchAll({ type: "window", includeUncontrolled: true });
    for (const w of wins) {
      if (new URL(w.url).origin !== self.location.origin) continue;
      await w.focus();
      w.postMessage({ type: "open", url });
      return;
    }
    await self.clients.openWindow(url);
  })());
});

// The browser renewed the subscription: tell the server the new one.
self.addEventListener("pushsubscriptionchange", (e) => {
  e.waitUntil((async () => {
    const sub = e.newSubscription || await self.registration.pushManager.subscribe(e.oldSubscription.options);
    await fetch("/ui/rpc", {
      method: "POST", credentials: "same-origin",
      headers: { "Content-Type": "application/json", "X-Lounge": "1" },
      body: JSON.stringify({ jsonrpc: "2.0", id: 1, method: "pushSubscribe", params: { subscription: sub.toJSON(), agent: navigator.userAgent } }),
    });
  })());
});
