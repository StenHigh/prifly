'use strict';
self.addEventListener('install', event => event.waitUntil(self.skipWaiting()));
self.addEventListener('activate', event => event.waitUntil(self.clients.claim()));

function runLocation(path) {
 let target;
 try {target=new URL(path || '/',self.location.origin);} catch {return '/';}
 if (target.origin !== self.location.origin || target.pathname !== '/' || target.search) return '/';
 const route = new URLSearchParams(target.hash.slice(1));
 if (!route.get('source') || !route.get('run')) return '/';
 return '/' + target.hash;
}
self.addEventListener('push', event => {
 let message = {};
 try { message = event.data?.json() || {}; } catch {}
 const path = runLocation(message.path);
 event.waitUntil(self.registration.showNotification(message.title || 'Pri-Fly', {
  body: message.body || 'Открыть монитор', icon:'/monitor-icon-192.png',badge:'/monitor-icon-192.png',
  tag: message.tag || undefined, silent:message.silent === true, data:{path}
 }));
});
self.addEventListener('notificationclick', event => {
 event.notification.close();
 const target = new URL(runLocation(event.notification.data?.path), self.location.origin).href;
 event.waitUntil((async () => {
  const windows = await self.clients.matchAll({type:'window',includeUncontrolled:true});
  const active = windows.find(client => new URL(client.url).origin===self.location.origin && new URL(client.url).pathname==='/');
  if (active) {
   try {const opened=await active.navigate(target); if(opened){await opened.focus(); return;}} catch {}
  }
  await self.clients.openWindow(target);
 })());
});
self.addEventListener('fetch',event=>{
 if(event.request.mode!=='navigate'||new URL(event.request.url).pathname!=='/')return;
 event.respondWith(fetch(event.request).catch(()=>new Response('<!doctype html><html lang="ru"><meta charset="utf-8"><meta name="viewport" content="width=device-width"><title>Pri-Fly</title><h1>Нет подключения к монитору</h1><p>Когда сеть появится, обновите страницу, чтобы открыть задачу.</p></html>',{headers:{'Content-Type':'text/html; charset=utf-8','Cache-Control':'no-store'}})));
});
