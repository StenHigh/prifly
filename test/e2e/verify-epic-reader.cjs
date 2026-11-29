'use strict';
const assert=require('node:assert/strict');

// A task changes its current Run while an operator reads an older attempt.
// Only the epic projection is synthesized. The iframe uses the regular Run API.
module.exports=async function verifyEpicReader(context,base,fixture){
 const page=await context.newPage();
 const epic='run:reader-test',source=fixture.source,run=fixture.id;
 const attempts=Object.values(fixture.run.attempts);
 assert.ok(attempts.length>=2);
 const task={definition:{id:'B',description:'Shared attempt',result:{output:'report',verifier:'read'}},
  state:{run_id:run},status:'working'};
 const tasks=[task,{definition:{id:'D',description:'Depends on B',depends_on:['B'],result:{}},state:{},status:'blocked',blocked_by:['B']}];
 try{
  await page.route('**/api/epic?*',route=>route.fulfill({json:{orchestrator_run_id:epic,subject:'Reader regression',status:'active',parallelism:2,tasks}}));
  const snapshot=await (await page.request.get(base+'/api/run?'+new URLSearchParams({id:run,source}))).json();
  const cut=String(snapshot.cut);
  const params=new URLSearchParams({source,epic,task:'B',child:run,tab:'artifacts',node:attempts[0].id,cut});
  await page.goto(base+'/epics#'+params);
  const frame=page.frameLocator('#run-reader iframe');
  const selected=frame.locator('.art-step-buttons button[aria-pressed=true]');
  await selected.waitFor();
  assert.equal(await selected.getAttribute('data-art-attempt'),attempts[0].id);
  assert.equal(await page.locator('#selected-title').evaluate(el=>document.activeElement===el),true);
  await frame.locator('.art-step-buttons button[data-art-attempt="'+attempts[1].id+'"]').click();
  const copied=page.url(),choice=new URLSearchParams(new URL(copied).hash.slice(1));
  for(const [key,value] of Object.entries({child:run,task:'B',node:attempts[1].id,cut}))assert.equal(choice.get(key),value);
  task.state={run_id:'run:successor',run_history:[run]};
  await page.evaluate(()=>document.dispatchEvent(new Event('visibilitychange')));
  await page.locator('#reader-origin').waitFor();
  assert.match(await page.locator('#reader-origin').innerText(),/предыдущий Run/);
  assert.equal(page.url(),copied);
  await page.reload();await selected.waitFor();
  assert.equal(await selected.getAttribute('data-art-attempt'),attempts[1].id);
  assert.equal(new URLSearchParams(new URL(page.frames().find(f=>f.parentFrame()).url()).hash.slice(1)).get('run'),run);

  const previous=await page.locator('#run-reader iframe').elementHandle();
  await page.locator('#tasks th[scope=row] a[href$="task=D"]').click();
  await page.waitForFunction(()=>document.querySelector('#selected-title')?.textContent==='Задача D');
  const address=page.url();
  await previous.evaluate((el,hash)=>el.dispatchEvent(new CustomEvent('readerlocation',{detail:hash})),
   '#'+new URLSearchParams({source,run,tab:'artifacts',node:attempts[0].id}));
  assert.equal(page.url(),address);
 }finally{await page.close();}
};
