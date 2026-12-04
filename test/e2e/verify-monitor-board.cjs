'use strict';
const {clickPanelAction}=require('./verify-monitor-personal.cjs');
const fs=require('node:fs'),path=require('node:path'),assert=require('node:assert/strict'),{execFileSync}=require('node:child_process');
const [base,target,binary,modulePath,chromium]=process.argv.slice(2);
const {chromium:engine}=require(modulePath);
const cli=JSON.parse(fs.readFileSync(path.join(target,'authorities/cli-fixtures.json')));
const runtime=JSON.parse(fs.readFileSync(path.join(target,'authorities/runtime-fixtures.json')));
const live=JSON.parse(fs.readFileSync(path.join(target,'authorities/live-fixture.json')));
const ids={parallel:runtime.parallel.run_id,resource:runtime.resource.run_id,holder:runtime.holder.run_id,uncertain:runtime.uncertain.run_id};
async function until(check,message){const end=Date.now()+20000;while(Date.now()<end){if(await check())return;await new Promise(r=>setTimeout(r,100));}throw new Error(message);}
(async()=>{
 const browser=await engine.launch({executablePath:chromium,headless:true,args:['--no-sandbox','--disable-dev-shm-usage']});
 const context=await browser.newContext({viewport:{width:1440,height:900}});await context.tracing.start({screenshots:true,snapshots:true,sources:true});
 const page=await context.newPage(),errors=[],consoleErrors=[],requests=[];page.on('pageerror',e=>errors.push(e.message));page.on('console',m=>{if(m.type()==='error')consoleErrors.push({text:m.text(),location:m.location()});});page.on('request',r=>requests.push(new URL(r.url()).pathname));
 const listing=async(query='')=>(await context.request.get(base+'/api/runs?view=board&'+query)).json();
 const search=async(id)=>{await page.locator('[name=q]').fill(id);await until(async()=>{const cards=page.locator('.board-card');return await cards.count()===1 && await cards.first().getAttribute('data-run-id')===id;},'search did not settle on '+id);};
 const command=(authority,...args)=>JSON.parse(execFileSync(binary,['--json','--project',path.join(target,'authorities',authority),...args],{encoding:'utf8'}));
 await page.clock.install();
 const checks=[];
 try {
  await require('./verify-monitor-personal.cjs').verifyPersonal(browser,base,cli.partial,ids.resource);
  checks.push('Compact views, exact notification route, two devices, hidden page and closed-window Web Push');
  await require('./verify-monitor-family.cjs')(browser,base,cli,target);
  checks.push('Run families: saved continuation path and return, 32 siblings, 69 chronological rows, narrow lanes and deep search');
  await page.goto(base);await require('./verify-monitor-personal.cjs').setTechnicalViews(page);await page.locator('#filter-summary').click();await page.locator('[name=view]').selectOption('board');await until(async()=>await page.locator('.board-column').count()===6,'six board columns missing');
  await search(ids.parallel);
  const parallel=page.locator('.board-card');assert.match(await parallel.innerText(),/reader-left/);assert.match(await parallel.innerText(),/reader-right/);assert.ok(await parallel.getByText('Нужен ответ',{exact:true}).isVisible());assert.equal(await parallel.locator('xpath=..').getAttribute('data-category'),'waiting');
  await page.screenshot({path:path.join(target,'parallel.png'),fullPage:true});
  assert.match(await parallel.innerText(),/Название задачи не записано/);checks.push('A1/A2/A4: pending decision, both saved branches, generic title fallback');
  await search(ids.resource);assert.equal(await page.locator('.board-card').locator('xpath=..').getAttribute('data-category'),'resource');assert.match(await page.locator('.board-card').innerText(),/heavy.*1\/1/);
  await search(live.run_id);const before=(await listing('q='+encodeURIComponent(live.run_id))).runs[0];
  assert.equal(before.board.category,'ready');command('live','run','drive',live.run_id);
  await until(async()=>await page.locator('.board-card').locator('xpath=..').getAttribute('data-category')==='terminal','live state change did not refresh board');
  const after=(await listing('q='+encodeURIComponent(live.run_id))).runs[0];assert.ok(after.run_version>before.run_version);assert.ok(after.event_sequence>before.event_sequence);assert.equal(after.board.category,'terminal');assert.equal(after.status,'completed');assert.equal(after.board.stages.length,0);
  checks.push('A3/A8: resource blocker displayed; live CLI Run replaces its complete card on terminal transition');
  for(const [id,category,status] of [[cli.partial,'terminal','partial'],[cli.cancelled,'terminal','cancelled'],[runtime.failed.run_id,'terminal','failed'],[runtime.uncertain.run_id,'stopped','uncertain']]) {
   await search(id);assert.equal(await page.locator('.board-card').locator('xpath=..').getAttribute('data-category'),category);
   const row=(await listing('q='+encodeURIComponent(id))).runs[0];assert.ok(row.status===status || row.outcome===status);
  }
  await search(cli.partial);let row=(await listing('q='+encodeURIComponent(cli.partial))).runs[0];assert.deepEqual(new Set(row.related_runs.map(r=>r.run_id)),new Set([cli.cancelled,cli.repeated]));assert.equal(row.outcome,'partial');
  await search(cli.next);row=(await listing('q='+encodeURIComponent(cli.next))).runs[0];assert.equal(row.fork_source_run_id,cli.cancelled);assert.notEqual(row.status,'cancelled');
  await search(cli.repeated);row=(await listing('q='+encodeURIComponent(cli.repeated))).runs[0];assert.equal(row.fork_source_run_id,cli.partial);
  await search(cli.legacy);assert.match(await page.locator('.board-card').innerText(),/Связь с исходным Run не записана/);assert.equal(await page.locator('.board-card img').count(),0);
  checks.push('A3/A5: partial, cancelled, failed, uncertain, continuation chain, repeated continue, legacy missing provenance');
  // Delay an obsolete list response, then select a different filter while it is in flight.
  let release,intercepted=false,obsoleteFinished=false;
  const obsoleteList=url=>url.searchParams.get('q')==='obsolete-filter' && url.searchParams.get('view')==='board';
  const obsoleteDone=request=>{if(obsoleteList(new URL(request.url())))obsoleteFinished=true;};
  page.on('requestfinished',obsoleteDone);
  await page.route('**/api/runs?*',async route=>{
   const url=new URL(route.request().url());
   if(obsoleteList(url) && !intercepted){
    const response=await route.fetch();assert.equal((await response.json()).runs.length,0);
    const held=new Promise(resolve=>{release=resolve;});intercepted=true;await held;await route.fulfill({response});
   }else await route.continue();
  });
  try {
   await page.locator('[name=q]').fill('obsolete-filter');await until(()=>intercepted,'delayed response was not intercepted');
   await page.clock.pauseAt(await page.evaluate(()=>Date.now()+1000));
   await page.evaluate(desired=>{
    window.obsoleteBoardInstalls=[];
    window.boardFilterObserver=new MutationObserver(records=>{
     if(document.querySelector('[name=q]').value!==desired)return;
     for(const record of records)for(const added of record.addedNodes){
      if(added.nodeType===1 && added.matches('.board-grid'))window.obsoleteBoardInstalls.push(added.querySelectorAll('.board-card').length);
     }
    });
    window.boardFilterObserver.observe(document.querySelector('#board'),{childList:true});
   },ids.parallel);
   await page.locator('[name=q]').fill(ids.parallel);release();
   await until(()=>obsoleteFinished,'obsolete HTTP response did not finish');
   // Network/DOM work settles while the 200ms debounce is still frozen.
   await page.evaluate(()=>new Promise(resolve=>queueMicrotask(resolve)));
   await page.clock.runFor(200);
   await until(async()=>await page.locator('.board-card').count()===1 && await page.locator('.board-card').getAttribute('data-run-id')===ids.parallel,'obsolete response overwrote new filter');
   const filterObservations=await page.evaluate(()=>window.obsoleteBoardInstalls);
   assert.ok(!filterObservations.includes(0),'obsolete empty response was installed before debounce completed');
   if(process.env.LOG_LEVEL==='debug')console.log('[FIX:monitor-filter]',JSON.stringify({filter:ids.parallel,card_counts:filterObservations,obsolete_installed:false}));
  }finally{
   if(release)release();await page.clock.resume();
   await page.evaluate(()=>window.boardFilterObserver?.disconnect());
   await page.unroute('**/api/runs?*');page.off('requestfinished',obsoleteDone);
  }
  checks.push('A8: obsolete real HTTP response discarded immediately on input with debounce clock frozen');
  const config=path.join(target,'authorities/generic/prifly.json'),saved=fs.readFileSync(config);
  try {fs.writeFileSync(config,'{}');await search(cli.legacy);await until(async()=>/Устаревшие данные/.test(await page.locator('.board-card').innerText()),'source error did not mark retained card stale');await search(ids.parallel);assert.doesNotMatch(await page.locator('.board-card').innerText(),/Устаревшие данные/);}finally{fs.writeFileSync(config,saved);}
  checks.push('A6: failed source keeps explicitly stale cards; healthy authority remains readable');
  await page.locator('[name=q]').fill('');await page.locator('[name=status]').selectOption('completed');await until(async()=>await page.locator('.board-card').count()===50,'full page of equal-title Runs missing');
  const keys=await page.locator('.board-card').evaluateAll(cards=>cards.map(c=>c.dataset.runKey));assert.equal(new Set(keys).size,50);
  for(let n=0;n<4;n++){await page.locator('#next').click();await until(async()=>new RegExp(`^${n+2} /`).test(await page.locator('#page').innerText()),'page did not advance');}
  assert.match(await page.locator('#page').innerText(),/^5 \/ /);assert.equal(await page.locator('.board-card').count(),50);
  assert.ok(!requests.includes('/api/run') && !requests.includes('/api/artifact'),'board eagerly fetched Run details or artifacts');
  checks.push('A7/A9: complete history >200, global filter, page 5, equal-title independent cards, compact metadata only');
  const grid=page.locator('.board-grid');await grid.evaluate(e=>{e.scrollLeft=e.scrollWidth;});
  await page.evaluate(()=>scrollTo(0,0));await page.screenshot({path:path.join(target,'board.png'),fullPage:true});
  for(const tab of ['workflow','facts','journal']) {
   const card=page.locator('.board-card').first();const link=card.locator(`nav a[href*="tab=${tab}"]`);await link.scrollIntoViewIfNeeded();
   const position=await page.evaluate(()=>({y:scrollY,x:document.querySelector('.board-grid').scrollLeft}));const run=await card.getAttribute('data-run-id');
   await link.click();await until(async()=>!await page.locator('#detail').isHidden() && await page.locator(`button[data-tab=${tab}]`).getAttribute('aria-pressed')==='true','detail tab was not selected');await until(async()=>!(await page.locator('#detail-title').innerText()).includes('Загрузка'),'detail never loaded');
   assert.equal(new URLSearchParams(new URL(page.url()).hash.slice(1)).get('run'),run);
   await page.locator('#back-to-runs').click();await until(async()=>!await page.locator('#run-list').isHidden(),'back did not restore list');assert.equal(await page.locator('[name=view]').inputValue(),'board');assert.equal(await page.locator('[name=status]').inputValue(),'completed');assert.match(await page.locator('#page').innerText(),/^5 \/ /);
   const returned=await page.evaluate(()=>({y:scrollY,x:document.querySelector('.board-grid').scrollLeft}));assert.ok(Math.abs(returned.y-position.y)<8,`vertical scroll lost: ${JSON.stringify({position,returned})}`);assert.ok(Math.abs(returned.x-position.x)<8,'board horizontal scroll lost');
  }
  checks.push('A8: graph/facts/journal links and back preserve view, filter, page and both scroll positions');
  // A real new Run changes the hidden list while a different Run's details
  // are open. Column scroll must survive the resulting DOM replacement.
  await search(cli.partial);await page.locator('[name=q]').fill('');await until(async()=>await page.locator('.board-card').count()===50 && /^1 \/ /.test(await page.locator('#page').innerText()),'first page did not return');
  const column=page.locator('.board-column[data-category=terminal]');await column.evaluate(e=>e.scrollTop=600);
  const detailLink=column.locator('.board-card').nth(1).locator('nav a[href*="tab=facts"]');await detailLink.scrollIntoViewIfNeeded();const columnPosition=await column.evaluate(e=>e.scrollTop);assert.ok(columnPosition>0);
  await detailLink.click();await until(async()=>!await page.locator('#detail').isHidden() && !(await page.locator('#detail-title').innerText()).includes('Загрузка'),'details did not load');
  const total=(await listing()).total;
  command('live','run','start','--workflow','workflows/shell.json','--brief','brief.json','--command-id','command:board-detail-update','--drive');
  await until(async()=>(await listing()).total===total+1,'new live Run did not enter catalog');await page.waitForTimeout(3000);
  await page.locator('#back-to-runs').click();await until(async()=>!await page.locator('#run-list').isHidden(),'updated board did not return');assert.ok(Math.abs(await column.evaluate(e=>e.scrollTop)-columnPosition)<8,'hidden polling lost column scroll');
  checks.push('A8: real Run arrival during details preserves column scroll after hidden-list DOM replacement');
  await page.locator('[name=status]').selectOption('');await search(cli.next);
  for(const view of ['flat','related','related-newest']) {await page.locator('[name=view]').selectOption(view);await until(async()=>!await page.locator('.table-wrap').isHidden(),'table view did not return');await until(async()=>await page.locator('#runs [data-run-key]').count()>0,'table results did not load');}
  await until(async()=>await page.locator('[data-run-depth="1"]').count()>0,'related indentation fixture missing');
  assert.equal(await page.locator('[data-run-depth="1"]').first().evaluate(e=>getComputedStyle(e).getPropertyValue('--run-depth')),'1');
  const mobile=await browser.newContext({viewport:{width:390,height:844}});
  const compact=await mobile.newPage();
  const beforeViewport=async(locator,label)=>{
   await locator.waitFor();
   let box;await until(async()=>!!(box=await locator.boundingBox()),label+' remained unavailable');
   assert.ok(box.x>=0 && box.x+box.width<=391 && box.y>=0 && box.y+box.height<=844,label);
  };
  const failList=route=>route.fulfill({status:503,body:'offline'});
  await compact.route('**/api/runs?*',failList);
  await compact.goto(base+'/?view=related');
  await until(async()=>/Не удалось прочитать список/.test(await compact.locator('#connection').innerText()),'first list failure not shown');
  assert.doesNotMatch(await compact.locator('#connection').innerText(),/устаревшие/);
  await compact.unroute('**/api/runs?*',failList);
  await compact.locator('#retry-list').press('Enter');
  await until(()=>compact.evaluate(()=>document.activeElement.id==='runs-title'),'list retry lost keyboard focus');
  await beforeViewport(compact.locator('.run-title-cell a').first(),'first title in mobile viewport');
  const nextAction='.run-status-cell :is(.branch-outcome,.run-explanation) > a';
  await beforeViewport(compact.locator(nextAction).first(),'first next step in mobile viewport');
  await compact.evaluate(()=>{
   const region=document.querySelector('#connection');
   window.stableStatusChanges=0;
   window.statusObserver=new MutationObserver(()=>window.stableStatusChanges++);
   window.statusObserver.observe(region,{subtree:true,childList:true,characterData:true});
  });
  // Observe a complete poll between responses, including its asynchronous render.
  for(let i=0;i<2;i++)await compact.waitForResponse(r=>new URL(r.url()).pathname.endsWith('/api/runs')&&r.ok());
  const statusChanges=await compact.evaluate(()=>{
   window.statusObserver.disconnect();
   return window.stableStatusChanges;
  });
  assert.equal(statusChanges,0,'polling rewrote an unchanged status');
  const pageFailure=route=>new URL(route.request().url()).searchParams.get('page')==='2'?failList(route):route.continue();
  await compact.route('**/api/runs?*',pageFailure);
  await compact.locator('#next').click();
  await until(async()=>/Не удалось прочитать список/.test(await compact.locator('#connection').innerText()),'second page failure not shown');
  assert.equal(await compact.locator('.run-title-cell').count(),0,'page A was shown as page B');
  await compact.unroute('**/api/runs?*',pageFailure);
  await compact.locator('#previous').click();
  await compact.locator('[name=q]').fill(ids.uncertain);
  const matching=compact.locator('#runs [data-run-key]').filter({hasText:ids.uncertain}).first();
  await beforeViewport(matching.locator('.run-title-cell a'),'title and status together');
  await beforeViewport(matching.locator(nextAction).first(),'uncertain next step on mobile');
  assert.ok(await compact.evaluate(()=>document.documentElement.scrollWidth<=innerWidth));
  await compact.screenshot({path:path.join(target,'table-mobile.png')});
  let driver=false, pinnedVersion;
  await compact.route('**/api/run?*',async route=>{
   const response=await route.fetch();
   const data=await response.json();
   pinnedVersion??=data.run_version;
   assert.equal(data.run_version,pinnedVersion);
   await route.fulfill({json:{...data,driver_live:driver}});
  });
  const focusKey=await matching.locator('.run-title-cell a').getAttribute('data-focus');
  await matching.locator('.run-title-cell a').focus();
  await compact.keyboard.press('Enter');
  const actions=compact.locator('.detail-primary .run-explanation > a');
  await beforeViewport(actions.first(),'primary mobile action before details');
  const focusKeys=await actions.evaluateAll(links=>links.map(link=>link.dataset.focus));
  assert.equal(new Set(focusKeys).size,focusKeys.length,'each stage action keeps its own keyboard focus');
  assert.match(await compact.locator('.detail-primary').innerText(),/Связь с хостом потеряна|Исход обязательств не установлен/);
  await compact.locator('#back-to-runs').focus();
  await compact.keyboard.press('Tab');
  assert.equal(await compact.evaluate(()=>document.activeElement.id),'skip-run');
  const detailURL=compact.url();
  await compact.keyboard.press('Enter');
  assert.equal(await compact.evaluate(()=>document.activeElement.dataset.tab),'overview');
  assert.equal(compact.url(),detailURL);
  await compact.locator('#overview-technical > summary').click();
  await compact.locator('[data-key=run-metadata] summary').click();
  await until(async()=>/Активность драйвера не подтверждена/.test(await compact.locator('#overview').innerText()),'driver inactive wording missing');
  driver=true;
  await until(async()=>/Драйвер активен/.test(await compact.locator('#overview').innerText()),'driver observation with the same run revision did not refresh');
  assert.equal(await compact.locator('[data-key=run-metadata]').evaluate(el=>el.open),true);
  await compact.locator('#back-to-runs').focus();
  await compact.keyboard.press('Enter');
  await compact.locator('#detail').waitFor({state:'hidden'});
  assert.equal(await compact.evaluate(()=>document.activeElement.dataset.focus),focusKey,'return lost keyboard focus');
  const titled=(await listing('q='+encodeURIComponent(ids.holder))).runs[0];
  assert.ok(titled.subject,'named fixture not found');
  const linkParams=new URLSearchParams({source:titled.source,run:titled.run_id});
  const direct=await mobile.newPage();
  const briefReads=[];
  direct.on('request',request=>{if(new URL(request.url()).pathname==='/api/artifact')briefReads.push(request.url());});
  await direct.goto(base+'/#'+linkParams);
  await until(async()=>await direct.locator('#detail-title').innerText()===titled.subject,'direct link lost the task title');
  assert.match(await direct.locator('#detail-workflow').textContent(),/^План: /);
  await direct.waitForTimeout(1800);
  assert.equal(briefReads.length,1,'selected brief must be reused by polling');
  const getRun=async id=>{
   const item=(await listing('q='+encodeURIComponent(id))).runs.find(item=>item.run_id===id);
   const response=await mobile.request.get(base+'/api/run?'+new URLSearchParams({source:item.source,id}));
   assert.ok(response.ok());
   return {source:item.source,id,run:(await response.json()).run};
  };
  const open=(fixture,fields={})=>direct.goto(base+'/#'+new URLSearchParams({source:fixture.source,run:fixture.id,...fields}));
  const pending=await getRun(ids.parallel), failed=await getRun(runtime.failed.run_id);
  await open(pending);
  const question=direct.locator('.detail-primary').getByRole('link',{name:'Открыть вопрос',exact:true});
  await question.waitFor();
  const questionHref=await question.getAttribute('href');
  const identity=new URLSearchParams(questionHref.slice(1));
  assert.equal(identity.get('decision'),pending.run.pending_decision.decision_id);
  assert.equal(identity.get('decision_attempt'),pending.run.pending_decision.attempt_id);
  assert.equal(identity.get('decision_digest'),pending.run.pending_decision.definition_digest);
  await question.click();
  const decision=direct.locator('#decision-target');
  assert.match(await decision.innerText(),/Ожидается ответ/);
  assert.equal(await direct.evaluate(()=>document.activeElement.id),'decision-target');
  assert.match(await decision.innerText(),/prifly run decision/);
  const joined=await getRun(runtime.joined.run_id);
  await open(joined,{tab:'workflow'});
  const joinedRows=direct.locator('#work-rows .work-row');
  const merge=joinedRows.filter({hasText:'Собраны результаты двух ветвей'});
  await merge.waitFor();
  while(await direct.locator('#work-more').isVisible()){
   const previous=await joinedRows.count();
   await direct.locator('#work-more').click();
   await direct.waitForFunction(n=>document.querySelectorAll('#work-rows .work-row').length>n,previous);
  }
  const links=await merge.locator('.work-connection').evaluateAll(lines=>lines.map(line=>[line.getAttribute('x1'),line.getAttribute('x2')]));
  assert.equal(links.length,2);
  assert.equal(new Set(links.map(line=>line[0])).size,2);
  assert.equal(new Set(links.map(line=>line[1])).size,1);
  for(const [title,count] of [['Задание отправлено ИИ-агенту «Codex App»',2],['ИИ-агент «reader-1» взял задание',1],['ИИ-агент «reader-2» взял задание',1],['Ждём остальные ветви',1]]){
   const items=joinedRows.filter({hasText:title});
   assert.equal(await items.count(),count,title);
   assert.equal(await items.locator('.work-connection').count(),0);
  }
  await require('./verify-run-work-history.cjs')(direct,base,pending,target);
  await open(pending,{tab:'workflow',graph_mode:'scheme'});
  const prompt=direct.locator('#overview .question-notice a');
  await beforeViewport(prompt,'pending question on mobile graph');
  assert.equal(await prompt.getAttribute('href'),questionHref);
  const signal=direct.locator('#graph-signals a[data-tone=answer]');
  await signal.click();
  await decision.waitFor();
  assert.equal(await direct.evaluate(()=>document.activeElement.id),'decision-target');
  await open(pending,{tab:'workflow',node:pending.run.pending_decision.attempt_id});
  await direct.locator('#node .question-notice a').click();
  await decision.waitFor();
  await clickPanelAction(direct,'run-tools','pin-run');
  await open(failed);
  const failureLink=direct.locator('.detail-primary .run-explanation a').first();
  await failureLink.waitFor();
  const failedHref=await failureLink.getAttribute('href');
  const failureRoute=new URLSearchParams(failedHref.slice(1));
  assert.equal(failureRoute.get('tab'),'workflow');
  assert.ok(failureRoute.get('node'));
  await clickPanelAction(direct,'run-tools','pin-run');
  await clickPanelAction(direct,'monitor-menu','observe-link');
  const pair=direct.locator('.pinned-run');
  const pinQuestion=pair.nth(0).getByRole('link',{name:'Открыть вопрос',exact:true});
  await pinQuestion.waitFor();
  assert.equal(await pinQuestion.getAttribute('href'),questionHref);
  assert.equal(await pair.nth(1).locator('.run-explanation a').getAttribute('href'),failedHref);
  assert.equal(await pair.getByRole('link',{name:/Открыть Run/}).count(),2);
  await pinQuestion.click();
  assert.match(await decision.innerText(),/Ожидается ответ/);
  await clickPanelAction(direct,'monitor-menu','observe-link');
  await until(async()=>await pair.count()===2,'Full lost the pinned pair');
  assert.deepEqual(await pair.evaluateAll(items=>items.map(item=>item.dataset.runId)),[pending.id,failed.id]);
  // Keep the native saved data intact. Alter the response only to check how an
  // old URL handles a recorded answer, an absent record, or duplicate matches.
  let variant='answered';
  const altered=async route=>{
   const response=await route.fetch();
   const data=await response.json();
   const match=record=>record.definition_id===identity.get('decision') && record.attempt_id===identity.get('decision_attempt') && record.definition_digest===identity.get('decision_digest');
   if(data.run.id===pending.id){
    const record=data.run.decision_ledger.find(match);
    if(variant==='answered'){
     data.run.pending_decision=null;
     record.status='answered';
    }
    if(variant==='missing')data.run.decision_ledger=data.run.decision_ledger.filter(item=>!match(item));
    if(variant==='duplicate')data.run.decision_ledger.push(record);
   }
   await route.fulfill({response,json:data}).catch(error=>{
    if(!error.message.includes('Route is already handled'))throw error;
   });
  };
  await direct.route('**/api/run?*',altered);
  for(const [kind,expected] of [['answered',/Ответ записан/],['missing',/Точная запись вопроса недоступна/],['duplicate',/Точная запись вопроса недоступна/]]){
   variant=kind;
   await direct.goto(base+'/?question='+kind+questionHref);
   await decision.waitFor();
   assert.match(await decision.innerText(),expected);
   assert.equal(await direct.evaluate(()=>document.activeElement.id),'decision-target');
   if(kind!=='answered')assert.doesNotMatch(await direct.locator('.detail-primary').innerText(),/Открыть вопрос/);
  }
  await open(pending);
  await direct.locator('.detail-primary').getByRole('link',{name:'Открыть решения',exact:true}).click();
  await decision.getByText('Точная запись вопроса недоступна',{exact:true}).waitFor();
  await direct.unroute('**/api/run?*',altered);
  await direct.goto(base+'/'+failedHref);
  const cause=direct.locator('#node .attempt-diagnostic');
  await cause.waitFor();
  assert.match(await cause.innerText(),/Истёк срок попытки.*attempt_deadline_expired/s);
  for(const width of [390,375,320]){
   await direct.setViewportSize({width,height:812});
   await direct.goto(base+'/'+failedHref);
   await cause.waitFor();
   await direct.locator('#back-to-tree').click();
   const node=direct.locator(`#tree [data-node="${failureRoute.get('node')}"]`);
   await node.waitFor();
   assert.equal(await node.evaluate(element=>element===document.activeElement),true);
   assert.equal(await node.evaluate(element=>{const box=element.getBoundingClientRect();return box.top>=0 && box.bottom<=innerHeight;}),true);
  }
  const other=Object.values(pending.run.attempts).find(attempt=>attempt.id!==pending.run.pending_decision.attempt_id);
  assert.ok(other,'parallel fixture must have another Attempt');
  const activation=pending.run.activations[other.stage_activation_id];
  await open(pending,{tab:'workflow',node:other.id,invocation:activation.workflow_invocation_id,focus:'1'});
  await direct.locator('#node-title').waitFor();
  assert.equal(await cause.count(),0);
  await direct.locator('#back-to-tree').click();
  await until(async()=>await direct.evaluate(()=>document.activeElement.dataset.node)===other.id,'nested Attempt did not regain focus');
  await open(pending,{tab:'workflow',node:'attempt:unknown',focus:'1'});
  await direct.locator('#back-to-tree').click();
  await until(async()=>await direct.evaluate(()=>document.activeElement.id)==='execution-tree-title','missing Attempt did not focus the tree heading');
  checks.push('F01–F05: exact question, saved-link answer and incomplete/ambiguous data, scoped failure, pinned actions, nested mobile return and fallback');
  await mobile.close();
  await require('./verify-artifact-readers.cjs')(context,base);
  await require('./verify-epic-reader.cjs')(context,base,pending);
  checks.push('Epic reader: pinned child Run, restored attempt and cut, stale iframe ignored');
  checks.push('Artifact readers: searched diff file and gallery keyboard focus');
  checks.push('Mobile title/status/next step, first-read failure and recovery, failed new page, same-revision driver observation');
  assert.deepEqual(errors,[]);assert.deepEqual(consoleErrors,[]);await page.screenshot({path:path.join(target,'table.png')});
  fs.writeFileSync(path.join(target,'browser.json'),JSON.stringify({outcome:'passed',checks,console_page_errors:errors,console_errors:consoleErrors,card_population:(await listing()).total,artifacts:['board.png','parallel.png','table.png','trace.zip']},null,2));
 } finally {await context.tracing.stop({path:path.join(target,'trace.zip')});await browser.close();}
})().catch(err=>{console.error(err);process.exitCode=1;});
