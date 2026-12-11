const assert = require('node:assert/strict');
const monitorJSSource=require('node:fs').readFileSync(require('node:path').join(__dirname,'monitor.js'),'utf8');
const {runChatDevice,runChatHref}=require('./monitor.js');
{
 const saved='codex://threads/Ab-41_7:test.1',mobile='https://chatgpt.com/codex/remote/thread/Ab-41_7:test.1';
 const explicit='https://chat.example/room/%37?hostId=saved&msg=a%2Fb#reply';
 assert.equal(runChatDevice({userAgentData:{mobile:true}}),'phone');
 assert.equal(runChatDevice({userAgent:'Mozilla/5.0 (Linux; Android 14) Mobile Safari/537.36'}),'phone');
 assert.equal(runChatDevice({userAgent:'Mozilla/5.0 (iPhone; CPU iPhone OS 17_0)'}),'phone');
 assert.equal(runChatDevice({userAgentData:{mobile:false}}),'desktop');
 assert.equal(runChatDevice({userAgent:'Mozilla/5.0 (X11; Linux x86_64)'}),'desktop');
 assert.equal(runChatDevice({}),'unknown');
 for(const device of ['phone','desktop','unknown']){
  assert.equal(runChatHref(saved,device),device==='phone'?mobile:saved);
  const savedWithDelimiters='CODEX://threads/Ab-41_7:test.1?#';
  assert.equal(runChatHref(savedWithDelimiters,device),device==='phone'?mobile:savedWithDelimiters);
  assert.equal(runChatHref(explicit,device),explicit);
  for(const invalid of [undefined,'','codex://threads/','codex://threads/a/../b','codex://threads/a%2Fb','codex://threads/a?hostId=x','codex://threads/a#fragment','http://chat.example','https://user@chat.example','https:///missing-host']){
   assert.equal(runChatHref(invalid,device),'');
  }
 }
}
const {exactDecision,pendingDecisionTarget,decisionDetailsHTML,attemptDiagnosticsHTML,reasonLink,esc,label,duration,graphData,definitionInvocation,fileChanges,nodeCard,executionRole,activityRows,progressView,progressHTML,outputHTML,inertText,receivedAttempt,partialCause,nowHTML,executionCounts,relatedTitle,expandedRuns,runStatus,stepReceipt,launchInputs,timeBreakdown,attemptPhases,resourceRows}=require('./monitor.js');
assert.equal(esc(`<img src='x' onerror="evil()">&`),'&lt;img src=&#39;x&#39; onerror=&quot;evil()&quot;&gt;&amp;');
assert.equal(label('ready'),'Подготовлен к выдаче Attempt');
assert.equal(label('pending'),'Attempt передан агенту');
assert.equal(label('running'),'Исполнение начато');
assert.equal(label('skipped'),'Будет пропущен');
assert.equal(label('future'),'Может быть выполнен');
assert.equal(label('no_work'),'Нет работы');
assert.equal(definitionInvocation({definitions:[{ref:{digest:'workflow'},bytes:'{"id":"plan"}'}],invocations:{one:{id:'actual',workflow_ref:{digest:'workflow'}}}},'plan'),'actual');
assert.equal(definitionInvocation({definitions:[{ref:{digest:'workflow'},bytes:'{"id":"plan"}'}],invocations:{one:{id:'first',workflow_ref:{digest:'workflow'}},two:{id:'second',workflow_ref:{digest:'workflow'}}}},'plan'),'__definition__');
assert.equal(duration({quality:'unknown'}),'Неизвестно');
assert.match(duration({quality:'partial',known_ms:2500}),/не менее 2.5 с/);
assert.match(duration({quality:'measured',value_ms:0}),/^0 мс/);
assert.match(duration({quality:'partial',known_ms:0,estimate_ms:300000}),/^около 5.0 мин/);
const workflow={definition:{entry:'choose',stages:{choose:{kind:'choice',branches:[{id:'yes',next:'fan'},{id:'no',next:'end'}]},fan:{kind:'parallel',branches:[{id:'left',workflow_ref:{id:'child'}},{id:'right',workflow_ref:{id:'child'}}],on:{ok:'repeat'}},repeat:{kind:'repeat',body_workflow_ref:{id:'child'},on_complete:{ok:'end'},on_limit:'end'},end:{kind:'finish'}}}};
const run={invocations:{root:{ready_stages:['fan']},child:{id:'child',branch_id:'left',caller_stage_activation_id:'activation',status:'running'}},activations:{choose:{id:'c',stage_id:'choose',workflow_invocation_id:'root',status:'completed'},fan:{id:'activation',stage_id:'fan',workflow_invocation_id:'root',status:'running'},other:{stage_id:'end',workflow_invocation_id:'other',status:'completed'}}};
const graph=graphData(workflow,run,'root');
assert.equal(graph.nodes.find(n=>n.id==='end').state,'future');
assert.equal(graph.nodes.find(n=>n.id==='fan / left').invocation,'child');
assert.equal(graph.nodes.find(n=>n.id==='fan / right').state,'future');
assert.equal(graph.nodes.filter(n=>n.kind==='repeat').length,1);
assert.ok(graph.edges.some(e=>e.from==='choose' && e.to==='fan'));
assert.ok(graph.edges.some(e=>e.from==='choose' && e.to==='fan' && e.path));
assert.ok(graph.edges.some(e=>e.from==='fan / right' && e.to==='repeat'));
const choiceGraph=graphData({definition:{entry:'choose',stages:{choose:{kind:'choice',branches:[{id:'yes',next:'yes'},{id:'no',next:'no'}]},yes:{kind:'step'},no:{kind:'step'}}}}, {}, '',[{stage_id:'choose',next_stage_id:'yes',route:'branch',branch_id:'yes'}]);
assert.equal(choiceGraph.nodes.find(n=>n.id==='no').state,'skipped');
assert.equal(choiceGraph.nodes.find(n=>n.id==='no').visual,'skipped');
assert.match(choiceGraph.nodes.find(n=>n.id==='no').reason,/Выбран маршрут yes → yes/);
assert.equal(choiceGraph.nodes.find(n=>n.id==='yes').state,'future');
const choiceEdges=choiceGraph.edges.filter(e=>e.from==='choose');
assert.equal(new Set(choiceEdges.map(e=>e.fromPort)).size,choiceEdges.length);
assert.ok(choiceEdges.find(e=>e.to==='no').muted);
const excludedGraph=graphData({definition:{entry:'choose-security',stages:{'choose-security':{kind:'choice',branches:[{id:'enabled',next:'security',predicate:{op:'eq',left:{ref:{from:'workflow_input',port:'security_enabled'}},right:{kind:'literal',value:true}}}],default:'review'},security:{kind:'step'},review:{kind:'step'}}}}, {}, '', [], {security_enabled:'false'});
assert.equal(excludedGraph.nodes.find(n=>n.id==='security').state,'skipped');
assert.equal(excludedGraph.nodes.find(n=>n.id==='review').state,'future');
const skippedCard=nodeCard(choiceGraph,'no',{context:{inputs:{brief:{}}},accepted:{outputs:{result:{}}}});
assert.match(skippedCard,/Закреплённый узел/);
assert.match(skippedCard,/Входящие переходы/);
assert.match(skippedCard,/Исходящие переходы/);
assert.match(skippedCard,/Выбран маршрут yes/);
assert.match(skippedCard,/Входы: brief/);
const arrivalGraph=graphData({definition:{entry:'plan',stages:{plan:{kind:'step',on:{no_work:'abandoned'}},abandoned:{kind:'finish'}}}},{activations:{plan:{stage_id:'plan',workflow_invocation_id:'root',status:'completed',step_instance_id:'step-plan'}}},'root');
const arrivedCard=nodeCard(arrivalGraph,'abandoned',{}, {attempts:{a:{step_instance_id:'step-plan',accepted:{summary:'План не требует работы'}}}});
assert.match(arrivedCard,/Почему выбран этот переход/);
assert.match(arrivedCard,/Нет работы.*План не требует работы/);
const readyGraph=graphData({definition:{entry:'ready',stages:{ready:{kind:'step'}}}},{ready_stages:['ready']},'');
assert.equal(readyGraph.nodes[0].visual,'reachable');
const unknownGraph=graphData({definition:{entry:'missing',stages:{missing:{kind:'step'}}}},{settled:true},'');
assert.equal(unknownGraph.nodes[0].visual,'unknown');
assert.match(unknownGraph.nodes[0].reason,/не записана/);
assert.deepEqual([...new Set(choiceEdges.map(e=>e.route))],['forward','skipped']);
const cycle=graphData({definition:{entry:'a',stages:{a:{on:{go:'b'}},b:{on:{again:'a'}}}}},{},'');
assert.equal(cycle.nodes.length,2);assert.ok(Number.isFinite(cycle.width));
assert.equal(fileChanges(null,{files:[]}),null);
assert.deepEqual(fileChanges({files:[{path:'a',ref:{digest:'old'}},{path:'deleted',ref:{digest:'d'}}]},{files:[{path:'a',ref:{digest:'new'}},{path:'new',ref:{digest:'n'}}]}),[{path:'a',change:'Изменён'},{path:'deleted',change:'Удалён'},{path:'new',change:'Добавлен'}]);
assert.deepEqual(executionRole({session:{principal_id:'host:codex'},started:null}),{kind:'Внешний host',detail:'host:codex',state:'Выдано · ожидается отчёт host'});
for(const started of [null,{}]){
 const role=executionRole({session:{host_state:'disconnected'},started});
 assert.match(role.state,/Связь с хостом потеряна/);
 assert.doesNotMatch(role.state,/ожидается отчёт/);
 assert.equal(role.detail,'host не записан');
}
assert.equal(executionRole({process:{executable:'go'},started:{}},null).kind,'Локальная программа');
assert.equal(executionRole(null,{kind:'call'}).detail,'Не является fork Run');
assert.match(executionRole(null,null).kind,/не записана/);
const activity=activityRows({attempts:{one:{id:'attempt:one',session:{principal_id:'host:one'}}},activations:{ready:{id:'activation:ready',stage_id:'plan',status:'ready'}},pending_decision:{attempt_id:'attempt:one',decision_id:'decision:go'},wait_registrations:{wait:{activation_id:'activation:wait',target_stage_id:'signal',status:'active'}},fork:{source_run_id:'run:source'}});
assert.equal(activity.length,5);assert.match(activity[0].detail,/ожидается отчёт/);
assert.equal(activityRows({fork:{source_run_id:'run:source',reason:'project continuation'}})[0].title,'Продолжение от Run');
const lineage={source:'authority',run_id:'run:child',subject:'#154',fork_source_run_id:'run:parent',fork_reason:'recover_failed_stage',children:2,descendants:4,matches:3,context:true};
let row=relatedTitle(lineage,2);
assert.match(row,/data-run-depth="2"/);assert.doesNotMatch(row,/\sstyle=/);assert.match(row,/Восстановление/);assert.match(row,/Контекст поиска/);
assert.match(row,/aria-expanded="false"/);assert.match(row,/data-expand=/);assert.match(row,/href="#source=authority&amp;run=run%3Achild"/);
expandedRuns.add(require('./monitor.js').runKey(lineage));row=relatedTitle(lineage,2);assert.match(row,/aria-expanded="true"/);
assert.match(relatedTitle({...lineage,children:0,missing_parent:true,fork_source_run_id:'run:deleted'},0),/Исходный Run недоступен: run:deleted/);
assert.match(relatedTitle({...lineage,fork_source_run_id:'',children:0},0),/#154/);
assert.match(relatedTitle({...lineage,children:0},3),/run-lineage is-child/);
expandedRuns.clear();
const branchStatus=runStatus({source:'authority',status:'failed',latest_descendant:{run_id:'run:recovery',status:'completed',outcome:'succeeded',last_observed:'2026-09-23T00:03:20Z'}});
assert.match(branchStatus,/Этот Run/);assert.match(branchStatus,/Ошибка/);
assert.match(branchStatus,/Последний производный Run/);assert.match(branchStatus,/Успешно/);
assert.match(branchStatus,/href="#source=authority&amp;run=run%3Arecovery"/);
{
 const waiting={run_id:'run:waiting',status:'running',board:{category:'waiting',reasons:[{code:'host'}]}};
 assert.match(runStatus(waiting),/catalogue-state-dot/);
 assert.match(runStatus(waiting),/В работе · ждёт хоста/);
 assert.doesNotMatch(runStatus(waiting),/data-host-taken|catalogue-work-dot/);
 for(const row of [{...waiting,error:'offline'},{...waiting,status:'failed'},
                    {...waiting,board:{category:'decision'}},{...waiting,status:'completed',outcome:'partial'}]){
  assert.doesNotMatch(runStatus(row),/catalogue-state-dot/);
 }
}
const issue40Status=runStatus({source:'authority',run_id:'run:original',status:'completed',outcome:'partial',branch_outcomes:[
 {run_id:'run:continued',status:'completed',outcome:'partial',run_count:2,rounds:6,review:{attempt:'attempt:fixed',final_step:'aif:step/fix',review_step:'aif:step/review',gate_schema:'aif:schema/gate-result',before_schema:'aif:schema/implementation',after_schema:'aif:schema/implementation'},reason:{code:'repeat_limit',text:'Достигнут лимит повторов',action:'workflow',stage_activation_id:'activation:limit',workflow_invocation_id:'invocation:batch'}}]});
assert.match(issue40Status,/Частично/);assert.match(issue40Status,/2 Run.*6 раундов/s);
assert.match(issue40Status,/Последнее исправление принято, повторное ревью не записано/);
assert.match(issue40Status,/Показать причину/);assert.match(issue40Status,/run%3Acontinued.*activation%3Alimit/);
assert.doesNotMatch(issue40Status,/class="[^"]*completed/);
const unknownContract=runStatus({source:'one',run_id:'old',branch_outcomes:[{run_id:'old',run_count:1,rounds:3,status:'completed',outcome:'partial',reason:{code:'repeat_limit',text:'Достигнут лимит повторов',action:'workflow'},review:{attempt:'x',final_step:'aif:step/fix',review_step:'aif:step/review',gate_schema:'other:schema/report',before_schema:'aif:schema/implementation',after_schema:'aif:schema/implementation'}}]});
assert.match(unknownContract,/Достигнут лимит повторов/);assert.doesNotMatch(unknownContract,/исправление принято|Результат исправления/);
const otherStep=runStatus({source:'one',branch_outcomes:[{run_id:'old',run_count:1,status:'completed',outcome:'partial',reason:{code:'repeat_limit',text:'Достигнут лимит повторов'},review:{attempt:'x',final_step:'custom:step/publish',review_step:'aif:step/review',gate_schema:'aif:schema/gate-result',before_schema:'aif:schema/implementation',after_schema:'aif:schema/implementation'}}]});
assert.match(otherStep,/Достигнут лимит повторов/);assert.doesNotMatch(otherStep,/исправление принято|Результат исправления/);
const recovered={root_workflow_invocation_id:'root',recovery:{source_run_id:'run:source',frontier_stage_id:'tests',reused:[{stage_id:'verify'}],root_output_refs:{verify:{implementation:{artifact_id:'artifact:old'}}}}};
assert.equal(graphData({definition:{entry:'verify',stages:{verify:{kind:'call',on:{succeeded:'tests'}},tests:{kind:'step'}}}},recovered,'root').nodes[0].state,'reused');
assert.match(activityRows(recovered)[0].detail,/1 узлов взято/);

// What a step received: every fact comes from the stored Run, and one it does
// not hold reads as not recorded rather than as an empty answer.
{
 const catalog={decisions:[
  {id:'plan_profile',title:'Planning depth',phase:'preflight',choices:[{title:'Fast',value:'fast'}],destination:{kind:'package_profile'}},
  {id:'improve_apply',title:'Apply improvements',phase:'runtime',choices:[{title:'All',value:'all'},{title:'None',value:'none'}],destination:{kind:'session_context',name:'improve_apply'}},
  {id:'plan_docs',title:'Docs checkpoint',phase:'preflight',choices:[{title:'Require',value:true}],destination:{kind:'session_context',name:'plan_docs'},when:{profiles:['full']}},
 ]};
 const step={id:'aif:step/plan',instructions_ref:{id:'bridge',digest:'d:bridge'},context_refs:[{id:'skill',digest:'d:skill'}],inputs:{task:{},handoff:{}},outputs:{plan:{schema_ref:{id:'plan-schema'},required_for:['pass']}},effects:{class:'workspace_write',retry_class:'never'}};
 const workflowDef={definition:{stages:{plan:{kind:'step',on:{pass:'done',fail:'done'},input_bindings:{task:{from:'workflow_input',port:'task'},handoff:{from:'stage_output',stage_id:'warmup',port:'handoff'}}}}}};
 const run={schema_version:'core-state/41',workflow_ref:{digest:'d:wf'},definitions:[{ref:{digest:'d:wf'},bytes:JSON.stringify(workflowDef)},{ref:{digest:'d:step'},bytes:JSON.stringify(step)}],
  context_resources:[{ref:{digest:'d:bridge'},bytes:'Bridge text'},{ref:{digest:'d:skill'},bytes:'Skill text'}],
  decision_catalog:catalog,decision_sheet:{package_profile:'fast',profile_source:'actor',decision_policy:'autonomous',records:[{definition_id:'improve_apply',source:'project_default',value:'all'}]},
  decision_ledger:[{definition_id:'improve_apply',source:'project_default',status:'answered',value:'all'}],
  activations:{act:{id:'act',stage_id:'plan'},warm:{id:'warm',stage_id:'warmup'}},steps:{s:{id:'s',definition_ref:{digest:'d:step'},stage_activation_id:'act',attempt_ids:['a']}},
  attempts:{a:{id:'a',stage_activation_id:'act',step_instance_id:'s',context:{inputs:{task:{ref:{artifact_id:'artifact:task',revision:1,digest:'d:task'}},handoff:{ref:{artifact_id:'artifact:h',revision:1,digest:'d:h'}}}},
   session:{decision_context:{'core:package_profile':'fast',improve_apply:'all'},skill_refs:[{id:'bridge',digest:'d:bridge'},{id:'skill',digest:'d:skill'}],workspace_trees:[{capture:{path:'.ai-factory/PLAN.md'}}]},
   question_report:{questions:[{question:'Which runner?',answer:'phpunit',basis:'instructions'},{question:'Apply?',answer:'all',basis:'decision',decision_id:'improve_apply'}]}}}};
 const r=stepReceipt(run,run.attempts.a);
 assert.deepEqual(r.inputs.map(i=>[i.port,i.origin.kind,i.origin.stage||i.origin.port]),[['handoff','stage_output','warmup'],['task','workflow_input','task']]);
 assert.deepEqual(r.decisions.map(d=>[d.id,d.choice,d.source]),[['plan_profile','Fast','actor'],['improve_apply','All','project_default']]);
 assert.deepEqual(r.texts.map(t=>[t.role,t.text]),[['instructions','Bridge text'],['context','Skill text']]);
 assert.deepEqual(r.expects.verdicts,['pass','fail']);
 assert.deepEqual(r.expects.trees,['.ai-factory/PLAN.md']);
 assert.equal(r.reported.length,2);
 assert.equal(r.program,false);
 // A Run written before 41 kept no list and no delivered answers: both read
 // as not recorded, never as "none".
 const older=JSON.parse(JSON.stringify(run));older.schema_version='core-state/40';delete older.attempts.a.question_report;delete older.attempts.a.session.decision_context;
 const o=stepReceipt(older,older.attempts.a);
 assert.equal(o.reported,null);assert.equal(o.reportsKept,false);assert.equal(o.decisions,null);
 // An empty report is the host's statement that there were none.
 const empty=JSON.parse(JSON.stringify(run));empty.attempts.a.question_report={questions:[]};
 assert.deepEqual(stepReceipt(empty,empty.attempts.a).reported,[]);
 // A program step is handed no answers and no instructions.
 const program=JSON.parse(JSON.stringify(run));delete program.attempts.a.session;
 assert.equal(stepReceipt(program,program.attempts.a).program,true);
 // A question asked through Pri-Fly during the attempt, and one still waiting.
 const asked=JSON.parse(JSON.stringify(run));asked.decision_ledger.push({definition_id:'improve_apply',attempt_id:'a',status:'answered',source:'actor',value:'none',requested:{utc:'2026-09-30T10:00:00Z'},observed:{utc:'2026-09-30T10:05:00Z'}});asked.pending_decision={attempt_id:'a',decision_id:'improve_apply'};
 const q=stepReceipt(asked,asked.attempts.a);
 assert.deepEqual(q.asked.map(x=>[x.id,x.choice,x.source]),[['improve_apply','None','actor']]);
 assert.equal(q.pending,'improve_apply');
 const launch=launchInputs(run,{task:{title:'Split files'},security_enabled:false});
 assert.deepEqual(launch.decisions.map(d=>[d.id,d.answered,d.excluded,d.source]),[['plan_profile',true,false,'actor'],['improve_apply',true,false,'project_default'],['plan_docs',false,true,null]]);
 assert.deepEqual(launch.inputs.map(i=>[i.port,i.source]),[['task','launch'],['security_enabled','launch']]);
}
// Where time went: only numbers the engine published, sorted by stage.
{
 const d=(ms,q='measured')=>q==='measured'?{quality:q,value_ms:ms}:{quality:q,estimate_ms:ms};
 const timing={root:{metrics:{elapsed:d(10000,'estimated'),host_work_sum:d(6000,'estimated'),idle:d(1000,'estimated'),executor_sum:{quality:'not_applicable'}},children:[{kind:'workflow_invocation',children:[
  {kind:'stage_activation',stage_id:'verify',metrics:{elapsed:d(2000),host_work_sum:d(1500)}},
  {kind:'stage_activation',stage_id:'verify',metrics:{elapsed:d(1000),host_work_sum:d(800)}},
  {kind:'stage_activation',stage_id:'implement',metrics:{elapsed:d(5000),host_work_sum:d(4000)}},
  {kind:'stage_activation',stage_id:'done',stage_kind:'finish',metrics:{elapsed:d(0)}},
 ]}]}};
 const t=timeBreakdown(timing);
 assert.deepEqual(t.categories.map(c=>c.key),['host_work_sum','idle']);
 assert.deepEqual(t.stages.map(s=>[s.stage,s.count,s.ms,s.agentMs]),[['implement',1,5000,4000],['verify',2,3000,2300]]);
 assert.equal(timeBreakdown({root:{metrics:{elapsed:d(1)}}}),null);
 assert.deepEqual(attemptPhases({metrics:{host_work:d(1),executor_time:{quality:'unavailable'}}},true).map(p=>p.key),['host_work']);
}
// Exclusive resources: what this Run sealed, and who holds each now.
{
 const run={stage_resources:{tests:['heavy'],verify:['heavy','db']},resource_limits:{heavy:1,db:2},attempts:{'attempt:mine':{}}};
 const rows=resourceRows(run,{held:{'attempt:mine':'run:this','attempt:other':'run:other'},resources:{heavy:['attempt:other']}});
 assert.deepEqual(rows.map(r=>[r.name,r.limit,r.stages.join(',')]),[['db',2,'verify'],['heavy',1,'tests,verify']]);
 assert.deepEqual(rows[1].holders,[{attempt:'attempt:other',run:'run:other',mine:false}]);
 assert.deepEqual(rows[0].holders,[]);
 assert.equal(resourceRows(run,undefined)[0].holders,null);
 assert.deepEqual(resourceRows({},{}),[]);
}
// Execution counts are two labelled numbers, never a fraction or a progress.
{
 assert.deepEqual(executionCounts({step_instances:4,attempts:4,settled_attempts:3,awaiting_hosts:1}),{steps:4,attempts:4,settled:3,open:1,hosts:1});
 assert.deepEqual(executionCounts({step_instances:1,attempts:2,settled_attempts:2,awaiting_hosts:0}),{steps:1,attempts:2,settled:2,open:0,hosts:0});
 assert.deepEqual(executionCounts({step_instances:2,attempts:1,settled_attempts:3}),{steps:2,attempts:1,settled:null,open:null,hosts:null},'more settled than made is unknown, not negative');
 assert.deepEqual(executionCounts({}),{steps:null,attempts:null,settled:null,open:null,hosts:null},'an absent count is unknown, not zero');
 assert.doesNotMatch(monitorJSSource,/step_instances \?\? '—'\)\} \/ /,'the list cell went back to a fraction');
}
// A terminal Run says it is over; a partial one names only a proven cause.
{
 const workflow=JSON.stringify({definition:{stages:{review:{kind:'step',on:{pass:'done',needs_revision:'stop'}},done:{kind:'finish',outcome:'succeeded'},stop:{kind:'finish',outcome:'partial'}}}});
 const base={id:'run:p',status:'completed',outcome:'partial',workflow,root_workflow_invocation_id:'inv:root',
  activations:{'act:review':{id:'act:review',stage_id:'review',kind:'step',status:'completed',workflow_invocation_id:'inv:root',step_instance_id:'step:review'},'act:stop':{id:'act:stop',stage_id:'stop',kind:'finish',status:'completed',workflow_invocation_id:'inv:root'}},
  steps:{'step:review':{id:'step:review',verdict:'needs_revision',attempt_ids:['attempt:r'],outputs:{report:{}}}},
  attempts:{'attempt:r':{id:'attempt:r',settled:{},accepted:{summary:'Two blocking findings'}}}};
 assert.deepEqual(partialCause(base),{kind:'verdict',finish:'stop',description:'',stage:'review',verdict:'needs_revision',node:'attempt:r',summary:'Two blocking findings',outputs:['report']});
 const html=nowHTML(base,activityRows(base));
 assert.match(html,/ничего не исполняется, и сам он не продолжится/);assert.match(html,/data-node="attempt:r"/);assert.match(html,/Two blocking findings/);
 assert.doesNotMatch(html,/не записаны|Ожидает агента/);
 // Two steps route to the same finish: no single one is blamed.
 const twice={...base,activations:{...base.activations,'act:again':{id:'act:again',stage_id:'review',kind:'step',status:'completed',workflow_invocation_id:'inv:root',step_instance_id:'step:again'}},steps:{...base.steps,'step:again':{id:'step:again',verdict:'needs_revision',attempt_ids:[]}}};
 assert.equal(partialCause(twice).kind,'unknown');assert.match(nowHTML(twice,[]),/Причина не установлена/);
 assert.equal(partialCause({...base,activations:{}}).kind,'unknown','no finish reached');
 // A waiver lowered a finish declared succeeded.
 const waived={...base,waiver_applied:true,waivers:[{reason:'flaky e2e',approver_id:'owner'}],activations:{...base.activations,'act:stop':{...base.activations['act:stop'],stage_id:'done'}}};
 assert.equal(partialCause(waived).kind,'waiver');assert.match(nowHTML(waived,[]),/flaky e2e/);
 // A call whose child ended partial routes to the finish; the cause is followed into the child.
 const child=JSON.stringify({definition:{stages:{check:{kind:'step',on:{blocked:'halt'}},halt:{kind:'finish',outcome:'partial'}}}});
 const nested={id:'run:n',status:'completed',outcome:'partial',root_workflow_invocation_id:'inv:root',
  workflow:{definition:{stages:{verify:{kind:'call',on:{partial:'fix',succeeded:'done'}},fix:{kind:'finish',outcome:'partial'},done:{kind:'finish',outcome:'succeeded'}}}},
  definitions:[{ref:{digest:'sha256:child'},bytes:child}],
  invocations:{'inv:root':{id:'inv:root',outcome:'partial'},'inv:child':{id:'inv:child',parent_invocation_id:'inv:root',caller_stage_activation_id:'act:verify',workflow_ref:{digest:'sha256:child'},outcome:'partial'}},
  activations:{'act:verify':{id:'act:verify',stage_id:'verify',kind:'call',status:'completed',workflow_invocation_id:'inv:root'},'act:fix':{id:'act:fix',stage_id:'fix',kind:'finish',status:'completed',workflow_invocation_id:'inv:root'},
   'act:check':{id:'act:check',stage_id:'check',kind:'step',status:'completed',workflow_invocation_id:'inv:child',step_instance_id:'step:check'},'act:halt':{id:'act:halt',stage_id:'halt',kind:'finish',status:'completed',workflow_invocation_id:'inv:child'}},
  steps:{'step:check':{id:'step:check',verdict:'blocked',attempt_ids:['attempt:c']}},attempts:{'attempt:c':{id:'attempt:c',accepted:{summary:'port busy'}}}};
 const found=partialCause(nested);
 assert.deepEqual([found.kind,found.stage,found.outcome,found.node,found.inner.kind,found.inner.stage,found.inner.verdict,found.inner.summary],['call','verify','partial','inv:child','verdict','check','blocked','port busy']);
 assert.match(nowHTML(nested,[]),/вложенный workflow[^]*port busy/);
 // A recorded choice that routes to the finish is the cause; the finish's own description is shown.
 const chosen={...base,workflow:JSON.stringify({definition:{stages:{decide:{kind:'choice'},owner:{kind:'finish',outcome:'partial',description:'The developer decides'}}}}),
  activations:{'act:decide':{id:'act:decide',stage_id:'decide',kind:'choice',status:'completed',workflow_invocation_id:'inv:root'},'act:owner':{id:'act:owner',stage_id:'owner',kind:'finish',status:'completed',workflow_invocation_id:'inv:root'}}};
 const choices=[{stage_activation_id:'act:decide',branch_id:'owner',next_stage_id:'owner'}];
 assert.deepEqual(partialCause(chosen,choices),{kind:'choice',finish:'owner',description:'The developer decides',stage:'decide',branch:'owner',node:'act:decide'});
 assert.equal(partialCause(chosen).kind,'unknown','a choice without its recorded decision is not guessed');
 assert.match(nowHTML(chosen,[],choices),/выбрала ветвь <b>owner<\/b>[^]*The developer decides/);
 // Other terminal outcomes get no partial explanation.
 assert.match(nowHTML(nested,[],[],true),/<summary[^>]*>Run не продолжится<\/summary>[^]*<\/details>[^]*port busy/);
 const rejected=nowHTML({...base,outcome:'rejected'},[]);
 assert.match(rejected,/не продолжится/);assert.doesNotMatch(rejected,/partial|Причина/);
 // A live Run with nothing recorded still says so; a stray unsettled row on a terminal one is not shown as work.
 assert.match(nowHTML({status:'running'},[]),/не записаны/);
 assert.doesNotMatch(nowHTML({...base,outcome:'succeeded'},[{node:'attempt:x',title:'Внешний host',detail:'host:x'}]),/host:x/);
}
// Roles and the admission queue.
{
 assert.equal(executionRole({session:{principal_id:'host:a',host_state:'waiting_admission'}}).state,'Ожидает повторного допуска');
 assert.equal(executionRole({session:{principal_id:'host:a',host_state:'waiting_decision'}}).state,'Ожидает решения оператора');
 const two=activityRows({attempts:{a:{id:'attempt:a',session:{principal_id:'host:a'}},b:{id:'attempt:b',session:{principal_id:'host:b'}}}});
 assert.deepEqual(two.map(r=>[r.node,r.detail]),[['attempt:a','host:a · Выдано · ожидается отчёт host'],['attempt:b','host:b · Выдано · ожидается отчёт host']]);
 const queued=activityRows({id:'run:b'},{capacity:1,waiting:{'run:c':9,'run:b':7,'run:a':3}});
 assert.deepEqual(queued,[{title:'Ожидает допуска',detail:'место 2 из 3 в очереди authority · capacity 1'}]);
 assert.deepEqual(activityRows({id:'run:z'},{capacity:1,waiting:{'run:a':1}}),[]);
 const decided=activityRows({pending_decision:{attempt_id:'attempt:q',decision_id:'decision:go'}});
 assert.deepEqual(decided,[{node:'attempt:q',title:'Ожидается решение',detail:'decision:go'}]);
}
// Program progress: what the program gave, how old, and whether it is now.
{
 const asOf='2026-09-30T12:00:30Z';
 const live={attempt_id:'attempt:t',state:'reported',settled:false,attempt_status:'running',phase:'product',current:4200,total:6994,observed:'2026-09-30T12:00:18Z',accepted:2,rejected:0,truncated:false};
 assert.deepEqual(progressView(live,asOf),{lead:'Сейчас',phase:'product',message:'',counted:{current:4200,total:6994},age:12,notes:[]});
 const html=progressHTML(live,asOf);
 assert.match(html,/<b>Сейчас<\/b>: product · 4200 \/ 6994/);assert.match(html,/<progress max="6994" value="4200">/);assert.match(html,/12 с на момент чтения/);
 assert.doesNotMatch(html,/%|pass|успех/i,'no invented percentage or success');
 // Failed after its last report: the phase is its last word, not the outcome.
 const failed=progressView({...live,settled:true,attempt_status:'failed',phase:'baseline',current:undefined,total:undefined},asOf);
 assert.equal(failed.lead,'Последняя фаза до завершения попытки');assert.equal(failed.counted,null);
 assert.match(failed.notes.join(' '),/Ошибка: фаза не говорит об итоге/);
 assert.match(progressHTML({...live,state:'stale'},asOf),/не текущий/);
 assert.match(progressHTML({attempt_id:'a',state:'not_reported',settled:false,rejected:3,truncated:true},asOf),/Прогресс не сообщается[^]*3 отчётов отклонено[^]*отброшена/);
 assert.match(progressHTML({attempt_id:'a',state:'unavailable'},asOf),/недоступен/);
 // A count past its total is shown as a count only, never a bar over 100%.
 assert.deepEqual(progressView({...live,current:9,total:3},asOf).counted,{current:9,total:null});
 // Untrusted text is text.
 const hostile=progressHTML({...live,phase:'<img src=x onerror=alert(1)>',message:'<script>alert(1)</script>'},asOf);
 assert.doesNotMatch(hostile,/<img|<script/);assert.match(hostile,/&lt;script&gt;/);
 assert.equal(progressHTML(undefined,asOf),'');
 // The "now" row of a running program carries its phase.
 const rows=activityRows({attempts:{t:{id:'attempt:t',process:{executable:'tests'},started:{}}}},null,{as_of:{utc:asOf},attempts:[live]});
 assert.match(rows[0].detail,/Исполнение начато · фаза product 4200\/6994/);
 const staleRows=activityRows({attempts:{t:{id:'attempt:t',process:{executable:'tests'},started:{}}}},null,{as_of:{utc:asOf},attempts:[{...live,state:'stale'}]});
 assert.match(staleRows[0].detail,/последняя фаза, не текущая: product/);
}
// Program output: only when opened, as inert text, with what was skipped.
{
 assert.equal(outputHTML({disclosed:false,streams:[{stream:'stdout',text:'secret'}]}),'','a program that did not open its output shows nothing');
 assert.equal(outputHTML(undefined),'');
 const view={disclosed:true,state:'reported',settled:false,attempt_status:'running',output_limit_bytes:65536,streams:[{stream:'stderr',start_offset:0,end_offset:30,gap:false,text:'warn \u001b[2J<script>x</script>'},{stream:'stdout',start_offset:4096,end_offset:70000,gap:true,text:'verdict: pass\n'}]};
 const html=outputHTML(view);
 assert.match(html,/Вывод работающей программы/);assert.match(html,/не весь вывод/);
 assert.match(html,/первые 4096 байт не сохранены/);assert.match(html,/есть пропуски/);
 assert.doesNotMatch(html,/<script>|\u001b/);assert.match(html,/\\x1b\[2J&lt;script&gt;/);
 assert.equal(inertText('a\tb\nc\u0007\u009b'),'a\tb\nc\\x07\\x9b');
 const ended=outputHTML({...view,settled:true,attempt_status:'failed',state:'reported'});
 assert.match(ended,/Вывод до завершения попытки[^]*вывод не говорит об итоге/);
 assert.match(outputHTML({...view,state:'stale'}),/не текущий/);
 // The attempt a node stands for: itself, or its stage's latest.
 const run={attempts:{'attempt:1':{id:'attempt:1'},'attempt:2':{id:'attempt:2'}},steps:{s:{stage_activation_id:'activation:a',attempt_ids:['attempt:1','attempt:2']}},activations:{'activation:a':{id:'activation:a'}}};
 assert.equal(receivedAttempt(run,'attempt:1').id,'attempt:1');assert.equal(receivedAttempt(run,'activation:a').id,'attempt:2');
}
console.log('monitor UI: status wording, escaping, timing quality, graph paths/ports/parallel/repeat/cycles, file evidence passed');

// Exercise the actual pre-paint script, including browsers that deny storage.
const vm = require('node:vm');
const fs = require('node:fs');
const path = require('node:path');
const monitorHTML=fs.readFileSync(path.join(__dirname,'monitor.html'),'utf8');
const monitorCSS=fs.readFileSync(path.join(__dirname,'monitor.css'),'utf8');
const monitorJS=fs.readFileSync(path.join(__dirname,'monitor.js'),'utf8');
// The default follows execution history. Reverse order remains an explicit view.
assert.match(monitorHTML,/<select name="view"[^>]*><option value="timeline">Линии по времени<\/option><option value="related">Связанные Run · ранние сверху<\/option><option value="related-newest">/);
assert.match(monitorHTML,/<option value="flat">Плоский список/);
assert.match(monitorCSS,/\.run-lineage\.is-child::before/);

// Time and launch inputs open on demand: collapsed at first, kept as the reader left them.
assert.match(monitorJS,/<details class="facts-section receipt" data-key="launch">/);
assert.match(monitorJS,/<details class="facts-section" data-key="time">/);
// The execution column retains its accessible description.
assert.match(monitorHTML,/<p class="muted table-note" id="execution-note">[^<]*не доля сценария\.<\/p>/);
assert.match(monitorHTML,/<th scope="col">Исполнение<\/th>/);
assert.doesNotMatch(monitorJS,/function executionCell[^\n]*badge/,'a settled count must not be coloured as success');
assert.match(monitorJS,/runStatus\(run\)/);assert.match(monitorJS,/run\.outcome/);
assert.match(monitorJS,/window\.scrollBy\(0,current\.getBoundingClientRect\(\)\.top-anchorTop\)/);
assert.match(monitorJS,/if\(child\.context && child\.children\)expandedRuns\.add/);
const themeSource = fs.readFileSync(require('node:path').join(__dirname,'monitor-theme.js'),'utf8');
function themeSession(saved, dark, blocked=false) {
 const callbacks={},media={matches:dark,addEventListener:(_,fn)=>callbacks.system=fn};
 const select={value:'',addEventListener:(_,fn)=>callbacks.select=fn};
 const document={documentElement:{dataset:{}},addEventListener:(_,fn)=>callbacks.ready=fn,getElementById:()=>select,querySelectorAll:()=>[]};
 const localStorage={getItem:()=>{if(blocked)throw Error('denied');return saved;},setItem:(_,value)=>{if(blocked)throw Error('denied');saved=value;}};
 vm.runInNewContext(themeSource,{window:{matchMedia:()=>media},document,localStorage});
 const firstPaint=document.documentElement.dataset.theme;
 callbacks.ready();
 return {document,firstPaint,select,change(value){select.value=value;callbacks.select();},system(value){media.matches=value;callbacks.system();},saved:()=>saved};
}
const automatic=themeSession(null,true);
assert.equal(automatic.firstPaint,'dark');assert.equal(automatic.select.value,'system');
automatic.system(false);assert.equal(automatic.document.documentElement.dataset.theme,'light');
automatic.change('dark');automatic.system(false);
assert.equal(automatic.document.documentElement.dataset.theme,'dark');
assert.equal(themeSession(automatic.saved(),false).firstPaint,'dark');
automatic.change('system');assert.equal(automatic.document.documentElement.dataset.theme,'light');
assert.equal(themeSession('invalid',true).firstPaint,'dark');
const denied=themeSession(null,false,true);denied.change('dark');
assert.equal(denied.document.documentElement.dataset.theme,'dark');
console.log('monitor themes: pre-paint, persistence, system changes and denied storage passed');

const {boardHTML,boardCardHTML,isRelatedView}=require('./monitor.js');
assert.equal(isRelatedView('board'),false);
assert.equal(isRelatedView('flat'),false);
assert.equal(isRelatedView('related-newest'),true);
assert.equal(isRelatedView('timeline'),true);

{
 const family=require('./monitor-family.js');
 const row=(run_id,fork_source_run_id,second)=>({run_id,fork_source_run_id,created:new Date(second*1000).toISOString()});
 const rows=[row('root','',10)];
 for(let i=0;i<32;i++){
  rows.push(row('b'+i,'root',20+i),row('c'+i,'b'+i,70+i));
 }
 rows.push(row('skew','c31',1));
 const model=family.index(rows.reverse(),'root'),limits=new Map();
 const first=family.visible(model,limits,false,'');
 assert.deepEqual(first.rows.map(n=>n.row.run_id),['root','b0','b1','b2','b3']);
 assert.equal(first.more.get(first.rows.at(-1)).count,4);
 limits.set('root',8);limits.set('b3',4);
 assert.equal(family.visible(model,limits,false,'').rows.length,10);
 const all=family.visible(model,new Map(),true,'').rows;
 assert.equal(all.length,66);
 assert.deepEqual(family.pathTo(model.nodes.get('skew')).map(n=>n.row.run_id),['root','b31','c31','skew']);
 assert.ok(all.indexOf(model.nodes.get('skew'))>all.indexOf(model.nodes.get('c31')));
 const plan=family.rails(all,3);
 assert.ok(plan.folded);assert.equal(plan.used,3);
 assert.equal(plan.families.get(model.root).children.length,32);
 for(const [parent,{children,lane,end}] of plan.families){
  for(const child of children)assert.equal(child.parent,parent);
  if(lane<0)continue;
  for(const [other,span] of plan.families)if(other!==parent && span.lane===lane)
   assert.ok(span.end<=all.indexOf(parent) || end<=all.indexOf(other));
 }
}
const boardRun={source:'source:a',run_id:'run:one',subject:'<img onerror="evil()">',workflow_id:'generic',status:'running',run_version:9,event_sequence:14,fork_source_run_id:'run:parent',fork_reason:'project continuation',fork_source_available:true,related_runs:[{run_id:'run:child-a',status:'cancelled'},{run_id:'run:child-b',status:'completed',outcome:'partial'}],board:{category:'decision',next_action:'waiting_decision',cut:21,reasons:[{code:'decision',text:'Answer <unsafe>',action:'facts'}],stages:[{stage_id:'read',workflow_invocation_id:'left',branches:['reader-left'],status:'running',attempts:[{attempt_id:'a-left',status:'pending',host_state:'awaiting_host'}]},{stage_id:'read',workflow_invocation_id:'right',branches:['reader-right'],status:'running',attempts:[]}]}};
const card=boardCardHTML(boardRun,[{id:'source:a',error:'disk unreadable'}]);
assert.ok(!card.includes('<img'));
for(const text of ['&lt;img','reader-left','reader-right','run:parent','run:child-a','run:child-b','Answer &lt;unsafe&gt;','Устаревшие данные','v9','e14'])assert.ok(card.includes(text),text);
assert.match(card,/#source=source%3Aa&amp;run=run%3Aone&amp;tab=facts/);
const noTitle=boardCardHTML({source:'b',run_id:'r',workflow_id:'generic',status:'running'},[]);
assert.match(noTitle,/Название задачи не записано/);assert.match(noTitle,/Локальное имя/);assert.match(noTitle,/Причина.*не записана/);
const columns=boardHTML([boardRun,{...boardRun,run_id:'run:independent',board:{category:'terminal',reasons:[],stages:[]}}],[]);
assert.equal((columns.match(/class="board-card"/g)||[]).length,2);
assert.equal((columns.match(/class="board-column[ " ]/g)||[]).length,6);
assert.match(columns,/Текущая страница/);
console.log('monitor board: independent identities, all branches, provenance, fallback and escaping passed');

const {detailReasons,reasonsHTML}=require('./monitor.js');
{
 const run={id:'run',status:'running',stage_resources:{build:['gpu']},resource_limits:{gpu:1},activations:{a:{id:'a',stage_id:'build',status:'ready'}}};
 for(const [capacity,code] of [[null,'resource_unconfirmed'],[{resources:{gpu:['other']}},'resource_busy'],[{resources:{}},'ready']]){
  const reason=detailReasons(run,capacity)[0];
  assert.equal(reason.code,code);
  assert.equal(reason.stage_activation_id,'a');
  if(code!=='ready')assert.equal(activityRows(run,capacity)[0].title,reason.text);
 }
}
const diagnostic={severity:'error',code:'attempt_deadline_expired',attempt_id:'old',stage_activation_id:'stage'};
const old={id:'old',status:'failed',step_instance_id:'step',stage_activation_id:'stage',settled:{}};
const failing={status:'failed',attempts:{old},steps:{step:{status:'failed',attempt_ids:['old']}},diagnostics:[diagnostic]};
assert.match(reasonsHTML(detailReasons(failing),'s','r'),/Истёк срок попытки.*attempt_deadline_expired/);
assert.equal(detailReasons({...failing,steps:{step:{status:'failed',attempt_ids:['old','new']}}})[0].code,'unknown');
assert.equal(detailReasons({...failing,diagnostics:[{...diagnostic,stage_activation_id:'another'}]})[0].code,'unknown');
const uncertain={status:'uncertain',attempts:{old,left:{id:'left',started:{},session:{host_state:'awaiting_host'}},right:{id:'right',session:{host_state:'disconnected'}}}};
const reasons=detailReasons(uncertain);
const compactResult=reasonsHTML(detailReasons({status:'completed',outcome:'succeeded'}),'s','r',undefined,true);
assert.doesNotMatch(compactResult,/Run завершён/);
assert.match(compactResult,/Открыть результаты и решения/);
assert.match(reasonsHTML(detailReasons(failing),'s','r',undefined,true),/Истёк срок попытки/);
const explanation=reasonsHTML(reasons,'source:a','run:a');
assert.match(explanation,/Связь с хостом потеряна[^]*Другие причины · 2/);
assert.match(explanation,/Задание передано. Ждём подтверждения исполнителя/);
assert.doesNotMatch(explanation,/attempt_deadline_expired/);

const {runTaskTitle}=require('./monitor.js');
assert.equal(runTaskTitle({task:{title:' Заголовок задачи '}},null),'Заголовок задачи');
assert.equal(runTaskTitle({task:{title:'Другой заголовок'}},{subject:'Название задачи <буквально>'}),'Название задачи <буквально>');
assert.equal(runTaskTitle({task:{title:42}},null),'Название задачи не записано');

const {runKey,catalogueAddress,currentRuns,matchingProgress,observedProgress}=require('./monitor.js');
assert.notEqual(runKey({source:'a|b',run_id:'c'}),runKey({source:'a',run_id:'b|c'}));
assert.equal(catalogueAddress('?view=board&status=failed&sort=status&page=5&q=%D0%91').toString(),'q=%D0%91&status=failed&view=board&sort=status&page=5');
assert.equal(catalogueAddress('?view=broken&status=bad&sort=bad&page=1e4&from=2026-02-30&to=2026-02-28&private=123').toString(),'to=2026-02-28');
const {validCatalogueDates}=require('./monitor.js');
assert.equal(validCatalogueDates('2026-11-29','2026-10-01'),false);
assert.equal(validCatalogueDates('2026-11-29','2026-11-29'),true);
assert.equal(validCatalogueDates('','2026-10-01'),true);
assert.equal(catalogueAddress('?from=2026-11-29&to=2026-10-01').get('to'),'2026-10-01');
assert.match(columns,/aria-controls="board-waiting"/);
assert.doesNotMatch(columns,/aria-controls="board-resource"/);
assert.match(boardHTML([]),/Измените фильтры/);
const oldRow={source:'source:a',run_id:'run:one',run_version:2,event_sequence:3,last_observed:'2026-11-12T00:00:01Z',status:'running'};
const sameID={...oldRow,source:'source:b',last_observed:'2026-11-12T00:00:02Z'};
const stopping={...oldRow,event_sequence:4,status:'stopping'};
assert.deepEqual(currentRuns([oldRow,sameID,stopping,{...oldRow,run_id:'other',last_observed:'2026-11-12T00:00:00Z'}]),[sameID,stopping]);
assert.match(executionRole({session:{host_state:'awaiting_host',taken:{}}}).state,/Исполнитель принял задание/);
assert.match(executionRole({session:{host_state:'awaiting_host'},started:{}}).state,/Ждём подтверждения исполнителя/);
const progressReport={attempts:[{attempt_id:'old',phase:'old'},{attempt_id:'new',phase:'<unsafe>',current:2,total:7,state:'reported'}]};
assert.deepEqual(matchingProgress(progressReport,[{id:'new'}]).attempts,[progressReport.attempts[1]]);
assert.match(observedProgress(progressReport,[{id:'new'}],true),/Последний отчёт — чтение прервано.*&lt;unsafe&gt;/);
assert.match(observedProgress(progressReport,[{id:'new',settled:{},status:'failed'}]),/Последняя фаза до завершения попытки/);
assert.doesNotMatch(observedProgress(progressReport,[{id:'new'}]),/old|<unsafe>/);
assert.match(reasonsHTML(detailReasons(failing),'s','r'),/tab=workflow&amp;focus=1&amp;node=old/);
console.log('monitor observation: catalogue URL, snapshot selection, host acceptance, progress identity and exact reasons passed');

const {positionNewGraph}=require('./monitor.js');
const openedBeforeActivation={clientHeight:300,clientWidth:390,dataset:{},scrollLeft:0,scrollTop:0};
positionNewGraph(openedBeforeActivation,'same graph',[]);
assert.equal(openedBeforeActivation.dataset.graphView,'same graph');
openedBeforeActivation.scrollLeft=175;
openedBeforeActivation.scrollTop=81;
positionNewGraph(openedBeforeActivation,'same graph',[{x:700,y:200}]);
assert.deepEqual([openedBeforeActivation.scrollLeft,openedBeforeActivation.scrollTop],[175,81]);
assert.match(progressHTML({...progressReport.attempts[1]},null,true),/Последний отчёт — чтение прервано/);

const questionIdentity={decision:'decision:continue',decision_attempt:'attempt:a',decision_digest:'sha256:exact'};
const questionRecord={definition_id:questionIdentity.decision,attempt_id:questionIdentity.decision_attempt,definition_digest:questionIdentity.decision_digest,status:'pending'};
const selectedAttempt={id:'attempt:a',status:'failed',stage_activation_id:'activation:a'};
const questionRun={
 id:'run:one', attempts:{'attempt:a':selectedAttempt,'attempt:b':{id:'attempt:b'}},
 pending_decision:{decision_id:questionRecord.definition_id,attempt_id:questionRecord.attempt_id,definition_digest:questionRecord.definition_digest},
 decision_ledger:[{...questionRecord,attempt_id:'attempt:b'},questionRecord],
 decision_catalog:{decisions:[{id:questionRecord.definition_id,title:'Continue <x>',choices:[{value:'yes',title:'Yes <x>'}]}]}
};
assert.equal(exactDecision(questionRun,questionIdentity),questionRecord);
assert.deepEqual(pendingDecisionTarget(questionRun),{...questionIdentity,decision_record:'2'});
assert.match(decisionDetailsHTML(questionRun,questionIdentity),/Continue &lt;x&gt;.*Ожидается ответ.*Yes &lt;x&gt;/s);
assert.match(decisionDetailsHTML(questionRun,questionIdentity,false,true),/привязанном чате задачи/);
assert.doesNotMatch(decisionDetailsHTML(questionRun,questionIdentity,false,true),/prifly run decision/);
assert.match(decisionDetailsHTML(questionRun,questionIdentity,true,true),/сохранённый вопрос/);
questionRecord.status='answered';
questionRecord.value='yes';
assert.equal(pendingDecisionTarget(questionRun),null);
assert.match(decisionDetailsHTML(questionRun,questionIdentity),/Ответ записан.*Yes &lt;x&gt;/s);
const repeated={...questionRecord,status:'pending',value:undefined};
questionRun.decision_ledger.push(repeated);
assert.equal(exactDecision(questionRun,{...questionIdentity,decision_record:'2'}),questionRecord);
assert.equal(exactDecision(questionRun,{...questionIdentity,decision_record:'3'}),repeated);
assert.equal(pendingDecisionTarget(questionRun)?.decision_record,'3');
assert.match(decisionDetailsHTML(questionRun,{...questionIdentity,decision_record:'2'}),/Ответ записан.*Yes &lt;x&gt;/s);
assert.match(decisionDetailsHTML(questionRun,{...questionIdentity,decision_record:'3'}),/Ожидается ответ/);
const ownerDigest='sha256:current';
const controllerTarget={stage_activation_id:'activation:owner',record_number:2,action_ref:{id:'review'},target_ref:{digest:'target'},target_label:'c'.repeat(40),report_ref:{digest:'report'}};
const ownerRecord={definition_id:questionIdentity.decision,definition_digest:ownerDigest,status:'pending',owner_target:controllerTarget};
const oldOwnerRecord={...ownerRecord,status:'answered',value:true,owner_target:{...controllerTarget,record_number:1,target_label:'b'.repeat(40)}};
const ownerRun={...questionRun,attempts:{},activations:{'activation:owner':{stage_id:'owner'}},pending_decision:{decision_id:ownerRecord.definition_id,definition_digest:ownerDigest,owner_target:controllerTarget},decision_ledger:[oldOwnerRecord,ownerRecord]};
const ownerIdentity=pendingDecisionTarget(ownerRun);
assert.equal(ownerIdentity.decision_activation,'activation:owner');
assert.equal(ownerIdentity.decision_record,'2');
assert.equal(exactDecision(ownerRun,ownerIdentity),ownerRecord);
assert.equal(exactDecision(ownerRun,{...ownerIdentity,decision_record:'1'}),oldOwnerRecord);
assert.equal(exactDecision(ownerRun,{...ownerIdentity,decision_attempt:'attempt:a'}),null);
assert.match(decisionDetailsHTML(ownerRun,ownerIdentity),new RegExp(controllerTarget.target_label));
const currentQuestion=runStatus({source:'one',run_id:'catalog',branch_outcomes:[{run_id:'test',status:'running',run_count:1,rounds:3,used_rounds:3,limit:3,reason:{code:'decision',text:'Continue <x>',action:'facts',question:pendingDecisionTarget(questionRun)}}]});
const exactQuestion=/Нужен ответ.*Использованы 3 из 3 раундов.*Continue &lt;x&gt;.*decision_record=3.*Ответить/s;
assert.match(currentQuestion,exactQuestion);
const flatQuestion={source:'one',run_id:'test',status:'running',branch_facts:{rounds:3,limit:3,reason:{code:'decision',text:'Continue <x>',action:'facts',question:pendingDecisionTarget(questionRun)}}};
assert.match(runStatus(flatQuestion),exactQuestion);
assert.match(boardCardHTML(flatQuestion),exactQuestion);
const closedFork={run_id:'closed-fork',status:'completed',outcome:'succeeded',run_count:2};
const parentWithQuestion=runStatus({...flatQuestion,matches:1,children:0,branch_outcomes:[closedFork]});
assert.match(parentWithQuestion,exactQuestion);
assert.match(parentWithQuestion,/run=test&amp;[^"]*decision_record=3[^"]*">Ответить</);
assert.match(parentWithQuestion,/run=closed-fork[^"]*">Открыть результат</);
const intermediateQuestion=runStatus({source:'one',run_id:'root',branch_questions:[{run_id:'test',branch_facts:flatQuestion.branch_facts}],branch_outcomes:[closedFork,{...closedFork,run_id:'other-fork'}]});
assert.match(intermediateQuestion,exactQuestion);
assert.match(intermediateQuestion,/run=test&amp;[^"]*decision_record=3[^"]*">Ответить</);
assert.equal((intermediateQuestion.match(/>Ответить<\/a>/g)||[]).length,1);
assert.equal((intermediateQuestion.match(/>Открыть результат<\/a>/g)||[]).length,2);
const pendingLeaf={...flatQuestion.branch_facts,run_id:'test',status:'running',run_count:1,used_rounds:3};
const leafWithQuestion=runStatus({...flatQuestion,branch_outcomes:[pendingLeaf]});
assert.equal((leafWithQuestion.match(/>Ответить<\/a>/g)||[]).length,1);
const unavailable={code:'decision',text:'Точная запись вопроса недоступна',action:'facts'};
const noTarget=boardCardHTML({...flatQuestion,branch_facts:{reason:unavailable},board:{category:'decision',next_action:'waiting_decision',reasons:[{...unavailable,text:'Ожидается ответ: old'}]}});
assert.match(noTarget,/Точная запись вопроса недоступна.*tab=facts.*Открыть решения/s);
assert.doesNotMatch(noTarget,/>Открыть вопрос<|>Ответить</);
assert.match(runStatus({source:'one',run_id:'catalog',branch_outcomes:[{run_id:'old',status:'completed',outcome:'partial',run_count:1}]}),/Частично.*Причина не записана.*Открыть результат/s);
assert.match(runStatus({source:'one',run_id:'catalog',branch_outcomes:[{run_id:'good',status:'completed',outcome:'succeeded',run_count:2}]}),/Успешно.*Продолжение завершилось успешно.*run=good.*Открыть результат/s);
questionRun.decision_ledger.push({...repeated});
assert.equal(pendingDecisionTarget(questionRun),null);
questionRun.decision_ledger.pop();
questionRun.decision_ledger.pop();
questionRun.decision_ledger.push(questionRecord);
assert.match(decisionDetailsHTML(questionRun,questionIdentity),/Точная запись вопроса недоступна/);
assert.match(decisionDetailsHTML(questionRun,null),/Точная запись вопроса недоступна/);
const error={severity:'error',run_id:'run:one',attempt_id:'attempt:a',stage_activation_id:'activation:a',code:'scoped_error',message:'Scope <x>'};
questionRun.diagnostics=[error,
 {...error,run_id:'run:other',code:'wrong_run'},
 {...error,stage_activation_id:'activation:b',code:'wrong_activation'},
 {...error,attempt_id:'attempt:b',code:'wrong_attempt'}];
const scopedDiagnostic=attemptDiagnosticsHTML(questionRun,selectedAttempt,'source:one');
assert.match(scopedDiagnostic,/Scope &lt;x&gt;.*scoped_error/s);
assert.doesNotMatch(scopedDiagnostic,/wrong_/);
assert.match(attemptDiagnosticsHTML({...questionRun,diagnostics:[]},selectedAttempt,'source:one'),/Причина ошибки не установлена/);
assert.equal(new URLSearchParams(reasonLink('source:one','run:one',{action:'journal',event_seq:24}).slice(1)).get('event'),'24');
assert.equal(new URLSearchParams(reasonLink('source:one','run:one',{action:'journal'}).slice(1)).has('event'),false);

const {attemptAttachmentRows,stepArtifacts,artifactRefKey,sameDocument,safeArtifactURL}=require('./monitor.js');
{
 const {acceptedImplementationOutputs}=require('./monitor.js');
 const implementation={artifact_id:'implementation',revision:2,digest:'sha256:implementation'};
 const diff={artifact_id:'diff',revision:1,digest:'sha256:diff'};
 const stepDiff={artifact_id:'step_diff',revision:1,digest:'sha256:step_diff'};
 const outputs={implementation,diff,step_diff:stepDiff};
 const run={id:'run',attempts:{producer:{accepted:{outputs}},other:{accepted:{outputs:{...outputs,implementation:{...implementation,revision:1}}}}}};
 const descriptor={
  id:implementation.artifact_id,revision:implementation.revision,digest:implementation.digest,
  schema_ref:{id:'aif:schema/implementation'},producer:{run_id:run.id,attempt_id:'producer'}
 };
 assert.equal(acceptedImplementationOutputs(run,descriptor),outputs);
 assert.equal(acceptedImplementationOutputs(run,{...descriptor,digest:'sha256:other'}),undefined);
 assert.equal(acceptedImplementationOutputs(run,{...descriptor,producer:{run_id:run.id,attempt_id:'other'}}),undefined);
 assert.equal(acceptedImplementationOutputs(run,{...descriptor,producer:{...descriptor.producer,run_id:'other-run'}}),undefined);
 assert.equal(acceptedImplementationOutputs(run,{...descriptor,schema_ref:{id:'aif:schema/merge-request'}}),undefined);
}
const historicalAttempt={id:'planning',admitted_run_version:5,admitted:{utc:'2026-12-02T10:00:00Z'}};
const historicalState={
 run:{attempts:{parallel:{id:'parallel'},old:{settled:{utc:'2026-12-02T09:59:00Z'}}}},
 attachments:{attach:[{}, {attempt_id:'parallel',visible_from_run_version:4},
  {attempt_id:'parallel',visible_from_run_version:6}, {attempt_id:'planning',visible_from_run_version:7}, {attempt_id:'old'}]},
};
assert.deepEqual(attemptAttachmentRows(historicalState,historicalAttempt),[0,1,3,4].map(i=>historicalState.attachments.attach[i]));
assert.deepEqual(attemptAttachmentRows(historicalState,null),historicalState.attachments.attach);
const inputPlan={artifact_id:'artifact:original',revision:1,digest:'sha256:manifest-one'};
const outputPlan={artifact_id:'artifact:copy',revision:1,digest:'sha256:manifest-two'};
const producer={id:'producer',step_instance_id:'step',settled:{utc:'2026-12-02T09:59:00Z'}};
const later={utc:'2026-12-02T10:01:00Z'};
const outputRow={attempt_id:producer.id,visible_from_run_version:4,output_port:'report',parent:outputPlan};
const publicationRow={attempt_id:producer.id,visible_from_run_version:4,publication:true,parent:inputPlan};
const checked={
 run:{attempts:{producer},steps:{step:{settled:later}},artifact_publications:[
  {attempt_id:producer.id,artifact_ref:outputPlan,accepted:producer.settled},
  {attempt_id:producer.id,artifact_ref:inputPlan,accepted:later}]},
 attachments:{attach:[outputRow,publicationRow]},
};
assert.deepEqual(attemptAttachmentRows(checked,historicalAttempt),[]);
assert.deepEqual(attemptAttachmentRows(checked,{...historicalAttempt,admitted:later}),[outputRow,publicationRow]);
const attemptWithPlan={
 context:{inputs:{plan:{ref:inputPlan}}},
 candidate:{outputs:{unaccepted:{...outputPlan,artifact_id:'artifact:unaccepted'}}},
 accepted:{outputs:{plan:outputPlan}},
};
assert.deepEqual(stepArtifacts({},attemptWithPlan).map(r=>[r.side,r.ref]),[['input',inputPlan],['output',outputPlan]]);
assert.notEqual(artifactRefKey(inputPlan),artifactRefKey({...inputPlan,artifact_id:outputPlan.artifact_id}));
const snapshot=ref=>({schema_version:'workspace-tree-manifest/1',entrypoint:'plan.md',files:[{path:'plan.md',ref}]});
const sameContent={...outputPlan,digest:inputPlan.digest};
assert.equal(sameDocument(snapshot(inputPlan),snapshot(sameContent)),true);
assert.equal(sameDocument(snapshot(inputPlan),snapshot(outputPlan)),false);
assert.equal(safeArtifactURL('javascript:alert(1)'),'');
assert.equal(safeArtifactURL('https://gitlab.com/project/-/merge_requests/1'),'https://gitlab.com/project/-/merge_requests/1');

// A pending decision inside a call must be visible on the outer graph.
{
 const vm=require('node:vm');
 const graphModule=require('node:fs').readFileSync(require('node:path').join(__dirname,'monitor-graph.js'),'utf8');
 const ctx=vm.createContext({esc,label,values:o=>Object.values(o||{}),activationWorkflow:r=>r.workflow});
 const graph=vm.runInContext(graphModule+'\nworkflowGraph',ctx);
 const outer={id:'review',kind:'call',actual:[{id:'outerStage'}],title:'review',visual:'current'};
 const inner={id:'check',kind:'step',title:'check',visual:'current'};
 const run={workflow:{definition:{stages:{check:{technical_retries:1}}}},invocations:{child:{id:'child',parent_invocation_id:'root',caller_stage_activation_id:'outerStage'}},
  activations:{outerStage:{id:'outerStage',workflow_invocation_id:'root',stage_id:'review'},s:{id:'s',workflow_invocation_id:'child',stage_id:'check'}},
  steps:{one:{stage_activation_id:'s',attempt_ids:['a','b']}},attempts:{a:{id:'a',status:'failed',settled:{}},b:{id:'b',status:'running'}},
  pending_decision:{attempt_id:'b',decision_id:'approve'},diagnostics:[{attempt_id:'a',phase:'dispatch',severity:'error',code:'spawn_failed'}]};
 graph.mark({nodes:[outer]},run,'root');
 assert.equal(outer.signals[0].tone,'answer');assert.equal(outer.signals[0].attempt,'b');
 delete run.pending_decision;
 graph.mark({nodes:[inner]},run,'child');
 assert.equal(inner.signals[0].tone,'retry');
 const completed={...inner,signals:undefined,state:'completed',visual:'completed'};
 run.attempts.b.settled={};graph.mark({nodes:[completed]},run,'child');
 assert.equal(graph.tone(completed),'done');
 const nodes=Array.from({length:18},(_,i)=>({id:'stage'+i,title:'stage'+i,kind:'step',visual:'future'}));
 const svg=graph.overview({nodes,edges:[]},'stage0',390,()=>false);
 assert.equal((svg.match(/role="button"/g)||[]).length,18);
 assert.ok(!svg.includes('undefined') && !svg.includes('NaN'));
}


// Recorded attempt order, parallel branch names and a pending decision must
// survive the same projection used for an historical timeline.
{
 const {timelineRows}=require('./monitor-history.js');
 const at=t=>({utc:'2026-01-01T00:00:0'+t+'Z'});
 const attempt=(id,step,stage,start,end)=>({id,step_instance_id:step,stage_activation_id:stage,admitted:at(start),settled:end?at(end):null,status:end?'failed':'running'});
 const run={invocations:{a:{id:'a',branch_id:'docs'},b:{id:'b',branch_id:'code'}},
  activations:{ac:{id:'ac',stage_id:'verify',workflow_invocation_id:'a'},bc:{id:'bc',stage_id:'test',workflow_invocation_id:'b'}},
  steps:{s:{id:'s',stage_activation_id:'ac',attempt_ids:['first','retry']},t:{id:'t',stage_activation_id:'bc',attempt_ids:['peer']}},
  attempts:{retry:attempt('retry','s','ac',3),first:attempt('first','s','ac',1,3),peer:attempt('peer','t','bc',2)},
  pending_decision:{attempt_id:'retry'}};
 const rows=timelineRows(run);
 assert.deepEqual(rows.map(r=>[r.id,r.branch,r.attemptNumber,r.tone]),[['first','docs',1,'failed'],['peer','code',1,'active'],['retry','docs',2,'waiting']]);
 assert.equal(label(rows[2].status),'Нужен ответ');
}

{
 const artifactReaders=require('node:vm').runInNewContext(
  fs.readFileSync(path.join(__dirname,'monitor-artifacts.js'),'utf8')+';artifactReader',
  {document:{addEventListener(){}},URLSearchParams}
 );
 const report=artifactReaders.report('project',{checks:[{id:'browser',evidence:[
  {observation:{scenario:'before',observations:'Снимок /tmp/private/path.png.'}},
  {screenshot:{name:'after.png',ref:{artifact_id:'screen',revision:2,digest:'sha256:sealed'}}}
 ]}]});
 assert.match(report,/Файл отсутствует в снимке/);
 assert.match(report,/src="api\/artifact\?source=project&amp;artifact_id=screen&amp;revision=2&amp;digest=sha256%3Asealed&amp;inline=1"/);
 assert.doesNotMatch(report,/src="(?:file:|\/tmp)/);
 const changed=artifactReaders.diff({complete:true,files:[{new_path:'</template><img>',patch:'+<script>'}]});
 assert.match(changed,/&lt;\/template&gt;&lt;img&gt;/);
 assert.doesNotMatch(changed,/<script>|<img>/);
 assert.match(artifactReaders.diff({complete:false,files:[]}),/В частичном diff нет сохранённых файлов/);
}

// Run 37112bb3: both branches admit plan before only the left requests a decision.
{
 const {timelineRows,createMonitorHistory,monitorExecutionStates}=require('./monitor-history.js');
 const at=ms=>({utc:new Date(Date.UTC(2026,0,1)+ms).toISOString()});
 const run={created:at(0),last_observed:at(400),pending_decision:{attempt_id:'left-attempt'},
  activations:{fan:{id:'fan',workflow_invocation_id:'root',stage_id:'fan',status:'waiting',created:at(0)}},
  invocations:{},steps:{},attempts:{}};
 for(const side of ['left','right']){
  const stage=side+'-stage',step=side+'-step',id=side+'-attempt';
  run.invocations[side]={id:side,parent_invocation_id:'root',branch_id:side,caller_stage_activation_id:'fan',status:'running'};
  run.activations[stage]={id:stage,workflow_invocation_id:side,stage_id:'plan',status:'ready'};
  run.steps[step]={id:step,stage_activation_id:stage,status:'ready',attempt_ids:[id]};
  run.attempts[id]={id,stage_activation_id:stage,step_instance_id:step,status:'pending',session:{host_state:side==='left'?'waiting_decision':'awaiting_host'},admitted:at(100)};
 }
 const branches=['left','right','future'].map(id=>({id,workflow_ref:{id:'reader'}}));
 const root={definition:{entry:'fan',stages:{fan:{kind:'parallel',branches}}}};
 const child={definition:{entry:'plan',stages:{plan:{kind:'step'}}}};
 const graph=graphData(root,run,'root'),rows=timelineRows(run),inspector=monitorExecutionStates(run);
 for(const [side,expected] of [['left','Нужен ответ'],['right','Attempt передан агенту']]){
  const branch=graph.nodes.find(n=>n.title===side);
  assert.equal(branch.visual,'current',side+' has a recorded invocation');
  assert.equal(label(branch.state),expected);
  for(const id of [side,side+'-stage',side+'-step',side+'-attempt'])assert.equal(label(inspector.get(id)),expected);
  assert.equal(label(rows.find(r=>r.id===side+'-attempt').status),expected);
  const detail=graphData(child,run,side);
  assert.match(nodeCard(detail,'plan',null,run),new RegExp(expected));
 }
 assert.equal(graph.nodes.find(n=>n.title==='future').state,'future');
 const box={addEventListener(){},contains(){return false;}};
 const monitor=createMonitorHistory({historyBox:box,timelineBox:box,link:r=>r.id,esc,label,duration,date:s=>s});
 function bar(asOf,settled,rowID='right-attempt'){
  const {document:previous}=global;
  try {
   global.document={activeElement:null};
   monitor.timeline({run:{...run,settled},timing:{as_of:at(asOf)}});
  }finally{if(previous===undefined)delete global.document;else global.document=previous;}
  const anchor=box.innerHTML.split('href="'+rowID+'"')[1].split('</a>')[0];
  const row=anchor.match(/<rect x="([\d.]+)%"[^>]+width="([\d.]+)%"/);
  return row.slice(1).map(Number);
 }
 assert.deepEqual(bar(1000),[10,90],'live estimate ends at server timing.as_of');
 assert.deepEqual(bar(400),[25,75],'historical cut uses its fixed as_of');
 assert.deepEqual(bar(1000,at(400)),[25,75],'settlement closes the Run axis');
 run.attempts['right-attempt'].settled=at(300);
 run.attempts['right-attempt'].status='succeeded';
 assert.deepEqual(bar(1000),[10,20],'closed attempt keeps its recorded end on a live axis');
 assert.equal(timelineRows(run).find(r=>r.id==='right-attempt').status,'succeeded');
 assert.equal(run.activations['left-stage'].status,'ready','view leaves the saved status intact');
}
console.log('monitor parallel branches: graph, timeline, inspector and snapshot timing passed');

// A decision and retry detail both belong to the current continuation.
{
 const {decisionURL,reason}=require('./monitor-epics.js');
 const task={state:{run_id:'run:new',run_history:['run:old']},status:'waiting_human',
  pending_decision:{decision_id:'publish',attempt_id:'attempt:new',definition_digest:'sha256:exact'}};
 const target=new URL(decisionURL('authority',task),'http://local/');
 const params=new URLSearchParams(target.hash.slice(1));
 assert.equal(params.get('run'),'run:new');
 assert.equal(params.get('tab'),'facts');
 const {decisionDetailsHTML,exactDecision,pendingDecisionTarget}=require('./monitor.js');
 const record={definition_id:'publish',definition_digest:'sha256:exact',attempt_id:'attempt:new'};
 const run={attempts:{'attempt:new':{}},pending_decision:task.pending_decision,
  decision_ledger:[{...record,status:'answered',value:true},{...record,status:'pending'}]};
 assert.equal(exactDecision(run,{decision:'publish',decision_digest:'sha256:exact',decision_attempt:'attempt:new'}),null);
 assert.equal(params.has('decision_attempt'),false,'the Run resolves the live question from its ledger');
 assert.equal(pendingDecisionTarget(run).decision_record,'2');
 assert.match(decisionDetailsHTML(run,null),/Ожидается ответ/);
 task.pending_decision.owner_target={stage_activation_id:'activation:owner',record_number:7};
 const owner=new URLSearchParams(new URL(decisionURL('authority',task),'http://local/').hash.slice(1));
 assert.equal(owner.get('decision_activation'),'activation:owner');
 assert.equal(owner.get('decision_record'),'7');
 delete task.pending_decision;
 task.status='waiting_retry';
 task.reason='Publication stopped on the current attempt';
 assert.equal(decisionURL('authority',task),'');
 assert.equal(reason(task),task.reason);
}
// The epic URL pins the selected child and its exact artifact, including a historical diff file.
{
 const {route,runURL}=require('./monitor-epics.js');
 const child=new URLSearchParams({source:'authority',run:'run:child',tab:'artifacts',cut:'12',node:'attempt:right',
  artifact:'output:step_diff',file:'docs/a & b.md',embedded:'1',focus:'1'});
 const parent=new URLSearchParams(route('authority','run:epic','B',child).slice(1));
 assert.equal(parent.get('child'),'run:child');
 assert.equal(parent.get('task'),'B');
 assert.equal(parent.has('embedded'),false);
 const restored=new URL(runURL(parent.get('source'),parent.get('child'),'artifacts',true,parent),'http://localhost');
 const view=new URLSearchParams(restored.hash.slice(1));
 for(const field of ['source','run','tab','cut','node','artifact','file','embedded'])assert.equal(view.get(field),child.get(field));
 assert.equal(view.has('task'),false);
 assert.equal(view.has('focus'),false);
}

require('node:test').test('closed notifications open only their exact Full route',async()=>{
 const assert=require('node:assert/strict'),vm=require('node:vm'),fs=require('node:fs');
 const handlers={},visited=[];const origin='https://monitor.example';
 const windowClient={url:origin+'/',navigate:async path=>{visited.push(path);return {focus:async()=>{}};}};
 const self={location:{origin},addEventListener:(name,fn)=>{handlers[name]=fn;},clients:{matchAll:async()=>[windowClient],openWindow:async path=>visited.push(path)}};
 vm.runInNewContext(fs.readFileSync(require.resolve('./monitor-worker.js'),'utf8'),{self,URL,URLSearchParams});
 for(const [path,target] of [['/#source=A&run=B&tab=journal&event=12',origin+'/#source=A&run=B&tab=journal&event=12'],['https://other.example/path',origin+'/'],['http://[',origin+'/']]){
  let pending;handlers.notificationclick({notification:{data:{path},close(){}},waitUntil(promise){pending=promise;}});await pending;assert.equal(visited.pop(),target);
 }
 self.clients.matchAll=async()=>[];
 let pending;handlers.notificationclick({notification:{data:{path:'/#source=A&run=B'},close(){}},waitUntil(promise){pending=promise;}});await pending;assert.equal(visited.pop(),origin+'/#source=A&run=B');
});

// Regression: a stage can still be ready while its host has already taken the attempt.
{
 const ui=require('./monitor.js'), {workHistoryRows}=require('./monitor-history.js');
 const run={id:'r',status:'running',activations:{
  impl:{id:'impl',stage_id:'implement',status:'ready',workflow_invocation_id:'main'},
  sibling:{id:'sibling',stage_id:'implement',status:'ready',workflow_invocation_id:'parallel'},
  plan:{id:'plan',stage_id:'Уточнение плана',status:'completed'}
 },invocations:{main:{id:'main',branch_id:'Core'},parallel:{id:'parallel',branch_id:'Classic'}},
 attempts:{live:{id:'live',stage_activation_id:'impl',session:{host_state:'awaiting_host',taken:{}}},
 prior:{stage_activation_id:'plan',settled:{utc:'2026-12-01T10:00:00Z'},accepted:{summary:'План готов к реализации'}}}};
 const reasons=ui.detailReasons(run);
 assert.deepEqual(reasons.filter(r=>r.code==='ready').map(r=>r.stage_activation_id),['sibling']);
 assert.match(reasons.find(r=>r.attempt_id==='live').scope,/Core.*implement/);
 assert.match(reasons.find(r=>r.attempt_id==='live').text,/Исполнитель принял/);
 assert.match(reasons.find(r=>r.code==='ready').scope,/Classic/);
 assert.deepEqual(ui.activityRows(run).filter(r=>r.title==='Готово к выдаче').map(r=>r.node),['sibling']);
 assert.match(ui.resultHeading(run,run.attempts.prior),/Ранее · Уточнение плана · .*2026/);
 const event={type:'attempt.session_taken',cut:22,shared:true,available:true,data:{attempt_id:'live'}};
 const [row]=workHistoryRows(run,[event],ui.stagePath,ui.label);
 assert.equal(row.title,'ИИ-агент взял задание');assert.equal(row.branch,'main');assert.equal(row.status,'Принято');assert.equal(row.time,undefined);
 assert.equal(row.event.cut,22);assert.match(row.context,/Core/);
 const taken=require('./monitor-history.js').monitorExecutionStates({...run,attempts:{live:{...run.attempts.live,status:'pending'}}});
 assert.equal(ui.label(taken.get('impl')),'Исполнитель принял задание');
 const taskEvents=[
  {type:'state.changed',cut:11,data:{transitions:[{kind:'run',id:run.id,to:'running'}]}},
  {type:'run.context_pinned',cut:2,data:{}},
  {type:'run.created',cut:1,data:{}}
 ];
 for(const root of ['root-workflow',undefined]){
  const rows=workHistoryRows({...run,root_workflow_invocation_id:root},taskEvents,ui.stagePath,ui.label);
  assert.deepEqual(rows.map(row=>row.branch),Array(3).fill(root || run.id));
 }
 const [old]=workHistoryRows({},[{type:'legacy.event'}],ui.stagePath,ui.label);
 assert.equal(old.title,'Записано событие');assert.equal(old.branch,'');
 const transitions=[{kind:'run',id:'r',to:'ready'},{kind:'activation',id:'impl',to:'ready'}];
 const statusRows=workHistoryRows(run,[{type:'state.changed',data:{transitions}}],ui.stagePath,ui.label);
 assert.deepEqual(statusRows.map(row=>row.status),['Готов','Можно начать']);
 const checked={...run,check_executions:{check:{request:{stage_activation_id:'sibling'}}}};
 const checkEvent={type:'check.settled',data:{check_execution_id:'check',status:'failed'}};
 const [failedCheck]=workHistoryRows(checked,[checkEvent],ui.stagePath,ui.label);
 const [opened]=workHistoryRows(run,[{type:'invocation.created',data:{workflow_invocation_id:'main'}}],ui.stagePath,ui.label);
 assert.equal(opened.title,'Открыта ветвь «Core»');
 const [question]=workHistoryRows(run,[{type:'decision.requested',data:{request:{decision_id:'release'}}}],ui.stagePath,ui.label,(_run,id)=>id==='release'?{title:'Выпускать сегодня?'}:null);
 assert.equal(question.title,'Вопрос владельцу — «Выпускать сегодня?»');assert.equal(question.status,'Нужен ответ');
 assert.equal(failedCheck.status,'Ошибка');assert.equal(failedCheck.branch,'parallel');
}

{
 const ui=require('./monitor.js'), {selectedHistoryBranches,workHistoryRows}=require('./monitor-history.js');
 const invocations={root:{id:'root'}};
 const branches=['one','two','three'].map(name=>{
  const id='inv-'+name;
  invocations[id]={id,branch_id:name,caller_stage_activation_id:'fan'};
  return {id:name,run_id:'r',workflow_invocation_id:id};
 });
 const run={id:'r',invocations},decision={id:'decision',workflow_invocation_id:'root',stage_activation_id:'fan',route:'satisfied'};
 const manifest={stage_activation_id:'fan',join_result:'satisfied',branches,selected_branch_ids:['two','three']};
 const selected=selectedHistoryBranches(run,decision,manifest);
 assert.deepEqual(selected,['inv-two','inv-three']);
 for(const invalid of [{stage_activation_id:'other'},{selected_branch_ids:['unknown']},{selected_branch_ids:['two','two']},{join_result:'unsatisfied'}]){
  assert.equal(selectedHistoryBranches(run,decision,{...manifest,...invalid}),null);
 }
 const joins=new Map([[decision.id,selected]]);
 const row=d=>workHistoryRows(run,[{type:'stage.join_decided',data:d}],ui.stagePath,ui.label,null,{},joins)[0];
 assert.deepEqual(row(decision).connections,selected);
 assert.deepEqual(row({...decision,route:'unsatisfied'}).connections,[]);
 assert.deepEqual(row({...decision,id:'missing-aggregate'}).connections,[]);
 for(const route of ['recorded','cancelling','next_branch','on_error']){
  const partial=row({...decision,route,branch_workflow_invocation_id:'inv-two'});
  assert.deepEqual(partial.connections,[]);assert.equal(partial.branch,'inv-two');
 }
 const event={type:'attempt.started',data:{attempt_id:'a'}};
 const title=(kind,name)=>workHistoryRows({},[event],ui.stagePath,ui.label,null,{program_executors:{a:{kind,name}}})[0].title;
 assert.equal(title('script','worker.mjs'),'Запущен скрипт «worker.mjs»');
 assert.equal(title('program','node'),'Запущена программа «node»');
}

{
 const {activeWorkAttempts}=require('./monitor.js');
 const attempt={status:'pending',session:{host_state:'awaiting_host',taken:{}}};
 const view={driver_live:false,run:{status:'running',attempts:{host:attempt}}};
 assert.deepEqual(activeWorkAttempts(view),[attempt]);
 for(const session of [{host_state:'awaiting_host'}, {...attempt.session,reported:{}},
  {...attempt.session,host_state:'disconnected'}, {...attempt.session,host_state:'waiting_decision'}]){
  assert.deepEqual(activeWorkAttempts({...view,run:{...view.run,attempts:{host:{...attempt,session}}}}),[]);
 }
 assert.deepEqual(activeWorkAttempts({...view,run:{...view.run,pending_decision:{}}}),[]);
 assert.deepEqual(activeWorkAttempts({...view,run:{...view.run,status:'completed'}}),[]);
}

{
 const {mrApprovalHTML}=require('./monitor.js');
 const draft={iid:35,url:'https://gitlab.com/example/project/-/merge_requests/35',
  target_branch:'development',head:'a'.repeat(40),status:'ready',token:'local',
  chat_url:'codex://threads/00000000-0000-4000-a000-000000000001'};
 assert.match(mrApprovalHTML(draft,false),/Ожидает проверки.*GitLab MR !35.*development/);
 assert.match(mrApprovalHTML(draft,false),/data-approve-mr[^>]*>Одобрить MR/);
 assert.match(mrApprovalHTML(draft,true),/data-approve-mr[^>]*disabled/);
 assert.match(mrApprovalHTML(draft,false,'sending'),/data-approve-mr[^>]*disabled/);
 assert.match(mrApprovalHTML(draft,false,'sending'),/Передаём одобрение в чат/);
 const queued=mrApprovalHTML({...draft,token:undefined,status:'queued'},false);
 assert.match(queued,/Одобрение в очереди чата/);
 assert.doesNotMatch(queued,/data-approve-mr|MR смержен/);
 const merged=mrApprovalHTML({...draft,token:undefined,status:'queued',merged:true},false,'queued');
 assert.match(merged,/<p role="status">MR смержен<\/p>/);
 assert.doesNotMatch(merged,/Одобрение в очереди чата|data-approve-mr/);
 assert.doesNotMatch(mrApprovalHTML({...draft,chat_url:'javascript:alert(1)'},false),/javascript:/);
 assert.equal(mrApprovalHTML({...draft,url:'javascript:alert(1)'},false),'');
 assert.equal(mrApprovalHTML(null,false),'');
}

async function testEpicReportSurvivesReload(){
 const beginning=monitorJSSource.indexOf("let epicCleanupSource='';");
 const end=monitorJSSource.indexOf("$('more-events').onclick",beginning);
 assert.ok(beginning>=0 && end>beginning);
 const elements=new Map();
 const requests=[];
 const report={
  id:'epic-cleanup:one',orchestrator:'run:coordinator',status:'running',
  runs:['run:coordinator','run:task'],deleted_runs:[],
  worktrees:[
   {path:'/tmp/first',branch:'first',status:'removed'},
   {path:'/tmp/second',branch:'second',status:'pending'},
  ],
 };
 const browser=vm.createContext({
  $,esc,maintenanceBusy:false,source:'different-source',selected:'',
  AbortSignal,get:async()=>({token:'maintenance-token'}),endpoint:path=>path,
  fetch:async(path,options)=>{
   assert.equal(path,'/api/maintenance');
   assert.equal(options.headers['X-PriFly-Maintenance'],'maintenance-token');
   const request=JSON.parse(options.body);
   requests.push(request);
   const result=request.action==='epic-resume'?{...report,status:'completed',deleted_runs:report.runs}:report;
   return {ok:true,json:async()=>result};
  },
  localStorage:{getItem:()=>JSON.stringify({source:'chosen-source',operation:report.id}),setItem(){}},
  schedule(){},refreshStorage(){},
 });
 function $(id){
  if(!elements.has(id))elements.set(id,{hidden:true,textContent:'',innerHTML:'',addEventListener(){}});
  return elements.get(id);
 }
 vm.runInContext(monitorJSSource.slice(beginning,end)+'\nrestoreEpicCleanup();',browser);
 await new Promise(resolve=>setImmediate(resolve));
 assert.equal($('epic-maintenance').hidden,false);
 assert.match($('epic-maintenance-content').innerHTML,/first.*Удалена/);
 assert.match($('epic-maintenance-content').innerHTML,/second.*Ожидает удаления/);
 await vm.runInContext("actOnEpicCleanup({dataset:{epicResume:'epic-cleanup:one'},hasAttribute:()=>false})",browser);
 assert.deepEqual(requests,[
  {source:'chosen-source',action:'epic-status',operation:report.id},
  {source:'chosen-source',action:'epic-resume',operation:report.id,digest:''},
 ]);
 assert.match($('epic-maintenance-content').innerHTML,/Удаление завершено/);
}
testEpicReportSurvivesReload().then(()=>console.log('monitor epic cleanup: reload, partial report and exact resume passed')).catch(error=>{
 console.error(error);
 process.exitCode=1;
});
