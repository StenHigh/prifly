'use strict';
// Run before the stylesheet so a saved theme also applies to the first paint.
(() => {
 const key = 'prifly.monitor.theme';
 const system = window.matchMedia('(prefers-color-scheme: dark)');
 let preference = 'system';
 try {
  const saved = localStorage.getItem(key);
  if(['light', 'dark', 'system'].includes(saved)) preference = saved;
 } catch { /* A blocked browser store must not prevent theme selection. */ }
 const apply = () => {
  document.documentElement.dataset.theme = preference === 'system' ? (system.matches ? 'dark' : 'light') : preference;
 };
 apply();
 system.addEventListener('change', apply);
 document.addEventListener('DOMContentLoaded', () => {
  // Full and the epic reader share this header. Panels expand in the page flow.
  for (const toggle of document.querySelectorAll('.compact-toggle')) {
   const panel = document.getElementById(toggle.getAttribute('aria-controls'));
   const close = () => {
    if (toggle.getAttribute('aria-expanded') !== 'true') return;
    if (panel.contains(document.activeElement)) toggle.focus({preventScroll:true});
    toggle.setAttribute('aria-expanded', 'false');
   };
   toggle.addEventListener('click', () => {
    toggle.setAttribute('aria-expanded', String(toggle.getAttribute('aria-expanded') !== 'true'));
   });
   toggle.parentElement.addEventListener('keydown', event => {
    if (event.key === 'Escape') close();
   });
   panel.addEventListener('click', event => { if (event.target.closest('a[href]')) close(); });
   document.addEventListener('click', event => {
    if (!toggle.contains(event.target) && !panel.contains(event.target) && !event.target.closest('dialog')) close();
   });
   window.addEventListener('hashchange', close);
  }
  const select = document.getElementById('theme');
  select.value = preference;
  select.addEventListener('change', () => {
   preference = select.value;
   apply();
   try { localStorage.setItem(key, preference); } catch { /* Keep the session choice. */ }
  });
 });
})();
