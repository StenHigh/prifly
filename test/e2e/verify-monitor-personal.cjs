'use strict';
const assert = require('node:assert/strict');

async function abortHeldRoute(route){
 try{await route.abort();}
 catch(error){if(!error.message.includes('Route is already handled'))throw error;}
}

async function clickPanelAction(page, panel, id) {
 const toggle=page.locator('.compact-toggle[aria-controls="'+panel+'"]');
 if(await toggle.isVisible() && await toggle.getAttribute('aria-expanded')==='false')await toggle.click();
 await page.locator('#'+id).click();
}

async function setTechnicalViews(page) {
 await clickPanelAction(page,'monitor-menu','personal-settings');
 await page.waitForFunction(()=>document.querySelector('#personal-blocks')?.inert===false && document.querySelector('#personal-policy')?.inert===false && document.querySelector('#personal-status')?.textContent!=='Загрузка настроек…');
 for(const key of ['workflow','timeline','executors','journal','history','resources','raw','sources','storage']){
  const box=page.locator('#personal-blocks [name='+key+']');
  if(!await box.isChecked())await Promise.all([page.waitForResponse(r=>r.url().endsWith('/api/personal')&&r.request().method()==='POST'&&r.status()===200),box.check()]);
 }
 await page.locator('#personal-dialog button[value=close]').click();
}

async function verifyPersonal(browser,base,materialRun,resourceRun) {
 const phone=await browser.newContext({viewport:{width:390,height:844},permissions:['notifications']});
 const desktop=await browser.newContext();
 try {
  const page=await phone.newPage();await page.goto(base);
  const blocked=await (await phone.request.get(base+'/api/runs?view=flat&q='+encodeURIComponent(resourceRun))).json();
  const waiting=blocked.runs?.[0]||blocked.items?.[0];
  assert.equal(waiting?.run_id,resourceRun);
  const attachmentListing=url=>url.pathname==='/api/attachments';
  await page.route(attachmentListing,route=>route.fulfill({status:403}));
  const detailError=page.locator('#detail-error');
  try {
   await page.goto(base+'/#'+new URLSearchParams({source:waiting.source,run:resourceRun}));
   await page.locator('.detail-primary').getByText(/По данным о ресурсах занято:/).waitFor({timeout:7000});
   await detailError.filter({hasText:'Прогон прочитан. Недоступно: вложения.'}).waitFor({timeout:7000});
  }finally{await page.unroute(attachmentListing);}
  await detailError.waitFor({state:'hidden',timeout:7000});
  assert.equal(await page.locator('#overview-metadata').isVisible(),false);
  const api=await (await phone.request.get(base+'/api/runs?view=flat&q='+encodeURIComponent(materialRun))).json();
  const row=api.runs?.[0]||api.items?.[0];assert.ok(row?.run_id,'fixture Run for a notification');
  const params=new URLSearchParams({source:row.source,id:row.run_id});
  const history=await (await phone.request.get(base+'/api/history?'+params)).json();
  let cut;
  for(const value of history.cuts){
   const snapshot=await (await phone.request.get(base+'/api/run?'+params+'&cut='+value)).json();
   if(snapshot.run.status==='running'&&Object.values(snapshot.run.attempts||{}).some(a=>Object.keys(a.accepted?.outputs||{}).length)){cut=value;break;}
  }
  assert.ok(cut,'an accepted output before completion');
  const historyRoute=url=>url.pathname==='/api/history';
  let held=false,began,releaseHistory;
  const historyStarted=new Promise(resolve=>{began=resolve;});
  const historyRelease=new Promise(resolve=>{releaseHistory=resolve;});
  await page.route(historyRoute,async route=>{
   if(held)return route.continue();
   held=true;began();await historyRelease;await abortHeldRoute(route);
  });
  try{
   await page.goto(base+'/#'+new URLSearchParams({source:row.source,run:row.run_id,cut}));
   await historyStarted;
   await page.evaluate(()=>{Object.defineProperty(document,'hidden',{configurable:true,get:()=>true});document.dispatchEvent(new Event('visibilitychange'));});
   releaseHistory();await page.waitForTimeout(120);
   await Promise.all([page.waitForResponse(r=>new URL(r.url()).pathname==='/api/history'&&r.ok(),{timeout:7000}),page.evaluate(()=>{delete document.hidden;document.dispatchEvent(new Event('visibilitychange'));})]);
  }finally{releaseHistory();await page.unroute(historyRoute);}
  const artifact=page.locator('.personal-artifacts a').first();await artifact.waitFor();
  const artifactLink=await artifact.getAttribute('href');assert.equal(new URLSearchParams(artifactLink.slice(1)).get('cut'),String(cut));
  let selectedURL='',artifactStarted,releaseArtifact;
  const startedArtifact=new Promise(resolve=>{artifactStarted=resolve;});
  const releasedArtifact=new Promise(resolve=>{releaseArtifact=resolve;});
  const artifactRoute=url=>url.pathname==='/api/artifact';
  await page.route(artifactRoute,async route=>{
   if(selectedURL)return route.continue();
   selectedURL=route.request().url();artifactStarted();await releasedArtifact;await abortHeldRoute(route);
  });
  try{
   await artifact.click();await startedArtifact;
   await page.evaluate(()=>{Object.defineProperty(document,'hidden',{configurable:true,get:()=>true});document.dispatchEvent(new Event('visibilitychange'));});
   releaseArtifact();await page.waitForTimeout(120);
   await Promise.all([page.waitForResponse(r=>r.url()===selectedURL&&r.ok(),{timeout:7000}),page.evaluate(()=>{delete document.hidden;document.dispatchEvent(new Event('visibilitychange'));})]);
   await page.locator('#artifact-workspace .artifact-flow-preview details').first().waitFor();
  }finally{releaseArtifact();await page.unroute(artifactRoute);}
  assert.equal(new URLSearchParams(new URL(page.url()).hash.slice(1)).get('tab'),'artifacts');
  const link=new URL(base+'/');link.hash=new URLSearchParams({source:row.source,run:row.run_id,tab:'journal',event:'1',focus:'1'});
  await page.goto(base+'/#'+new URLSearchParams({source:row.source,run:row.run_id}));
  await page.locator('#detail-title').waitFor();
  await page.waitForFunction(()=>document.querySelector('[data-tab=artifacts]').getBoundingClientRect().height>0&&!document.documentElement.hasAttribute('data-show-raw'));
  assert.equal(await page.locator('[data-tab=workflow]').isVisible(),false);
  await page.goto(link.href);await page.locator('#events [data-seq="1"]').first().waitFor();
  assert.equal(await page.locator('[data-tab=journal]').isVisible(),true);
  assert.equal(await page.evaluate(()=>document.documentElement.hasAttribute('data-show-journal')),false);
  await clickPanelAction(page,'monitor-menu','personal-settings');const block=page.locator('#personal-blocks [name=timeline]');
  let releaseFirst,firstStored;
  const release=new Promise(resolve=>{releaseFirst=resolve;});
  const stored=new Promise(resolve=>{firstStored=resolve;});
  const settingsRoute=url=>url.pathname==='/api/personal';
  await page.route(settingsRoute,async route=>{
   if(route.request().method()==='POST'&&route.request().postDataJSON()?.block==='timeline'){
    const response=await route.fetch();firstStored();await release;await route.fulfill({response});
   }else await route.continue();
  });
  try{
   await block.check();await stored;
   await page.locator('#personal-blocks [name=journal]').check();
   await page.waitForTimeout(250);releaseFirst();
   await page.waitForFunction(()=>['timeline','journal'].every(k=>!document.querySelector('#personal-blocks [name='+k+']').disabled));
   const saved=await page.evaluate(()=>JSON.parse(localStorage.getItem('prifly-personal-view/1')));
   assert.ok(saved.timeline&&saved.journal,'rapid independent changes persist in the displayed view');
  }finally{releaseFirst();await page.unroute(settingsRoute);}
  const modes=page.locator('#personal-policy');await modes.locator('[name=success]').selectOption('all');
  let finishDevice,deviceStored;
  const deviceRelease=new Promise(resolve=>{finishDevice=resolve;});
  const deviceWritten=new Promise(resolve=>{deviceStored=resolve;});
  await page.route(settingsRoute,async route=>{
   if(route.request().method()==='POST'&&route.request().postDataJSON()?.action==='device'){
    const response=await route.fetch(),saved=await response.json();
    deviceStored();await deviceRelease;
    // The same device was connected in a second tab after this form opened.
    await route.fulfill({response,json:{...saved,subscribed:true}});
   }else await route.continue();
  });
  const pendingBlocks=['sources','storage'];
  try{
   await modes.locator('[type=submit]').click();await deviceWritten;
   for(const name of pendingBlocks)await page.locator('#personal-blocks [name='+name+']').check();
   await modes.locator('[name=detailed]').check();
   finishDevice();
   await page.waitForFunction(keys=>keys.every(k=>!document.querySelector('#personal-blocks [name='+k+']').disabled),pendingBlocks);
   for(const name of pendingBlocks)assert.ok(await page.locator('#personal-blocks [name='+name+']').isChecked(),'saving the device reverted '+name+' in the open dialog');
   assert.ok(await modes.locator('[name=detailed]').isChecked(),'saving the earlier policy discarded its next editable value');
   assert.ok(await modes.locator('[name=enabled]').isEnabled(),'the connected device must be controllable without reopening the dialog');
  }finally{finishDevice();await page.unroute(settingsRoute);}
  const other=await desktop.newPage();await other.goto(base);await clickPanelAction(other,'monitor-menu','personal-settings');
  await other.waitForFunction(()=>document.querySelector('#personal-blocks [name=timeline]').checked);
  assert.equal(await other.locator('#personal-policy [name=success]').inputValue(),'marked');await desktop.close();
  await page.locator('#personal-dialog button[value=close]').click();
  let reads=0;page.on('request',r=>{if(new URL(r.url()).pathname.startsWith('/api/'))reads++;});
  await page.evaluate(()=>{Object.defineProperty(document,'hidden',{configurable:true,get:()=>true});document.dispatchEvent(new Event('visibilitychange'));});
  await page.waitForTimeout(350);const before=reads;await page.waitForTimeout(1700);assert.equal(reads,before);
  await page.evaluate(()=>{delete document.hidden;document.dispatchEvent(new Event('visibilitychange'));});await page.waitForResponse(r=>new URL(r.url()).pathname==='/api/run');
  await page.evaluate(()=>navigator.serviceWorker.ready.then(()=>true));
  const probe=await phone.newPage();await probe.goto(base+'/monitor-icon-192.png');
  const protocol=await phone.newCDPSession(probe);
  const registration=new Promise(resolve=>protocol.on('ServiceWorker.workerRegistrationUpdated',event=>{
   const entry=event.registrations.find(r=>!r.isDeleted&&r.scopeURL===new URL('/',base).href);if(entry)resolve(entry.registrationId);
  }));
  await protocol.send('ServiceWorker.enable');const registrationId=await registration;
  await page.close();const origin=new URL(base).origin;
  await protocol.send('ServiceWorker.deliverPushMessage',{origin,registrationId,data:JSON.stringify({title:'Нужен ваш ответ',body:'Открыть Run в Pri-Fly',path:link.pathname+link.hash,tag:'test-closed-run',silent:true})});
  const notification=await probe.waitForFunction(async()=>{
   const reg=await navigator.serviceWorker.getRegistration('/');
   const list=await reg.getNotifications({tag:'test-closed-run'});
   if(!list.length)return null;
   const data=list.map(n=>({title:n.title,body:n.body,path:n.data.path}));
   list.forEach(n=>n.close());
   return data;
  });
  const result=await notification.jsonValue();
  await notification.dispose();
  assert.deepEqual(result,[{title:'Нужен ваш ответ',body:'Открыть Run в Pri-Fly',path:link.pathname+link.hash}]);
 }finally{await phone.close();if(browser.contexts().includes(desktop))await desktop.close();}
}
module.exports={clickPanelAction,setTechnicalViews,verifyPersonal};
