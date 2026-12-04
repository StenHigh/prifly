'use strict';

const assert = require('node:assert/strict');
const fs = require('node:fs');
const {execFileSync} = require('node:child_process');
const path = require('node:path');
const [base, target, binary, modulePath, executablePath] = process.argv.slice(2);
const {chromium} = require(modulePath);

async function verify() {
 const report = JSON.parse(fs.readFileSync(path.join(target, 'authorities/answer-fixtures.json')));
 const browser = await chromium.launch({executablePath, headless:true, args:['--no-sandbox','--disable-dev-shm-usage']});
 try {
  const page = await browser.newPage();
  const id = report.continuation;
  const listing = await (await page.request.get(base+'/api/runs?q='+encodeURIComponent(id))).json();
  const {source} = listing.runs.find(row => row.run_id===id);
  const runURL = base+'/api/run?'+new URLSearchParams({id,source});
  const read = async () => {
   const response = await page.request.get(runURL);
   assert.equal(response.status(),200);
   return response.json();
  };
  const before = await read();
  const address = base+'/#'+new URLSearchParams({run:id,source,tab:'facts'});
  assert.equal((await page.goto(address)).status(),200);
  const form = page.locator('#run-answer');
  const status = page.locator('#answer-status');
  const submit = async () => {
   const choices = form.locator('#answer-choice');
   if(await choices.isVisible())await choices.selectOption({index:1});
   else await form.locator('#answer-value').fill('true');
   await form.getByRole('button',{name:'Отправить ответ'}).click();
  };
  await form.waitFor();
  let posts = 0;
  const answer = '**/api/decision-answer';
  const token = '**/api/decision-answer-token';
  await page.route(answer, route => {
   posts++;
   return route.fulfill({status:403, json:{code:'object_access_denied'}});
  });
  await page.route(token, route => route.fulfill({status:403, contentType:'text/html', body:'<h1>Proxy error</h1>'}));
  await submit();
  await page.waitForFunction(() => /HTTP 403|Можно повторить/.test(document.querySelector('#answer-status').textContent));
  assert.match(await status.textContent(), /Получение токена.*HTTP 403.*OAuth/);
  assert.doesNotMatch(await status.textContent(), /повторить|Proxy error/);
  assert.equal(posts,0);
  assert.deepEqual((await read()).run.decision_ledger,before.run.decision_ledger);

  await page.unroute(token);
  await submit();
  await page.waitForFunction(() => document.querySelector('#answer-status').textContent.includes('нет права'));
  assert.match(await status.textContent(), /Отправка ответа.*HTTP 403/);
  assert.equal(posts,1);
  assert.deepEqual((await read()).run.decision_ledger,before.run.decision_ledger);
  const epicURL = base+'/api/epic?'+new URLSearchParams({source,id:report.epic});
  const readEpic = async () => {
   const response=await page.request.get(epicURL);
   assert.equal(response.status(),200);
   return response.json();
  };
  const task = async name => (await readEpic()).tasks.find(row=>row.definition.id===name);
  const runAPI = run => base+'/api/run?'+new URLSearchParams({id:run,source});
  const view = async run => (await page.request.get(runAPI(run))).json();
  const open = run => page.goto(base+'/#'+new URLSearchParams({source,run,tab:'facts'}));
  const text = expression => page.waitForFunction(pattern=>new RegExp(pattern).test(document.querySelector('#answer-status').textContent),expression.source);
  const command = (...args) => JSON.parse(execFileSync(binary,['--project',report.authority,'--json',...args],{encoding:'utf8',stdio:['ignore','pipe','pipe']}));
  const currentRead = response => {
   const url=new URL(response.url());
   return url.pathname==='/api/run' && url.searchParams.get('id')===id && url.searchParams.get('source')===source &&
    !url.searchParams.has('cut') && response.status()===200;
  };
  await page.waitForResponse(currentRead);
  assert.match(await status.textContent(), /Отправка ответа.*HTTP 403/);
  await page.unroute(answer);

  const originalTask=await task('A'), originalRun=await view(report.source_run);
  assert.equal(originalTask.status,'waiting_retry');
  assert.equal(originalTask.state.run_id,report.source_run);
  assert.equal(originalRun.run.pending_decision,undefined);
  await page.goto(base+'/epics#'+new URLSearchParams({source,epic:report.epic,task:'A'}));
  const section=page.locator('#task-info section').filter({hasText:'Вопросы в Run продолжения'});
  const question=section.getByRole('link');
  await question.waitFor();
  assert.match(await section.innerText(),new RegExp(report.continuation));
  const href=new URL(await question.getAttribute('href'),base+'/epics');
  const exact=new URLSearchParams(href.hash.slice(1));
  assert.equal(exact.get('run'),report.continuation);
  assert.equal(exact.get('decision'),'review_repaired_commit');
  assert.equal(exact.get('decision_record'),'1');
  await question.click();
  assert.match(await page.locator('#decision-target').innerText(),/run decision .* answer/);

  let release, delayed, delivered;
  const held=new Promise(resolve=>{release=resolve;});
  const started=new Promise(resolve=>{delayed=resolve;});
  const finished=new Promise(resolve=>{delivered=resolve;});
  await page.route(answer,async route=>{
   delayed();
   await held;
   await route.fulfill({status:403,json:{code:'object_access_denied'}});
   delivered();
  });
  await submit();
  await started;
  await page.evaluate(hash=>{location.hash=hash;},new URLSearchParams({source,run:report.bound,tab:'facts'}).toString());
  await page.waitForFunction(id=>document.querySelector('#detail-id').textContent.endsWith(' · '+id),report.bound);
  release();
  await finished;
  await form.waitFor();
  assert.equal(await status.textContent(),'');
  assert.match(await page.locator('#decision-target').innerText(),/подтверждения хоста/);
  await page.unroute(answer);
  await page.goto(href.toString());
  await form.waitFor();

  let attempts=0, submitted, failRead=false;
  const runRead='**/api/run?*';
  await page.route(runRead,route=>failRead?route.fulfill({status:503,body:'Fixture outage'}):route.continue());
  await page.route(answer,route=>{
   attempts++;
   failRead=attempts===2;
   return route.abort();
  });
  await submit();
  await text(/Вопрос ещё открыт. Можно повторить отправку/);
  assert.equal(attempts,1);
  await submit();
  await text(/Исход отправки неизвестен/);
  assert.equal(attempts,2);
  const refresh=page.locator('#answer-refresh');
  assert.equal(await refresh.isVisible(),true);
  assert.equal(await form.getByRole('button').isVisible(),false);
  await page.unroute(runRead);
  await refresh.click();
  await text(/Вопрос ещё открыт. Можно повторить отправку/);
  assert.equal(attempts,2);
  console.info('Full: both 403 stages, exact continuation link, isolated navigation and retry after a fresh read passed');
  await page.unroute(answer);

  await page.route(answer,async route=>{
   attempts++;
   submitted=route.request().postDataJSON();
   const response=await route.fetch();
   assert.equal(response.status(),200,await response.text());
   await route.abort();
  });
  await submit();
  await text(/Pri-Fly принял ответ/);
  assert.equal(attempts,3);
  assert.equal(submitted.answer.run_id,report.continuation);
  assert.equal(submitted.answer.request_digest,before.pending_request_digest);
  assert.equal(submitted.answer.expected_run_version,before.run_version);
  const saved=await read();
  assert.equal(saved.run.decision_ledger.length,1);
  assert.equal(saved.run.decision_ledger[0].status,'answered');
  assert.equal(saved.run.decision_ledger[0].value,true);
  assert.equal(saved.run.pending_decision,undefined);
  assert.deepEqual((await view(report.source_run)).run,originalRun.run);
  const afterTask=await task('A');
  assert.equal(afterTask.status,originalTask.status);
  assert.deepEqual(afterTask.state,originalTask.state);
  await page.unroute(answer);

  command('run','drive',report.continuation);
  let next=command('session','task','--run',report.continuation);
  if(next.take_command){
   command('session','take','--run',report.continuation,'--attempt',next.attempt_id,'--host','codex-cli');
   next=command('session','task','--run',report.continuation);
  }
  command('run','decision',report.continuation,'request','--attempt',next.attempt_id,
   '--envelope-digest',next.envelope_digest,'--decision','review_repaired_commit','--expected-run-version',String(next.run_version),'--yield-execution');
  await page.waitForResponse(currentRead);
  await text(/Pri-Fly принял ответ/);
  assert.equal(await form.isVisible(),false);
  const reopened=await read();
  assert.notEqual(reopened.pending_request_digest,before.pending_request_digest);
  assert.deepEqual(reopened.run.decision_ledger.map(record=>record.status),['answered','pending']);

  await open(report.bound);
  await form.waitFor();
  const bound=await view(report.bound);
  const bindingTask=await task('B');
  assert.throws(()=>command('run','decision',report.bound,'answer','--decision','review_repaired_commit',
   '--request-digest',bound.pending_request_digest,'--expected-run-version',String(bound.run_version),'--value','true'),
   error=>JSON.parse(error.stderr.toString()).code==='epic_answer_source_required');
  await page.route(answer,async route=>{
   attempts++;
   const response=await route.fetch();
   assert.equal(response.status(),202,await response.text());
   await route.abort();
  });
  await submit();
  await text(/Ответ ожидает подтверждения хоста/);
  assert.equal(await form.getByRole('button').isDisabled(),true);
  assert.equal(attempts,4);
  const queue=await view(report.bound);
  assert.equal(queue.answer_queued,true);
  assert.equal(queue.run.decision_ledger[0].status,'pending');
  const receipt=path.join(target,'host-answer.json');
  fs.writeFileSync(receipt,JSON.stringify({schema_version:'epic-answer/1',
   orchestrator_run_id:report.epic,task_id:'B',host:'codex-cli',chat_id:bindingTask.state.chat.id,
   participant:'operator',message_id:'fixture:lost-post',decision:{
    schema_version:'decision-answer/1',run_id:report.bound,decision_id:'review_repaired_commit',
    definition_digest:bound.run.pending_decision.definition_digest,request_digest:bound.pending_request_digest,
    expected_run_version:bound.run_version,value:true
   }}));
  command('project','epic','answer','--repository',report.project,'--file',receipt);
  await text(/Pri-Fly принял ответ/);
  const settlement=await view(report.bound);
  assert.deepEqual(settlement.run.decision_ledger.map(record=>[record.status,record.value]),[['answered',true]]);
  fs.writeFileSync(path.join(target,'browser.json'),JSON.stringify({checks:['Token 403 and POST 403 with readable Run', 'Late result isolated across Run navigation', 'Exact continuation link preserves epic binding', 'Lost POST before and after commit, unreadable refresh, same-name successor', 'Lost queued POST and confirmed host delivery']}));
 } finally { await browser.close(); }
}
verify().catch(error => { console.error(error); process.exitCode=1; });
