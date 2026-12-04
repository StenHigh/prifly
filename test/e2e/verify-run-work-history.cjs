'use strict';
const assert=require('node:assert/strict');
const path=require('node:path');

// Exercise a deeper hierarchy than the saved two-branch fixture. Keep the
// real monitor renderer, theme, keyboard interaction and viewport layout.
async function verifyNestedPaths(page,base,pending,target){
 const params=new URLSearchParams({source:pending.source,id:pending.id});
 const snapshot=await (await page.request.get(base+'/api/run?'+params)).json();
 const run=snapshot.run,events=[];
 let parent=run.root_workflow_invocation_id;
 for(let i=1;i<=14;i++){
  const id='nested-'+i;
  run.invocations[id]={id,parent_invocation_id:parent,branch_id:'Вложенный сценарий '+i};
  parent=id;
 }
 for(let i=1;i<=7;i++){
  const id='branch-'+i, activation='activation-'+i;
  run.invocations[id]={id,parent_invocation_id:parent,branch_id:'Ветвь '+i};
  run.activations[activation]={id:activation,workflow_invocation_id:id,stage_id:'Проверка договора'};
  for(const [seq,status] of [[i,'running'],[7+i,'completed']]){
   events.push({seq,cut:seq,available:true,type:'state.changed',data:{transitions:[
    {kind:'activation',id:activation,to:status,at:run.last_observed}
   ]}});
  }
 }
 const read=route=>route.fulfill({json:snapshot});
 const journal=route=>route.fulfill({json:{events:events.sort((a,b)=>b.seq-a.seq),more:false}});
 await page.route('**/api/run?*',read);
 await page.route('**/api/history-events?*',journal);
 try{
  await page.emulateMedia({colorScheme:'dark'});
  const route=new URLSearchParams({source:pending.source,run:pending.id,tab:'workflow'});
  await page.goto(base+'/#'+route);await page.reload();
  const graph=page.locator('#work-history'),first=graph.locator('.work-row').first();
  await first.getByText('Завершён',{exact:true}).waitFor();
  assert.match(await first.innerText(),/Ветвь 7/);
  const markers=await graph.locator('.work-rail circle').evaluateAll(dots=>dots.map(dot=>dot.getAttribute('cx')));
  assert.equal(markers.length,14);assert.equal(new Set(markers).size,7);
  const details=graph.locator('.work-path').first();
  for(const width of [375,1120]){
   await page.setViewportSize({width,height:860});
   const summary=details.locator('summary');
   await summary.press('Enter');
   const levels=await details.locator('li').allTextContents();
   assert.equal(levels.length,16);
   assert.equal(levels[14],'Ветвь 7');
   assert.equal(levels[15],'Проверка договора');
   assert.ok(await graph.evaluate(el=>el.scrollWidth<=el.clientWidth+1));
   await summary.press('Enter');
   const style=await first.locator('.badge.completed').evaluate(el=>({
    border:getComputedStyle(el).borderTopWidth,dot:getComputedStyle(el,'::before').width,
    color:getComputedStyle(el).color,reference:getComputedStyle(el).getPropertyValue('--good').trim()
   }));
   assert.notEqual(style.border,'0px');assert.equal(style.dot,'5px');
   assert.ok(style.reference && style.color);
   await first.scrollIntoViewIfNeeded();
   await graph.screenshot({path:path.join(target,'work-nested-'+width+'.png'),style:'.run-chat-bar,#run-chat-bar,.run-console-bar{visibility:hidden!important}'});
  }
 }finally{
  await page.unroute('**/api/history-events?*',journal);await page.unroute('**/api/run?*',read);
  await page.emulateMedia({colorScheme:null});
  const current=new URLSearchParams({source:pending.source,run:pending.id,tab:'overview'});
  await page.goto(base+'/#'+current);await page.reload();
  await page.locator('#overview .question-notice').waitFor();
 }
}

module.exports=async function verifyRunWorkHistory(page,base,pending,target){
 const viewport=page.viewportSize();
 try{
  for(const width of [375,1120]){
   await page.setViewportSize({width,height:860});
   const route=new URLSearchParams({source:pending.source,run:pending.id});
   await page.goto(base+'/#'+route);
   await page.locator('#overview .question-notice').waitFor();
   assert.match(await page.locator('.run-response').innerText(),/ответ владельца/);
   const history=page.getByRole('link',{name:'Посмотреть ход работы'});
   await history.press('Enter');
   const rows=page.locator('#work-rows a.work-row');
   await rows.first().waitFor();
   assert.equal(await page.locator('#graph-surface').isVisible(),false);
   assert.ok((await page.locator('.work-rail').first().boundingBox()).width>=18);
   assert.equal(await page.locator('#work-rows').evaluate(el=>el.scrollWidth<=el.clientWidth+1),true);
   await page.locator('#work-history').screenshot({path:path.join(target,'work-history-'+width+'.png'),style:'.run-chat-bar,#run-chat-bar,.run-console-bar{visibility:hidden!important}'});
   const missingDots=await page.locator('#work-rows .work-row').evaluateAll(items=>items.filter(item=>!item.querySelector('.work-rail circle')).map(item=>item.innerText));
   assert.deepEqual(missingDots,[]);
   const mainTrack=[];
   for(const title of ['Задача создана','Система сохранила исходные данные задачи','Работа по задаче началась']){
    mainTrack.push(await rows.filter({hasText:title}).locator('.work-rail circle').getAttribute('cx'));
   }
   assert.equal(new Set(mainTrack).size,1);
   const request=rows.filter({has:page.locator('.badge.needs_answer')}).first();
   const firstCut=new URLSearchParams((await request.getAttribute('href')).slice(1)).get('cut');
   // Select an older committed frame: the pending question belongs to the head.
   let earlier;
   for(;;){
    const hrefs=await rows.evaluateAll(links=>links.map(a=>a.hash));
    const index=hrefs.findIndex(hash=>Number(new URLSearchParams(hash.slice(1)).get('cut'))<Number(firstCut));
    if(index>=0){earlier=rows.nth(index);break;}
    assert.ok(await page.locator('#work-more').isVisible(),'older frame not found');
    await page.locator('#work-more').click();await rows.nth(hrefs.length).waitFor();
   }
   const address=await earlier.getAttribute('href');
   await earlier.press('Enter');
   await page.locator('[data-h=live]').waitFor();
   assert.equal(new URL(page.url()).hash,address);
   await page.reload();await page.locator('[data-h=live]').waitFor();
   assert.equal(await page.locator('#overview .question-notice').count(),0);
   await page.locator('[data-tab=facts]').click();
   assert.equal(new URLSearchParams(new URL(page.url()).hash.slice(1)).get('cut'),new URLSearchParams(address.slice(1)).get('cut'));
   assert.equal(await page.locator('#run-answer').isVisible(),false);
   await page.locator('[data-tab=overview]').click();
   await page.locator('[data-h=live]').click();
   await page.locator('#overview .question-notice').waitFor();
   assert.equal(new URLSearchParams(new URL(page.url()).hash.slice(1)).has('cut'),false);
   if(width===1120){
    route.set('cut',String(Number.MAX_SAFE_INTEGER));
    await page.goto(base+'/#'+route);
    const missing=page.locator('#run-history').getByText('Снимок недоступен.',{exact:false}).first();
    await missing.waitFor();
    assert.equal(await page.locator('#overview .question-notice').count(),0);
    await page.locator('#run-history a').click();
    await page.locator('#overview .question-notice').waitFor();
   }
  }
  await verifyNestedPaths(page,base,pending,target);
 }finally{if(viewport)await page.setViewportSize(viewport);}
};
