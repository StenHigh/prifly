'use strict';
const assert=require('node:assert/strict');
const path=require('node:path');

// The first journey uses persisted CLI Runs. The second supplies a large
// family to the same page to exercise narrow lanes and hidden search results.
module.exports=async function verifyFamily(browser,base,cli,target){
 const context=await browser.newContext({viewport:{width:390,height:844},isMobile:true,hasTouch:true,colorScheme:'dark',locale:'ru-RU',serviceWorkers:'block'});
 const page=await context.newPage(),errors=[];
 page.on('pageerror',err=>errors.push(err.message));
 const lines=page.locator('#family-rows > li');
 const count=async n=>page.waitForFunction(n=>document.querySelectorAll('#family-rows > li').length===n,n);
 try{
  await page.goto(base+'/?'+new URLSearchParams({q:cli.next}));
  const root=page.locator('.family-root-link').first();
  await root.waitFor();assert.equal(await page.locator('[name=view]').inputValue(),'timeline');
  assert.equal(new URL(await root.getAttribute('href'),base).hash.includes(encodeURIComponent(cli.partial)),true);
  await root.tap();
  const hits=page.locator('#family-hits a');
  await hits.first().waitFor();assert.equal(await hits.count(),1);
  await hits.first().tap();await count(3);
  assert.deepEqual(await lines.evaluateAll(els=>els.map(el=>el.dataset.id)),[cli.partial,cli.cancelled,cli.next]);
  await lines.last().locator('.family-row-link').tap();
  await page.locator('#detail-title').waitFor();await page.locator('#back-to-runs').tap();
  await count(3);await page.waitForFunction(()=>document.activeElement.dataset.focus?.startsWith('run:'));
  await page.locator('#family-back').tap();await page.locator('#family-find').waitFor();
  await page.locator('#family-all').tap();await count(4);
  await page.screenshot({path:path.join(target,'family-real-390.png')});
  await page.locator('#family-back').tap();
  assert.equal(await page.locator('[name=q]').inputValue(),cli.next);
  await root.waitFor();

  const data=[],rootID='run:root',child=i=>'run:b'+String(i).padStart(3,'0'),grand=i=>'run:c'+String(i).padStart(3,'0');
  function add(id,parent,minute,subject,status='completed',outcome='partial'){
   const time=new Date(Date.UTC(2026,10,30,9,minute)).toISOString();
   data.push({run_id:id,fork_source_run_id:parent,fork_reason:parent?'project continuation':'',subject,status,outcome,created:time,last_observed:time,matched:true});
  }
  add(rootID,'',0,'Доставка уведомлений на телефон');
  for(let i=0;i<32;i++){
   const names=['Доставка Web Push','Тихие часы','Настройки владельца','Повторная доставка'];
   add(child(i),rootID,i+1,names[i] || 'Доставка в проект '+(i+1));
   add(grand(i),child(i),34+i,'Проверка доставки '+(i+1));
  }
  add('run:d001',grand(0),70,'Восстановление');add('run:e001','run:d001',71,'Возобновление');
  add('run:d002',grand(1),72,'Повторная доставка');add('run:d003',grand(2),73,'Проверка устройства');
  const source='wide-local',params=new URLSearchParams({source,family:rootID});
  let failRead=false;
  await page.route(url=>url.pathname==='/api/runs' && url.searchParams.get('family')===rootID,route=>
   route.fulfill(failRead?{status:503,body:'unavailable'}:{json:{runs:data}}));
  await page.goto(base+'/#'+params);await count(5);
  await lines.nth(1).locator('[data-toggle]').tap();await count(6);
  await page.locator('[data-more-branches]').tap();await count(10);
  await page.locator('#family-find').tap();
  assert.ok((await page.locator('#family-find-more').boundingBox()).height>=44);
  await page.locator('#family-query').fill('#e001');
  await hits.first().tap();await count(5);
  assert.equal(await lines.last().getAttribute('data-id'),'run:e001');
  assert.equal(await page.locator('#family-rails path').count(),4);
  await page.reload();await count(5);
  await page.locator('#family-back').tap();
  await page.locator('#family-all').tap();await count(69);
  for(const width of [320,390,768,1280]){
   await page.setViewportSize({width,height:844});
   await page.waitForFunction(()=>!document.getElementById('family-hint').hidden);
   assert.ok(await page.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
   const button=await lines.nth(1).locator('.family-origin').boundingBox();
   assert.ok(button.width>=44 && button.height>=44);
  }
  await page.setViewportSize({width:320,height:740});
  // ResizeObserver and the following paint can change which family is folded.
  await page.waitForFunction(()=>innerWidth===320 && !document.querySelector('#family-rails [data-lane="3"]') &&
   document.querySelector('#family-rails [data-lane="2"]'));
  const id=await page.locator('.family-line[data-lane="-1"]').first().getAttribute('data-id');
  const origin=page.locator('.family-line[data-id="'+id+'"] .family-origin');
  await origin.scrollIntoViewIfNeeded();
  const before=await origin.boundingBox();await origin.tap();
  await page.locator('.family-destination').waitFor();
  assert.equal(await lines.last().getAttribute('data-id'),id);
  await page.goBack();await count(69);
  await page.waitForFunction(id=>document.activeElement.dataset.focus==='path:'+id,id);
  assert.ok(Math.abs((await origin.boundingBox()).y-before.y)<4);
  await page.setViewportSize({width:390,height:844});
  await page.locator('#family-all').tap();await count(1);
  await lines.first().locator('[data-toggle]').tap();await count(5);
  for(let i=0;i<4;i++)await page.locator('[data-toggle="'+child(i)+'"]').tap();
  await page.locator('[data-toggle="'+grand(0)+'"]').tap();
  await page.evaluate(()=>window.scrollTo(0,0));
  await page.screenshot({path:path.join(target,'family-wide-390.png')});
  await page.reload();await count(10);
  failRead=true;await page.locator('#family-retry').waitFor();
  assert.ok((await page.locator('#family-retry').boundingBox()).height>=44);
  assert.match(await page.locator('#family-error').innerText(),/последняя прочитанная история/);
  await count(10);failRead=false;await page.locator('#family-retry').tap();
  await page.locator('#family-retry').waitFor({state:'hidden'});
  assert.deepEqual(errors,[]);
 }finally{await context.close();}
};
