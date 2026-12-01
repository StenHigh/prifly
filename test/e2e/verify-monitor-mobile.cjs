'use strict';
const assert = require('node:assert/strict');
const path = require('node:path');

async function swipe(touch, start, end) {
 const send = (type, points) => touch.send('Input.dispatchTouchEvent',{type,touchPoints:points});
 await send('touchStart',[start]);
 for (let i=1; i<=6; i++) {
  await send('touchMove',[{x:start.x+(end.x-start.x)*i/6,y:start.y+(end.y-start.y)*i/6}]);
 }
 await send('touchEnd',[]);
}

async function verifySearch(page, base, row, target) {
 await page.setViewportSize({width:320,height:640});
 await page.goto(base);
 const search=page.getByRole('searchbox',{name:'Поиск прогонов'});
 const filters=page.getByRole('button',{name:/Фильтры и вид/});
 const fields=page.locator('#catalogue-filter-fields');
 assert.match(await search.getAttribute('placeholder'),/^Поиск/);
 const [field,button]=await Promise.all([search.boundingBox(),filters.boundingBox()]);
 assert.ok(field.y===button.y && field.x+field.width<button.x && button.width>=44 && button.height>=44);
 assert.equal(await fields.isHidden(),true);
 await search.fill(row.run_id);
 await page.waitForFunction(id=>new URL(location.href).searchParams.get('q')===id,row.run_id);
 await filters.tap();
 const expanded=await fields.boundingBox();
 assert.ok(expanded.y>=field.y+field.height && expanded.x+expanded.width<=320);
 await fields.locator('[name=view]').selectOption('flat');
 await page.waitForFunction(()=>document.getElementById('filter-count').textContent==='1');
 await fields.locator('[name=sort]').selectOption('created');
 await page.waitForFunction(()=>document.getElementById('filter-count').textContent==='2');
 await filters.press('Space');
 assert.equal(await fields.isHidden(),true);
 assert.equal(await search.inputValue(),row.run_id);
 await filters.press('Enter');
 assert.equal(await fields.locator('[name=sort]').inputValue(),'created');
 await fields.locator('[name=view]').selectOption('timeline');
 await page.waitForFunction(()=>document.getElementById('filter-count').textContent==='');
 await page.goto(base+'/?from=2026-11-30&to=2026-11-01');
 await page.locator('#date-range-error').waitFor();
 assert.equal(await filters.getAttribute('aria-expanded'),'true');
 await page.setViewportSize({width:390,height:844});
 await page.goto(base);
 await page.locator('#family-roots .family-root-link').first().waitFor();
 const menu=page.getByRole('button',{name:'Меню',exact:true});
 await menu.tap();
 await page.locator('#theme').selectOption('dark');
 await menu.tap();
 await page.locator('.filter-bar').screenshot({path:path.join(target,'search-bar.png'),scale:'css'});
 await page.screenshot({path:path.join(target,'catalogue-390.png'),scale:'css'});
 await filters.tap();
 await page.locator('#filters').screenshot({path:path.join(target,'search-filters.png'),scale:'css'});
}

module.exports = async function verifyMobileLayout(page, base, row, target) {
 const params = new URLSearchParams({source:row.source, id:row.run_id});
 const {cuts} = await (await page.request.get(base+'/api/history?'+params)).json();
 assert.ok(cuts.length > 1);
 const route = new URLSearchParams({source:row.source, run:row.run_id, cut:cuts.at(-1)});
 await page.goto(base+'/#'+route);
 const menu = page.getByRole('button', {name:'Меню', exact:true});
 const more = page.getByRole('button', {name:'Ещё действия Run'});
 const history = page.locator('.history-toggle');
 const playback = page.locator('#history-playback');
 await history.waitFor();
 await page.waitForFunction(() => document.querySelector('.history-position')?.textContent.includes('/'));
 for (const [width,height] of [[320,640],[390,844],[430,932],[768,1024],[844,390],[932,430]]) {
  await page.setViewportSize({width,height});
  assert.equal(await page.locator('#monitor-menu').isHidden(), true);
  assert.equal(await playback.isHidden(), true);
  const layout = await page.evaluate(() => {
   const rect = selector => document.querySelector(selector).getBoundingClientRect();
   const back = rect('#back-to-runs'), chat = rect('#run-chat'), more = rect('[aria-controls="run-tools"]');
   return {header:rect('header').height, sameRow:back.top===chat.top && chat.top===more.top,
    separate:back.right<=chat.left && chat.right<=more.left,
    target:Math.min(back.height,chat.height,more.height), tabs:rect('.tabs').height,
    overlapsTitle:rect('.run-chat-bar').bottom>rect('#detail-title').top, pageWidth:document.documentElement.scrollWidth};
  });
  assert.ok(layout.header<=64 && layout.sameRow && layout.separate && layout.target>=44,JSON.stringify({width,layout}));
  assert.ok(layout.tabs<=56 && !layout.overlapsTitle && layout.pageWidth<=width,JSON.stringify({width,layout}));
 }

 await page.setViewportSize({width:390,height:844});
 await menu.tap();
 await page.locator('#theme').selectOption('light');
 assert.equal(await page.locator('html').getAttribute('data-theme'),'light');
 await page.locator('#personal-settings').tap();
 await page.locator('#personal-dialog button[value=close]').tap();
 await page.keyboard.press('Escape');
 assert.equal(await menu.getAttribute('aria-expanded'),'false');
 assert.equal(await menu.evaluate(el => document.activeElement===el),true);

 await more.tap();
 await page.locator('#switch-runs').tap();
 assert.equal(await page.locator('#neighbor-query').evaluate(el => document.activeElement===el),true);
 await more.tap();
 await page.locator('#switch-runs').tap();
 assert.equal(await page.locator('#neighbor-runs').isHidden(),true);

 await history.tap();
 await playback.locator('[data-h=prev]').tap();
 await page.waitForFunction(cut => new URLSearchParams(location.hash.slice(1)).get('cut')===String(cut),cuts.at(-2));
 assert.equal(await history.getAttribute('aria-expanded'),'true');
 const slider = playback.locator('input');
 await slider.scrollIntoViewIfNeeded();
 const bounds = await slider.boundingBox(), y=bounds.y+bounds.height/2;
 const thumb = await slider.evaluate(el => (el.valueAsNumber-Number(el.min))/(Number(el.max)-Number(el.min)));
 const touch = await page.context().newCDPSession(page);
 try {
  const beforeDrag = page.url();
  await swipe(touch,{x:bounds.x+8+thumb*(bounds.width-16),y},{x:bounds.x+bounds.width/3,y});
  await page.waitForFunction(previous => location.href!==previous,beforeDrag);
  const beforeScroll = await page.evaluate(() => scrollY);
  await swipe(touch,{x:bounds.x+bounds.width/3,y},{x:bounds.x+bounds.width/3,y:y-90});
  await page.waitForFunction(previous => scrollY>previous+15,beforeScroll);
 } finally { await touch.detach(); }
 await history.tap();
 await page.locator('[data-h=live]').tap();
 await page.waitForFunction(() => !new URLSearchParams(location.hash.slice(1)).has('cut'));

 route.delete('cut');
 route.set('tab','journal');
 await page.goto(base+'/#'+route);
 const active = page.locator('.tabs [data-tab=journal][aria-pressed=true]');
 await active.waitFor();
 const tab = await active.boundingBox(), tabs = await page.locator('.tabs').boundingBox();
 assert.ok(tab.x>=tabs.x-1 && tab.x+tab.width<=tabs.x+tabs.width+1,'direct link must reveal the active tab');
 await page.evaluate(() => window.scrollBy(0,innerHeight));
 const chat = await page.locator('#run-chat').boundingBox();
 assert.ok(chat.y>=0 && chat.y+chat.height<=844,'chat remains reachable while reading');

 await page.goto(base+'/epics');
 assert.equal(await page.locator('#monitor-menu').isHidden(),true);
 await menu.tap();
 await page.getByRole('link',{name:'Наблюдение'}).tap();
 await page.locator('#observations-title').waitFor();
 await verifySearch(page,base,row,target);
};
