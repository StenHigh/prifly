'use strict';
const executionProjection = typeof module!=='undefined' ? require('./monitor-history.js') : {monitorExecutionStates,monitorIntervalEnd};
const esc = value => String(value ?? '').replace(/[&<>"']/g, c => ({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
const labels = {running:'В работе',completed:'Завершён',failed:'Ошибка',cancelled:'Отменён',uncertain:'Неопределённость',waiting:'Ожидание',pending:'Ожидает',ready:'Готов',succeeded:'Выполнен',rejected:'Отклонён',stopping:'Останавливается',awaiting_host:'Ожидает агента',reported:'Результат получен',disconnected:'Связь потеряна',settled:'Завершено',future:'Ещё не выполнен',unchosen:'Ветвь не выбрана',not_taken:'Не выполнен в этом исполнении',workflow_invocation:'WorkflowInvocation',stage_activation:'StageActivation',step_instance:'StepInstance',attempt:'Attempt',run:'Run',check_execution:'Проверка',step:'Шаг',choice:'Развилка',parallel:'Параллельные ветви',call:'Вложенный workflow',repeat:'Повтор',map:'Обработка элементов',wait:'Ожидание события',finish:'Завершение',elapsed:'Общее время',executor:'Работа исполнителя',queue:'Ожидание допуска',active:'Активное время',quality:'Качество измерения',measured:'Измерено',estimated:'Оценка',partial:'Частично',unknown:'Неизвестно',not_applicable:'Не применимо',unavailable:'Недоступно',incomparable_clock_domains:'Разные сессии часов',calendar_suspend_coverage_unqualified:'Сон машины не учтён достоверно',authority_wall_estimate:'Оценка по календарным часам authority',executor_time:'Работа исполнителя',executor_sum:'Сумма времени исполнителей',executor_active_union:'Интервалы активности исполнителей',check_executor_sum:'Сумма времени проверок',check_executor_active_union:'Интервалы активности проверок',ready_queue:'Ожидание в очереди',restricted_time:'Время ограничений',dispatch_latency:'Задержка передачи',result_to_acceptance:'От результата до приёмки',post_execution_settlement:'Завершение после исполнения',output_contracts:'Требования к результату',subject:'Задача',desired_outcome:'Ожидаемый результат',in_scope:'Входит в задачу',out_of_scope:'За пределами задачи',completion_criteria:'Критерии завершения',source_refs:'Источники',assumptions:'Предположения',confirmation:'Подтверждение',summary:'Описание результата',verdict:'Вердикт',outputs:'Выходы',inputs:'Входы',instructions:'Инструкции',context:'Контекст',description:'Описание',status:'Состояние',reason:'Причина',message:'Сообщение',code:'Код',severity:'Важность',phase:'Фаза',observed:'Зафиксировано',actor:'Автор',actor_id:'Автор',amount:'Сумма',currency:'Валюта',source:'Источник',reported_costs:'Заявленная стоимость',permitted_effects:'Разрешённые действия',workspace:'Рабочая папка',skill_refs:'Навыки',host_state:'Состояние агента',deadline:'Срок',process_outcome:'Итог процесса',error:'Ошибка',evidence_refs:'Свидетельства',effect_receipt_refs:'Подтверждения эффектов'};
Object.assign(labels,{host_take_not_recorded:'агент не отметил, когда взял задание (session take)',decision_request_time_not_recorded:'момент вопроса не записан в этом Run',host_work_needs_session_and_wait:'нужны время сессии и ожидание ответа',difference_of_intervals:'разность интервалов',executor_start_not_observed:'старт исполнителя не наблюдался'});
Object.assign(labels,{needs_answer:'Нужен ответ',host_taken:'Исполнитель принял задание',ready:'Подготовлен к выдаче Attempt',pending:'Attempt передан агенту',running:'Исполнение начато',future:'Может быть выполнен',skipped:'Будет пропущен',reused:'Из исходного Run',revalidated:'Перепроверен без запуска',no_work:'Нет работы'});
const label = s => labels[s] || s;
const badge = (s,text=label(s),attributes='',marker='') => `<span class="badge ${/^[a-z_]+$/.test(s || '') ? s : ''}"${attributes}>${marker}${esc(text || 'Не записано')}</span>`;
const runBadge = status => status==='running'?badge(status,'В работе'):badge(status);
const parseMaybe = value => { if(typeof value !== 'string') return value; try{return JSON.parse(value);}catch{return value;} };
const values = o => Object.values(o || {}).filter(Boolean);
const short = s => String(s || '').replace(/^[a-z_]+:/,'').slice(0,12);
function executionRole(object,stage,status=object?.status) {
 if(object?.session){
  const states={
   awaiting_host:object.session.taken?'Исполнитель принял задание. Ждём его отчёт':'Задание передано. Ждём подтверждения исполнителя',
   disconnected:'Связь с хостом потеряна; исход требует проверки',
   waiting_admission:'Ожидает повторного допуска',
   waiting_decision:'Ожидает решения оператора',
   reported:'Отчёт получен; ожидается обработка'
  };
  return {kind:'Внешний host',detail:object.session.principal_id || 'host не записан',
   state:states[object.session.host_state] || (object.started?'Исполнение начато':'Выдано · ожидается отчёт host')};
 }
 if(object?.process)return {kind:'Локальная программа',detail:object.process.executable || 'программа не записана',state:object.started?'Исполнение начато':'Процесс ещё не начал работу'};
 if(stage?.kind==='call')return {kind:'Вложенный workflow',detail:'Не является fork Run',state:label(status || 'future')};
 if(stage?.kind)return {kind:'Управляющий узел workflow',detail:label(stage.kind),state:label(status || 'future')};
 return {kind:'Роль не записана',detail:'Нельзя определить по сохранённым фактам',state:''};
}
function attemptActivation(run,a){
 return a?.stage_activation_id || run.steps?.[a?.step_instance_id]?.stage_activation_id;
}
function readyWork(run){
 const active=new Set(values(run.attempts).filter(a=>!a.settled).map(a=>attemptActivation(run,a)).filter(Boolean));
 return values(run.activations).filter(a=>a.status==='ready' && !active.has(a.id));
}
function stagePath(run,activation,attempt,invocation){
 const parts=[],seen=new Set();
 for(let inv=invocation || run.invocations?.[activation?.workflow_invocation_id];inv&&!seen.has(inv.id);inv=run.invocations?.[inv.parent_invocation_id]){
  seen.add(inv.id);
  const caller=run.activations?.[inv.caller_stage_activation_id]?.stage_id;
  const segment=[inv.branch_id || caller,inv.iteration?'Итерация '+inv.iteration:''].filter(Boolean).join(' · ');
  if(segment)parts.unshift(segment);
 }
 if(!activation)return parts;
 const workflow=invocationWorkflow(run,activation.workflow_invocation_id);
 const stage=workflow?.definition?.stages?.[activation.stage_id];
 const step=run.steps?.[activation.step_instance_id || attempt?.step_instance_id];
 const title=definitionBytes(run,step?.definition_ref || stage?.step_ref)?.title;
 parts.push(stage?.description || title || activation.stage_id || 'Стадия');
 const number=run.steps?.[attempt?.step_instance_id]?.attempt_ids?.indexOf(attempt?.id);
 if(number>0)parts.push('Попытка '+(number+1));
 return parts;
}
function stageScope(run,activation,attempt){
 return stagePath(run,activation,attempt).join(' / ');
}
function resultHeading(run,attempt){
 const stage=stageScope(run,run.activations?.[attemptActivation(run,attempt)],attempt) || 'Предыдущий шаг';
 return 'Ранее · '+stage+(attempt.settled?.utc?' · '+date(attempt.settled.utc):' · время не записано');
}
// A Run in the admission queue is the authority's fact, not the Run's: it is
// read from the capacity answer, and only when that answer was fetched.
function activityRows(run,capacity,progress) {const rows=[];const queue=Object.entries(capacity?.waiting||{}).sort((a,b)=>a[1]-b[1]||a[0].localeCompare(b[0])),place=queue.findIndex(([id])=>id===run.id);if(place>=0)rows.push({title:'Ожидает допуска',detail:`место ${place+1} из ${queue.length} в очереди authority · capacity ${capacity.capacity}`});for(const a of values(run.attempts).filter(a=>!a.settled)){const r=executionRole(a),p=progressView(progress?.attempts?.find(x=>x.attempt_id===a.id),progress?.as_of?.utc);rows.push({node:a.id,title:r.kind,detail:r.detail+' · '+r.state+(p?.phase?` · ${p.lead==='Сейчас'?'фаза':'последняя фаза, не текущая:'} ${p.phase}${p.counted?` ${p.counted.current}${p.counted.total?'/'+p.counted.total:''}`:''}`:'')});}for(const a of readyWork(run)){const resource=readyStageResource(run,a,capacity);rows.push({node:a.id,title:resource?.text||'Готово к выдаче',detail:a.stage_id});}if(run.pending_decision)rows.push({node:run.pending_decision.attempt_id,title:'Ожидается решение',detail:run.pending_decision.decision_id});for(const w of values(run.wait_registrations).filter(w=>w.status==='active'))rows.push({node:w.activation_id,title:'Ожидается сигнал',detail:w.target_stage_id});if(run.recovery)rows.push({run:run.recovery.source_run_id,title:'Восстановлен от Run',detail:`${run.recovery.reused.length} узлов взято из источника · ${run.recovery.frontier_stage_id}: ${run.recovery.frontier_action==='revalidate'?'перепроверен без запуска':'новое исполнение'}`});else if(run.fork)rows.push({run:run.fork.source_run_id,title:run.fork.reason==='project continuation'?'Продолжение от Run':'Run создан как fork',detail:run.fork.source_run_id});return rows;}
const terminalStatuses=['completed','failed','cancelled'];
// Why a completed Run ended partial, only as far as the record proves it: the
// one finish an invocation reached, then either a waiver that changed that
// finish's declared outcome, or the one settled step whose verdict, call whose
// child outcome, or repeat or choice whose recorded decision routes straight to
// it; a call or a repeat is followed into the body that decided. Anything else
// (a join, two candidates, no finish) is unknown, not "the latest step": parallel and nested branches make that a
// guess.
function invocationWorkflow(run,id) {
 const inv=run.invocations?.[id];
 if(!inv?.parent_invocation_id)return parseMaybe(run.workflow);
 return parseMaybe((run.definitions||[]).find(d=>d.ref?.digest===inv.workflow_ref?.digest)?.bytes);
}
function partialCause(run,choices=[],id=run.root_workflow_invocation_id||'') {
 const stages=invocationWorkflow(run,id)?.definition?.stages||{};
 const here=values(run.activations).filter(a=>(a.workflow_invocation_id||'')===id);
 const finishes=here.filter(a=>a.kind==='finish'&&a.status==='completed');
 if(finishes.length!==1)return {kind:'unknown'};
 const finish=finishes[0].stage_id,description=stages[finish]?.description||'',declared=stages[finish]?.outcome,actual=run.invocations?.[id]?.outcome||run.outcome;
 if(values(run.waivers).length&&declared&&actual&&declared!==actual)return {kind:'waiver',finish,description,waivers:values(run.waivers)};
 const routes=here.flatMap(a=>{
  const on=stages[a.stage_id]?.on||{};
  if(a.kind==='choice'){const d=choices.find(c=>c.stage_activation_id===a.id);return d?.next_stage_id===finish?[{a,choice:d}]:[];}
  if(a.kind==='repeat'){const d=a.repeat?.last_decision;return d?.next_stage_id===finish?[{a,repeat:d}]:[];}
  if(a.kind==='call'){const child=values(run.invocations).find(i=>i.caller_stage_activation_id===a.id);return child?.outcome&&on[child.outcome]===finish?[{a,child}]:[];}
  const step=run.steps?.[a.step_instance_id];return step?.verdict&&on[step.verdict]===finish?[{a,step}]:[];
 });
 if(routes.length!==1)return {kind:'unknown',finish,description};
 const {a,step,child,repeat,choice}=routes[0];
 if(choice)return {kind:'choice',finish,description,stage:a.stage_id,branch:choice.branch_id,node:a.id};
 if(repeat)return {kind:'repeat',finish,description,stage:a.stage_id,route:repeat.route,iteration:repeat.iteration,outcome:repeat.body_outcome,node:repeat.body_workflow_invocation_id,inner:partialCause(run,choices,repeat.body_workflow_invocation_id)};
 if(child)return {kind:'call',finish,description,stage:a.stage_id,outcome:child.outcome,node:child.id,inner:partialCause(run,choices,child.id)};
 const attempt=run.attempts?.[step.attempt_ids?.at(-1)];
 return {kind:'verdict',finish,description,stage:a.stage_id,verdict:step.verdict,node:attempt?.id||step.id,summary:attempt?.accepted?.summary||'',outputs:Object.keys(step.outputs||{}).sort()};
}
// The finish's description is the author's, from the sealed definition.
const finishName = c => `<b>${esc(c.finish)}</b>${c.description?` <span class="muted">— ${esc(c.description.replace(/[.\s]+$/,''))}</span>`:''}`;
function causeHTML(cause) {
 if(cause.kind==='choice')return `<p>Развилка <button data-node="${esc(cause.node)}">${esc(cause.stage)}</button> выбрала ветвь <b>${esc(cause.branch)}</b>, и она ведёт к завершению ${finishName(cause)}.</p>`;
 if(cause.kind==='call')return `<p>Стадия <button data-node="${esc(cause.node)}">${esc(cause.stage)}</button> (вложенный workflow) завершилась с исходом <b>${esc(cause.outcome)}</b>, и маршрут по нему ведёт к завершению ${finishName(cause)}. Внутри неё:</p>`+causeHTML(cause.inner);
 if(cause.kind==='repeat')return `<p>Стадия <button data-node="${esc(cause.node)}">${esc(cause.stage)}</button> (повтор) после итерации ${esc(cause.iteration)} ${cause.route==='on_limit'?'исчерпала лимит повторов':`получила исход <b>${esc(cause.outcome)}</b> (маршрут ${esc(cause.route)})`}, и это ведёт к завершению ${finishName(cause)}. В последней итерации:</p>`+causeHTML(cause.inner);
 if(cause.kind==='verdict')return `<p>Стадия <button data-node="${esc(cause.node)}">${esc(cause.stage)}</button> вернула вердикт <b>${esc(cause.verdict)}</b>, и маршрут по нему ведёт к завершению ${finishName(cause)}.</p>${cause.summary?`<blockquote><small>Описание результата, записанное исполнителем</small><p>${esc(cause.summary)}</p></blockquote>`:''}${cause.outputs.length?`<p class="muted">Выходы этой стадии: ${esc(cause.outputs.join(', '))}</p>`:''}`;
 if(cause.kind==='waiver')return `<p>Завершение ${finishName(cause)} опирается на проверку, снятую waiver, поэтому объявленный исход изменён.</p>${cause.waivers.map(w=>`<p class="muted">${esc(w.reason)} · ${esc(w.approver_id)}</p>`).join('')}`;
 return '<p class="muted">Причина не установлена по записи Run: завершающий маршрут нельзя однозначно связать с одним результатом.</p>';
}
// The "now" section. A terminal Run says it is over instead of "nothing
// recorded", which read as a pause; a live one lists its recorded activity.
function nowHTML(run,activity,choices=[],compact=false) {
 const rows=list=>list.map(a=>`<p>${a.node?`<button data-node="${esc(a.node)}">${esc(a.title)}</button>`:a.run?`<a href="#${esc(new URLSearchParams({source:run.source||'',run:a.run}))}">${esc(a.title)}</a>`:`<b>${esc(a.title)}</b>`} <span class="muted">${esc(a.detail)}</span></p>`).join('');
 if(!terminalStatuses.includes(run.status))return activity.length?rows(activity):'<p class="muted">Активная работа и ожидания не записаны.</p>';
 const explanation=`<p><b>${esc(label(run.status))}.</b> Внутри этого Run ничего не исполняется, и сам он не продолжится. Работа хоста вне его попыток к нему не относится.</p>`;
 const context=compact?`<details data-key="terminal-context"><summary data-focus="terminal-context">Run не продолжится</summary>${explanation}</details>`:explanation;
 let html=context+rows(activity.filter(a=>a.run));
 if(run.outcome!=='partial')return html;
 html+='<p>Outcome <b>partial</b>: сценарий дошёл до завершения, но записал результат как частичный. Причина по записи Run:</p>'+causeHTML(partialCause(run,choices));
 return html;
}
// The list's execution cell: created StepInstances and all Attempts are two
// separate counts, never a fraction -- a retry raises only the second one, and
// neither counts future or unchosen stages. A missing or inconsistent value is
// unknown, never zero or a negative difference.
function executionCounts(run) {
 const count=v=>Number.isInteger(v)&&v>=0?v:null,steps=count(run.step_instances),attempts=count(run.attempts),settled=count(run.settled_attempts),hosts=count(run.awaiting_hosts);
 const consistent=attempts!==null&&settled!==null&&settled<=attempts;
 return {steps,attempts,settled:consistent?settled:null,open:consistent?attempts-settled:null,hosts};
}
const known = v => v===null ? 'неизвестно' : String(v);
// What a program said about itself over fd 4, as a reader may take it: the
// phase and count it gave, how old that is, and whether it is now, its last
// word, or unknowable. Never a percentage it did not give, never a success.
function progressView(row,asOf) {
 if(!row)return null;
 const age=row.observed&&asOf?Math.max(0,Math.round((Date.parse(asOf)-Date.parse(row.observed))/1000)):null;
 const counted=Number.isInteger(row.current)?(Number.isInteger(row.total)&&row.total>0&&row.current<=row.total?{current:row.current,total:row.total}:{current:row.current,total:null}):null;
 const lead={reported:row.settled?'Последняя фаза до завершения попытки':'Сейчас',stale:'Последний отчёт — не текущий',read_stale:'Последний отчёт — чтение прервано',not_reported:'Прогресс не сообщается',unavailable:'Прогресс недоступен в этом хранилище'}[row.state]||'Прогресс неизвестен';
 const notes=[];
 if(row.state==='stale')notes.push('драйвер попытки не наблюдается или отчёт от прежнего запуска');
 if(row.settled&&row.phase)notes.push(`попытка ${label(row.attempt_status)}: фаза не говорит об итоге`);
 if(row.rejected)notes.push(`${row.rejected} отчётов отклонено как неверные`);
 if(row.truncated)notes.push('часть отчётов отброшена сверх предела');
 return {lead,phase:row.phase||'',message:row.message||'',counted,age,notes};
}
// A program's own output, as text that cannot act: every control character
// but a line break or tab is shown as an escape, then HTML-escaped.
const inertText = text => String(text||'').replace(/[\u0000-\u0008\u000b-\u001f\u007f-\u009f]/g,c=>'\\x'+c.charCodeAt(0).toString(16).padStart(2,'0'));
function outputHTML(view) {
 if(!view?.disclosed)return '';
 const lead={reported:view.settled?'Вывод до завершения попытки':'Вывод работающей программы',stale:'Последний сохранённый вывод — не текущий',unavailable:'Вывод недоступен в этом хранилище',not_reported:'Программа ещё ничего не напечатала'}[view.state]||'Вывод неизвестен';
 let html=`<h4>Вывод программы</h4><p><b>${esc(lead)}</b> <span class="muted">· последние 64 КиБ каждого потока, не весь вывод · предел программы ${esc(view.output_limit_bytes)} байт на поток${view.settled?` · попытка ${esc(label(view.attempt_status))}: вывод не говорит об итоге`:''}</span></p>`;
 for(const stream of view.streams||[]){
  const notes=[`байты ${stream.start_offset}–${stream.end_offset}`];
  if(stream.start_offset>0)notes.push(`первые ${stream.start_offset} байт не сохранены`);
  if(stream.gap)notes.push('есть пропуски: часть не поместилась');
  html+=`<p><b>${esc(stream.stream)}</b> <span class="muted">${esc(notes.join(' · '))}</span></p><pre class="program-output">${esc(inertText(stream.text))}</pre>`;
 }
 return html;
}
function nodeObject(run,id) {for(const pool of [run.attempts,run.steps,run.activations,run.invocations,run.check_executions])if(pool?.[id])return pool[id];return id===run.id?run:null;}
function receivedAttempt(run,id) {
 const object=nodeObject(run,id);
 const steps=run.steps?.[id]?[run.steps[id]]:object?values(run.steps).filter(s=>s.stage_activation_id===object.id):[];
 return run.attempts?.[id]||steps.flatMap(s=>s.attempt_ids||[]).map(a=>run.attempts?.[a]).filter(Boolean).at(-1)||null;
}
const artifactRefKey=ref=>JSON.stringify([ref.artifact_id||ref.id,ref.revision,ref.digest]);
function acceptedImplementationOutputs(run,descriptor) {
 const producer=descriptor?.producer;
 if(descriptor?.schema_ref?.id!=='aif:schema/implementation'||!run||!producer||producer.run_id!==run.id)return;
 const outputs=run.attempts?.[producer.attempt_id]?.accepted?.outputs;
 if(outputs?.implementation&&artifactRefKey(outputs.implementation)===artifactRefKey(descriptor))return outputs;
}
function artifactKind(schema,media='') {
 const names={
  'core:schema/workspace-tree-manifest':'Документ',
  'core:schema/git-diff':'Сохранённый diff',
  'aif:schema/implementation':'Коммиты',
  'aif:schema/merge-request':'Merge request',
  'aif:schema/pull-request':'Pull request',
  'aif:schema/gate-result':'Результат проверки',
  'aif:schema/test-run':'Отчёт тестов',
  'aif-evidence:schema/report':'Отчёт тестов',
  'aif:schema/challenge-findings':'Замечания',
  'aif:schema/task':'Задача',
  'aif:schema/warmup-handoff':'Контекст',
 };
 return names[schema]||(media.startsWith('text/')?'Документ':'Артефакт');
}
function stepArtifacts(run,attempt) {
 if(!attempt)return [];
 const definition=definitionBytes(run,run.steps?.[attempt.step_instance_id]?.definition_ref)||{};
 const envelope=parseMaybe(attempt.envelope)||{};
 const inputs=attempt.context?.inputs
  ?Object.fromEntries(Object.entries(attempt.context.inputs).map(([port,value])=>[port,value.ref]))
  :envelope.input_artifacts;
 return [['input',inputs,definition.inputs],['output',attempt.accepted?.outputs,definition.outputs||envelope.output_contracts]]
  .flatMap(([side,ports,contracts])=>Object.entries(ports||{}).sort(([a],[b])=>a.localeCompare(b)).flatMap(([port,ref])=>{
   if(!ref?.artifact_id||!ref.revision||!ref.digest)return [];
   const contract=contracts?.[port],schema=contract?.schema_ref?.id||'';
   return [{side,port,ref,schema,kind:artifactKind(schema,contract?.media_types?.[0]),key:JSON.stringify([side,port,artifactRefKey(ref)])}];
  }));
}
function attemptAttachmentRows(state,attempt) {
 const rows=state?.attachments?.attach||[];
 if(!attempt)return rows;
 const admitted=attempt.admitted?.utc;
 const beforeAdmission=time=>time&&admitted&&time.replace(/Z$/,'')<=admitted.replace(/Z$/,'');
 return rows.filter(row=>{
  if(!row.attempt_id||row.attempt_id===attempt.id)return true;
  if(row.visible_from_run_version>attempt.admitted_run_version)return false;
  const producer=state.run.attempts?.[row.attempt_id];
  if(row.output_port)return beforeAdmission((state.run.steps?.[producer?.step_instance_id]?.settled||producer?.settled)?.utc);
  if(row.publication)return state.run.artifact_publications?.some(p=>p.attempt_id===row.attempt_id&&artifactRefKey(p.artifact_ref)===artifactRefKey(row.parent)&&beforeAdmission(p.accepted.utc));
  return row.visible_from_run_version>0||beforeAdmission(producer?.settled?.utc);
 });
}
function sameDocument(before,after) {
 if(before?.schema_version!=='workspace-tree-manifest/1'||after?.schema_version!==before.schema_version||before.entrypoint!==after.entrypoint)return false;
 const files=tree=>Array.isArray(tree.files)&&tree.files.length&&tree.files.every(f=>f.path&&f.ref?.digest)?tree.files.map(f=>JSON.stringify([f.path,f.ref.digest])).sort():null;
 const a=files(before),b=files(after);
 return !!a&&!!b&&a.length===b.length&&a.every((file,i)=>file===b[i]);
}
function safeArtifactURL(value) {
 try {
  const url=new URL(value);
  return ['https:','http:'].includes(url.protocol)&&!url.username&&!url.password?url.href:'';
 } catch {return '';}
}
function runChatDevice(browser) {
 const mobile=browser.userAgentData?.mobile;
 if(typeof mobile==='boolean')return mobile?'phone':'desktop';
 const agent=browser.userAgent || '';
 if(/\b(iPhone|iPod|Windows Phone)\b|\bAndroid\b.*\bMobile\b/i.test(agent))return 'phone';
 if(/\b(Windows NT|Macintosh|X11|CrOS)\b/i.test(agent))return 'desktop';
 return 'unknown';
}
function runChatHref(saved,device) {
 if(typeof saved!=='string' || saved.length>4096 || /[\s\\\p{Cc}]/u.test(saved))return '';
 if(/^https:\/\/[^/?#@]+(?:[/?#]|$)/i.test(saved))return safeArtifactURL(saved)?saved:'';
 // Match the raw path before URL parsing can collapse dot segments. The
 // stored link may have an empty query or fragment under ValidRunChatURL.
 const thread=/^([A-Za-z]+):\/\/threads\/([A-Za-z0-9][A-Za-z0-9_.:-]{0,127})\??#?$/.exec(saved);
 if(!thread || thread[1].toLowerCase()!=='codex')return '';
 return device==='phone'?'https://chatgpt.com/codex/remote/thread/'+thread[2]:saved;
}
function progressHTML(row,asOf,interrupted=false) {
 if(interrupted && row && !row.settled)row={...row,state:'read_stale'};
 const v=progressView(row,asOf);if(!v)return '';
 return `<h4>Прогресс программы</h4><p><b>${esc(v.lead)}</b>${v.phase?`: ${esc(v.phase)}`:''}${v.counted?` · ${esc(v.counted.current)}${v.counted.total?' / '+esc(v.counted.total):''}`:''}${v.age!==null?` <span class="muted">· ${esc(v.age)} с на момент чтения</span>`:''}</p>${v.counted?.total?`<progress max="${esc(v.counted.total)}" value="${esc(v.counted.current)}"></progress>`:''}${v.message?`<p class="muted">${esc(v.message)}</p>`:''}${v.notes.map(n=>`<p class="muted">${esc(n)}</p>`).join('')}`;
}
const ms = n => n >= 86400000 ? `${Math.floor(n/86400000)} д ${Math.floor(n%86400000/3600000)} ч`
 : n >= 3600000 ? `${Math.floor(n/3600000)} ч ${Math.floor(n%3600000/60000)} мин`
 : n >= 60000 ? `${(n/60000).toFixed(1)} мин` : n >= 1000 ? `${(n/1000).toFixed(1)} с` : `${n} мс`;
function spreadPorts(edges,key,port) {
 const groups=new Map();for(const edge of edges){const group=groups.get(edge[key])||[];group.push(edge);groups.set(edge[key],group);}
 for(const group of groups.values())group.forEach((edge,index)=>edge[port]=(index-(group.length-1)/2)*14);
}
function duration(d,withReasons=false) {
 if(!d) return 'Не записано';
 const text = d.value_ms != null ? ms(d.value_ms) : d.estimate_ms != null ? `около ${ms(d.estimate_ms)}` : d.known_ms != null ? `не менее ${ms(d.known_ms)}` : label(d.quality || 'unknown');
 return `${text}${d.is_open ? ' · интервал открыт' : ''}${d.quality && d.quality !== 'measured' && (d.value_ms!=null || d.known_ms!=null || d.estimate_ms!=null) ? ' · '+label(d.quality) : ''}${withReasons && d.reasons?.length ? ' · '+d.reasons.map(label).join(', ') : ''}`;
}
const date = s => s ? new Date(s).toLocaleString('ru-RU') : 'Не записано';
function graphData(workflow, run, invocation, choices=[], inputValues={}) {
 const stages = workflow?.definition?.stages || {}, nodes = [], edges = [];
 const inv = run.invocations?.[invocation],states=executionProjection.monitorExecutionStates(run);
 const activations = values(run.activations).filter(a => (a.workflow_invocation_id || '') === (invocation || ''));
 for(const [id,stage] of Object.entries(stages)) {
  const actual = activations.filter(a=>a.stage_id===id);
  const recovery=invocation===run.root_workflow_invocation_id && run.recovery;
  const inherited=recovery && !!recovery.root_output_refs?.[id];
  const state = states.get(actual.at(-1)?.id) || actual.at(-1)?.status || (inherited?(recovery.frontier_action==='revalidate' && id===recovery.frontier_stage_id?'revalidated':'reused'):invocation==='__definition__' ? 'future' : ((inv?.ready_stages || run.ready_stages || []).includes(id) ? 'ready' : (inv?.settled || (!inv && run.settled)) ? 'not_taken' : 'future'));
  nodes.push({id,title:id,kind:stage.kind,state,actual,stage,visual:'future',reason:''});
  const add = (to,reason) => {if(typeof to==='string' && stages[to]) edges.push({from:id,to,label:reason});};
  for(const key of (stage.kind==='parallel' && stage.branches?.length ? [] : ['on','on_complete'])) for(const [reason,to] of Object.entries(stage[key] || {})) add(to,reason);
  for(const key of ['on_error','on_limit','on_event','on_timeout','default','on_unknown']) add(stage[key],key);
  for(const branch of stage.branches || []) {
   if(branch.next) add(branch.next,branch.id);
   if(branch.workflow_ref) {
    const branchID=id+' / '+branch.id;
    const children=values(run.invocations).filter(i=>i.branch_id===branch.id && actual.some(a=>i.caller_stage_activation_id===a.id));
    const child=children.at(-1);
    nodes.push({id:branchID,title:branch.id,kind:'call',state:states.get(child?.id)||child?.status||'future',ref:branch.workflow_ref,invocation:child?.id,stage:branch,visual:'future'});
    edges.push({from:id,to:branchID,label:'параллельно'});
    for(const [reason,to] of Object.entries(stage.on || stage.on_complete || {})) if(stages[to]) edges.push({from:branchID,to,label:'join · '+reason});
   }
  }
 }
 const decisions=new Map(choices.filter(c=>(c.workflow_invocation_id || '')===(invocation || '')).map(c=>[c.stage_id,c]));
 for(const [id,stage] of Object.entries(stages))if(stage.kind==='choice'&&!decisions.has(id)){const branches=stage.branches||[],known=branches.every(b=>{const p=b.predicate,v=p?.left?.ref;return p?.op==='eq'&&v?.from==='workflow_input'&&v.port&&p?.right?.kind==='literal'&&Object.hasOwn(inputValues,v.port);}),branch=branches.find(b=>{const p=b.predicate,v=p?.left?.ref;if(p?.op!=='eq'||v?.from!=='workflow_input'||!v.port||p?.right?.kind!=='literal')return false;try{return JSON.stringify(JSON.parse(inputValues[v.port]))===JSON.stringify(p.right.value);}catch{return false;}});if(branch)decisions.set(id,{stage_id:id,route:'branch',branch_id:branch.id,next_stage_id:branch.next});else if(known&&stage.default)decisions.set(id,{stage_id:id,route:'default',branch_id:'default',next_stage_id:stage.default});}
 for(const edge of edges) {const decision=decisions.get(edge.from);if(!decision)continue;const selected=decision.route==='branch'?decision.branch_id:decision.route;edge.unchosen=edge.to!==decision.next_stage_id || edge.label!==selected;if(edge.unchosen)edge.reason=`Выбран маршрут ${selected}${decision.next_stage_id?` → ${decision.next_stage_id}`:''}`;}
 const reachable=filtered=>{const found=new Set([workflow?.definition?.entry]),pending=[workflow?.definition?.entry];for(let i=0;i<pending.length;i++)for(const e of edges)if(e.from===pending[i] && (!filtered || !e.unchosen) && !found.has(e.to)){found.add(e.to);pending.push(e.to);}return found;};
 const all=reachable(false),chosen=reachable(true),byID=new Map(nodes.map(n=>[n.id,n])),skipped=new Map();
 for(const edge of edges)if(edge.unchosen)skipped.set(edge.to,edge.reason);
 for(const [id,reason] of skipped)for(const edge of edges)if(edge.from===id&&!skipped.has(edge.to))skipped.set(edge.to,reason);
 for(const node of nodes) {
  if(node.state==='reused' || node.state==='revalidated') {node.visual='completed';node.reason=node.state==='reused'?'Принято в исходном Run; повторно не исполнялось':'Сохранённые bytes прошли контракт новой версии без запуска процесса';}
  else if(node.invocation||node.actual?.length) node.visual=['completed','failed','cancelled'].includes(node.state)?'completed':'current';
  else if(all.has(node.id)&&!chosen.has(node.id)) {node.visual='skipped';node.reason=skipped.get(node.id)||'Причина пропуска не записана';node.state='skipped';}
  else if(node.state==='ready') {node.visual='reachable';node.reason='Подготовлен к выдаче Attempt';}
  else if(node.state==='not_taken') {node.visual='unknown';node.reason='Причина отсутствия исполнения не записана';}
 }
 // ponytail: a breadth-first layout handles cycles without a graph dependency; dense graphs remain scrollable.
 const rank = new Map(), queue = [];
 if(stages[workflow?.definition?.entry]) {rank.set(workflow.definition.entry,0);queue.push(workflow.definition.entry);}
 for(let i=0;i<queue.length;i++)for(const edge of edges.filter(e=>e.from===queue[i]&&!e.unchosen))if(!rank.has(edge.to)){rank.set(edge.to,rank.get(edge.from)+1);queue.push(edge.to);}
 const columns=new Map();for(const node of nodes){const column=rank.get(node.id)??0,group=columns.get(column)||[];group.push(node);columns.set(column,group);}
 let maxRank=0,maxY=0;
 for(const [column,group] of columns) {maxRank=Math.max(maxRank,column);group.sort((a,b)=>['completed','current','reachable','future','unknown','skipped'].indexOf(a.visual)-['completed','current','reachable','future','unknown','skipped'].indexOf(b.visual)||a.id.localeCompare(b.id));let main=0,side=0,terminal=0;for(const node of group){node.x=30+column*300;if(node.kind==='finish'||node.visual==='skipped')node.y=360+terminal++*100;else if(['completed','current','reachable'].includes(node.visual))node.y=105+main++*100;else node.y=245+side++*100;maxY=Math.max(maxY,node.y);}}
 for(const edge of edges) {const from=byID.get(edge.from),to=byID.get(edge.to);edge.path=!edge.unchosen&&['completed','current','reachable'].includes(from?.visual)&&['completed','current','reachable'].includes(to?.visual);edge.muted=!!edge.unchosen||['future','unknown','skipped'].includes(to?.visual);edge.route=edge.unchosen?'skipped':(rank.get(edge.to)??0)<=(rank.get(edge.from)??0)?'return':to?.kind==='finish'?'terminal':'forward';}
 spreadPorts(edges,'from','fromPort');spreadPorts(edges,'to','toPort');
 return {nodes,edges,width:Math.max(760,(maxRank+1)*300+50),height:Math.max(480,maxY+120)};
}
function definitionInvocation(run,id) {
 const definition=(run.definitions||[]).find(d=>parseMaybe(d.bytes)?.id===id),matches=values(run.invocations).filter(i=>i.workflow_ref?.digest===definition?.ref?.digest);
 return matches.length===1?matches[0].id:'__definition__';
}
function fileChanges(before,after) {
 if(!before || !after) return null;
 const left = new Map(before.files.map(f=>[f.path,f.ref?.digest])), right = new Map(after.files.map(f=>[f.path,f.ref?.digest]));
 return [...new Set([...left.keys(),...right.keys()])].sort().flatMap(path => !left.has(path) ? [{path,change:'Добавлен'}] : !right.has(path) ? [{path,change:'Удалён'}] : left.get(path)!==right.get(path) ? [{path,change:'Изменён'}] : []);
}
function nodeCard(graph,id,object,run) {
 const node=graph.nodes.find(n=>n.id===id);if(!node)return '';
 const list=(title,edges)=>`<div><small>${title}</small>${edges.length?`<ul>${edges.map(e=>`<li>${esc(e.label||'переход')} · ${esc(e.from===id?e.to:e.from)}${e.reason?` · ${esc(e.reason)}`:''}</li>`).join('')}</ul>`:'<p class="muted">Нет закреплённых переходов</p>'}</div>`;
 const inputs=Object.keys(object?.context?.inputs||node.stage?.input_bindings||{}),outputs=Object.keys(object?.accepted?.outputs||node.stage?.output_bindings||{});
 const incoming=graph.edges.filter(e=>e.to===id),attemptFor=e=>{const source=graph.nodes.find(n=>n.id===e.from);return values(run?.attempts).find(a=>a.step_instance_id===source?.actual?.at(-1)?.step_instance_id);};
 const arrived=incoming.find(e=>{const attempt=attemptFor(e);return attempt && (attempt.accepted?.verdict||attempt.candidate?.verdict)===e.label;})||incoming.find(e=>graph.nodes.find(n=>n.id===e.from)?.actual?.length),source=graph.nodes.find(n=>n.id===arrived?.from),attempt=arrived&&attemptFor(arrived),summary=attempt?.accepted?.summary||attempt?.candidate?.summary;
 const reason=arrived?`<div><small>Почему выбран этот переход</small><p>После ${esc(arrived.from)}: ${esc(label(arrived.label))}${summary?` — ${esc(summary)}`:''}</p></div>`:'';
 return `<section class="node-card"><div><small>Закреплённый узел</small><p>${esc(node.title)} · ${esc(label(node.kind))}</p></div><p>${badge(node.state)}${node.reason?` <span class="muted">${esc(node.reason)}</span>`:''}</p>${reason}${list('Входящие переходы',graph.edges.filter(e=>e.to===id))}${list('Исходящие переходы',graph.edges.filter(e=>e.from===id))}<div><small>Данные</small><p>${inputs.length?`Входы: ${esc(inputs.join(', '))}`:'Входы не записаны'}${outputs.length?` · Выходы: ${esc(outputs.join(', '))}`:''}</p></div></section>`;
}
const runKey = run => JSON.stringify([run.source,run.run_id]);
function runHash(source,run,params={}){
 const target=new URLSearchParams({source,run,...params});
 if(typeof location!=='undefined' && params.tab){
  const here=new URLSearchParams(location.hash.slice(1));
  if(here.get('source')===source && here.get('run')===run && here.has('cut') && !target.has('cut'))target.set('cut',here.get('cut'));
 }
 return '#'+target;
}
const runTabs = ['overview','artifacts','workflow','timeline','executors','facts','journal'];
const defaultCatalogueView = 'timeline';
const catalogueViews = [defaultCatalogueView,'related','related-newest','flat','board'];
const catalogueStatuses = ['ready','running','stopping','completed','failed','cancelled','uncertain'];
const catalogueFields = ['attention','q','project','status','executor','from','to','view','sort'];
function catalogueAddress(search) {
 const input=new URLSearchParams(search), params=new URLSearchParams();
 for(const name of catalogueFields){
  const value=input.get(name);
  if(!value)continue;
  if(name==='attention' && value!=='decision')continue;
  if(name==='view' && !catalogueViews.includes(value))continue;
  if(name==='status' && !catalogueStatuses.includes(value))continue;
  if(name==='sort' && !['created','oldest','status'].includes(value))continue;
  if((name==='from' || name==='to') && (!/^\d{4}-\d{2}-\d{2}$/.test(value) || !Number.isFinite(Date.parse(value)) || new Date(value).toISOString().slice(0,10)!==value))continue;
  params.set(name,value);
 }
 const page=/^\d+$/.test(input.get('page')||'')?Number(input.get('page')):1;
 if(Number.isSafeInteger(page) && page>1 && page<=100000000)params.set('page',page);
 return params;
}
function validCatalogueDates(from,to){
 return !from || !to || from<=to;
}
function currentRuns(rows) {
 const latest=new Map();
 for(const run of rows){
  const key=runKey(run), previous=latest.get(key);
  if(!previous || run.run_version>previous.run_version ||
   (run.run_version===previous.run_version && run.event_sequence>previous.event_sequence))latest.set(key,run);
 }
 return [...latest.values()].sort((a,b)=>(Date.parse(b.last_observed||'')||0)-(Date.parse(a.last_observed||'')||0) ||
  a.source.localeCompare(b.source) || a.run_id.localeCompare(b.run_id)).slice(0,2);
}
const programsIn = run => values(run?.attempts).filter(a=>!a.session && a.process);
function matchingProgress(progress,programs) {
 if(!progress)return null;
 const known=new Map(programs.map(a=>[a.id,a]));
 return {...progress,attempts:(progress.attempts||[]).flatMap(row=>{
  const attempt=known.get(row.attempt_id);
  if(!attempt)return [];
  if(!attempt.settled || row.settled)return [row];
  return [{...row,settled:true,attempt_status:attempt.status}];
 })};
}
function observedProgress(progress,programs,stale=false) {
 const matched=matchingProgress(progress,programs);
 if(!matched)return '';
 const running=new Set(programs.filter(a=>!a.settled).map(a=>a.id));
 const recent=matched.attempts.filter(a=>!running.size || running.has(a.attempt_id));
 const rows=running.size?recent:recent.filter(a=>a.phase).sort((a,b)=>String(b.observed||'').localeCompare(String(a.observed||''))).slice(0,1);
 return rows.map(row=>`<section class="observed-progress">${rows.length>1?`<small>Attempt ${esc(short(row.attempt_id))}</small>`:''}${progressHTML(row,matched.as_of?.utc,stale)}</section>`).join('');
}
function relatedTitle(run,depth) {
 const relation=run.fork_source_run_id?(run.fork_reason==='project continuation'?'Продолжение':run.fork_reason==='recover_failed_stage'?'Восстановление':run.fork_reason==='resume_stopped_run'?'Возобновление':'Производный Run'):'';
 const missing=run.missing_parent?`<span class="missing-parent">Исходный Run недоступен: ${esc(run.fork_source_run_id)}</span>`:'';
 const context=run.context?'<span class="run-context">Контекст поиска</span>':'';
 const count=run.children?`${run.descendants} связанных Run · ${run.matches} совпадений в ветви`:'';
 return `<div class="run-lineage ${depth?'is-child':''}" data-run-depth="${depth}">${run.children?`<button type="button" class="run-expand" data-expand="${esc(runKey(run))}" data-focus="toggle:${esc(runKey(run))}" aria-expanded="${expandedRuns.has(runKey(run))}" aria-label="${expandedRuns.has(runKey(run))?'Свернуть':'Развернуть'} связанные Run (${run.descendants})">${expandedRuns.has(runKey(run))?'▾':'▸'}</button>`:'<span class="run-expand-spacer" aria-hidden="true"></span>'}<div>${relation?`<span class="run-relation">${relation}</span>`:''}${context}${missing}<a data-focus="${esc(runKey(run))}" href="${esc(runHash(run.source,run.run_id))}">${esc(runLabel(run) || 'Название задачи не записано')}</a>${count?`<small>${esc(count)}</small>`:''}<small>${esc(run.run_id)}</small>${run.error?`<p class="error">${esc(run.error)}</p>`:''}</div></div>`;
}
function outcomeBadge(run,detailWork=false) {
 const question=run.reason?.question || run.branch_facts?.reason?.question || run.board?.category==='decision' || run.pending_decision;
 const tone=question?'needs_answer':run.outcome || (run.status==='completed'?'recorded':run.status);
 const waitsForHost=run.board?.category==='waiting' && run.board.reasons?.some(reason=>reason.code==='host');
 const runningCaption=waitsForHost?'В работе · ждёт хоста':'В работе';
 const caption=tone==='running'?runningCaption:tone==='succeeded'?'Успешно':tone==='recorded'?label(run.status):label(tone);
 let marker=detailWork && tone==='running'?'<span class="detail-work-dot" aria-hidden="true"></span>':'';
 let attributes=run.run_id?' data-status-run="'+esc(run.run_id)+'"':'';
 if(tone==='running' && run.run_id && !run.error)marker='<span class="catalogue-state-dot" aria-hidden="true"></span>';
 if(tone==='running' && run.board?.category==='working' && !run.error && Number.isSafeInteger(run.event_sequence)){
  marker='<span class="catalogue-work-dot catalogue-state-dot" aria-hidden="true"></span>';
  if(run.board.reasons?.some(r=>r.code==='host_taken'))attributes+=' data-host-taken';
  else if(run.source && run.board.reasons?.some(r=>r.code==='started')){
   attributes+=' data-working-key="'+esc(runKey(run))+'"';
  }
  attributes+=' data-work-event="'+run.event_sequence+'"';
 }
 return badge(tone,caption,attributes,marker);
}
const roundForms={one:'раунд',few:'раунда',many:'раундов',other:'раунда'};
const roundPlural=new Intl.PluralRules('ru');
function stagePositionHTML(position) {
 const stages=position?.stages;
 if(!stages?.length)return '';
 const prefix={current:stages.length===1?'Шаг':'Шаги',question:'Спрашивает',finished:'Финиш',stopped:'Остановка',parent:'У родителя'}[position.kind];
 if(!prefix)return '';
 return '<span class="run-stage-position">'+prefix+' · '+esc(stages.join(', '))+'</span>';
}
function branchStatus(source,branch,forked){
 const review=branch.review;
 const reviewFix=review && ['aif','aif-profiled'].some(pkg=>review.final_step===pkg+':step/fix' && review.review_step===pkg+':step/review');
 const fixed=branch.reason?.code==='repeat_limit' && reviewFix && review.gate_schema==='aif:schema/gate-result' && review.before_schema==='aif:schema/implementation' && review.after_schema==='aif:schema/implementation';
 const why=branch.reason, question=why?.question, success=branch.status==='completed' && branch.outcome==='succeeded';
 const target=success?{action:'facts'}:why || {action:'facts'};
 const action=question?'Ответить':success?'Открыть результат':why?.code==='decision'?'Открыть решения':why?'Показать причину':'Открыть результат';
 const text=success?(why?.text || (branch.run_count>1?'Продолжение завершилось успешно':'')):fixed?'Последнее исправление принято, повторное ревью не записано':why?.text || (branch.outcome==='partial'?'Причина не записана':'');
 const counts=[branch.run_count+' Run'];
 if(branch.rounds>0)counts.push(branch.rounds+' '+roundForms[roundPlural.select(branch.rounds)]);
 const limit=question && branch.used_rounds>0 && branch.limit>0?'Использованы '+branch.used_rounds+' из '+branch.limit+' раундов':'';
 const relation=branch.fork_reason==='project continuation'?'Продолжение':branch.fork_reason==='recover_failed_stage'?'Восстановление':branch.fork_reason==='resume_stopped_run'?'Возобновление':'Производный Run';
 const summary=forked?'<small>'+esc(relation+' · '+short(branch.run_id))+'</small>':'';
 const result=fixed?'<a class="branch-result" href="'+esc(runHash(source,branch.run_id,{tab:'artifacts',node:review.attempt}))+'">Результат исправления</a>':'';
 return '<div class="branch-outcome">'+summary+outcomeBadge(branch)+' '+stagePositionHTML(branch.stage_position)+' <small>'+esc(counts.join(' · '))+'</small>'+(limit?'<p>'+esc(limit)+'</p>':'')+(text?'<p>'+esc(text)+'</p>':'')+'<a data-focus="'+esc(source+':'+branch.run_id+':branch')+'" href="'+esc(reasonLink(source,branch.run_id,target))+'">'+action+'</a>'+result+'</div>';
}
function currentQuestionStatus(run){
 const facts=run.branch_facts;
 if(!facts?.reason?.question)return '';
 return branchStatus(run.source,{...facts,stage_position:run.showQuestionStage?run.stage_position:null,run_id:run.run_id,status:run.status,outcome:run.outcome,run_count:1,used_rounds:facts.rounds},false);
}
function runStatus(run,depth=0) {
 if(run.branch_outcomes?.length && !expandedRuns.has(runKey(run))){
  const own=depth>0?'<small>Этот Run · '+esc(label(run.status))+(run.outcome?' · '+esc(label(run.outcome)):'')+'</small>':'';
  const isLeaf=run.branch_outcomes.some(branch=>branch.run_id===run.run_id);
  const question=isLeaf?'':currentQuestionStatus(run);
  const intermediate=(run.branch_questions || []).map(q=>'<small>Вопрос Run · '+esc(short(q.run_id))+'</small>'+currentQuestionStatus({...q,source:run.source,showQuestionStage:true})).join('');
  const outcomes=run.branch_outcomes.map(b=>branchStatus(run.source,b,run.branch_outcomes.length>1)).join('');
  return own+(isLeaf?'':stagePositionHTML(run.stage_position))+(question?'<small>Вопрос этого Run</small>'+question:'')+intermediate+outcomes;
 }

 const tip=run.latest_descendant;
 const handed=run.status==='running' && run.active_attempts>0 && run.active_attempts===run.awaiting_hosts;
 const current=currentQuestionStatus(run) || `${tip?'<small>Этот Run</small>':''}${outcomeBadge(run)}${handed?'<small>Задания выданы хосту</small>':''}${run.outcome?`<small>Outcome: ${esc(run.outcome)}</small>`:''}`;
 const ownPosition=stagePositionHTML(run.stage_position);
 if(!tip)return current+ownPosition;
 const hash=new URLSearchParams({source:run.source,run:tip.run_id});
 return `${current}${ownPosition}<div class="branch-tip"><small>Последний производный Run · ${esc(date(tip.last_observed))}</small><a href="#${esc(hash)}">${outcomeBadge(tip)} ${stagePositionHTML(tip.stage_position)} <span>${esc(short(tip.run_id))}</span></a><small>Состояние: ${esc(label(tip.status))}</small></div>`;
}
const expandedRuns = new Set();
// What a step was handed and what is expected of it, read only from the stored
// Run. Nothing is inferred from the current project, profile or catalog: a fact
// the Run does not hold is returned as null and shown as not recorded.
const answerSources={actor:'ответ владельца при запуске',project_default:'значение проекта по умолчанию',package_default:'значение пакета по умолчанию',autonomous_policy:'автономная политика',unanswered:'ещё без ответа',launch:'указано при запуске'};
const questionBases={decision:'объявленное решение Run',input:'вход шага',instructions:'инструкции шага',person:'человек в сессии',judgement:'решение агента'};
const sameValue=(a,b)=>JSON.stringify(a)===JSON.stringify(b);
function definitionBytes(run,ref) {return parseMaybe((run.definitions||[]).find(d=>ref && d.ref?.digest===ref.digest)?.bytes);}
function activationWorkflow(run,activation) {const ref=run.invocations?.[activation?.workflow_invocation_id]?.workflow_ref||run.workflow_ref;return definitionBytes(run,ref)||parseMaybe(run.workflow);}
function catalogDecision(run,id) {return (run.decision_catalog?.decisions||[]).find(d=>d.id===id);}
function choiceTitle(definition,value) {return (definition?.choices||[]).find(c=>sameValue(c.value,value))?.title||null;}
function stateNumber(run) {return Number(/^core-state\/(\d+)$/.exec(run?.schema_version||'')?.[1]||0);}
function stepReceipt(run,attempt) {
 const activation=run.activations?.[attempt.stage_activation_id],stageID=activation?.stage_id||'';
 const stage=activationWorkflow(run,activation)?.definition?.stages?.[stageID]||{};
 const step=run.steps?.[attempt.step_instance_id],definition=definitionBytes(run,step?.definition_ref)||{};
 const inputs=Object.keys({...(definition.inputs||{}),...(attempt.context?.inputs||{})}).sort().map(port=>{
  const given=attempt.context?.inputs?.[port],binding=stage.input_bindings?.[port];
  const origin=binding?.from==='workflow_input'?{kind:'workflow_input',port:binding.port}:binding?.from==='stage_output'?{kind:'stage_output',stage:binding.stage_id,port:binding.port}:binding?{kind:binding.from}:null;
  return {port,ref:given?.ref||null,origin};
 });
 const session=attempt.session||null;
 let decisions=null;
 if(session?.decision_context){
  const catalog=run.decision_catalog?.decisions||[];
  decisions=Object.entries(session.decision_context).map(([name,value])=>{
   const d=name==='core:package_profile'?catalog.find(x=>x.destination?.kind==='package_profile'):catalog.find(x=>x.destination?.kind==='session_context'&&x.destination?.name===name);
   const record=[...(run.decision_ledger||[])].reverse().find(r=>r.definition_id===d?.id&&(!r.attempt_id||r.attempt_id===attempt.id));
   return {name,id:d?.id||name,title:d?.title||name,phase:d?.phase||'',value,choice:choiceTitle(d,value),source:name==='core:package_profile'?run.decision_sheet?.profile_source:record?.source||null,during:!!record?.attempt_id};
  });
 }
 const refs=session?.skill_refs||[definition.instructions_ref,...(definition.context_refs||[])].filter(Boolean);
 const texts=refs.map(ref=>{const resource=(run.context_resources||[]).find(x=>x.ref?.digest===ref.digest);return {ref,role:ref.digest===definition.instructions_ref?.digest?'instructions':'context',text:resource?.bytes??null};});
 const expects={outputs:Object.entries(definition.outputs||{}).map(([port,o])=>({port,schema:o.schema_ref?.id||o.format||'',requiredFor:o.required_for||[]})),verdicts:Object.keys(stage.on||{}),effect:definition.effects||null,externalWrite:definition.external_write||null,trees:(session?.workspace_trees||[]).map(t=>t.capture?.path||t.output_port).filter(Boolean)};
 const asked=(run.decision_ledger||[]).filter(r=>r.attempt_id===attempt.id).map(r=>{const d=catalogDecision(run,r.definition_id);return {id:r.definition_id,title:d?.title||r.definition_id,options:(d?.choices||[]).map(c=>c.title),value:r.value,choice:choiceTitle(d,r.value),status:r.status,source:r.source,requested:r.requested?.utc||'',answered:r.status==='pending'?'':r.observed?.utc||''};});
 const pending=run.pending_decision?.attempt_id===attempt.id?run.pending_decision.decision_id:'';
 // A report is owed from state 41; before it no list was kept, which is not
 // the same as a host saying there were no questions.
 const reported=attempt.question_report?attempt.question_report.questions:null;
 return {stage:stageID,program:!session,inputs,decisions,texts,expects,asked,pending,reported,reportsKept:stateNumber(run)>=41};
}
const missingRunTaskTitle='Название задачи не записано';
// Use the same saved title sources as the Run catalog.
function runLabel(run){return run?.run_name || run?.subject || '';}
function runTaskTitle(inputValues,brief,fallback=missingRunTaskTitle){
 const subject=brief?.subject;
 if(typeof subject==='string' && subject)return subject;
 const task=inputValues?.task?.title;
 return (typeof task==='string' && task.trim()) || fallback;
}
// Launch inputs and every decision of the sealed sheet, with who gave each
// answer. A decision the profile excludes is named as such, not left out.
function launchInputs(run,inputValues={}) {
 const configured=run.effective_configuration?.inputs||{};
 const inputs=Object.entries(inputValues||{}).map(([port,value])=>({port,value,source:configured[port]?.source||'launch'}));
 const sheet=run.decision_sheet,records=sheet?.records||[];
 const decisions=(run.decision_catalog?.decisions||[]).map(d=>{
  const record=records.find(r=>r.definition_id===d.id)||[...(run.decision_ledger||[])].reverse().find(r=>r.definition_id===d.id&&r.status!=='pending');
  const profiles=d.when?.profiles,answers=d.when?.answers||{};
  const excluded=!record&&((profiles&&!profiles.includes(sheet?.package_profile))||Object.entries(answers).some(([id,want])=>!records.some(r=>r.definition_id===id&&sameValue(r.value,want))));
  const value=d.destination?.kind==='package_profile'&&!record?sheet?.package_profile:record?.value;
  return {id:d.id,title:d.title,phase:d.phase,answered:!!record||d.destination?.kind==='package_profile'&&!!sheet,value,choice:choiceTitle(d,value),source:record?.source||(d.destination?.kind==='package_profile'?sheet?.profile_source:null),excluded};
 });
 return {inputs,decisions,profile:sheet?.package_profile||'',profileSource:sheet?.profile_source||'',policy:sheet?.decision_policy||''};
}
// Where the Run's time went, from the timing tree the engine computed. Nothing
// here subtracts observations: every number is one the calculator published.
const amount=d=>d?.value_ms??d?.estimate_ms??d?.known_ms??null;
function timeBreakdown(timing) {
 const root=timing?.root,metrics=root?.metrics||{};
 if(!metrics.idle)return null;
 const categories=[['host_work_sum','Работа агентов'],['host_pickup_sum','Ожидание, пока агент возьмёт задание'],['decision_wait_sum','Ожидание ответа на вопрос'],['executor_sum','Работа программ'],['check_executor_sum','Проверки'],['idle','Ничего не выполнялось']]
  .map(([key,title])=>({key,title,d:metrics[key]})).filter(c=>c.d&&c.d.quality!=='not_applicable');
 const stages=new Map();
 for(const invocation of root.children||[])for(const node of invocation.children||[]){
  if(node.kind!=='stage_activation'||node.stage_kind==='finish')continue;
  const row=stages.get(node.stage_id)||{stage:node.stage_id,count:0,ms:0,agentMs:0,unknown:false};
  row.count++;const value=amount(node.metrics?.elapsed);if(value==null)row.unknown=true;else row.ms+=value;
  const agent=amount(node.metrics?.host_work_sum);if(agent!=null)row.agentMs+=agent;
  stages.set(node.stage_id,row);
 }
 return {elapsed:metrics.elapsed,categories,stages:[...stages.values()].sort((a,b)=>b.ms-a.ms)};
}
// The exclusive resources this Run sealed, with who holds each now. Holders
// come from the authority's capacity read and name attempts of any Run.
function resourceRows(run,capacity) {
 const byName=new Map();
 for(const [stage,names] of Object.entries(run.stage_resources||{}))for(const name of names){const r=byName.get(name)||{name,limit:run.resource_limits?.[name]??null,stages:[]};r.stages.push(stage);byName.set(name,r);}
 return [...byName.values()].sort((a,b)=>a.name.localeCompare(b.name)).map(r=>({...r,stages:r.stages.sort(),holders:capacity?.resources?(capacity.resources[r.name]||[]).map(attempt=>({attempt,run:capacity.held?.[attempt]||'',mine:!!run.attempts?.[attempt]})):null}));
}
function attemptPhases(node,assisted) {
 const m={...(node?.metrics||{})};
 // An assisted attempt has no process, so its executor time is not a phase of it.
 if(assisted)delete m.executor_time;
 return [['host_pickup','Ждал, пока агент возьмёт задание'],['host_work','Агент работал'],['decision_wait','Ждал ответа на вопрос'],['executor_time','Программа работала'],['result_to_acceptance','Приёмка результата']]
  .map(([key,title])=>({key,title,d:m[key]})).filter(p=>p.d&&p.d.quality!=='not_applicable');
}
function isRelatedView(view) { return view==='timeline' || view==='related' || view==='related-newest'; }
const boardColumns=[['work','Работа и готовые стадии',['working','ready']],['waiting','Ответ, хост или сигнал',['decision','waiting']],['resource','Ожидание ресурса',['resource']],['stopped','Остановка или неопределённость',['stopped']],['terminal','Завершённые Run',['terminal']],['unknown','Причина неизвестна',['unknown']]];
function boardAction(board) {
 const actions={terminal:'Просмотреть результат',uncertain:'Разобрать неопределённость',restricted:'Проверить ограничения',guarded:'Проверить условие допуска',resume_required:'Проверить возобновление',waiting_decision:'Открыть вопрос',active:'Открыть исполнение',check:'Открыть проверку',acceptance:'Открыть приёмку',publication_checks:'Открыть проверки публикации',cancel:'Проверить завершение отмены',session_resume:'Проверить повторный допуск',stage:'Открыть готовую стадию'};
 return actions[board?.next_action]||(board?.category==='working'?'Открыть исполнение':board?.category==='waiting'?'Открыть задание или ожидание':'Уточнить состояние по журналу');
}
const reasonPriority=['disconnected','unresolved','cancelling','stop','restricted','guarded','resume_required','branch_cancel','branch_resume','decision','resource_busy','admission','signal'];
function reasonRank(reason){
 const rank=reasonPriority.indexOf(reason.code);
 return rank<0?reasonPriority.length:rank;
}
function reasonText(reason){
 if(reason.code==='attempt_deadline_expired')return 'Истёк срок попытки';
 if(reason.code==='terminal')return 'Исполнение завершено';
 return reason.text || 'Причина не установлена по текущим данным';
}
function matchesDecision(record,identity){
 if(!record || record.definition_id!==identity.decision || record.definition_digest!==identity.decision_digest)return false;
 if(identity.decision_activation)return !identity.decision_attempt && record.owner_target?.stage_activation_id===identity.decision_activation && !!identity.decision_record;
 return !record.owner_target && record.attempt_id===identity.decision_attempt;
}
function exactDecision(run,identity){
 const {decision,decision_attempt,decision_digest}=identity;
 if(!decision || !decision_digest)return null;
 if(identity.decision_activation){
  if(decision_attempt || !run.activations?.[identity.decision_activation] || !identity.decision_record)return null;
 }else if(!decision_attempt || !run.attempts?.[decision_attempt])return null;
 const ledger=run.decision_ledger||[];
 if(identity.decision_record!=null){
  if(!/^[1-9]\d*$/.test(identity.decision_record))return null;
  const index=Number(identity.decision_record)-1,record=ledger[index];
  if(!matchesDecision(record,identity))return null;
  if(record.status==='pending' && ledger.some((other,i)=>i!==index && other.status==='pending' && matchesDecision(other,identity)))return null;
  return record;
 }
 const records=ledger.filter(record=>matchesDecision(record,identity));
 return records.length===1?records[0]:null;
}
function pendingDecisionTarget(run){
 const pending=run.pending_decision;
 if(!pending)return null;
 const identity={decision:pending.decision_id,decision_digest:pending.definition_digest};
 if(pending.owner_target){
  identity.decision_activation=pending.owner_target.stage_activation_id;
  identity.decision_record=String(pending.owner_target.record_number);
  return exactDecision(run,identity)?.status==='pending'?identity:null;
 }
 identity.decision_attempt=pending.attempt_id;
 const ledger=run.decision_ledger||[];
 const index=ledger.findIndex(r=>r.status==='pending' && matchesDecision(r,identity));
 if(index<0)return null;
 identity.decision_record=String(index+1);
 return exactDecision(run,identity)?.status==='pending'?identity:null;
}
function decisionRoute(params){
 const keys=['decision','decision_attempt','decision_activation','decision_digest','decision_record'];
 return keys.some(key=>params.has(key))?Object.fromEntries(keys.map(key=>[key,params.get(key)])):null;
}
function questionNotice(run,source,attemptID,heading='Нужен ответ'){
 const question=pendingDecisionTarget(run);
 if(terminalStatuses.includes(run.status) || !question || (attemptID && question.decision_attempt!==attemptID))return '';
 const activation=question.decision_activation || attemptActivation(run,run.attempts?.[question.decision_attempt]);
 const stage=stageScope(run,run.activations?.[activation],run.attempts?.[question.decision_attempt]);
 const title=catalogDecision(run,question.decision)?.title || question.decision;
 const href=reasonLink(source,run.id,{action:'facts',question});
 return `<div class="question-notice"><span><b>${esc(heading)}${stage?' · '+esc(stage):''}</b> ${esc(title)}</span><a href="${esc(href)}" data-focus="question:${esc(question.decision_activation || question.decision_attempt)}">Открыть вопрос</a></div>`;
}
function decisionDetailsHTML(run,requested,historical=false,epic=false){
 const identity=requested || pendingDecisionTarget(run);
 if(!identity && !run.pending_decision)return '';
 const record=identity && exactDecision(run,identity);
 if(!record)return '<section class="decision-target" id="decision-target" tabindex="-1"><h4>Точная запись вопроса недоступна</h4><p>Доступные записи находятся в разделе «Решения».</p></section>';
 const definition=catalogDecision(run,record.definition_id);
 const choices=definition?.choices || [];
 const status=({pending:'Ожидается ответ',answered:'Ответ записан',closed:'Вопрос закрыт',cancelled:'Вопрос отменён',expired:'Срок ответа истёк',excluded:'Не применяется'})[record.status] || 'Состояние вопроса не установлено';
 const answer=record.status==='answered'?(choiceTitle(definition,record.value) || JSON.stringify(record.value)):null;
 const channel=record.status==='pending'
  ? (historical?'Это сохранённый вопрос. Проверьте текущий Run перед ответом.':epic?'Выберите ответ ниже или ответьте в привязанном чате задачи. Pri-Fly примет ответ после подтверждения хоста.':'Ответьте ниже или через команду prifly run decision … answer.')
  : '';
 const target=record.owner_target;
 const ownerDetails=target?`<p>Действие · ${esc(target.action_ref.id)}</p><p>Результат · <code>${esc(target.target_label || target.target_ref.digest)}</code></p><p>Отчёт · <code>${esc(target.report_ref.digest)}</code></p>`:'';
 return `<section class="decision-target" id="decision-target" tabindex="-1"><h4>${esc(definition?.title || record.definition_id)}</h4><p><strong>${status}</strong>${answer?' · '+esc(answer):''}</p>${definition?.description?`<p>${esc(definition.description)}</p>`:''}${ownerDetails}${choices.length?`<p>Варианты ответа</p><ul>${choices.map(choice=>`<li>${esc(choice.title)}</li>`).join('')}</ul>`:''}${channel?`<p class="muted">${esc(channel)}</p>`:''}</section>`;
}
function diagnosticBelongs(run,attempt,diagnostic){
 return attempt && diagnostic.attempt_id===attempt.id &&
  (!diagnostic.run_id || diagnostic.run_id===run.id) &&
  (!diagnostic.stage_activation_id || diagnostic.stage_activation_id===attempt.stage_activation_id);
}
function attemptDiagnosticsHTML(run,attempt,source){
 if(!attempt)return '';
 const errors=(run.diagnostics || []).filter(diagnostic=>diagnostic.severity==='error' && diagnosticBelongs(run,attempt,diagnostic));
 if(!errors.length && attempt.status!=='failed')return '';
 const body=errors.length?errors.map(diagnostic=>`<p>${esc(reasonText({code:diagnostic.code,text:diagnostic.message}))} <code>${esc(diagnostic.code)}</code></p>`).join(''):
  `<p>Причина ошибки не установлена по текущим данным.</p><a href="${esc(runHash(source,run.id,{tab:'facts',focus:'1'}))}">Открыть результаты и решения</a>`;
 return `<section class="attempt-diagnostic"><h4>Причина ошибки попытки</h4>${body}</section>`;
}
function reasonLink(source,id,reason){
 const tab=runTabs.includes(reason.action)?reason.action:'facts';
 const target={tab,focus:'1'};
 const node=reason.attempt_id || reason.stage_activation_id;
 if(tab==='workflow' && node){
  target.node=node;
  if(reason.workflow_invocation_id)target.invocation=reason.workflow_invocation_id;
 }
 if(tab==='facts' && reason.question)Object.assign(target,reason.question);
 if(tab==='journal' && Number.isSafeInteger(reason.event_seq) && reason.event_seq>0)target.event=reason.event_seq;
 return runHash(source,id,target);
}
function reasonsHTML(reasons,source,id,action,compact=false,groupID){
 const ordered=reasons.filter(r=>r.code!=='terminal').sort((a,b)=>reasonRank(a)-reasonRank(b));
 const [primary,...rest]=ordered;
 const reason=primary || reasons.find(r=>r.code==='terminal') || {text:'Причина текущего состояния не записана',action:'facts'};
 const area={workflow:reason.attempt_id?'Открыть задание':reason.stage_activation_id?'Открыть стадию':'Открыть схему и шаги',facts:'Открыть результаты и решения',journal:'Открыть журнал'};
 const key=source+':'+id+(groupID?':'+groupID:'');
 const show=r=>esc(reasonText(r))+(r.code==='attempt_deadline_expired'?' <code>attempt_deadline_expired</code>':'')+(r.scope?` <small>${esc(r.scope)}</small>`:'');
 const linkText=reason.code==='decision'?(reason.question?'Открыть вопрос':'Открыть решения'):action || area[reason.action] || 'Открыть результаты и решения';
 const primaryText=reasonText(reason);
 const characters=Array.from(primaryText);
 const main=characters.length>180
  ? `<details data-key="${esc(key+':long-reason')}"><summary>${esc(characters.slice(0,175).join(''))}…</summary><p>${show(reason)}</p></details>`
  : `<p>${show(reason)}</p>`;
 return `<div class="run-explanation">${compact && reason.code==='result'?'':main}<a data-focus="${esc(key+':reason')}" href="${esc(reasonLink(source,id,reason))}">${esc(linkText)}</a>${rest.length?`<details data-key="${esc(key+':reasons')}"><summary data-focus="${esc(key+':reasons')}">Другие причины · ${rest.length}</summary><ul class="board-reasons">${rest.map(r=>`<li><a href="${esc(reasonLink(source,id,r))}">${show(r)}</a></li>`).join('')}</ul></details>`:''}</div>`;
}
function listReasons(run){
 return (run.board?.reasons || []).map(reason=>{
  const stage=run.board.stages?.find(s=>s.stage_activation_id===reason.stage_activation_id && reason.stage_activation_id);
  const shown=reason.code==='decision' && run.branch_facts?.reason?.code==='decision'?run.branch_facts.reason:reason;
  return {...shown,scope:[...(stage?.branches || []),stage?.stage_id].filter(Boolean).join(' / ')};
 });
}
function readyStageResource(run,activation,capacity){
 const limited=(run.stage_resources?.[activation.stage_id]||[]).filter(name=>run.resource_limits?.[name]>0);
 if(limited.length&&!capacity)return {code:'resource_unconfirmed',text:'Доступность ресурса ещё не подтверждена: '+limited.join(', ')};
 const blocked=limited.filter(name=>(capacity?.resources?.[name]?.length||0)>=run.resource_limits[name]);
 if(blocked.length)return {code:'resource_busy',text:'По данным о ресурсах занято: '+blocked.join(', ')};
 return null;
}
function detailReasons(run,capacity){
 const reasons=[];
 const add=(code,text,action='facts',scope='',target={})=>{
  const attempt=run.attempts?.[target.attempt_id];
  const activation=run.activations?.[attemptActivation(run,attempt) || target.stage_activation_id];
  scope=stageScope(run,activation,attempt)||scope;
  reasons.push({code,text,action,scope,...target,...(activation?.workflow_invocation_id?{workflow_invocation_id:activation.workflow_invocation_id}:{})});
 };
 if(run.status==='completed'){
  add('result',run.outcome==='partial'?'Записан частичный результат':'Run завершён');
  return reasons;
 }
 if(run.status==='cancelled'){
  add('result','Отмена завершена','journal');
  return reasons;
 }
 if(run.status==='failed'){
  const current=(run.diagnostics || []).filter(d=>{
   const attempt=run.attempts?.[d.attempt_id];
   const step=run.steps?.[attempt?.step_instance_id];
   return d.severity==='error' && attempt?.status==='failed' && step?.status==='failed' &&
    step?.attempt_ids?.at(-1)===attempt.id &&
    diagnosticBelongs(run,attempt,d);
  });
  if(current.length===1)add(current[0].code,current[0].message,'workflow','',{attempt_id:current[0].attempt_id});
  else add('unknown','Причина ошибки не установлена по текущим данным','journal');
  return reasons;
 }
 if(run.has_unresolved_effects || run.status==='uncertain')add('unresolved','Исход обязательств не установлен');
 if(run.cancel_requested || run.status==='stopping')add('cancelling','Запрошена отмена; завершение ещё не записано','journal');
 if(run.resume_required)add('resume_required','Требуется явное возобновление');
 for(const stop of (run.stops || []).filter(s=>s.status==='active'))add('stop',stop.reason,'facts',stop.scope_id);
 if(run.pending_decision){
  const pending=run.pending_decision, question=pendingDecisionTarget(run);
  const title=catalogDecision(run,pending.decision_id)?.title || pending.decision_id;
  const scope=run.activations?.[pending.owner_target?.stage_activation_id || run.attempts?.[pending.attempt_id]?.stage_activation_id]?.stage_id || '';
  add('decision','Ожидается ответ: '+title,'facts',scope,question?{question}:{});
 }
 for(const attempt of values(run.attempts).filter(a=>!a.settled)){
  if(attempt.session?.host_state==='waiting_decision' && run.pending_decision?.attempt_id===attempt.id)continue;
  const role=executionRole(attempt);
  const code=({waiting_decision:'decision',waiting_admission:'admission'})[attempt.session?.host_state] || attempt.session?.host_state || 'attempt';
  add(code,role.state || 'Начало исполнения не подтверждено','workflow',run.activations?.[attempt.stage_activation_id]?.stage_id || attempt.id,{attempt_id:attempt.id});
 }
 for(const wait of values(run.wait_registrations).filter(w=>w.status==='active'))add('signal','Стадия ожидает сигнал','facts',wait.target_stage_id,{stage_activation_id:wait.activation_id});
 if(Object.hasOwn(capacity?.waiting || {},run.id))add('admission','Run ожидает допуска');
 for(const activation of readyWork(run)){
  const resource=readyStageResource(run,activation,capacity);
  if(resource)add(resource.code,resource.text,'workflow',activation.stage_id,{stage_activation_id:activation.id});
  else add('ready','Стадия готова к выдаче','workflow',activation.stage_id,{stage_activation_id:activation.id});
 }
 return reasons;
}
function boardCardHTML(run,sources=[]) {
 const source=sources.find(s=>s.id===run.source),board=run.board;
 const link=(text,tab='overview',id=run.run_id,extra={})=>`<a href="${esc(runHash(run.source,id,{tab,...extra}))}">${esc(text)}</a>`;
 const stages=(board?.stages||[]).map(s=>`<li>${link(s.stage_id||'Стадия не записана','workflow',run.run_id,{...(s.workflow_invocation_id?{invocation:s.workflow_invocation_id}:{}),...(s.stage_activation_id?{node:s.stage_activation_id}:{})})} <span>${esc(s.status)}</span>${s.branches?.length?`<div class="board-branches">Ветвь: ${esc(s.branches.join(' / '))}</div>`:''}<small>${esc(s.workflow_invocation_id)}</small>${(s.attempts||[]).map(a=>`<small>${esc(a.attempt_id)} · ${esc(a.status)}${a.host_state?' · '+esc(a.host_state):''}</small>`).join('')}</li>`).join('');

 const parent=run.fork_source_run_id?`<p>Источник: ${link(run.fork_source_run_id,'facts',run.fork_source_run_id)}<small>${esc(run.fork_reason||'Тип связи не записан')}${run.fork_source_available?'':' · источник вне прочитанного каталога'}</small></p>`:'<p class="muted">Связь с исходным Run не записана</p>';
 const children=(run.related_runs||[]).map(child=>`<li>${link(child.run_id,'facts',child.run_id)} · ${esc(child.status)}${child.outcome?' / '+esc(child.outcome):''}</li>`).join('');
 const error=run.error||source?.error,question=currentQuestionStatus(run);
 return `<article class="board-card" data-run-key="${esc(runKey(run))}" data-run-id="${esc(run.run_id)}"><h3>${link(runLabel(run)||'Название задачи не записано')}</h3>${question||`<p>${outcomeBadge(run)}${run.outcome?` <b>Outcome: ${esc(run.outcome)}</b>`:''}</p>`}${stagePositionHTML(run.stage_position)}${error?`<p class="error" role="status">Устаревшие данные: ${esc(error)}</p>`:''}${question?'':reasonsHTML(listReasons(run),run.source,run.run_id,boardAction(board))}<details data-key="board-meta:${esc(runKey(run))}"><summary>Сведения о Run</summary><small>${esc(run.run_id)} · ${esc(run.source)}</small><p>${esc(run.project_title||run.project_fallback||'Имя не записано')}${!run.project_title?'<small>Локальное имя · fallback</small>':''}<small>${esc(run.workflow_id)} · ${esc(run.project)}</small><small>${esc(run.root)}</small></p></details>${stages?`<h4>Активные стадии и ветви</h4><ul class="board-stages">${stages}</ul>`:''}${parent}${children?`<h4>Производные Run</h4><ul>${children}</ul>`:''}<nav aria-label="Подробности Run">${link('Схема','workflow',run.run_id,{graph_mode:'scheme'})} · ${link('Результаты и решения','facts')} · ${link('Журнал','journal')}</nav><small>v${esc(run.run_version??'?')} · e${esc(run.event_sequence??'?')} · authority cut ${esc(board?.cut??'?')}</small></article>`;
}
function boardHTML(runs,sources=[]) {
 if(!runs.length)return '<p class="empty">В выбранной выборке нет Run. Измените фильтры или проверьте сведения о хранилищах.</p>';
 const groups=boardColumns.map(([id,title,categories])=>({id,title,cards:runs.filter(run=>{
  const category=run.board?.category;
  return categories.includes(boardColumns.some(column=>column[2].includes(category))?category:'unknown');
 })}));
 const jumps=groups.filter(group=>group.cards.length).map(({id,title,cards})=>`<button type="button" data-column="${id}" data-focus="jump-${id}" aria-controls="board-${id}">${esc(title)} · ${cards.length}</button>`).join('');
 return '<nav class="board-jumps" aria-label="Колонки на этой странице">'+jumps+'</nav><p class="muted board-note">Текущая страница · одна карточка на Run.</p><div class="board-grid" data-scroll="board">'+groups.map(({id,title,cards})=>{
  return `<section id="board-${id}" class="board-column${cards.length?'':' is-empty'}" tabindex="0" data-scroll="board-column-${id}" data-category="${id}" aria-label="${esc(title)}"><h2>${esc(title)} <span>${cards.length}</span></h2>${cards.map(r=>boardCardHTML(r,sources)).join('')}${!cards.length?'<p class="muted">На этой странице нет Run</p>':''}</section>`;
 }).join('')+'</div>';
}
function positionNewGraph(box,key,active){
 if(!box.clientHeight || box.dataset.graphView===key)return;
 box.dataset.graphView=key;
 if(!active.length)return;
 const pad=parseFloat(getComputedStyle(box).paddingTop)||0;
 const ys=active.map(n=>n.y),xs=active.map(n=>n.x);
 box.scrollTop=pad+(Math.min(...ys)+Math.max(...ys)+78)/2-box.clientHeight/2;
 box.scrollLeft=pad+(Math.min(...xs)+Math.max(...xs)+230)/2-box.clientWidth/2;
}
// A host records acceptance independently of the local driver. Its waiting
// session stops representing work as soon as it reports, disconnects or asks.
function activeWorkAttempts(view){
 const run=view.run;
 if(run.settled || run.pending_decision || run.status!=='running')return [];
 return values(run.attempts).filter(a=>{
  if(a.settled)return false;
  if(a.session)return a.session.host_state==='awaiting_host' && a.session.taken && !a.session.reported;
  return view.driver_live && a.process && a.started && a.status==='running';
 });
}
function mrApprovalHTML(mr,stale,request) {
 if(!mr)return '';
 const href=safeArtifactURL(mr.url);
 if(!href)return '';
 const status=mr.merged===true?'merged':request||mr.status;
 const message=({
  sending:'Передаём одобрение в чат…',
  dispatching:'Отправка началась. Если сообщение не появилось, проверьте чат Run.',
  queued:'Одобрение в очереди чата. Результат слияния появится в чате Run.',
  merged:'MR смержен',
  unknown:'Исход отправки неизвестен. Проверьте чат Run.',
  retry:'Codex не запустился. Можно повторить отправку.',
  changed:'Run, MR или чат изменился. Обновите страницу перед одобрением.',
  failed:'Монитор не подтвердил отправку. Проверьте текущее состояние Run.'
 })[status]||'';
 const canApprove=!!mr.token&&!['sending','queued','unknown','merged'].includes(status);
 const chat=typeof mr.chat_url==='string'&&/^codex:\/\/threads\/[0-9a-f-]{36}$/.test(mr.chat_url)
  ?`<a href="${esc(mr.chat_url)}">Открыть чат Run</a>`:'';

 return `<div class="mr-approval">
  <p><strong>${mr.token?'Ожидает проверки':'Одобрение MR'}</strong> · <a href="${esc(href)}" target="_blank" rel="noopener noreferrer">GitLab MR !${esc(mr.iid)}</a> → <code>${esc(mr.target_branch)}</code></p>
  <p>Коммит <code>${esc(mr.head)}</code></p>
  ${canApprove||status==='sending'?`<button type="button" data-approve-mr data-focus="approve-mr" ${stale||status==='sending'?'disabled':''}>Одобрить MR</button>`:''}
  ${chat}
  <p role="status"${message?'':' hidden'}>${esc(message)}</p>
 </div>`;
}

if(typeof module !== 'undefined') module.exports = {mrApprovalHTML,attemptAttachmentRows,stagePath,stageScope,resultHeading,stagePositionHTML,activeWorkAttempts,stepArtifacts,artifactRefKey,acceptedImplementationOutputs,sameDocument,safeArtifactURL,runChatDevice,runChatHref,exactDecision,pendingDecisionTarget,decisionDetailsHTML,attemptDiagnosticsHTML,reasonLink,positionNewGraph,runKey,catalogueAddress,validCatalogueDates,currentRuns,matchingProgress,observedProgress,runHash,boardHTML,boardCardHTML,detailReasons,listReasons,reasonsHTML,isRelatedView,esc,label,duration,graphData,definitionInvocation,fileChanges,nodeCard,executionRole,activityRows,runTaskTitle,progressView,progressHTML,outputHTML,inertText,receivedAttempt,partialCause,nowHTML,executionCounts,relatedTitle,expandedRuns,runStatus,stepReceipt,launchInputs,timeBreakdown,attemptPhases,resourceRows};
if(typeof document !== 'undefined') {
const $ = id => document.getElementById(id);
const personalView=window.priflyPersonal;
const chatDevice=runChatDevice(navigator);
let visibleReads=new AbortController();
function updateMessage(node,text){
 if(node.textContent!==text)node.textContent=text;
}
function runStatusChanged(previous,next){
 return previous && (previous.status!==next.status || previous.outcome!==next.outcome);
}
function signalStatusChange(badge){
 if(!badge || !runningMotionAllowed())return;
 badge.animate?.([{opacity:0.65,transform:'translateY(2px)'},{opacity:1,transform:'translateY(0)'}],
  {duration:200,easing:'cubic-bezier(0.23, 1, 0.32, 1)'});
}
function pulseWorkMarker(dot){
 dot?.animate?.([{opacity:0.48,transform:'scale(.85)'},{opacity:1,transform:'scale(1.45)',offset:0.5},{opacity:1,transform:'scale(1)'}],
  {duration:1050,easing:'ease-in-out'});
}
function pulseObservedWork(){
 if(!runningMotionAllowed() || !$('detail').hasAttribute('data-live-work'))return;
 for(const dot of $('detail').querySelectorAll('.detail-work-dot, .stage-live-dot, .timeline-live-tip')){
  if(!dot.getClientRects().length)continue;
  if(dot.classList.contains('timeline-live-tip')){
   dot.animate?.([{opacity:0.45},{opacity:1}],{duration:1000,easing:'ease-out'});
  }else pulseWorkMarker(dot);
 }
}
const catalogueStatusReads=new WeakMap();
function signalCatalogueStatuses(box){
 const previous=catalogueStatusReads.get(box),scope=generation,states=new Map();
 for(const badge of box.querySelectorAll('[data-status-run], .family-answer')){
  const row=badge.closest('[data-run-key],[data-current-key]');
  if(!row)continue;
  const answerLink=badge.classList.contains('family-answer');
  const id=answerLink?badge.getAttribute('href'):badge.dataset.statusRun;
  const key=JSON.stringify([row.dataset.runKey||row.dataset.currentKey,id,answerLink]);
  if(states.has(key))continue;
  const question=answerLink || badge.classList.contains('needs_answer');
  const state={tone:badge.className,event:Number(badge.dataset.workEvent)};
  states.set(key,state);
  if(previous?.scope!==scope || !runningMotionAllowed())continue;
  const before=previous.states.get(key);
  const target=badge.closest('.family-state') || badge;
  if((!before && !question) || !target.getClientRects().length)continue;
  if(question && before?.tone!==state.tone){
   target.animate?.([{transform:'scale(1)'},{transform:'scale(1.055)',offset:0.36},{transform:'scale(1)'}],
    {duration:480,easing:'ease-out'});
  }else if(before && before.tone!==state.tone)signalStatusChange(target);
  else if(before && !badge.hasAttribute('data-host-taken') && !badge.dataset.workingKey && state.event>before.event){
   badge.querySelector('.catalogue-work-dot')?.animate?.([{opacity:0.65},{opacity:1}],{duration:420,easing:'ease-out'});
  }
 }
 catalogueStatusReads.set(box,{scope,states});
}
// The catalogue can retain a recorded start after a driver exits. Confirm only
// visible program Runs, sharing one read when two views show the same Run.
const workReads=new Set();
function pulseCatalogueWork(g){
 if(!runningMotionAllowed() || listFailed || g!==generation)return;
 const groups=new Map();
 for(const badge of $('run-list').querySelectorAll('[data-working-key], [data-host-taken]')){
  const rect=badge.getBoundingClientRect();
  if(!rect.height || rect.bottom<=0 || rect.top>=innerHeight)continue;
  if(badge.hasAttribute('data-host-taken')){
   pulseWorkMarker(badge.querySelector('.catalogue-work-dot'));
   continue;
  }
  const key=badge.dataset.workingKey;
  if(!groups.has(key))groups.set(key,[]);
  groups.get(key).push(badge);
 }
 for(const [key,badges] of groups){
  if(workReads.has(key))continue;
  const [source,id]=JSON.parse(key);
  workReads.add(key);
  get('/api/progress',{source,id}).then(view=>{
   if(g!==generation || listFailed || !runningMotionAllowed() || view.run_id!==id || !view.driver_live)return;
   if(!view.attempts?.some(a=>a.attempt_status==='running' && !a.settled))return;
   for(const badge of badges){
    if(badge.isConnected)pulseWorkMarker(badge.querySelector('.catalogue-work-dot'));
   }
  }).catch(()=>{}).finally(()=>workReads.delete(key));
 }
}
function runningMotionAllowed(){
 return !document.hidden && !matchMedia('(prefers-reduced-motion: reduce)').matches;
}
function enterScreen(panel){
 if(runningMotionAllowed())panel.animate?.([{opacity:0.8,transform:'translateY(3px)'},{opacity:1,transform:'none'}],
  {duration:160,easing:'cubic-bezier(0.23, 1, 0.32, 1)'});
}
function finishReadRetry(button,target){
 if(document.activeElement===button)target.focus();
 button.hidden=true;
}
$('skip-run').onclick=event=>{
 event.preventDefault();
 document.querySelector('#detail .tabs button[aria-pressed="true"]')?.focus();
};
let selected='',source='',generation=0,page=1,pages=1,state=null,nodeID='',invocation='',definition='',tab='overview',stamp='',filterTimer,revealed='';
let observing=false,readingList=false,detailFlight=null,detailAux=new Set(),focusRoute='',restoreTreeFocus='';
let familyOpen=false;
let selectedRead={at:null,stale:false},eventView='recent',eventCursor=0,eventMore=false,eventPending=true,eventKey='',recentKey='';
let listScroll=0,listPositions=new Map(),listFocus=null,maintenanceBusy=false,storageBusy=false;
let expandSearch=false;
const childPages=new Map(),childCache=new Map();
const artifactCache=new Map(),fileCache=new Map();
const fileKey=a=>source+selected+nodeID+JSON.stringify(a?.accepted?.outputs || {});
const form=$('filters');
const query = () => {
 const params=new URLSearchParams(new FormData(form));
 if(isRelatedView(params.get('view')))params.delete('sort');
 else if(form.elements.sort.value)params.set('sort',form.elements.sort.value);
 return params;
};
const route = () => new URLSearchParams(location.hash.slice(1));
const familyView=monitorFamilies.create({get,esc,label,date,short,runHash,runKey,outcomeBadge,stagePositionHTML,branchStatus,currentQuestionStatus,listReasons,reasonsHTML,boardAction,reasonLink,preserve,params:listParams});
let historyCut=null;
const sliceParams=()=>historyCut===null?{}:{cut:historyCut};
const monitorHistory=createMonitorHistory({
 historyBox:$('run-history'),timelineBox:$('run-timeline'),esc,label,date,duration,
 readIndex:(after,through,signal)=>get('/api/history',{source,id:selected,after,...(through===undefined?{}:{through})},signal),
 navigate:(cut,replace)=>{
  const h=route();h.delete('focus');
  if(cut===null)h.delete('cut');else h.set('cut',cut);
  if(replace){history.replaceState(history.state,'','#'+h);useRoute();}else goTo('#'+h);
 },
 link:row=>runHash(source,selected,{tab:row.attemptNumber?'artifacts':'workflow',node:row.id,invocation:row.invocation,focus:'1',...(route().get('embedded')==='1'?{embedded:'1'}:{})})
});
// Keep the page boundary fixed while the operator browses older events.
let workPage=null;
function showScheme(){
 const h=route();
 return h.get('graph_mode')==='scheme' || h.has('node') || h.has('invocation') || h.has('definition');
}
function chooseWorkMode(scheme){
 const h=route();
 for(const key of ['node','definition','invocation','focus'])h.delete(key);
 if(scheme)h.set('graph_mode','scheme');else h.delete('graph_mode');
 goTo('#'+h);
}
$('work-history-mode').onclick=()=>chooseWorkMode(false);
$('work-scheme-mode').onclick=()=>chooseWorkMode(true);
function drawWorkHistory(){
 if(!workPage || !state)return;
 const page=workPage;
 const rows=workHistoryRows(state.run,page.events,stagePath,label,catalogDecision,state,page.joins);
 const bounds=new Map();
 const touch=(id,index)=>{
  if(!id)return;
  const range=bounds.get(id)||[index,index];
  range[1]=index;bounds.set(id,range);
 };
 rows.forEach((row,index)=>{
  // An event without a recorded owner gets its own point, with no connecting line.
  touch(row.branch || row,index);
  for(const connected of row.connections)touch(connected,index);
 });
 // Reuse the column after its branch ends. Compress only the spacing
 // between simultaneous branches on deep runs, keeping every recorded line.
 const laneEnds=[],positions=new Map(),starts=new Map(),ends=new Map();
 function boundary(map,index,lane){
  if(!map.has(index))map.set(index,[]);
  map.get(index).push(lane);
 }
 for(const [id,[first,last]] of bounds){
  let lane=laneEnds.findIndex(end=>end<first);
  if(lane<0)lane=laneEnds.length;
  positions.set(id,lane);laneEnds[lane]=last;
  boundary(starts,first,[lane,first,last]);boundary(ends,last,lane);
 }
 const laneCount=laneEnds.length,railSize=Math.min(8,Math.max(1,laneCount));
 const pitch=(railSize*10+8)/Math.max(1,laneCount),radius=Math.min(4,pitch/3);
 const laneX=lane=>(lane+.5)*100/laneCount+'%';
 const activeLanes=new Map();
 const body=rows.map((row,index)=>{
  const e=row.event,lane=positions.get(row.branch || row);
  for(const [lane,first,last] of starts.get(index)||[])activeLanes.set(lane,[first,last]);
  const lines=Array.from(activeLanes,([lane,[first,last]])=>{
   if(first===last)return '';
   const x=laneX(lane);
   const joinsHere=first===index && e.type==='stage.join_decided' && row.connections.some(id=>positions.get(id)===lane);
   return '<line data-lane="'+(lane%3)+'" x1="'+x+'" x2="'+x+'" y1="'+(joinsHere?'80%':index===first?'50%':'0')+'" y2="'+(index===last?'50%':'100%')+'"/>';
  }).join('');
  for(const lane of ends.get(index)||[])activeLanes.delete(lane);
  const fork=row.connections.map(id=>{
   const from=positions.get(id),join=e.type==='stage.join_decided';
   return '<line class="work-connection" data-lane="'+(from%3)+'" x1="'+laneX(from)+'" x2="'+laneX(lane)+'" y1="'+(join?'80%':'50%')+'" y2="50%"/>';
  }).join('');
  const mark=row.branch?'data-lane="'+(lane%3)+'"':'class="unplaced"';
  const dot='<circle '+mark+' cx="'+laneX(lane)+'" cy="50%" r="'+radius+'"/>';
  const rail='<span class="work-rail" aria-hidden="true" data-lanes="'+railSize+'"><svg>'+lines+fork+dot+'</svg></span>';
  const parts=row.parts,deep=parts.length>3;
  const context=deep?[parts[0],'…',...parts.slice(-2)].join(' / '):row.context || (row.title==='Записано событие'?e.type:row.branch?'Запуск':'Ветвь не указана');
  const time=row.time?date(row.time):'Время неизвестно';
  const details=e.shared?' · общий снимок':'';
  const target=runHash(source,selected,{tab:'overview',cut:e.cut,focus:'1',...(route().get('embedded')==='1'?{embedded:'1'}:{})});
  const key=esc(e.seq+':'+(row.id||row.title));
  const link='data-focus="work:'+key+'" href="'+esc(target)+'"';
  const pathDetails=deep?'<details class="work-path" data-key="path:'+key+'"><summary data-focus="path:'+key+'">Полный путь ветви</summary><ol>'+parts.map(part=>'<li>'+esc(part)+'</li>').join('')+'</ol></details>':'';
  const title=deep && e.available?'<a '+link+'>'+esc(row.title)+'</a>':esc(row.title);
  const content=rail+'<div class="work-caption"><strong>'+title+'</strong><small>'+esc(context)+'</small>'+pathDetails+'</div>'+badge(row.statusKey,row.status)+'<small>'+esc(time)+details+(e.available?'':' · снимок недоступен')+'</small>';
  const entry=deep || !e.available?'<div class="work-row">'+content+'</div>':'<a class="work-row" '+link+'>'+content+'</a>';
  if(!e.available)return entry;
  const journal=runHash(source,selected,{tab:'journal',event:e.seq,cut:e.cut,focus:'1',...(route().get('embedded')==='1'?{embedded:'1'}:{})});
  return '<div class="work-entry">'+entry+'<a class="work-source" data-focus="event:'+key+'" href="'+esc(journal)+'" aria-label="Запись журнала '+esc(e.seq)+'">#'+esc(e.seq)+'</a></div>';
 }).join('');
 preserve($('work-rows'),body+(page.error?'<p role="status">Не удалось прочитать историю.</p>':!rows.length?'<p class="muted">'+(page.loading?'Читаем историю…':'Записи истории недоступны для этого запуска.')+'</p>':''));
 $('work-more').hidden=page.loading || (!page.more && !page.error);
 $('work-more').textContent=page.error?'Повторить чтение':'Предыдущие события';
 $('work-refresh').hidden=historyCut!==null || state.event_sequence<=page.head;
}
// The aggregate artifact is immutable and names the selected branches even
// for older Runs. Open it only when its final decision enters the history page.
async function readHistoryJoins(page,events,run){
 for(const event of events){
  const d=event.data;
  if(event.type!=='stage.join_decided' || d?.route!=='satisfied' || page.joins.has(d.id))continue;
  const progress=run.activations?.[d.stage_activation_id]?.parallel;
  if(!progress?.results_ref || progress.last_decision?.id!==d.id)continue;
  try{
   const artifact=await get('/api/artifact',{source,...progress.results_ref,full:'1'},page.controller.signal);
   const manifest=JSON.parse(artifact.content);
   const ids=selectedHistoryBranches(run,d,manifest);
   if(ids)page.joins.set(d.id,ids);
  }catch{if(page.controller.signal.aborted)return;}
 }
}

async function loadWorkHistory(){
 const page=workPage;
 if(!page || page.loading)return;
 page.loading=true;page.error=false;drawWorkHistory();
 try{
  const reply=await get('/api/history-events',{source,id:selected,through:page.next},page.controller.signal);
  if(workPage!==page)return;
  await readHistoryJoins(page,reply.events,state.run);
  if(workPage!==page)return;
  page.events.push(...reply.events);
  page.more=reply.more && reply.events.length>0;
  if(page.more)page.next=reply.events.at(-1).seq-1;
 }catch{if(!page.controller.signal.aborted)page.error=true;}
 finally{page.loading=false;if(workPage===page)drawWorkHistory();}
}
function resetWorkHistory(){
 workPage?.controller.abort();workPage=null;
}
function renderWorkMode(){
 const scheme=showScheme();
 $('work-history-mode').setAttribute('aria-pressed',String(!scheme));
 $('work-scheme-mode').setAttribute('aria-pressed',String(scheme));
 $('work-history').hidden=scheme;$('graph-surface').hidden=!scheme;
 $('execution-tree').parentElement.hidden=!scheme;
 if(!scheme){
  if(!workPage){
   const head=state.event_sequence;
   workPage={head,next:head,events:[],joins:new Map(),controller:new AbortController()};
   loadWorkHistory();
  }else drawWorkHistory();
 }
 return scheme;
}
$('work-more').onclick=loadWorkHistory;
$('work-refresh').onclick=()=>{resetWorkHistory();renderWorkMode();};
function renderRunTimeline(view){monitorHistory.timeline(view,new Set(activeWorkAttempts(view).map(a=>a.id)));}
const endpoint = path => new URL(path.slice(1),new URL('.',location.href));
async function get(path,params={},signal) {
 const url=endpoint(path);url.search=new URLSearchParams(params);
 const signals=[visibleReads.signal,AbortSignal.timeout(15000)];if(signal)signals.push(signal);
 const response=await fetch(url,{signal:AbortSignal.any(signals)});
 if(!response.ok) throw new Error((await response.text()).slice(0,1200));
 return response.json();
}
function syncCatalogueAddress() {
 if(!validCatalogueDates(form.elements.from.value,form.elements.to.value))return;
 const url=new URL(location.href),params=catalogueAddress(listParams());
 if(params.get('view')===defaultCatalogueView)params.delete('view');
 for(const name of [...catalogueFields,'page'])url.searchParams.delete(name);
 for(const [name,value] of params)url.searchParams.set(name,value);
 if(url.href!==location.href)history.replaceState(history.state,'',url);
}
function setFiltersOpen(open) {
 $('catalogue-filter-fields').hidden=!open;
 $('filter-summary').setAttribute('aria-expanded',String(open));
}
function restoreCatalogueAddress() {
 const params=catalogueAddress(location.search);
 for(const name of catalogueFields){
  const field=form.elements[name],value=params.get(name)||(name==='view'?defaultCatalogueView:'');
  if(field.tagName==='SELECT' && value && ![...field.options].some(o=>o.value===value))field.add(new Option(name==='status'?label(value):value,value));
  field.value=value;
 }
 page=Number(params.get('page'))||1;
 if(!validateDateRange()){
  setFiltersOpen(true);
  if(!listSnapshot)preserve($('runs'),'<tr><td colspan="5">Исправьте диапазон дат, чтобы открыть список Run.</td></tr>');
 }
}
function setCatalogueView(kind) {
 form.elements.attention.value=kind==='attention'?'decision':'';
 const presets={attention:['flat',''],done:['flat','completed'],current:['flat',$('current-state').value],recent:['flat',''],failed:['flat','failed'],history:[defaultCatalogueView,'']};
 const [view,status]=presets[kind];
 if(status && ![...form.elements.status.options].some(o=>o.value===status))form.elements.status.add(new Option(label(status),status));
 form.elements.view.value=view;
 form.elements.status.value=status;
 form.elements.sort.value='';
 changeCatalogue();
}
function renderCatalogueControls() {
 const {view,status,sort}=form.elements;
 const selectedFilters=['project','status','executor','from','to'].filter(name=>form.elements[name].value).length
  +Number(view.value!==defaultCatalogueView)+Number(Boolean(sort.value) && !isRelatedView(view.value));
 updateMessage($('filter-count'),selectedFilters?String(selectedFilters):'');
 const preset=form.elements.attention.value==='decision'?'attention':sort.value?'':view.value==='flat'?(['running','stopping'].includes(status.value)?'current':status.value==='failed'?'failed':status.value==='completed'?'done':status.value?'':'recent'):isRelatedView(view.value)?'history':'';
 $('current-status').hidden=preset!=='current';
 if(preset==='current')$('current-state').value=status.value;
 for(const button of $('catalog-views').querySelectorAll('[data-view]'))button.setAttribute('aria-pressed',String(button.dataset.view===preset));
 for(const suffix of ['','-top']){
  $('page'+suffix).textContent=pages?`${page} / ${pages}`:'';
  $('previous'+suffix).disabled=page<=1;
  $('next'+suffix).disabled=page>=pages;
 }
}
function validateDateRange(){
 const valid=validCatalogueDates(form.elements.from.value,form.elements.to.value);
 const error=$('date-range-error');
 const message=valid?'':'Конец диапазона должен быть не раньше начала.';
 if(error.textContent!==message)error.textContent=message;
 error.hidden=valid;
 form.elements.to.setCustomValidity(message);
 if(valid)form.elements.to.removeAttribute('aria-invalid');
 else form.elements.to.setAttribute('aria-invalid','true');
 return valid;
}
function changeCatalogue(debounce=false){
 clearTimeout(filterTimer);filterTimer=null;
 generation++;
 if(!validateDateRange()){
  if(listSnapshot)updateMessage($('connection'),'Показана последняя корректная выборка.');
  return;
 }
 const apply=()=>{
  filterTimer=null;page=1;expandSearch=true;
  syncCatalogueAddress();prepareListRead(listParams());renderCatalogueControls();
  schedule();
 };
 if(debounce)filterTimer=setTimeout(apply,200);
 else apply();
}

const pinStorage='prifly-full-observation/1';
const pins=new Map();
const titles=new Map();
const sourceNames=new Map();
function restorePins() {
 try{
  const pairs=JSON.parse(sessionStorage.getItem(pinStorage));
  if(!Array.isArray(pairs))return;
  for(const pair of pairs){
   if(pins.size>=2)break;
   if(typeof pair?.source!=='string' || !pair.source || typeof pair.run_id!=='string' || !pair.run_id)continue;
   const key=runKey(pair);
   if(!pins.has(key))pins.set(key,{source:pair.source,run_id:pair.run_id});
  }
 }catch{}
}
function pinControl(source,id,title='') {
 const pair={source,run_id:id},key=runKey(pair);
 return `<button type="button" data-pin="${esc(key)}" data-source="${esc(source)}" data-run="${esc(id)}" data-title="${esc(title)}" data-focus="${esc('pin:'+key)}" aria-label="${esc((pins.has(key)?'Снять закрепление: ':'Закрепить: ')+(title||short(id)))}">${pins.has(key)?'Снять':'Закрепить'}</button>`;
}
function togglePin(source,id,title) {
 const pair={source,run_id:id},key=runKey(pair);
 if(pins.has(key)){cancelPinReads(pins.get(key));pins.delete(key);titles.delete(key);}
 else if(pins.size<2)pins.set(key,pair);
 else{
  const box=observing?'observation-message':selected?'pin-message':'catalogue-message';
  $(box).textContent='Снимите одно из двух закреплений, чтобы добавить этот Run.';
  return;
 }
 if(pins.has(key) && title && title!=='Название задачи не записано')titles.set(key,title);
 for(const id of ['observation-message','pin-message','catalogue-message'])$(id).textContent='';
 try{sessionStorage.setItem(pinStorage,JSON.stringify([...pins.values()].map(({source,run_id})=>({source,run_id}))));}catch{}
 updatePinControls();
 if(observing)refreshPins();
}
function updatePinControls() {
 $('pin-count').textContent=pins.size;
 $('observe-link').setAttribute('aria-current',observing?'page':'false');
 $('observation-count').textContent=`Закреплено ${pins.size} из 2`;
 $('no-pins').hidden=!!pins.size;
 const control=$('pin-run');
 control.hidden=!selected || !source;
 control.textContent=pins.has(runKey({source,run_id:selected}))?'Снять закрепление':'Закрепить';
 // Re-render only the catalogue preview that owns pin controls.
 if(!selected && !observing && currentRead)renderCurrent();
 if(observing)renderPins();
}
function rememberSource(run){
 const name=run.project_title || run.project_fallback;
 if(name)sourceNames.set(run.source,name);
}
function renderCurrent(){
 if(!currentRead)return;
 const {rows,counts,partial}=currentRead;
 $('current').hidden=!(rows.length || partial);
 $('current-counts').textContent=counts.join(' · ')+(partial?' · выборка неполная':'');
 preserve($('current-runs'),rows.map(run=>{
  const title=runLabel(run)||'Run '+short(run.run_id);
  if(runLabel(run) && pins.has(runKey(run)))titles.set(runKey(run),runLabel(run));
  rememberSource(run);
  return `<article class="observation-card current-run" data-current-key="${esc(runKey(run))}"><div class="observation-heading"><h3><a href="${esc(runHash(run.source,run.run_id,{tab:'overview'}))}">${esc(title)}</a></h3>${runStatus(run)}</div><small>${esc([run.project_title||run.project_fallback,runLabel(run)?short(run.run_id):''].filter(Boolean).join(' · '))}</small>${run.error?'<p class="error">Данные источника устарели.</p>':''}${pinControl(run.source,run.run_id,runLabel(run)||'')}</article>`;
 }).join('') || '<p class="muted">Текущие Run не прочитаны.</p>');
 signalCatalogueStatuses($('current-runs'));
}
let currentRead=null;
async function refreshCurrent(params,g) {
 const results=await Promise.allSettled(['running','stopping'].map(status=>{
  const search=new URLSearchParams(params);
  search.set('view','flat');search.set('status',status);search.delete('page');search.delete('sort');
  return get('/api/runs',search);
 }));
 if(g!==generation)return;
 const rows=[],counts=[];
 let partial=false,truncated=false;
 for(const [i,result] of results.entries()){
  const name=i?'останавливается':'в работе или ожидании';
  if(result.status==='rejected'){partial=true;counts.push(`${name}: недоступно`);continue;}
  const data=result.value;
  truncated ||= data.filtered>data.runs.length;
  counts.push(`${data.filtered} ${name}`);
  rows.push(...data.runs);
  partial ||= data.discovery.scanning || data.sources.some(s=>s.error || !s.indexed);
 }
 const preview=currentRuns(rows);
 if(truncated || new Set(rows.map(runKey)).size>preview.length)counts.push(`показано ${preview.length}`);
 // Retain the compact preview only when it adds information or an unavailable source matters.
 currentRead={rows:preview,counts,partial};
 renderCurrent();
}

function snapshotReadHTML(at,stale) {
 return `<span>${stale?'Последнее успешное чтение':'Чтение Run'}: <time>${esc(date(at))}</time></span>`;
}
function renderPins() {
 syncComparison();
 for(const card of [...$('pinned-runs').children])if(!pins.has(card.dataset.pinKey))card.remove();
 for(const [key,pin] of pins){
  let card=[...$('pinned-runs').children].find(el=>el.dataset.pinKey===key);
  if(!card){card=document.createElement('article');card.className='observation-card pinned-run';card.dataset.pinKey=key;card.dataset.runId=pin.run_id;card.dataset.source=pin.source;$('pinned-runs').append(card);}
  const run=pin.view?.run,title=pin.title||titles.get(key)||'Название задачи не прочитано';
  const outcome=run?.outcome;
  const activity=run?activityRows(run,null,null).filter(row=>!row.run):[];
  const rows=activity.map(row=>{
   const attempt=run.attempts?.[row.node],stage=run.activations?.[attempt?.stage_activation_id||row.node]?.stage_id;
   const activity=attempt?.process?executionRole(attempt).state:row.detail;
   return `<li><b>${esc(stage||row.title)}</b> · ${esc(activity)}</li>`;
  });
  const origin=run?.project_title || sourceNames.get(pin.source) || 'Источник '+short(pin.source);
  const main=run?`<div>${outcomeBadge(run)}${outcome?` · ${esc(label(run.status))}`:''}</div>${activity.length?`<ul class="observation-activity">${rows.join('')}</ul>`:terminalStatuses.includes(run.status)?'':'<p class="muted">Текущая стадия не записана.</p>'}`:'<p class="muted">Снимок Run ещё не прочитан.</p>';
  const reasons=run?detailReasons(run,null).filter(reason=>run.status==='failed' || reasonPriority.includes(reason.code) || reason.code==='awaiting_host'):[];
  const explanation=reasons.length?(pin.error?'<small>Последняя известная причина</small>':'')+reasonsHTML(reasons,pin.source,pin.run_id):'';
  const error=pin.error?`<p class="error">${esc(readStatus(!!run,'прогон'))}</p>`:'';
  const progress=run&&personalView.enabled('progress')?observedProgress(pin.progress,programsIn(run),!!pin.error||!!pin.progressError):'';
  preserve(card,`<div class="observation-heading"><h2>${esc(title)}</h2>${pinControl(pin.source,pin.run_id,pin.title||titles.get(key)||'')}</div><small>${esc(origin)} · Run ${esc(short(pin.run_id))}</small>${error}${main}${explanation}${progress}${pin.progressError?'<p class="muted">Прогресс программы недоступен.</p>':''}${run?`<div class="read-facts muted">${snapshotReadHTML(pin.at,pin.error)}<span>Наблюдение Run: ${esc(date(run.last_observed?.utc))}</span></div>`:''}<a data-focus="${esc('open:'+key)}" href="${esc(runHash(pin.source,pin.run_id,{tab:'overview'}))}">Открыть Run →</a>`);
 }
}
function cancelPinReads(pin){
 pin.runFlight?.abort();
 pin.progressFlight?.abort();
 pin.runFlight=pin.progressFlight=null;
}
const pinIsCurrent=(key,pin,signal)=>observing && pins.get(key)===pin && !signal.aborted;
async function refreshPinProgress(key,pin,params){
 if(pin.progressFlight)return;
 const flight=new AbortController();pin.progressFlight=flight;
 try{
  const progress=await get('/api/progress',params,flight.signal);
  if(!pinIsCurrent(key,pin,flight.signal))return;
  pin.progress=matchingProgress(progress,programsIn(pin.view.run));
  pin.progressError=false;
 }catch{
  if(!pinIsCurrent(key,pin,flight.signal))return;
  pin.progressError=true;
 }finally{if(pin.progressFlight===flight)pin.progressFlight=null;}
 renderPins();
}
async function refreshPin(key,pin){
 if(pin.runFlight)return;
 const flight=new AbortController();pin.runFlight=flight;
 const params={source:pin.source,id:pin.run_id};
 try{
  const view=await get('/api/run',params,flight.signal);
  if(view.run?.id!==pin.run_id)throw new Error('Mismatched Run');
  if(!pinIsCurrent(key,pin,flight.signal))return;
  pin.view=view;pin.at=new Date().toISOString();pin.error=false;
  const title=view.run_name || runTaskTitle(view.input_values,null);
  if(title!=='Название задачи не записано')pin.title=title;
  const programs=programsIn(view.run);
  pin.progress=matchingProgress(pin.progress,programs);
  if(programs.length && personalView.enabled('progress'))refreshPinProgress(key,pin,params);
  else pin.progressError=false;
 }catch{
  if(!pinIsCurrent(key,pin,flight.signal))return;
  pin.error=true;
 }finally{if(pin.runFlight===flight)pin.runFlight=null;}
 renderPins();
}
function refreshPins(){
 for(const [key,pin] of pins)refreshPin(key,pin);
}

const lastMarkup=new WeakMap();
function preserve(box,html) {
 if(lastMarkup.get(box)===html)return;
 lastMarkup.set(box,html);
 const open=new Map([...box.querySelectorAll('details[data-key]')].map(d=>[d.dataset.key,d.open]));
 const scroll=new Map([...box.querySelectorAll('[data-scroll]')].map(e=>[e.dataset.scroll,[e.scrollLeft,e.scrollTop]]));
 const active=document.activeElement;
 const focus=box.contains(active)?active.dataset.focus:null;
 box.innerHTML=html;
 for(const d of box.querySelectorAll('details[data-key]')) if(open.has(d.dataset.key)) d.open=open.get(d.dataset.key);
 hydrate(box);
 for(const e of box.querySelectorAll('[data-scroll]')) {const old=scroll.get(e.dataset.scroll);if(old){e.scrollLeft=old[0];e.scrollTop=old[1];}}
 if(focus) [...box.querySelectorAll('[data-focus]')].find(e=>e.dataset.focus===focus)?.focus({preventScroll:true});
}

function plainValue(value) {return typeof value==='string'?value:JSON.stringify(value,null,2);}
function shownValue(value,key) {
 const text=plainValue(value);
 if(text==='')return '<span class="muted">(пусто)</span>';
 if(text.length<=140&&!text.includes('\n'))return `<code>${esc(text)}</code>`;
 return `<details class="long-value" data-key="${esc(key)}"><summary>${esc(text.replace(/\s+/g,' ').slice(0,110))}…</summary><pre class="raw" data-scroll="${esc(key)}">${esc(text)}</pre></details>`;
}
function launchValue(value,key) {
 if(value&&typeof value==='object'&&typeof value.title==='string')return `<b>${esc(value.title)}</b>${value.reference?` <a href="${esc(value.reference)}" target="_blank" rel="noopener">${esc(value.reference)}</a>`:''}${value.description?shownValue(value.description,key+':description'):''}`;
 return shownValue(value,key);
}
function stageLink(run,stage) {const activation=values(run.activations).filter(a=>a.stage_id===stage).at(-1);return activation?`<button type="button" data-node="${esc(activation.id)}">${esc(stage)}</button>`:`<b>${esc(stage)}</b>`;}
function receiptHTML(run,attempt,inputValues,phases,note='') {
 const r=stepReceipt(run,attempt),key='receipt:'+attempt.id,row=(title,body)=>`<div class="receipt-row"><div class="receipt-key">${title}</div><div>${body}</div></div>`;
 let html=`<section class="receipt"><h4>Что получил шаг${r.stage?` · ${esc(r.stage)}`:''}</h4>${note?`<p class="muted">${esc(note)}</p>`:''}`;
 if(phases.length)html+=`<h5>Время шага</h5>`+phases.map(p=>row(esc(p.title),esc(amount(p.d)==null?duration(p.d,true):duration(p.d))+(p.key==='host_work'&&p.d.reasons?.includes('host_take_not_recorded')?'<br><small class="muted">включает время до того, как агент взял задание</small>':''))).join('');
 html+='<h5>Входы</h5>'+(r.inputs.length?r.inputs.map(i=>{
  const from=i.origin?.kind==='workflow_input'?`вход запуска <code>${esc(i.origin.port)}</code>${inputValues&&Object.hasOwn(inputValues,i.origin.port)?launchValue(inputValues[i.origin.port],key+':in:'+i.port):''}`:i.origin?.kind==='stage_output'?`результат шага ${stageLink(run,i.origin.stage)}, выход <code>${esc(i.origin.port)}</code>`:i.origin?`источник ${esc(i.origin.kind)}`:'<span class="muted">происхождение в закреплённом workflow не найдено</span>';
  return row(`<code>${esc(i.port)}</code>`,from+(i.ref?artifact(i.ref,'Содержимое, переданное шагу'):'<p class="muted">Артефакт не передан</p>'));
 }).join(''):'<p class="muted">У шага нет входов.</p>');
 if(r.program)html+='<h5>Решения и инструкции</h5><p class="muted">Шаг исполняет программа: ответы решений и тексты инструкций такому шагу не передаются.</p>';
 else{
  html+='<h5>Решения, переданные агенту</h5>'+(r.decisions===null?'<p class="muted">В этом Run не записано, какие ответы переданы агенту.</p>':r.decisions.length?r.decisions.map(d=>row(`${esc(d.title)}<br><small class="muted">${esc(d.id)}${d.phase==='runtime'?' · вопрос навыка':''}</small>`,`${d.choice?`<b>${esc(d.choice)}</b> `:''}${shownValue(d.value,key+':d:'+d.name)}<br><small class="muted">${esc(answerSources[d.source]||d.source||'источник не записан')}${d.phase==='runtime'?' · ответ дан заранее':''}</small>`)).join(''):'<p class="muted">Агенту не передано ни одного ответа.</p>');
  html+='<h5>Инструкции и навыки</h5>'+(r.texts.length?r.texts.map(t=>row(`${t.role==='instructions'?'Инструкции шага':'Контекст'}<br><small class="muted">${esc(t.ref.id)}</small>`,t.text==null?'<p class="muted">Текст не закреплён в Run</p>':`<details class="long-value" data-key="${esc(key+':t:'+t.ref.digest)}"><summary>${esc(Math.round(t.text.length/1024))} КБ текста</summary><pre class="raw" data-scroll="${esc(key+':t:'+t.ref.digest)}">${esc(t.text)}</pre></details>`)).join(''):'<p class="muted">Текстов не передано.</p>');
  html+='<h5>Вопросы шага</h5>';
  if(r.pending)html+=row('Ждёт ответа',`<b>${esc(catalogDecision(run,r.pending)?.title||r.pending)}</b> <code>${esc(r.pending)}</code>`);
  html+=r.asked.map(q=>row(`${esc(q.title)}<br><small class="muted">${esc(q.id)} · задан через Pri-Fly</small>`,q.status==='pending'?'<span class="muted">ответа ещё нет</span>':`${q.choice?`<b>${esc(q.choice)}</b> `:''}${shownValue(q.value,key+':q:'+q.id)}<br><small class="muted">${esc(answerSources[q.source]||q.source)}${q.answered?' · '+esc(date(q.answered)):''}${q.options.length?' · варианты: '+esc(q.options.join(' / ')):''}</small>`)).join('');
  if(r.reported===null)html+=`<p class="muted">${r.reportsKept?'Агент ещё не отчитался о вопросах этого шага.':'В этом Run вопросы, на которые агент ответил сам, не записывались.'}</p>`;
  else if(!r.reported.length)html+='<p class="muted">Агент заявил: вопросов не было.</p>';
  else html+='<p class="muted">Заявление агента в отчёте; Pri-Fly проверяет форму и ссылки, но не правдивость.</p>'+r.reported.map((q,index)=>row(`${esc(q.question)}${q.asked_by?`<br><small class="muted">спросил: ${esc(q.asked_by)}</small>`:''}`,`${shownValue(q.answer,key+':r:'+index)}<br><small class="muted">основание: ${esc(questionBases[q.basis]||q.basis)}${q.decision_id?` <code>${esc(q.decision_id)}</code>`:''}${q.port?` <code>${esc(q.port)}</code>`:''}${q.options?.length?' · варианты: '+esc(q.options.join(' / ')):''}</small>`)).join('');
 }
 const e=r.expects;
 html+='<h5>Что шаг должен вернуть</h5>'+row('Выходы',e.outputs.length?e.outputs.map(o=>`<code>${esc(o.port)}</code> <small class="muted">${esc(o.schema)}${o.requiredFor.length?' · обязателен при '+esc(o.requiredFor.join(', ')):''}</small>`).join('<br>'):'<span class="muted">нет</span>')
  +row('Вердикты с продолжением',e.verdicts.length?e.verdicts.map(v=>`<code>${esc(v)}</code>`).join(' '):'<span class="muted">не объявлены</span>')
  +(e.effect?row('Что шаг может менять',`<code>${esc(e.effect.class)}</code> · повтор: <code>${esc(e.effect.retry_class)}</code>${e.externalWrite?` · ${esc(e.externalWrite.system)}: ${esc((e.externalWrite.operations||[]).join(', '))} → ${esc(e.externalWrite.target)}`:''}`):'')
  +(e.trees.length?row('Забирается из рабочей копии',e.trees.map(t=>`<code>${esc(t)}</code>`).join(' ')):'');
 return html+'</section>';
}
function resourceHTML(run,capacity) {
 const rows=resourceRows(run,capacity);
 if(!rows.length)return '';
 const row=(title,body)=>`<div class="receipt-row"><div class="receipt-key">${title}</div><div>${body}</div></div>`;
 return '<details class="facts-section" data-key="resources" open><summary>Исключительные ресурсы</summary><div class="facts-body"><p class="muted">Стадии разных Run, держащие один ресурс, не идут одновременно сверх лимита; ждущая стадия допускается на следующем запуске драйвера, когда держатель завершится.</p>'+rows.map(r=>row(`<code>${esc(r.name)}</code><br><small class="muted">лимит ${esc(r.limit)}</small>`,`стадии: ${r.stages.map(s=>`<code>${esc(s)}</code>`).join(' ')}<br>${r.holders===null?'<small class="muted">держатели не прочитаны</small>':r.holders.length?`<small>держат сейчас: ${r.holders.map(h=>`${h.mine?'этот Run':esc(short(h.run))} (${esc(short(h.attempt))})`).join(', ')}</small>`:'<small class="muted">свободен</small>'}`)).join('')+'</div></details>';
}
function launchHTML(run,inputValues) {
 const l=launchInputs(run,inputValues);
 if(!l.inputs.length&&!l.decisions.length)return '';
 const row=(title,body)=>`<div class="receipt-row"><div class="receipt-key">${title}</div><div>${body}</div></div>`;
 let html='<details class="facts-section receipt" data-key="launch"><summary>Входы и решения запуска</summary><div class="facts-body">';
 if(l.profile)html+=row('Профиль пакета',`<b>${esc(l.profile)}</b> <small class="muted">${esc(answerSources[l.profileSource]||l.profileSource)}${l.policy?' · политика: '+esc(l.policy):''}</small>`);
 html+=l.inputs.map(i=>row(`Вход <code>${esc(i.port)}</code>`,`${launchValue(i.value,'launch:in:'+i.port)}<br><small class="muted">${esc(answerSources[i.source]||i.source)}</small>`)).join('');
 html+=l.decisions.map(d=>row(`${esc(d.title)}<br><small class="muted">${esc(d.id)}${d.phase==='runtime'?' · вопрос во время работы':''}</small>`,d.excluded?'<span class="muted">не применяется к этому профилю</span>':!d.answered?'<span class="muted">не отвечено до запуска</span>':`${d.choice?`<b>${esc(d.choice)}</b> `:''}${shownValue(d.value,'launch:d:'+d.id)}<br><small class="muted">${esc(answerSources[d.source]||d.source||'источник не записан')}</small>`)).join('');
 return html+'</div></details>';
}
function timeHTML(timing) {
 const t=timeBreakdown(timing);
 if(!t)return '';
 const total=amount(t.elapsed)||0,share=d=>total&&amount(d)!=null?Math.min(100,Math.round(amount(d)*100/total)):0;
 let html=`<details class="facts-section" data-key="time"><summary>Куда ушло время</summary><div class="facts-body"><p>Всего: <b>${esc(duration(t.elapsed))}</b></p><div class="time-bars">`;
 html+=t.categories.map(c=>`<div class="time-bar"><span>${esc(c.title)}</span><progress max="100" value="${share(c.d)}" aria-label="${esc(c.title)}"></progress><span>${esc(amount(c.d)==null?duration(c.d,true):duration(c.d))}</span></div>`).join('');
 html+='</div><p class="muted">Суммы по попыткам; параллельные ветви пересекаются, поэтому сумма может быть больше общего времени. «Оценка» — по часам authority между разными процессами.</p>';
 if(t.stages.length)html+='<table class="time-stages"><thead><tr><th>Стадия</th><th>Раз</th><th>Время</th><th>Из него агент</th></tr></thead><tbody>'+t.stages.map(s=>`<tr><td>${esc(s.stage)}</td><td>${s.count>1?'×'+s.count:'1'}</td><td>${s.unknown?'не менее ':''}${esc(ms(s.ms))}</td><td>${s.agentMs?esc(ms(s.agentMs)):'—'}</td></tr>`).join('')+'</tbody></table>';
 return html+'</div></details>';
}
function raw(value,key) {return `<details class="facts-section" data-key="raw:${esc(key)}"><summary>Исходные сохранённые данные</summary><pre class="raw" data-scroll="${esc(key)}">${esc(JSON.stringify(value,null,2))}</pre></details>`;}
function artifact(ref,title,open=false,documentPath='') {return `<details class="artifact" data-key="artifact:${esc(artifactRefKey(ref))}" data-ref="${esc(JSON.stringify(ref))}" data-document-path="${esc(documentPath)}" ${open?'open':''}><summary>${esc(title || ref.artifact_id)} <small>Ревизия ${esc(ref.revision)} · ${esc(short(ref.digest))}</small></summary><div class="artifact-content">Откройте для чтения содержимого</div></details>`;}
function readable(value,key='',depth=0) {
 if(value==null) return '<span class="muted">Не записано</span>';
 if(value?.artifact_id && value?.digest && value?.revision) return artifact(value,'Артефакт '+short(value.artifact_id));
 if(typeof value!=='object') return `<span class="prose">${esc(typeof value==='boolean' ? (value?'Да':'Нет') : value)}</span>`;
 if(depth>8) return raw(value,key);
 if(Array.isArray(value)) return value.length ? '<ol>'+value.map((v,i)=>`<li>${readable(v,key+':'+i,depth+1)}</li>`).join('')+'</ol>' : '<span class="muted">Нет записей</span>';
 if(value.utc) return esc(date(value.utc));
 if(value.byte_encoding && typeof value.bytes==='string') {let text;try{text=new TextDecoder().decode(Uint8Array.from(atob(value.bytes),c=>c.charCodeAt(0)));}catch{text='Не удалось декодировать сохранённый текст';}return `<p>${esc(value.ref?.id || '')}</p><pre class="raw">${esc(text)}</pre>`;}
 return '<dl class="kv">'+Object.entries(value).map(([k,v])=>`<dt>${esc(label(k))}</dt><dd>${readable(v,key+':'+k,depth+1)}</dd>`).join('')+'</dl>';
}
function section(title,value,key,open=false) {return `<details class="facts-section" data-key="${esc(key)}" ${open?'open':''}><summary>${esc(title)}</summary><div class="facts-body">${readable(value,key)}</div></details>`;}
function attachmentParentLinks(rows,visible) {
 const aliases=new Set(rows.map(row=>row.name));
 const links=rows.map(row=>{
  const key=artifactRefKey(row.parent);
  const portFor=a=>stepArtifacts(state.run,a).find(p=>artifactRefKey(p.ref)===key);
  const attempt=state.run.attempts?.[row.attempt_id]||values(state.run.attempts).filter(portFor).sort((a,b)=>a.admitted_run_version-b.admitted_run_version)[0];
  const stage=state.run.activations?.[attempt?.stage_activation_id]?.stage_id;
  const name=portFor(attempt)?.port||visible.find(p=>p.ref&&artifactRefKey(p.ref)===key)?.name||row.parent.artifact_id;
  const label=[name,row.origin==='agent'?'Добавил агент':'Из текста',stage,attempt?'Попытка '+short(attempt.id):'',row.field,aliases.size>1?row.name:''].filter(Boolean).join(' · ');
  return attempt?'<a href="'+esc(runHash(source,selected,{tab:'artifacts',node:attempt.id,artifact:key,...sliceParams()}))+'">'+esc(label)+'</a>':artifact(row.parent,label);
 });
 return [...new Set(links)].join(' · ');
}
function attachmentList(rows,visible) {
 const groups=new Map();
 for(const row of rows){
  const key=row.ref?artifactRefKey(row.ref):JSON.stringify([row.parent,row.target,row.reason]);
  if(!groups.has(key))groups.set(key,[]);
  groups.get(key).push(row);
 }
 const reasons={file_missing:'Файл отсутствовал',file_unavailable:'Файл недоступен или превышает предел',unsafe_path:'Путь недоступен',directory_manifest_missing:'Список файлов каталога не передан'};
 return [...groups.values()].map(group=>{
  const first=group[0];
  const item=first.ref?artifact(first.ref,first.name,false,first.name):'<p>'+esc(first.name)+' · '+esc(reasons[first.reason]||first.reason)+'</p>';
  return '<div class="attachment-item">'+item+'<small>'+attachmentParentLinks(group,visible)+'</small></div>';
 }).join('');
}
function attachmentsHTML(ref,attempt,ancestors){
 const index=state?.attachments;
 if(!index)return '<p class="muted">'+(detailAux.has('attachments')?'Не удалось прочитать вложения.':'Загрузка вложений…')+'</p>';
 if(!index.schema_version)return '<p class="muted">В этом Run вложения не записывались.</p>';
 const visible=attemptAttachmentRows(state,attempt);
 const rows=ref?visible.filter(row=>artifactRefKey(ref)===artifactRefKey(row.parent)&&(!row.ref||!ancestors?.has(artifactRefKey(row.ref)))):visible;
 return (rows.length?attachmentList(rows,visible):'<p class="muted">Вложений нет.</p>')+(index.truncated?'<p>Сбор ссылок ограничен бюджетом Run.</p>':'');
}
function attachmentSourcesHTML(ref,visible) {
 const parents=visible.filter(row=>row.ref&&artifactRefKey(row.ref)===artifactRefKey(ref));
 return parents.length?'<section><h5>Родительские артефакты</h5>'+attachmentParentLinks(parents,visible)+'</section>':'';
}
function artifactRequest(authority,ref) {
 const key=artifactRefKey(ref);
 const index=state?.attachments;
 const scoped=source===authority&&index?.run_id===selected&&index.attach?.some(row=>row.ref&&artifactRefKey(row.ref)===key);
 const params={source:authority,artifact_id:ref.artifact_id||ref.id,revision:ref.revision,digest:ref.digest};
 if(scoped)Object.assign(params,{id:selected},sliceParams());
 return {path:scoped?'/api/attachment':'/api/artifact',params,key:JSON.stringify([authority,scoped?selected:null,scoped?historyCut:null,key])};
}
function artifactBody(a,documentPath='') {
 const parsed=parseMaybe(a.content);
 const descriptor=a.artifact;
 const request=descriptor&&artifactRequest(source,descriptor);
 const base=request&&endpoint(request.path).href+'?'+esc(new URLSearchParams(request.params).toString());
 if(descriptor?.format==='blob'){
  const download='<a href="'+base+'&amp;download=1" download>Скачать файл</a>';
  if(descriptor.media_type==='application/vnd.prifly.url+json' && safeArtifactURL(parsed?.url))return '<p><a href="'+esc(parsed.url)+'" target="_blank" rel="noopener noreferrer">'+esc(parsed.url)+' ↗</a></p>';
  if(request.path==='/api/attachment' && ['image/png','image/jpeg','image/gif','image/webp','video/mp4','video/webm'].includes(descriptor.media_type)){
   const src=base+'&amp;preview=1';
   return (descriptor.media_type.startsWith('image/')?'<img class="attachment-media" src="'+src+'" alt="'+esc(documentPath||'Изображение')+'">':'<video class="attachment-media" controls preload="metadata" src="'+src+'"></video>')+'<p>'+download+' · '+esc(a.bytes)+' байт</p>';
  }
  if(descriptor.media_type?.split(';')[0]==='text/html')return '<p>'+download+' · '+esc(a.bytes)+' байт</p><pre>'+esc(a.content)+'</pre>'+(a.truncated?'<button data-full>Загрузить целиком</button>':'');
 }
 const schema=a.artifact?.schema_ref?.id,media=a.artifact?.media_type||'',key=artifactRefKey(a.artifact||{});
 const sourceText=`<pre class="raw" data-scroll="blob:${esc(key)}">${esc(a.content)}</pre>`;
 let preview=sourceText;
 const markdown=media.startsWith('text/markdown')||(a.artifact?.format==='blob'&&/\.md$/i.test(documentPath));
 if(a.artifact?.format==='blob'&&!markdown&&!media.startsWith('text/')){
  const ref=a.artifact;
  if(/^image\/(png|jpeg|gif|webp)\b/i.test(media)||/\.(png|jpe?g|gif|webp)$/i.test(documentPath)){
   return artifactReader.gallery([{name:documentPath||'Изображение',src:artifactReader.imageURL(source,ref,'inline')}])+
    '<a download href="'+esc(artifactReader.imageURL(source,ref,'download'))+'">Скачать изображение</a>';
  }
  return `<p class="muted">${esc(media||'Двоичный файл')} · ${esc(a.bytes)} байт</p><p><a href="${base}&amp;download=1" download>Скачать артефакт</a></p>`;
 }
 if(!a.truncated && markdown) {
  preview=artifactMarkdown(a.content);
 } else if(!a.truncated && media.startsWith('text/')) {
  preview='<div class="artifact-document">'+esc(a.content)+'</div>';
 } else if(!a.truncated && schema==='core:schema/workspace-tree-manifest' && Array.isArray(parsed?.files)) {
  const entry=parsed.files.find(file=>file.path===parsed.entrypoint)||parsed.files[0];
  const images=[],documents=[];
  for(const file of parsed.files){
   if(!file?.ref)continue;
   if(/\.(?:png|jpe?g|gif|webp)$/i.test(file.path))images.push({name:file.path,src:artifactReader.imageURL(source,file.ref,'inline')});
   else documents.push(artifact(file.ref,file.path,file===entry,file.path));
  }
  preview=documents.join('')+artifactReader.gallery(images)||'<p class="muted">В снимке нет файлов.</p>';
 } else if(!a.truncated && schema==='core:schema/git-diff' && parsed?.schema_version==='git-diff/1'){
  preview=savedDiffHTML(parsed,key);
 } else if(!a.truncated && ['aif-evidence:schema/report','aif:schema/test-run'].includes(schema) && Array.isArray(parsed?.checks)){
  preview=artifactReader.report(source,parsed);
 } else if(!a.truncated && schema==='aif:schema/implementation' && parsed?.head_commit){
  preview=commitRangeHTML(parsed.base_commit,parsed.head_commit)+changedFilesHTML(parsed.changed_files);
 } else if(!a.truncated && ['aif:schema/merge-request','aif:schema/pull-request'].includes(schema) && parsed?.published){
  preview=mergeRequestHTML(parsed);
 } else if(!a.truncated&&parsed&&typeof parsed==='object')preview=readable(parsed);
 const isTree=schema==='core:schema/workspace-tree-manifest';
 const type=isTree?'Снимок документа':markdown?'Документ':artifactKind(schema,media);
 const sourceLabel=isTree?'Исходные данные снимка':markdown?'Исходный текст файла':'Исходные данные артефакта';
 return `<p class="muted">${esc(type)} · ${esc(a.bytes)} байт${a.truncated ? ' · Показан только первый 1 МиБ' : ''}</p>`+
  (a.truncated?`<button type="button" data-full>Загрузить целиком</button>${sourceText}`:preview)+
  (preview!==sourceText&&!markdown&&!a.truncated?`<details class="facts-section" data-key="source:${esc(key)}"><summary>${sourceLabel}</summary>${sourceText}</details>`:'');
}
// Saved markup and links remain text. Opening a document loads no external content.
function artifactMarkdownInline(text) {
 const tokens=/(\x60[^\x60\n]+\x60|\[[^\]\n]+\]\([^)\n]+\)|\*\*[^*\n]+\*\*)/g;
 return text.split(tokens).map((part,i)=>{
  if(i%2===0)return esc(part);
  if(part.startsWith('\x60'))return '<code>'+esc(part.slice(1,-1))+'</code>';
  if(part.startsWith('**'))return '<strong>'+esc(part.slice(2,-2))+'</strong>';
  const link=/^\[([^\]]+)\]\(([^)]+)\)$/.exec(part);
  return link?'<span title="'+esc(link[2])+'">'+esc(link[1])+'</span>':esc(part);
 }).join('');
}
function artifactMarkdown(text) {
 const lines=text.split(/\r?\n/),blocks=[],sections=[];
 const inline=artifactMarkdownInline;
 const special=line=>/^(\s*$|#{1,6}\s+|[\x60~]{3,}|[-*+]\s+|\d+[.)]\s+|>\s?|(?:---+|\*\*\*+)\s*$)/.test(line);
 const cells=line=>line.trim().replace(/^\||\|$/g,'').split(/(?<!\\)\|/).map(x=>x.trim().replaceAll('\\|','|'));
 const tableAt=i=>lines[i]?.includes('|')&&lines[i+1]?.includes('|')&&cells(lines[i+1]).every(x=>/^:?-{3,}:?$/.test(x));
 for(let i=0;i<lines.length;){
  const line=lines[i++];
  if(!line.trim())continue;
  const fence=/^(\x60{3,}|~{3,})(.*)$/.exec(line);
  if(fence){const code=[];const end=new RegExp('^'+fence[1][0]+'{'+fence[1].length+',}\\s*$');while(i<lines.length&&!end.test(lines[i]))code.push(lines[i++]);i++;
   blocks.push('<pre><code>'+esc(code.join('\n'))+'</code></pre>');continue;}
  const heading=/^(#{1,6})\s+(.+)$/.exec(line);
  if(heading){const depth=Math.min(6,heading[1].length+2);sections.push(heading[2]);blocks.push(`<h${depth} tabindex="-1" data-section>${inline(heading[2])}</h${depth}>`);continue;}
  if(tableAt(i-1)){const header=cells(line);i++;const rows=[];while(i<lines.length&&lines[i].includes('|'))rows.push(cells(lines[i++]));
   blocks.push('<div class="md-table"><table><thead><tr>'+header.map(c=>'<th>'+inline(c)+'</th>').join('')+'</tr></thead><tbody>'+rows.map(row=>'<tr>'+header.map((_,j)=>'<td>'+inline(row[j]||'')+'</td>').join('')+'</tr>').join('')+'</tbody></table></div>');continue;}
  const bullet=/^([-*+]|\d+[.)])\s+(.*)$/.exec(line);
  if(bullet){const ordered=/^\d/.test(bullet[1]),tag=ordered?'ol':'ul',items=[bullet[2]],re=ordered?/^\d+[.)]\s+(.*)$/:/^[-*+]\s+(.*)$/;
   while(i<lines.length&&re.test(lines[i]))items.push(re.exec(lines[i++])[1]);
   blocks.push('<'+tag+(ordered?' start="'+parseInt(bullet[1],10)+'"':'')+'>'+items.map(item=>'<li>'+inline(item.replace(/^\[ \]\s+/,'☐ ').replace(/^\[x\]\s+/i,'☑ '))+'</li>').join('')+'</'+tag+'>');continue;}
  if(/^>\s?/.test(line)){const quote=[line.replace(/^>\s?/,'')];while(i<lines.length&&/^>/.test(lines[i]))quote.push(lines[i++].replace(/^>\s?/,''));blocks.push('<blockquote>'+inline(quote.join(' '))+'</blockquote>');continue;}
  if(/^(?:---+|\*\*\*+)\s*$/.test(line)){blocks.push('<hr>');continue;}
  const paragraph=[line];while(i<lines.length&&!special(lines[i])&&!tableAt(i))paragraph.push(lines[i++]);
  blocks.push('<p>'+inline(paragraph.join('\n'))+'</p>');
 }
 return `<section class="md-reader"><div class="md-tools"><div role="group" aria-label="Вид документа"><button type="button" data-md="read" aria-pressed="true">Документ</button><button type="button" data-md="source" aria-pressed="false">Markdown</button></div>${sections.length>1?'<select aria-label="Перейти к разделу"><option value="">К разделу…</option>'+sections.map((s,i)=>'<option value="'+i+'">'+esc(s)+'</option>').join('')+'</select>':''}</div><article class="md-text">${blocks.join('')}</article><pre class="md-source" hidden>${esc(text)}</pre></section>`;
}

function commitRangeHTML(base,head) {
 return `<dl class="kv artifact-range"><dt>База</dt><dd><code>${esc(base||'Не записана')}</code></dd><dt>Голова</dt><dd><code>${esc(head||'Не записана')}</code></dd></dl>`;
}
function changedFilesHTML(files) {
 if(!Array.isArray(files))return '<p class="muted">Список файлов не записан.</p>';
 if(!files.length)return '<p>Изменённых файлов нет.</p>';
 return `<details class="facts-section"><summary>Изменённые файлы · ${files.length}</summary><ul>${files.map(file=>`<li><code>${esc(file)}</code></li>`).join('')}</ul></details>`;
}
function mergeRequestHTML(value) {
 const published=value.published,url=safeArtifactURL(published.mr_url||published.pr_url);
 return `<h5>${esc(value.title||'Запрос на слияние')}</h5>
 <p>${published.mr_iid!=null?`<b>MR !${esc(published.mr_iid)}</b> · `:''}${esc(value.source_branch)} → ${esc(value.target?.branch||value.base?.branch)}${value.draft===true?' · Черновик на момент записи':''}</p>
 ${url?`<p><a href="${esc(url)}" target="_blank" rel="noopener noreferrer">Открыть запрос на слияние</a></p>`:''}
 ${commitRangeHTML(value.range?.from||value.base?.expected_commit,value.range?.to||value.head_commit)}
 ${changedFilesHTML(value.changed_files)}
 ${value.description?`<details class="facts-section"><summary>Описание</summary><div class="artifact-document">${esc(value.description)}</div></details>`:''}`;
}
function savedDiffHTML(diff) {
 return commitRangeHTML(diff.base_commit,diff.head_commit)+artifactReader.diff(diff);
}
const stepInspector=document.getElementById('step-artifacts');
const inspectorHome=stepInspector.parentElement;
function retryExplanation(run,attempt){
 if(!attempt)return '';
 const retry=workflowGraph.retryInfo(run,run.steps?.[attempt.step_instance_id],attempt.id);
 if(!retry)return '';
 const {previous,index,budget,fault,automatic}=retry;
 const code=previous.process_outcome?.exit_code;
 const detail=[code!=null?'Код выхода '+code:'',fault?.code].filter(Boolean).join(' · ');
 const title=automatic?'Автоматический повтор':'Повторная попытка';
 const why=automatic?'В workflow задано технических повторов: '+budget+'.':'Причина повтора в этом снимке не указана.';
 const previousLink=runHash(source,selected,{tab:'artifacts',node:previous.id,...(route().get('embedded')==='1'?{embedded:'1'}:{})});
 return `<div class="retry-note"><strong>${esc(title)}</strong> · ${esc(why)} <a href="${esc(previousLink)}">Попытка ${index}</a> · ${esc(label(previous.status))}${detail?' · '+esc(detail):''}</div>`;
}
function renderArtifactWorkspace(run,node){
 const host=$('artifact-workspace'),states=executionProjection.monitorExecutionStates(run);
 if(!host.querySelector('.art-work-layout')){
  host.innerHTML='<div class="art-work-layout"><nav class="art-step-list" aria-label="Шаги Run"><h4>Шаги Run</h4><label>Шаг <select></select></label><div class="art-step-buttons"></div></nav><section class="art-detail"><div class="art-detail-head"></div><div data-artifact-host></div></section></div>';
  host.querySelector('select').onchange=e=>navigateArtifactAttempt(e.target.value);
  host.onclick=e=>{const b=e.target.closest('[data-art-attempt]');if(b)navigateArtifactAttempt(b.dataset.artAttempt);};
 }
 const detailHost=host.querySelector('[data-artifact-host]');
 if(stepInspector.parentElement!==detailHost)detailHost.append(stepInspector);
 const steps=values(run.steps).map(step=>{
  const activation=run.activations?.[step.stage_activation_id],attempts=(step.attempt_ids||[]).map(id=>run.attempts?.[id]).filter(Boolean);
  return {id:step.id,name:activation?.stage_id||step.definition_ref?.id||short(step.id),status:states.get(step.id)||step.status||activation?.status,activation,attempts,target:attempts.at(-1)?.id||step.id};
 }).sort((a,b)=>(a.attempts[0]?.admitted_run_version??Infinity)-(b.attempts[0]?.admitted_run_version??Infinity)||a.name.localeCompare(b.name)||a.id.localeCompare(b.id));
 const pending=run.pending_decision?.attempt_id;
 const match=(s,id)=>id&&(s.id===id||s.activation?.id===id||s.attempts.some(a=>a.id===id));
 const selectedStep=steps.find(s=>match(s,node))||steps.find(s=>s.name===node)||(!node&&(steps.find(s=>match(s,pending))||steps.find(s=>s.attempts.some(a=>!a.settled))||steps.at(-1)));
 const attempt=selectedStep?.attempts.find(a=>a.id===node)||selectedStep?.attempts.at(-1);
 const text=s=>s.name+(s.attempts.length>1?' · попыток '+s.attempts.length:'');
 const names=new Map();for(const s of steps)names.set(s.name,(names.get(s.name)||0)+1);
 const description=s=>names.get(s.name)>1?'Исполнение '+short(s.activation?.workflow_invocation_id)+' · '+short(s.id):'';
 const buttons=host.querySelector('.art-step-buttons'),list=host.querySelector('select');
 const navKey=JSON.stringify([steps.map(s=>[s.target,s.name,s.status,s.attempts.length]),selectedStep?.id]);
 if(buttons.dataset.inventory!==navKey){
  buttons.innerHTML=steps.map(s=>`<button type="button" data-art-attempt="${esc(s.target)}" aria-pressed="${s===selectedStep}"><b>${esc(s.name)}</b><small>${esc([label(s.status),s.attempts.length>1?'Попыток · '+s.attempts.length:'',description(s)].filter(Boolean).join(' · '))}</small></button>`).join('');
  list.innerHTML=(!selectedStep?'<option value="">Выберите шаг</option>':'')+steps.map(s=>`<option value="${esc(s.target)}" ${s===selectedStep?'selected':''}>${esc(text(s))} ${esc(description(s))}</option>`).join('');
  buttons.dataset.inventory=navKey;
 }
 const head=host.querySelector('.art-detail-head');
 const heading=selectedStep?`<h4>${esc(selectedStep.name)}</h4><div class="art-attempts" role="group" aria-label="Попытки шага">${selectedStep.attempts.map((a,i)=>`<button type="button" data-art-attempt="${esc(a.id)}" aria-pressed="${a===attempt}">Попытка ${i+1}</button>`).join('')}</div>${attempt?'':'<p>Попыток пока нет.</p>'}`:`<p>${steps.length?'Выберите шаг в списке.':'В этом состоянии Run шагов пока нет.'}</p>`;
 const details=heading+retryExplanation(run,attempt);
 if(head.dataset.view!==details){head.innerHTML=details;head.dataset.view=details;}
 renderStepArtifacts(run,attempt,true);
}
function artifactGlyph(kind){
 const paths={
  'Сохранённый diff':'M6 7h7m-3.5-3.5v7M7 16h8',
  'Коммиты':'M2 11h5m8 0h5M15 11a4 4 0 1 1-8 0 4 4 0 1 1 8 0',
  'Merge request':'M6 4v13m9-13v3c0 4-9 2-9 7M12 6l3-3 3 3',
  'Документ':'M5 2h8l4 4v14H5zM13 2v5h4M8 11h6m-6 4h6',
  'Отчёт тестов':'M4 3h14v16H4zM7 11l3 3 5-6',
  'Артефакт':'m2 6 8-4 8 4-8 4zm0 0v9l8 5 8-5V6m-8 4v10'
 };
 const path=paths[kind]||paths[kind==='Pull request'?'Merge request':kind==='Результат проверки'?'Отчёт тестов':'Артефакт'];
 return `<svg aria-hidden="true" viewBox="0 0 22 22" width="19" height="19" fill="none" stroke="currentColor" stroke-width="1.6" stroke-linecap="round" stroke-linejoin="round"><path d="${path}"/></svg>`;
}

let stepArtifactView=null;
const stepArtifactRequests=new Map();
function waitForArtifactVisibility(){
 if(!document.hidden)return Promise.resolve();
 return new Promise(resolve=>{
  const resume=()=>{if(!document.hidden){document.removeEventListener('visibilitychange',resume);resolve();}};
  document.addEventListener('visibilitychange',resume);
 });
}
async function fetchSelectedArtifact(path,params){
 for(;;){
  if(document.hidden)await waitForArtifactVisibility();
  const foreground=visibleReads.signal;
  try{return await get(path,params);}
  catch(error){if(!foreground.aborted)throw error;}
 }
}
function readStepArtifact(authority,ref,full=false) {
 const {path,params,key}=artifactRequest(authority,ref),cached=artifactCache.get(key);
 if(cached&&(!full||!cached.truncated))return Promise.resolve(cached);
 const requestKey=key+':'+full;
 if(!stepArtifactRequests.has(requestKey))stepArtifactRequests.set(requestKey,
  fetchSelectedArtifact(path,{...params,...(full?{full:'1'}:{})}).then(value=>{
   if(!artifactCache.has(key)||!value.truncated)artifactCache.set(key,value);
   return artifactCache.get(key);
  }).finally(()=>stepArtifactRequests.delete(requestKey)));
 return stepArtifactRequests.get(requestKey);
}
function renderStepArtifacts(run,attempt,workspace=false) {
 if(!workspace&&stepInspector.parentElement!==inspectorHome)inspectorHome.insertBefore(stepInspector,$('node'));
 const box=$('step-artifacts');
 if(!attempt){box.hidden=true;box.replaceChildren();stepArtifactView=null;return;}
 const rows=stepArtifacts(run,attempt),requested=(workspace&&route().get('artifact'))||route().get('art');
 const identity=JSON.stringify([source,run.id,attempt.id,requested]);
 if(requested && !rows.some(row=>artifactRefKey(row.ref)===requested)) {
  const visible=attemptAttachmentRows(state,attempt);
  const relation=visible.find(row=>row.attempt_id===attempt.id&&artifactRefKey(row.parent)===requested);
  if(relation) {
   const parent=visible.find(row=>row.ref && artifactRefKey(row.ref)===requested);
   rows.push({key:requested,side:'input',port:parent?.name||'Родительский артефакт',ref:relation.parent,kind:'Артефакт'});
  }
 }
 const inventory=JSON.stringify([rows,!!attempt.accepted,state?.attachments?.schema_version||!!state?.attachments,state?.attachments?.attach,detailAux.has('attachments')]);
 if(stepArtifactView?.identity===identity&&stepArtifactView.inventory===inventory)return;
 const previous=stepArtifactView?.identity===identity?stepArtifactView.selected:null;
 const chosen=rows.find(row=>row.key===previous)||rows.find(row=>[row.key,row.side+':'+row.port,artifactRefKey(row.ref)].includes(requested))||rows.find(row=>row.side==='output'&&row.port!=='diff'&&row.port!=='step_diff')||rows[0];
 stepArtifactView={identity,inventory,rows,attempt,run,selected:chosen?.key,authority:source,revision:0};
 box.hidden=false;
 const group=(side,label,empty)=>`<section class="artifact-flow-list" aria-label="${label}"><h5>${label}</h5>`+
  (rows.filter(row=>row.side===side).map(row=>`<button type="button" data-step-artifact="${esc(row.key)}" aria-pressed="${row.key===chosen?.key}"><span class="art-glyph">${artifactGlyph(row.kind)}</span><b>${esc(row.port==='step_diff'?'Diff шага':row.port==='diff'?'Общий diff':row.port)}</b><small>${esc(row.kind)}</small></button>`).join('')||`<p class="muted">${empty}</p>`)+
  '</section>';
 box.innerHTML=`<section class="artifact-flow"><h4>Артефакты шага</h4>
 <div class="artifact-flow-ports">${group('input','Получено','Артефакты не переданы.')}${group('output','Создано',attempt.accepted?'Результат без артефактов.':'Принятых выходов пока нет.')}</div>
 ${chosen?'<div class="artifact-flow-preview" aria-busy="true"><p class="muted">Загрузка артефакта…</p></div>':''}</section>`;
 if(chosen){
  if(workspace && window.frameElement?.dataset.epicTask && (!requested || !nodeID))
   replaceArtifactLocation(chosen,route().get('file'));
  loadStepArtifact();
 }
}
function artifactMetadata(artifact,view) {
 const producer=artifact.producer||{},sameRun=producer.run_id===view.run.id;
 let origin=esc(({authority:'Из хранилища проекта',import:'Импорт',workflow_input:'Вход запуска'})[producer.kind]||producer.run_id||producer.kind||'Не записан');
 if(sameRun&&view.run.attempts?.[producer.attempt_id]){
  const stage=view.run.activations?.[producer.stage_activation_id]?.stage_id;
  origin=`<button type="button" ${tab==='artifacts'?'data-art-attempt':'data-node'}="${esc(producer.attempt_id)}">${esc(stage||short(producer.attempt_id))}</button>`;
 }else if(producer.run_id&&producer.attempt_id){
  const href=runHash(view.authority,producer.run_id,{tab:tab==='artifacts'?'artifacts':'workflow',node:producer.attempt_id,focus:'1'});
  origin=`<a href="${esc(href)}">Попытка ${esc(short(producer.attempt_id))} · Run ${esc(short(producer.run_id))}</a>`;
 }
 return `<p class="artifact-origin"><span class="muted">Источник</span> ${origin}${producer.port?` · ${esc(producer.port)}`:''}</p><details class="facts-section"><summary>Точная ссылка</summary><dl class="kv">
 <dt>Артефакт</dt><dd><code>${esc(artifact.id)}</code></dd>
 <dt>Ревизия</dt><dd>${esc(artifact.revision)}</dd>
 <dt>Хеш</dt><dd><code>${esc(artifact.digest)}</code></dd>
 <dt>Схема</dt><dd>${esc(artifact.schema_ref?.id||artifact.media_type||artifact.format)} ${esc(artifact.schema_ref?.version||'')}</dd>
 </dl></details>`;
}
function implementationDiffHTML(outputs,includeStep) {
 const overall=outputs?.diff?artifact(outputs.diff,'Diff всего результата'):'';
 const step=includeStep&&outputs?.step_diff?artifact(outputs.step_diff,'Diff только этого шага'):'';
 return overall+step;
}
async function artifactContextHTML(row,value,view) {
 const parsed=parseMaybe(value.content),schema=value.artifact.schema_ref?.id;
 const other=view.rows.find(candidate=>candidate.side!==row.side&&candidate.port===row.port&&artifactRefKey(candidate.ref)!==artifactRefKey(row.ref));
 if(schema==='core:schema/workspace-tree-manifest'&&other&&!value.truncated){
  const compare=await readStepArtifact(view.authority,other.ref).catch(()=>null);
  if(compare&&!compare.truncated&&sameDocument(parsed,parseMaybe(compare.content)))return '<p class="artifact-note">Содержимое входного и выходного снимков совпадает. Ссылки разные.</p>';
 }
 if(schema!=='aif:schema/implementation')return '';
 const outputs=acceptedImplementationOutputs(view.run,value.artifact);
 const saved=outputs?.diff;
 let html=saved?'':'<p class="muted">Сохранённый diff для этого диапазона не записан.</p>';
 html+=implementationDiffHTML(outputs,row.side==='output');
 if(row.side==='output'){
  if(outputs?.step_diff)return html;
  const input=view.rows.find(i=>i.side==='input'&&i.port==='implementation');
  if(input&&!value.truncated){
   const before=await readStepArtifact(view.authority,input.ref).catch(()=>null);
   const head=before&&!before.truncated?parseMaybe(before.content)?.head_commit:null;
   if(head&&head===parsed?.head_commit)html+='<p class="artifact-note">Шаг получил и вернул один коммит. Изменений между ними нет.</p>';
   else if(head&&head===parsed?.base_commit&&saved)html+='<p class="artifact-note">Общий diff совпадает с diff шага.</p>';
   else if(head)html+='<p class="muted">Отдельный diff шага не записан.</p>';
  }
 }
 return html;
}
async function loadStepArtifact(full=false) {
 const view=stepArtifactView,box=$('step-artifacts').querySelector('.artifact-flow-preview');
 const row=view?.rows.find(candidate=>candidate.key===view.selected);
 if(!row||!box)return;
 const revision=++view.revision;
 box.setAttribute('aria-busy','true');
 box.innerHTML='<p class="muted" role="status">Загрузка артефакта…</p>';
 try {
  const value=await readStepArtifact(view.authority,row.ref,full);
  const extra=await artifactContextHTML(row,value,view);
  if(stepArtifactView!==view||revision!==view.revision||!box.isConnected)return;
  const selectedButton=[...$('step-artifacts').querySelectorAll('[data-step-artifact]')].find(button=>button.dataset.stepArtifact===row.key);
  if(selectedButton){const kind=artifactKind(value.artifact.schema_ref?.id,value.artifact.media_type);selectedButton.querySelector('small').textContent=kind;selectedButton.querySelector('.art-glyph').innerHTML=artifactGlyph(kind);}
  const isTree=value.artifact.schema_ref?.id==='core:schema/workspace-tree-manifest';
  const body=artifactBody(value);
  box.innerHTML=artifactMetadata(value.artifact,view)+(isTree?extra+body:body+extra)+'<section><h5>Вложения</h5>'+attachmentsHTML(row.ref,view.attempt)+'</section>'+attachmentSourcesHTML(row.ref,attemptAttachmentRows(state,view.attempt));
  if(value.truncated){
   const fullButton=box.querySelector('[data-full]');
   fullButton?.removeAttribute('data-full');
   fullButton?.setAttribute('data-step-full','');
  }
  hydrate(box);
 } catch(err){
  if(stepArtifactView===view&&revision===view.revision&&box.isConnected)box.innerHTML=`<p class="error" role="status">Не удалось прочитать артефакт. ${esc(err.message)}</p><button type="button" data-step-full>Повторить</button>`;
 } finally {
  if(stepArtifactView===view&&revision===view.revision)box.setAttribute('aria-busy','false');
 }
}
function notifyEpicReader(){
 const frame=window.frameElement;
 if(frame?.hasAttribute('data-epic-task'))
  frame.dispatchEvent(new CustomEvent('readerlocation',{detail:location.hash}));
}
function replaceArtifactLocation(row,file){
 const h=route();h.set('node',stepArtifactView.attempt.id);h.set('artifact',row.side+':'+row.port);
 if(file)h.set('file',file);else h.delete('file');
 const url=new URL(location.href);url.hash=h;
 history.replaceState(history.state,'',url);currentHash=url.hash;nodeID=stepArtifactView.attempt.id;notifyEpicReader();
 stepArtifactView.inventory=JSON.stringify([stepArtifactView.rows,!!stepArtifactView.attempt.accepted,h.get('artifact')]);
}
stepInspector.addEventListener('artifactfile',e=>{
 const view=stepArtifactView;if(!view||tab!=='artifacts')return;
 const ref=e.target.closest('details[data-ref]')?.dataset.ref;
 const row=(ref&&view.rows.find(r=>artifactRefKey(r.ref)===artifactRefKey(JSON.parse(ref))))||view.rows.find(r=>r.key===view.selected);
 if(row)replaceArtifactLocation(row,e.detail);
});
$('step-artifacts').addEventListener('click',event=>{
 const button=event.target.closest('[data-step-artifact]');
 if(button&&stepArtifactView&&button.dataset.stepArtifact!==stepArtifactView.selected){
  stepArtifactView.selected=button.dataset.stepArtifact;
  if(tab==='artifacts'){
   const view=stepArtifactView,row=view.rows.find(item=>item.key===view.selected);
   replaceArtifactLocation(row,'');
  }
  for(const item of $('step-artifacts').querySelectorAll('[data-step-artifact]'))item.setAttribute('aria-pressed',String(item===button));
  loadStepArtifact();
 }
 if(event.target.closest('[data-step-full]'))loadStepArtifact(true);
});
function hydrate(box) {
 for(const host of box.querySelectorAll('.dv'))artifactReader.mountDiff(host);
 for(const element of box.querySelectorAll('[data-run-depth]')) {const depth=Number(element.dataset.runDepth);if(Number.isSafeInteger(depth)&&depth>=0)element.style.setProperty('--run-depth',String(depth));}
 for(const details of box.querySelectorAll('details[data-ref]')) {
  const ref=JSON.parse(details.dataset.ref),cached=artifactCache.get(artifactRequest(source,ref).key);
  if(cached && details.open) mountArtifact(details,cached);
  else if(details.open && !cached) loadArtifact(details);
 }

}
function mountArtifact(details,value) {
 const box=details.querySelector('.artifact-content');
 const attempt=tab==='workflow'&&state?.run?receivedAttempt(state.run,nodeID):null;
 if(box.dataset.loaded!==String(value.truncated)){
  box.dataset.loaded=String(value.truncated);
  const outputs=acceptedImplementationOutputs(state?.run,value.artifact);
  box.innerHTML=artifactBody(value,details.dataset.documentPath)+implementationDiffHTML(outputs,true)+'<div class="artifact-relations"></div>';
  hydrate(box);
 }
 if(!state?.run)return;
 const ref=JSON.parse(details.dataset.ref);
 const ancestors=new Set();
 for(let current=details;current;current=current.parentElement?.closest('details[data-ref]')){
  ancestors.add(artifactRefKey(JSON.parse(current.dataset.ref)));
 }
 const visible=attemptAttachmentRows(state,attempt);
 const relations='<section><h5>Вложения</h5>'+attachmentsHTML(ref,attempt,ancestors)+'</section>'+attachmentSourcesHTML(ref,visible);
 preserve(box.querySelector(':scope > .artifact-relations'),relations);
}
async function loadArtifact(details,full=false) {
 const ref=JSON.parse(details.dataset.ref),g=JSON.stringify([source,selected]);
 const box=details.querySelector('.artifact-content');
 delete box.dataset.loaded;
 box.textContent='Загрузка…';
 try {const value=await readStepArtifact(source,ref,full);if(g!==JSON.stringify([source,selected])||!details.isConnected)return;mountArtifact(details,value);}
 catch(err){if(g===JSON.stringify([source,selected])&&details.isConnected)box.textContent='Не удалось прочитать: '+err.message;}
}
document.addEventListener('toggle',event=>{
 const d=event.target;
 if(!d.open)return;

 if(d.matches?.('details[data-ref]')){
  const value=artifactCache.get(artifactRequest(source,JSON.parse(d.dataset.ref)).key);
  if(value)mountArtifact(d,value);
  else loadArtifact(d);
 }
},true);
document.addEventListener('click',event=>{if(event.target.closest('[data-full]'))loadArtifact(event.target.closest('details[data-ref]'),true);});
function options(name,items,all) {
 const el=form.elements[name],old=el.value;
 if(old && !items.includes(old))items=[...items,old];
 const html=`<option value="">${all}</option>`+items.map(v=>`<option value="${esc(v)}">${esc(name==='status'?label(v):v)}</option>`).join('');
 if(el.innerHTML!==html){el.innerHTML=html;if(items.includes(old))el.value=old;}
}
const sizeText = n => {if(n==null)return 'Недоступно';const units=['Б','КиБ','МиБ','ГиБ','ТиБ'];let i=0;while(n>=1024 && i<units.length-1){n/=1024;i++;}return n.toLocaleString('ru-RU',{maximumFractionDigits:1})+' '+units[i];};
async function refreshStorage(){
 if(storageBusy)return;storageBusy=true;
 try {const data=await get('/api/storage');$('storage-title').textContent=data.measured?'Учтено в найденных хранилищах: '+sizeText(data.bytes)+(data.sources.some(s=>s.errors.length)?' · подсчёт неполный':''):'Размер хранилищ: измерение…';
 preserve($('storage-details'),`<p class="muted">Выделенное место по данным файловой системы. Общие файлы учтены один раз. Клоны и снимки APFS могут использовать одни блоки, поэтому размер приблизительный. Внешние рабочие репозитории не включены. ${data.scanning?'Измерение продолжается.':''} ${data.measured?'Измерено '+esc(date(data.measured)):''}</p>${(data.sources||[]).map(s=>`<div class="storage-source"><b>${esc(s.root)}</b><p>${s.errors.length?'Учтено (неполно)':'Занято'}: ${sizeText(s.measured?s.bytes:null)} · артефакты: ${sizeText(s.measured?s.artifacts:null)} · доступно на диске: ${sizeText(s.available)}</p>${s.errors.length?'':`<button type="button" data-clean-source="${esc(s.id)}">Очистить завершённые Run…</button> <button type="button" data-epic-source="${esc(s.id)}">Удалить эпик…</button>`}${s.errors.map(e=>`<p class="error">${esc(e)}</p>`).join('')}</div>`).join('')}`);
 }catch(err){$('storage-title').textContent='Размер хранилищ недоступен: '+err.message;}finally{storageBusy=false;}
}
function renderList(data) {
 pages=data.pages;page=data.page;
 form.elements.sort.disabled=isRelatedView(form.elements.view.value);
 form.elements.sort.title=form.elements.sort.disabled?'Порядок связанных Run выбран в поле «Вид»':'';
 $('totals').innerHTML=`<span><b>${data.total}</b> прогонов</span><span><b>${data.active}</b> с активными попытками</span>`;
 const d=data.discovery,errors=data.sources.filter(s=>s.error),pending=data.sources.filter(s=>!s.indexed && !s.error).length;
 $('coverage-title').textContent=`${data.sources.length} хранилищ · ${d.scanning?'поиск продолжается':'обход завершён'} · ${d.directories} каталогов${d.unreadable?' · недоступно: '+d.unreadable:''}${errors.length?' · ошибок чтения: '+errors.length:''}${pending?' · индексируется: '+pending:''}`;
 if(personalView.enabled('sources'))preserve($('sources'),`<p class="muted">Область поиска: ${esc(d.roots.join(', '))}. Исключены системные/сетевые каталоги: ${d.excluded}. Символические ссылки при обходе не раскрываются; физические каталоги читаются по исходному пути. Полнота относится к доступной проверенной области.</p>${d.completed?`<p>Последний обход: ${esc(date(d.completed))}</p>`:''}${data.sources.map(s=>`<div class="source"><b>${esc(s.project || 'Хранилище')}</b><small>${esc(s.root)}</small>${s.conflict?'<p class="error">Конфликт: одинаковая идентичность у нескольких хранилищ. Их Run показаны отдельно.</p>':''}<p class="${s.error?'error':'muted'}">${esc(s.error || (s.indexed?'Прочитано '+date(s.updated):'Индексируется…'))}</p></div>`).join('')}${d.errors.length?section('Недоступные пути (примеры)',d.errors,'scan-errors'):''}`);
 for(const run of data.runs){
  rememberSource(run);
  if(runLabel(run) && pins.has(runKey(run)))titles.set(runKey(run),runLabel(run));
 }
 options('project',data.filters.projects,'Все проекты');options('status',data.filters.statuses,'Все статусы');options('executor',data.filters.executors,'Все исполнители');
 const boardView=form.elements.view.value==='board',timelineView=form.elements.view.value==='timeline';
 const filtered=['attention','q','project','status','executor','from','to'].some(name=>form.elements[name].value);
 const anchorForCurrent=filtered?document.querySelector('.list-metadata'):$('catalogue-message');
 if($('current').nextElementSibling!==anchorForCurrent)anchorForCurrent.before($('current'));
 document.querySelector('.table-wrap').hidden=boardView || timelineView;$('board').hidden=!boardView;$('family-roots').hidden=!timelineView;
 const listBox=timelineView?$('family-roots'):boardView?$('board'):$('runs');
 const anchor=[...listBox.querySelectorAll('[data-run-key]')].find(row=>row.getBoundingClientRect().bottom>0);
 const anchorTop=anchor?.getBoundingClientRect().top,anchorKey=anchor?.dataset.runKey;
 if(boardView)preserve($('board'),boardHTML(data.runs,data.sources));
 if(timelineView)preserve(listBox,familyView.rootsHTML(data.runs,filtered));
 const listed=[];
 const append=(run,depth)=>{
  listed.push({run,depth});
  if(timelineView || !isRelatedView(form.elements.view.value) || !expandedRuns.has(runKey(run)))return;
  const loaded=childCache.get(runKey(run));
  for(const child of loaded?.runs||[])append(child,depth+1);
  if(loaded && loaded.loadedPages<loaded.pages)listed.push({more:run,depth:depth+1});
 };
 for(const run of data.runs)append(run,0);
 catalogueNeighbors={query:catalogueAddress(listParams()).toString(),rows:listed.filter(item=>item.run).map(item=>item.run),pages:data.pages};
 if(!boardView && !timelineView)preserve($('runs'),listed.length?listed.map(({run,depth,more})=>{
  if(more)return `<tr><td colspan="5" class="run-more" data-run-depth="${depth}"><button type="button" data-more="${esc(runKey(more))}">Показать ещё дочерние Run →</button></td></tr>`;
  const hash=new URLSearchParams({source:run.source,run:run.run_id,tab:'overview'});
  const task=runLabel(run) || 'Название задачи не записано',project=run.project_title || run.project_fallback || 'Локальное имя не найдено',fallback=!run.project_title;
  return `<tr role="row" data-run-key="${esc(runKey(run))}" class="${run.source===source && run.run_id===selected?'selected':''} ${run.context?'run-context-row':''}"><td role="cell" class="run-title-cell">${isRelatedView(form.elements.view.value)?relatedTitle(run,depth):`<a data-focus="${esc(runKey(run))}" href="#${esc(hash)}">${esc(task)}</a><small>${esc(run.run_id)}</small>${run.error?`<p class="error">${esc(run.error)}</p>`:''}`}</td><td role="cell" class="run-project-cell"><details data-key="project:${esc(runKey(run))}"><summary>${esc(project)}</summary>${fallback?'<small>Локальное имя</small>':''}<small>${esc(run.project)}</small><small>${esc(run.workflow_id)}</small><small>${esc(run.root)}</small></details></td><td role="cell" class="run-status-cell">${runStatus(run,depth)}${run.branch_facts?.reason?.question || (run.branch_outcomes?.length && !expandedRuns.has(runKey(run)))?'':reasonsHTML(listReasons(run),run.source,run.run_id,boardAction(run.board))}</td><td role="cell" class="run-execution-cell">${executionCell(run)}</td><td role="cell" class="run-created-cell">${esc(date(run.created))}<small>v${esc(run.run_version)} · e${esc(run.event_sequence)}</small></td></tr>`;
 }).join(''):'<tr><td colspan="5" class="empty">Прогоны не найдены в прочитанной области. Измените фильтры или проверьте состояние поиска выше.</td></tr>');
 signalCatalogueStatuses(listBox);
 if(!selected && anchorKey && anchorTop!=null){const current=[...listBox.querySelectorAll('[data-run-key]')].find(row=>row.dataset.runKey===anchorKey);if(current)window.scrollBy(0,current.getBoundingClientRect().top-anchorTop);}
 $('matches').textContent=timelineView?`Исходных Run на странице · ${data.runs.length} · Совпадений · ${data.filtered}`:`Найдено: ${data.filtered}`;renderCatalogueControls();syncCatalogueAddress();
}
async function loadRelated(rows,params,g,autoExpand) {
 const seen=new Set();
 const load=async run=>{
  const key=runKey(run);
  if(!run.children || !expandedRuns.has(key) || seen.has(key))return;
  seen.add(key);
  const requested=childPages.get(key)||1,children=[];
  let pages=1;
  for(let next=1;next<=requested && next<=pages;next++) {
   const query=new URLSearchParams(params);query.set('parent',run.run_id);query.set('source',run.source);query.set('page',next);
   const data=await get('/api/runs',query);if(g!==generation)return;
   pages=data.pages;children.push(...data.runs);
  }
  childCache.set(key,{runs:children,pages,loadedPages:Math.min(requested,pages)});
  if(autoExpand)for(const child of children)if(child.context && child.children)expandedRuns.add(runKey(child));
  await Promise.all(children.map(load));
 };
 await Promise.all(rows.map(load));
}
function definitions(run) {return (run.definitions || []).map(d=>parseMaybe(d.bytes)).filter(d=>d?.definition?.stages);}
function executionCell(run) {const c=executionCounts(run);return `Шагов создано: ${esc(known(c.steps))}<br>Попыток: ${esc(known(c.attempts))}<small>Учтено: ${esc(known(c.settled))} · не учтено: ${esc(known(c.open))}${c.hosts?` · выдано хосту: ${esc(c.hosts)}`:''}</small>`;}
function currentWorkflow(run) {
 if(definition) return definitions(run).find(d=>d.id===definition) || run.workflow;
 const ref=run.invocations?.[invocation]?.workflow_ref || run.workflow_ref;
 return (run.definitions || []).find(d=>d.ref?.digest===ref?.digest)?.bytes || run.workflow;
}
let graphScope='',graphDetailed=false,graphNodes=new Map(),hintTarget=null,touchedStage=null;
function hideGraphHint(){
 if(hintTarget)hintTarget.removeAttribute('aria-describedby');
 hintTarget=null;
 $('stage-hint').hidden=true;
}
function showGraphHint(target,touch=false){
 const node=graphNodes.get(target.dataset.stage);
 if(!node)return;
 hideGraphHint();hintTarget=target;
 const hint=$('stage-hint'),signal=node.signals?.[0];
 hint.querySelector('b').textContent=node.title;
 const elapsed=timingNode(state.timing?.root,node.invocation||node.actual?.at(-1)?.id)?.metrics?.elapsed;
 hint.querySelector('div').textContent=[label(node.kind),signal?workflowGraph.captions[signal.tone]:label(node.state),signal?.detail||node.reason,elapsed?'Общее время · '+duration(elapsed):''].filter(Boolean).join(' · ');
 const button=hint.querySelector('button');button.hidden=!touch;
 button.onclick=()=>{hideGraphHint();target.dispatchEvent(new MouseEvent('click',{bubbles:true}));};
 hint.setAttribute('role',touch?'dialog':'tooltip');hint.hidden=false;
 target.setAttribute('aria-describedby',hint.id);
 const r=target.getBoundingClientRect(),h=hint.getBoundingClientRect();
 hint.style.left=Math.max(5,Math.min(innerWidth-h.width-5,r.x+(r.width-h.width)/2))+'px';
 hint.style.top=Math.max(5,Math.min(innerHeight-h.height-5,r.y>h.height+6?r.y-h.height-5:r.bottom+5))+'px';
}
const compactGraph=window.matchMedia('(max-width: 650px)');
function resizeGraphTools(){ $('graph-tools').open=!compactGraph.matches; }
resizeGraphTools();compactGraph.addEventListener('change',resizeGraphTools);
const graphBox=$('graph'),graphDialog=$('graph-dialog'),graphSurface=$('graph-surface');
function restoreGraphSurface(){
 if(graphSurface.parentElement!==graphDialog)return;
 graphDialog.before(graphSurface);
 $('graph-expand').textContent='Развернуть';
 hideGraphHint();
}
$('graph-expand').onclick=()=>{
 if(graphDialog.open){graphDialog.close();return;}
 hideGraphHint();graphDialog.append(graphSurface);graphDialog.showModal();
 $('graph-expand').textContent='Свернуть';$('graph-expand').focus();
};
graphDialog.addEventListener('close',()=>{restoreGraphSurface();if(tab==='workflow'&&!nodeID)$('graph-expand').focus({preventScroll:true});});
$('graph-locate').onclick=()=>{
 const target=graphBox.querySelector('[data-stage].selected');
 if(target){target.scrollIntoView({block:'nearest',inline:'center'});target.focus({preventScroll:true});}
};
graphBox.addEventListener('pointerover',e=>{const target=e.target.closest('[data-stage]');if(target&&e.pointerType!=='touch')showGraphHint(target);});
graphBox.addEventListener('pointerout',e=>{if(hintTarget&&!hintTarget.contains(e.relatedTarget)&&document.activeElement!==hintTarget&&$('stage-hint').querySelector('button').hidden)hideGraphHint();});
graphBox.addEventListener('focusin',e=>{const target=e.target.closest('[data-stage]');if(target)showGraphHint(target);});
graphBox.addEventListener('focusout',e=>{if(!$('stage-hint').contains(e.relatedTarget))hideGraphHint();});
document.addEventListener('pointerdown',e=>{touchedStage=e.pointerType==='touch'?e.target.closest('#graph [data-stage]'):null;if(!e.target.closest('#stage-hint'))hideGraphHint();});
graphBox.addEventListener('click',e=>{
 const target=e.target.closest('[data-stage]');
 if(target&&target===touchedStage){touchedStage=null;e.stopImmediatePropagation();showGraphHint(target,true);}
},true);
document.addEventListener('keydown',e=>{if(e.key==='Escape')hideGraphHint();});
window.addEventListener('scroll',hideGraphHint,true);
$('graph-fit').onclick=()=>{graphDetailed=false;hideGraphHint();renderGraph();};
$('graph-detail').onclick=()=>{graphDetailed=true;delete graphBox.dataset.graphView;hideGraphHint();renderGraph();};
let graphWidth=0;
new ResizeObserver(()=>{if(graphBox.clientWidth!==graphWidth){graphWidth=graphBox.clientWidth;if(graphWidth&&state&&tab==='workflow')renderGraph();}}).observe(graphBox);

function renderGraph() {
 if(!state)return;const run=state.run,workflow=parseMaybe(currentWorkflow(run));
 const selectedActivation=run.attempts?.[nodeID]?.stage_activation_id || run.steps?.[nodeID]?.stage_activation_id || nodeID;
 const graphInvocation=definition?definitionInvocation(run,definition):invocation,data=graphData(workflow,run,graphInvocation,state.choices,state.input_values),byID=new Map(data.nodes.map(n=>[n.id,n]));
 const key=JSON.stringify([source,selected,graphInvocation,definition]);
 if(key!==graphScope){graphScope=key;graphDetailed=false;hideGraphHint();}
 workflowGraph.mark(data,run,graphInvocation);
 const liveStages=new Set(activeWorkAttempts(state).map(attempt=>attempt.stage_activation_id));
 for(const node of data.nodes)node.live=node.actual?.some(a=>liveStages.has(a.id));
 graphNodes=byID;
 const isSelected=n=>n.id===nodeID || n.actual?.some(a=>a.id===selectedActivation);
 $('graph').classList.toggle('graph-fit',!graphDetailed);
 $('graph-fit').setAttribute('aria-pressed',String(!graphDetailed));
 $('graph-detail').setAttribute('aria-pressed',String(graphDetailed));
 const svg=!graphDetailed?workflowGraph.overview(data,workflow?.definition?.entry,$('graph').clientWidth,isSelected):`<svg width="${data.width}" height="${data.height}" viewBox="0 0 ${data.width} ${data.height}" role="group" aria-label="Связи закреплённых стадий workflow"><defs><marker id="arrow" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse"><path d="M 0 0 L 10 5 L 0 10 z"/></marker></defs>${data.edges.map((e,index)=>{const a=byID.get(e.from),b=byID.get(e.to);if(!a||!b)return '';const x=a.x+230,y=a.y+39+e.fromPort,tx=b.x,ty=b.y+39+e.toPort,channel=e.route==='return'?42+index%3*18:data.height-42-index%3*18,route=e.route==='forward'?`M ${x} ${y} H ${tx-22} V ${ty} H ${tx}`:`M ${x} ${y} H ${x+22} V ${channel} H ${tx-22} V ${ty} H ${tx}`,classes=[`route-${e.route}`,e.path?'active-path':'',e.muted?'muted-path':''].filter(Boolean).join(' ');return `<path class="${classes}" d="${route}" marker-end="url(#arrow)"/><text class="edge-label ${e.muted?'muted-path':''}" x="${(x+tx)/2}" y="${e.route==='forward'?(y+ty)/2-8:channel-6}" text-anchor="middle">${esc(e.label)}</text>`;}).join('')}${data.nodes.map(n=>workflowGraph.glyph(n,isSelected(n),n.x,n.y,230,78)).join('')}</svg>`;
 const left=$('graph').scrollLeft,top=$('graph').scrollTop;preserve($('graph'),svg);$('graph').scrollLeft=left;$('graph').scrollTop=top;
 // Centre the active stages on first opening a graph. Subsequent polling keeps its position.
 const focusKey=JSON.stringify([source,selected,invocation,definition]);
 if(graphDetailed)positionNewGraph($('graph'),focusKey,data.nodes.some(isSelected)?data.nodes.filter(isSelected):data.nodes.filter(n=>n.visual==='current'));
 $('graph-locate').disabled=!data.nodes.some(isSelected);
 const tones=new Set(data.nodes.map(workflowGraph.tone));
 preserve($('graph-key'),[...tones].map(t=>`<span data-tone="${t}"><i aria-hidden="true"></i>${esc(workflowGraph.captions[t])}</span>`).join(''));
 const signals=data.nodes.flatMap(n=>n.signals||[]);
 const question=pendingDecisionTarget(run);
 preserve($('graph-signals'),signals.map(s=>s.tone==='answer'&&question?.decision_attempt===s.attempt
  ? `<a data-tone="answer" href="${esc(reasonLink(source,run.id,{action:'facts',question}))}"><b>Нужен ответ</b> · ${esc(s.stage)} · ${esc(s.detail)}</a>`
  : `<button data-tone="${s.tone}" data-node="${esc(s.attempt)}"><b>${esc(workflowGraph.captions[s.tone])}</b> · ${esc(s.stage)} · ${esc(s.detail)}</button>`).join(''));
 if(hintTarget&&!hintTarget.isConnected)hideGraphHint();
 $('graph').onclick=event=>{const target=event.target.closest('[data-stage]');if(!target)return;const n=byID.get(target.dataset.stage);if(n.invocation){navigateNode('',n.invocation,'');return;}if(n.ref||n.stage?.workflow_ref){navigateNode('','',(n.ref||n.stage.workflow_ref).id);return;}navigateNode(n.actual?.at(-1)?.id || n.id,invocation);};
 $('graph').onkeydown=event=>{if(event.key==='Enter'||event.key===' '){const n=event.target.closest('[data-stage]');if(n){event.preventDefault();n.dispatchEvent(new MouseEvent('click',{bubbles:true}));}}};
}
function treeNode(n,states,depth=0) {
 return `<details class="node" data-key="tree:${esc(n.kind+':'+n.id)}" ${depth<2?'open':''}><summary><button data-node="${esc(n.id)}" data-focus="node:${esc(n.id)}" aria-pressed="${n.id===nodeID}">${esc(n.stage_id || label(n.kind))} · ${esc(short(n.id))}</button> ${badge(states.get(n.id)||n.status)} <small>${esc(duration(n.metrics?.elapsed))}</small></summary>${(n.children||[]).map(c=>treeNode(c,states,depth+1)).join('')}</details>`;
}
function timingNode(node,id) {if(!node)return null;if(node.id===id)return node;for(const child of node.children||[]){const found=timingNode(child,id);if(found)return found;}return null;}
function renderNode() {
 const run=state.run,states=executionProjection.monitorExecutionStates(run),object=nodeObject(run,nodeID),timing=timingNode(state.timing?.root,nodeID);
 const activation=run.activations?.[object?.stage_activation_id||object?.activation_id||nodeID],stageID=activation?.stage_id||object?.stage_id||nodeID,graph=graphData(parseMaybe(currentWorkflow(run)),run,definition?definitionInvocation(run,definition):invocation,state.choices,state.input_values);
 let html=attemptDiagnosticsHTML(run,run.attempts?.[nodeID],source)+nodeCard(graph,stageID,object,run),role=executionRole(object,parseMaybe(currentWorkflow(run))?.definition?.stages?.[stageID],states.get(nodeID));
 const received=receivedAttempt(run,nodeID);
 const program=historyCut===null && received && !received.session;
 const progress=program && personalView.enabled('progress')?progressHTML(state.progress?.attempts?.find(a=>a.attempt_id===received.id),state.progress?.as_of?.utc,selectedRead.stale||detailAux.has('progress')):'';
 if(received)html=questionNotice(run,source,received.id)+html;
 renderStepArtifacts(run,personalView.enabled('artifacts')?received:null);
 if(!personalView.enabled('raw')&&object){
  const summary=received?.accepted?.summary;
  $('node-title').textContent=stageID;
  html=attemptDiagnosticsHTML(run,received,source)+(received?questionNotice(run,source,received.id):'')+'<p>'+badge(states.get(nodeID)||object.status)+'</p>';
  html+='<p><b>'+esc(role.kind)+'</b> · '+esc(role.detail)+'</p>';
  html+=summary&&personalView.enabled('results')?'<h4>Результат шага</h4><p class="personal-summary">'+esc(summary)+'</p>':'';
  html+=progress;
  preserve($('node'),html);return;
 }
 if(received)html+=receiptHTML(run,received,state.input_values,attemptPhases(timingNode(state.timing?.root,received.id),!!received.session),received.id===nodeID?'':'Последнее исполнение этой стадии: '+short(received.id));
 if(!object) {
  const stage=parseMaybe(currentWorkflow(run))?.definition?.stages?.[nodeID];
  $('node-title').textContent=stage ? nodeID+' · '+label(stage.kind) : 'Выберите шаг или попытку';
  if(stage){html+='<p class="muted">Закреплённое определение стадии.</p>'+readable(stage,nodeID);const actual=values(run.activations).filter(a=>a.stage_id===nodeID && (a.workflow_invocation_id || '')===invocation);html+=actual.map(a=>`<p><button data-node="${esc(a.id)}">Открыть исполнение ${esc(short(a.id))}</button></p>`).join('');}
  preserve($('node'),html);return;
 }
 $('node-title').textContent=(timing?.stage_id || label(timing?.kind) || 'Исполнение')+' · '+short(nodeID);html+=`<h4>Роль исполнения</h4><p><b>${esc(role.kind)}</b><br><span class="muted">${esc(role.detail)}${role.state?' · '+esc(role.state):''}</span></p>`;
 html+=`<p>${badge(states.get(nodeID)||object.status)} ${esc(object.verdict || object.outcome || '')}</p>`;
 html+=progress;
 if(program && state.output?.attempt_id===received.id)html+=outputHTML(state.output);
 if(timing?.metrics?.elapsed?.is_open)html+=`<p class="muted">Открытый интервал рассчитан на ${esc(date(executionProjection.monitorIntervalEnd(state)))}</p>`;
 if(timing){const metrics=Object.entries(timing.metrics||{}),shown=metrics.filter(([,v])=>v.quality!=='not_applicable');html+=section('Время',Object.fromEntries(shown.map(([k,v])=>[label(k),duration(v,true)])),nodeID+':time',true);const other=metrics.filter(([,v])=>v.quality==='not_applicable');if(other.length)html+=section('Неприменимые метрики',Object.fromEntries(other.map(([k,v])=>[label(k),duration(v,true)])),nodeID+':other-time');}
 if(received){
  const params={tab:'artifacts',node:received.id,...(route().get('embedded')==='1'?{embedded:'1'}:{})};
  html=retryExplanation(run,received)+`<p><a href="${esc(runHash(source,selected,params))}">Артефакты попытки →</a></p>`+html;
 }
 if(run.attempts?.[nodeID]) {
  const context=object.context || {},envelope=parseMaybe(object.envelope),step=run.steps?.[object.step_instance_id],def=(run.definitions||[]).find(d=>d.ref?.digest===step?.definition_ref?.digest)?.bytes;
  const task=parseMaybe(def),instruction=(run.context_resources||[]).find(r=>r.ref?.digest===task?.instructions_ref?.digest);
  if(instruction)html+=section('Инструкции агенту',instruction,nodeID+':instructions',true);
  html+=section('Что отправлено агенту',{inputs:envelope?.input_artifacts,output_contracts:envelope?.output_contracts,context:envelope?.context_manifest_ref},nodeID+':sent',true)+section('Конверт исполнения',envelope,nodeID+':envelope');
  if(def)html+=section('Закреплённое задание шага',def,nodeID+':definition');
  if(context.rendering?.ref)html+=artifact(context.rendering.ref,'Текст контекста');
  html+=section('Входы и источники контекста',context,nodeID+':context');
  html+=section('Полученный результат (кандидат)',object.candidate,nodeID+':candidate',true)+section('Принятый результат',object.accepted,nodeID+':accepted',true);
  html+=section('Исполнитель и процесс',object.session || {process:object.process,process_outcome:object.process_outcome,workspace:object.workspace},nodeID+':executor');
  html+=section('Заявленная стоимость',object.reported_costs,nodeID+':cost');
  html+='<p class="muted">Модель, reasoning и токены: отдельные метрики не записаны. Суммы разных источников не складываются.</p><button type="button" id="load-files">Список файлов из сохранённых результатов</button><div id="file-list">'+(fileCache.get(fileKey(object)) || '')+'</div>';
 } else html+=section('Данные исполнения',object,nodeID+':facts',true);
 if(timing?.children?.length)html+='<h4>Вложенные исполнения</h4>'+timing.children.map(n=>`<p><button data-node="${esc(n.id)}" data-focus="node:${esc(n.id)}">${esc(label(n.kind))} · ${esc(n.stage_id || short(n.id))}</button> ${badge(states.get(n.id)||n.status)}</p>`).join('');
 html+=raw(object,nodeID);
 preserve($('node'),html);
}
async function loadFiles() {
 const g=source+selected,id=nodeID,a=state.run.attempts[id],box=$('file-list');box.textContent='Читаем сохранённые manifests…';
 try {
  const readTrees=async refs=>{const result=[];for(const ref of refs){const v=await readStepArtifact(source,ref,true),p=parseMaybe(v.content);if(p?.schema_version==='workspace-tree-manifest/1' && Array.isArray(p.files))result.push(p);}return result;};
  const before=await readTrees(values(a.context?.inputs).map(v=>v.ref)),after=await readTrees(values(a.accepted?.outputs));
  if(g!==source+selected || id!==nodeID || !box.isConnected)return;
  if(before.length===1 && after.length===1){const rows=fileChanges(before[0],after[0]);box.innerHTML='<p>Изменения между сохранёнными входным и выходным деревьями:</p>'+ (rows.length?readable(rows):'<p>Изменений файлов нет.</p>');}
  else box.innerHTML='<p class="muted">Точный список изменений не установлен: нужна однозначная пара сохранённых входного и выходного деревьев.</p>'+(after.length?after.map(tree=>readable(tree.files)).join(''):'<p>Выходное дерево файлов не записано.</p>');
  fileCache.set(fileKey(a),box.innerHTML);
 } catch(err){if(g===source+selected && box.isConnected)box.textContent='Не удалось прочитать файлы: '+err.message;}
}

let answerKey='', answerSubmission=null;
function resetAnswerControls(){
 answerKey='';answerSubmission=null;
 $('run-answer').reset();$('run-answer').hidden=true;$('answer-status').textContent='';$('answer-refresh').hidden=true;
}
function renderRunChatLink(){
 const link=$('run-chat'),help=$('run-chat-help'),saved=state?.chat_url;
 const href=runChatHref(saved,chatDevice),converted=!!href && href!==saved;
 const hadLink=link.hasAttribute('href');
 let note='Загрузка ссылки…';
 if(href){
  link.setAttribute('href',href);
  link.target=converted?'_self':'_blank';
  link.removeAttribute('aria-disabled');
  note=state.epic_task?'Чат задачи эпика':'Чат этого Run';
 }else{
  link.removeAttribute('href');
  link.setAttribute('aria-disabled','true');
  if(state)note=saved?'Не удалось определить адрес беседы для этого устройства.':'Для этого Run адрес чата не записан.';
 }
 updateMessage($('run-chat-note'),note);
 const phone=chatDevice==='phone';
 const showHelp=!!state && (chatDevice==='unknown' || phone);
 // Preserve the reader's disclosure and text selection across polling.
 if(!phone && (help.hidden || !showHelp || hadLink!==!!href))help.open=showHelp && !href;
 help.hidden=!showHelp;
 const project=state?.run.project_title || state?.run.project_id || '';
 const chatTitle=typeof state?.chat_title==='string'?state.chat_title.trim():'';
 const taskTitle=(state?.taskTitle || '').trim();
 const title=chatTitle || (phone?'':taskTitle);
 updateMessage($('run-chat-project'),project);
 $('run-chat-project').parentElement.hidden=!project;
 updateMessage($('run-chat-title-label'),chatTitle?'Беседа':'Задача');
 updateMessage($('run-chat-title'),title);
 $('run-chat-title').parentElement.hidden=!title || (phone && title===(taskTitle || missingRunTaskTitle));
}
function answerSubmissionVisible(submission){
 return answerSubmission===submission && selected===submission.input.answer.run_id &&
  source===submission.input.source && state?.run.authority_id===submission.input.authority &&
  location.hash===submission.hash;
}
function renderChatControls(){
 renderRunChatLink();
 const run=state?.run, pending=run && pendingDecisionTarget(run), requested=decisionRoute(route());
 const record=requested && run && exactDecision(run,requested);
 const current=pending && (!requested || record===exactDecision(run,pending));
 const definition=current && catalogDecision(run,pending.decision);
 const active=tab==='facts' && historyCut===null && !selectedRead.stale && definition && state.pending_request_digest;
 if(answerSubmission && !answerSubmissionVisible(answerSubmission))answerSubmission=null;
 if(answerSubmission?.waitingForHost && current && !selectedRead.stale && !state.answer_queued &&
    state.run_version!==answerSubmission.queueVersion)answerSubmission=null;
 const submission=answerSubmission;
 const form=$('run-answer');
 form.hidden=!active;
 const queued=current && !selectedRead.stale && state.answer_queued;
 const accepted=record?.status==='answered' && !selectedRead.stale;
 $('answer-refresh').hidden=!submission?.verify || queued || accepted;
 updateMessage($('answer-status'),accepted?'Pri-Fly принял ответ · '+(choiceTitle(catalogDecision(run,record.definition_id),record.value) || JSON.stringify(record.value)):
  queued?'Ответ ожидает подтверждения хоста. Пока вопрос открыт, можно ответить в привязанном чате.':submission?.message || '');
 if(!active){answerKey='';return;}
 const key=JSON.stringify([source,run.authority_id,run.id,state.run_version,state.pending_request_digest,pending]);
 const choices=definition.choices||[], picker=$('answer-choice'),field=$('answer-value');
 if(key!==answerKey){
  answerKey=key;
  picker.replaceChildren(new Option('Выберите вариант',''),...choices.map(choice=>new Option(choice.title,choice.id)));
  picker.hidden=!choices.length;picker.required=!!choices.length;
  field.hidden=!!choices.length;field.required=!choices.length&&definition.value_schema?.type!=='string';field.value='';
  const label=$('answer-label');
  label.htmlFor=choices.length?'answer-choice':'answer-value';
  label.textContent=choices.length?'Вариант ответа':definition.value_schema?.type==='string'?'Текст ответа':'Значение в формате JSON';
 }
 form.querySelector('fieldset').disabled=queued || !!submission?.blocked;
}

async function verifyAnswerSubmission(submission, prefix=''){
 if(!answerSubmissionVisible(submission))return;
 submission.message=prefix+'Проверяю состояние вопроса…';
 submission.blocked=true;
 submission.verify=false;
 renderChatControls();
 // A poll that began before the POST could still show the old, open request.
 const refreshed=await refreshDetail(generation,true);
 if(!answerSubmissionVisible(submission))return;
 const record=refreshed && exactDecision(state.run,submission.target);
 if(record?.status==='answered' || (record && record.status!=='pending')){
  submission.message=record.status==='answered'?'':'Вопрос закрыт. Откройте текущее состояние Run.';
 }else if(record?.status==='pending' && state.pending_request_digest===submission.input.answer.request_digest){
  submission.waitingForHost=!!state.answer_queued;
  submission.queueVersion=state.run_version;
  if(!submission.waitingForHost){
   submission.message=prefix+'Вопрос ещё открыт. Можно повторить отправку.';
   submission.blocked=false;
  }
 }else{
  submission.message=prefix+'Исход отправки неизвестен. Обновите сведения о вопросе.';
  submission.verify=true;
 }
 renderChatControls();
}
$('answer-refresh').onclick=()=>{
 if(answerSubmission?.verify)void verifyAnswerSubmission(answerSubmission,answerSubmission.prefix);
};

async function fetchAnswerToken(){
 const response=await fetch(endpoint('/api/decision-answer-token'),{cache:'no-store',signal:AbortSignal.timeout(15000)});
 if(!response.ok)return {status:response.status};
 const value=await response.json().catch(()=>null);
 return typeof value?.token==='string' && value.token?{token:value.token}:{status:response.status};
}
function answerRefusal(status,code){
 const reasons={
  object_access_denied:'У текущего владельца нет права ответить на этот вопрос.',
  decision_wait_expired:'Время для ответа истекло. Откройте текущее состояние Run.',
  invalid_decision_answer:'Проверьте значение ответа.'
 };
 const refusal=typeof code==='string' && /^[a-z_]{1,80}$/.test(code)?' ('+code+')':'';
 const detail=Object.hasOwn(reasons,code)?reasons[code]:status===403?'Проверьте вход владельца и разрешение POST /api/decision-answer в прокси.':
  'Ответ отклонён'+refusal+'. Проверьте текущий вопрос и состояние Run.';
 return 'Отправка ответа · HTTP '+status+'. '+detail;
}

$('run-answer').onsubmit=async event=>{
 event.preventDefault();
 const key=answerKey;
 if(!key || answerSubmission?.blocked || selectedRead.stale || state.answer_queued)return;
 const run=state.run, target=pendingDecisionTarget(run),definition=catalogDecision(run,target.decision);
 const input={source,authority:run.authority_id,answer:{schema_version:'decision-answer/1',run_id:run.id,
  decision_id:target.decision,definition_digest:target.decision_digest,request_digest:state.pending_request_digest,expected_run_version:state.run_version}};
 if(definition.choices?.length){
  input.choice_id=$('answer-choice').value;
  if(!input.choice_id)return;
 }else{
  const raw=$('answer-value').value;
  const value=definition.value_schema?.type==='string'?JSON.stringify(raw):raw;
  try{JSON.parse(value);}catch{$('answer-status').textContent='Введите корректное значение JSON.';return;}
  // Keep the operator's exact JSON number. Parsing and re-encoding it in JS can round it.
  input.value_json=value;
 }
 const address=route();
 for(const [name,value] of Object.entries(target))address.set(name,value);
 history.replaceState(history.state,'','#'+address);
 const submission={input,target,hash:location.hash,message:'Получаю токен ответа…',blocked:true};
 answerSubmission=submission;
 renderChatControls();
 const token=await fetchAnswerToken().catch(()=>({}));
 if(!answerSubmissionVisible(submission))return;
 if(!token.token){
  const code=token.status?' · HTTP '+token.status:'';
  submission.message='Получение токена'+code+'. '+(token.status===403?
   'Проверьте вход владельца и разрешение GET /api/decision-answer-token в OAuth-прокси.':'Не удалось получить токен. Проверьте соединение и вход владельца.');
  submission.blocked=false;
  renderChatControls();
  return;
 }
 if(answerKey!==key || selectedRead.stale || state.answer_queued){
  answerSubmission=null;
  renderChatControls();
  return;
 }
 submission.message='Отправляю ответ…';
 renderChatControls();
 const response=await fetch(endpoint('/api/decision-answer'),{method:'POST',headers:{'Content-Type':'application/json','X-PriFly-Answer':token.token},body:JSON.stringify(input),signal:AbortSignal.timeout(20000)}).catch(()=>null);
 const result=await response?.json().catch(()=>null);
 if(!answerSubmissionVisible(submission))return;
 if(!response || response.status>=500 || (response.ok && typeof result?.queued!=='boolean')){
  submission.prefix=response?'Отправка ответа · HTTP '+response.status+'. ':'';
  await verifyAnswerSubmission(submission,submission.prefix);
  return;
 }
 if(response.ok){
  submission.waitingForHost=result.queued;
  submission.queueVersion=input.answer.expected_run_version;
  submission.message=result.queued?'Ответ ожидает подтверждения хоста.':'Pri-Fly принял ответ.';
 }else{
  submission.message=answerRefusal(response.status,result?.code);
  submission.blocked=false;
 }
 renderChatControls();
 if(response.status===409 || response.ok)await refreshDetail(generation,true);
};
function personalResults(run){
 const attempts=values(run.attempts).filter(a=>a.accepted).sort((a,b)=>(Date.parse(b.settled?.utc)||0)-(Date.parse(a.settled?.utc)||0));
 const latest=attempts.find(a=>typeof a.accepted.summary==='string'&&a.accepted.summary.trim());
 const title=latest?esc(resultHeading(run,latest)):'';
 let html=latest&&personalView.enabled('results')?'<section><h3>'+title+'</h3><p class="personal-summary">'+esc(latest.accepted.summary)+'</p></section>':'';
 if(!personalView.enabled('artifacts'))return html;
 const links=attempts.flatMap(a=>stepArtifacts(run,a).filter(row=>row.side==='output').map(row=>{
  const stage=run.activations?.[a.stage_activation_id]?.stage_id||'Шаг';
  const target={tab:'artifacts',node:a.id,artifact:row.key,focus:'1',...sliceParams()};
  return '<li><a href="'+esc(runHash(source,run.id,target))+'">'+esc(row.port)+'</a> · '+esc(stage)+'</li>';
 }));
 const outputs=Object.entries(run.output_artifacts||{}).map(([name,ref])=>artifact(ref,name));
 if(links.length||outputs.length)html+='<section class="personal-artifacts"><h3>Артефакты</h3>'+outputs.join('')+'<ul>'+links.slice(0,8).join('')+'</ul>'+(links.length>8?'<details><summary>Ещё '+(links.length-8)+'</summary><ul>'+links.slice(8).join('')+'</ul></details>':'')+'</section>';
 return html;
}
function overviewReasons(run,reasons,phone){
 const groups=new Map();
 for(const reason of [...reasons].sort((a,b)=>reasonRank(a)-reasonRank(b))){
  const activation=reason.stage_activation_id || attemptActivation(run,run.attempts?.[reason.attempt_id]);
  const group=groups.get(activation)||[];
  group.push(reason);groups.set(activation,group);
 }
 return [...groups].map(([activation,group])=>reasonsHTML(group,source,run.id,undefined,phone,activation)).join('');
}
const mrApprovalRequests=new Map();
function mrApprovalKey(mr){
 return JSON.stringify([source,selected,mr.review]);
}
async function approveMR(){
 const mr=state?.mr_approval;
 if(!mr?.token||historyCut!==null||selectedRead.stale)return;
 const key=mrApprovalKey(mr),g=generation;
 if(['sending','queued','unknown'].includes(mrApprovalRequests.get(key)))return;
 const input={source,run:selected,review:mr.review};
 mrApprovalRequests.set(key,'sending');
 renderDetailRead();
 try{
  const response=await fetch(endpoint('/api/mr-approval'),{
   method:'POST',
   headers:{'Content-Type':'application/json','X-PriFly-MR-Approval':mr.token},
   body:JSON.stringify(input),
   signal:AbortSignal.timeout(40000)
  });
  if(!response.ok){
   mrApprovalRequests.set(key,response.status===409?'changed':'failed');
  }else{
   const result=await response.json();
   mrApprovalRequests.set(key,['queued','retry'].includes(result.status)?result.status:'unknown');
  }
 }catch{
  mrApprovalRequests.set(key,'unknown');
 }finally{
  if(g===generation){
   renderDetailRead();
   schedule();
  }
 }
}
function renderDetailRead(){
 if(!state)return;
 const work=historyCut===null && !selectedRead.stale?activeWorkAttempts(state):[];
 $('detail').toggleAttribute('data-live-work',work.length>0);
 renderChatControls();
 const run=state.run,historical=historyCut!==null;
 const approval=historyCut===null?state.mr_approval:null;
 const approvalHTML=approval?mrApprovalHTML(approval,selectedRead.stale,mrApprovalRequests.get(mrApprovalKey(approval))):'';
 let questionHeading='Нужен ответ';
 if(historical)questionHeading='Вопрос на тот момент';
 else if(selectedRead.stale)questionHeading='Вопрос при последнем чтении';
 else if(state.answer_queued)questionHeading='Ответ передан';
 const question=questionNotice(run,source,null,questionHeading);
 const uncertain=selectedRead.stale || run.status==='uncertain' || values(run.attempts).some(a=>!a.settled && a.session?.host_state==='waiting_decision');
 let response='Ваш ответ не требуется.';
 if(historical)response='На этот момент ответ не требовался.';
 if(uncertain)response=historical?'Данных о том, требовался ли ответ, недостаточно.':'Требуется ли сейчас ответ, неизвестно.';
 if(run.pending_decision && !terminalStatuses.includes(run.status))response=historical?'На этот момент требовался ответ владельца.':selectedRead.stale?'При последнем чтении требовался ответ владельца.':'Требуется ответ владельца.';
 if(state.answer_queued && !historical && run.pending_decision)response=selectedRead.stale?'При последнем чтении ответ ожидал подтверждения.':'Ответ уже передан. Ждём подтверждения. Повторный ответ не требуется.';
 const action='<p class="run-response">'+response+'</p>';
 const historyLink=tab==='overview'?'<a class="work-history-link" data-focus="open-work-history" href="'+esc(runHash(source,run.id,{tab:'workflow',...sliceParams()}))+'">Посмотреть ход работы</a>':'';
 const reasons=detailReasons(run,state.capacity).filter(r=>!(question && r.code==='decision' && r.question));
 const reasonBlock=reasons.length?overviewReasons(run,reasons,chatDevice==='phone'):question?'':reasonsHTML([],source,run.id);
 const phone=chatDevice==='phone';
 const status=run.outcome && (!phone || run.status!==run.outcome)?' · '+esc(label(run.status)):'';
 preserve($('overview'),`<div class="detail-primary"><div class="observation-heading"><p>${outcomeBadge(run,work.length>0)}${status}</p><small>${selectedRead.stale?'При последнем чтении: ':''}${historyCut!==null?'Сохранённый снимок':work.some(a=>a.session)?'Исполнитель принял задание':state.driver_live?'Драйвер активен':'Активность драйвера не подтверждена'}</small></div>${historical?'<p class="history-moment"><b>Состояние на '+esc(date(run.last_observed?.utc))+'</b></p>':''}${question}${action}${approvalHTML}${reasonBlock}${historyLink}<div class="read-facts muted">${snapshotReadHTML(selectedRead.at,selectedRead.stale)}<span>Наблюдение Run: ${esc(date(run.last_observed?.utc))}</span></div></div>`);
}
let runNameSubmission=null;
function setRunNameStatus(message,error=false){
 const status=$('run-name-status');
 status.hidden=!message;
 status.classList.toggle('error',error);
 status.textContent=message;
}
function closeRunNameForm(restoreFocus){
 $('rename-run-form').hidden=true;
 $('rename-run').setAttribute('aria-expanded','false');
 if(restoreFocus)$('rename-run').focus();
}
function setRunNameBusy(busy){
 $('run-name-input').readOnly=busy;
 $('rename-run-form').querySelector('[type=submit]').disabled=busy;
 $('cancel-run-name').disabled=busy;
 $('rename-run').disabled=busy;
}
function resetRunNameForm(){
 runNameSubmission=null;
 $('rename-run').hidden=true;
 closeRunNameForm(false);
 setRunNameBusy(false);
 setRunNameStatus('');
}
$('rename-run').onclick=()=>{
 if(!state || historyCut!==null)return;
 if(!$('rename-run-form').hidden){cancelRunName();return;}
 const input=$('run-name-input');
 input.value=state.run_name || state.taskTitle || '';
 $('rename-run-form').hidden=false;
 $('rename-run').setAttribute('aria-expanded','true');
 setRunNameStatus('');
 input.focus();input.select();
};
function cancelRunName(){
 if(runNameSubmission)return;
 closeRunNameForm(true);setRunNameStatus('');
}
$('cancel-run-name').onclick=cancelRunName;
$('rename-run-form').onkeydown=event=>{
 if(event.key==='Escape' && !runNameSubmission){event.preventDefault();cancelRunName();}
};
$('rename-run-form').onsubmit=async event=>{
 event.preventDefault();
 const name=$('run-name-input').value.trim();
 if(!state || historyCut!==null || runNameSubmission)return;
 if(!name){setRunNameStatus('Введите имя Run.',true);$('run-name-input').focus();return;}
 const request={source,authority:state.run.authority_id,run_id:selected,name};
 runNameSubmission=request;
 setRunNameBusy(true);setRunNameStatus('Сохраняем имя…');
 try{
  const savedName=await monitorRunNames.save(request);
  if(runNameSubmission!==request)return;
  state.run_name=savedName;
  const key=runKey({source,run_id:selected});
  if(pins.has(key))titles.set(key,savedName);
  updateDetail();
  setRunNameBusy(false);closeRunNameForm(true);setRunNameStatus('Имя сохранено.');
  void refreshDetail(generation,true);
 }catch(error){
  if(runNameSubmission===request)setRunNameStatus(error.message,true);
 }finally{
  if(runNameSubmission===request){runNameSubmission=null;setRunNameBusy(false);}
 }
};
function renderDetail() {
 const run=state.run;
 $('detail').classList.remove('loading-history');
 if(personalView.enabled('history')||historyCut!==null)monitorHistory.sync(state,JSON.stringify([source,selected]),historyCut);else if($('run-history').childElementCount)monitorHistory.reset();
 $('delete-run').disabled=historyCut!==null || maintenanceBusy || !run.settled || !terminalStatuses.includes(run.status);
 $('detail-title').textContent=state.run_name || state.taskTitle || missingRunTaskTitle;
 $('rename-run').hidden=historyCut!==null || !run.authority_id;
 $('detail-workflow').textContent='План: '+(parseMaybe(run.workflow)?.title || run.workflow_ref?.id || 'Название не записано');
 $('detail-id').textContent=run.project_id+' · '+run.id;
 $('permalink').href=location.hash;
 renderDetailRead();
 if(tab==='overview'){
  preserve($('personal-results'),personalResults(run));
  const activity=activityRows(run,state.capacity,null);
  const technical=nowHTML({...run,source},activity,state.choices,chatDevice==='phone');
  preserve($('activity'),(terminalStatuses.includes(run.status)?technical:'<details data-key="current-work"><summary>Подробности исполнения</summary>'+technical+'</details>')+(personalView.enabled('progress')?observedProgress(state.progress,programsIn(run),selectedRead.stale||detailAux.has('progress')):''));
  const attempts=values(run.attempts),active=attempts.filter(a=>!a.settled),waiting=active.filter(a=>a.session?.host_state==='awaiting_host' && !a.session.taken);
  if(personalView.enabled('resources'))preserve($('overview-metadata'),`<details class="facts-section" data-key="run-metadata"><summary data-focus="run-metadata">Попытки и версии</summary><p>Всего: ${attempts.length} · незавершённых: ${active.length} · принятие не записано: ${waiting.length}</p><p>v${esc(state.run_version)} · e${esc(state.event_sequence)}</p></details>${timeHTML(state.timing)}${resourceHTML(run,state.capacity)}${launchHTML(run,state.input_values)}${run.brief_ref?artifact(run.brief_ref,'Задача и критерии завершения'):''}${run.pending_decision?section('Ожидается решение',run.pending_decision,'pending',true):''}${run.stops?.length?section('Причины остановки',run.stops,'stops',true):''}${run.gaps?.length?section('Разрывы наблюдения',run.gaps,'gaps',true):''}`);
 }
 if(tab==='workflow' && renderWorkMode()){
  const invs=values(run.invocations),plans=definitions(run);
  if(definition && !plans.some(plan=>plan.id===definition))definition='';
  if(!definition && !run.invocations?.[invocation])invocation=run.root_workflow_invocation_id || '';
  const options=invs.map(i=>`<option value="${esc(i.id)}">${esc(i.workflow_ref.id)} · ${esc(i.branch_id || '')}${i.iteration?' · итерация '+i.iteration:''} · ${esc(short(i.id))}</option>`).join('')+(!invs.length?'<option value="">Корневой workflow</option>':'')+plans.map(d=>`<option value="def:${esc(d.id)}">План: ${esc(d.title || d.id)}</option>`).join('');
  if($('invocation').innerHTML!==options)$('invocation').innerHTML=options;
  $('invocation').value=definition?'def:'+definition:invocation;
  renderGraph();
  preserve($('tree'),state.timing?.root?treeNode(state.timing.root,executionProjection.monitorExecutionStates(run)):'<p>Дерево времени не записано.</p>');
  renderNode();
  const revealKey=JSON.stringify([source,selected,nodeID,invocation]);
  if(revealed!==revealKey){
   const target=[...$('tree').querySelectorAll('[data-node]')].find(n=>n.dataset.node===(nodeID || invocation));
   revealTreePath(target);
   revealed=revealKey;
  }
 }
 if(tab==='artifacts')renderArtifactWorkspace(run,nodeID);
 if(tab==='timeline')renderRunTimeline(state);
 if(tab==='executors')renderExecutors(run);
 if(tab==='facts'){
  const costs=values(run.attempts).flatMap(a=>(a.reported_costs||[]).map(c=>({attempt_id:a.id,...c})));
  preserve($('question'),decisionDetailsHTML(run,decisionRoute(route()),historyCut!==null,state.epic_task));
  const allAttachments='<details class="facts-section" data-key="all-attachments"><summary>Все вложения Run</summary>'+attachmentsHTML(null,null)+'</details>';
  if(!personalView.enabled('raw'))preserve($('facts'),personalResults(run)+allAttachments);
  else preserve($('facts'),allAttachments+section('Выходные артефакты',run.output_artifacts,'outputs',true)+section('Решения',run.decision_ledger,'decisions',true)+section('Проверки',run.check_executions,'checks')+section('Ожидающая приёмка',run.pending_acceptance,'acceptance')+section('Диагностика',run.diagnostics,'diagnostics',true)+section('Отклонения качества',run.waivers,'waivers')+section('Публикации артефактов',run.artifact_publications,'publications')+section('Заявленная стоимость по попыткам и источникам',costs,'costs')+section('Входные артефакты',run.input_artifacts,'inputs')+section('Закреплённые ресурсы контекста',run.context_resources,'resources')+section('Ожидания, сигналы и ограничения',{waits:run.wait_registrations,inbox:run.inbox,guards:run.guards},'control')+raw(run,'run'));
 }
 if(enterAfterRead){
  enterAfterRead=false;
  enterScreen($('detail').querySelector('.run-content'));
 }
 focusDetailRoute();
}
let catalogueNeighbors=null,neighborContext=null,neighborRevealed='';
let neighborPage=1,neighborPages=1,neighborTimer,neighborFlight,neighborRows=null;
const wideMonitor=window.matchMedia('(min-width: 1060px)');
let showNeighbors=wideMonitor.matches;
try {
 const saved=localStorage.getItem('prifly.monitor.showNeighbors');
 if(saved!==null && wideMonitor.matches)showNeighbors=saved==='true';
} catch {}
function renderNeighbors(){
 const box=$('neighbor-results');
 if(!neighborRows)return;
 const links=neighborRows.map(run=>{
  const current=run.run_id===selected && run.source===source;
  return `<a href="${esc(runHash(run.source,run.run_id,{tab}))}" data-focus="${esc(runKey(run))}"${current?' aria-current="page"':''}><b>${esc(runLabel(run) || short(run.run_id))}</b><small>${esc(run.project_title || run.project_fallback || short(run.source))} · ${esc(run.outcome?label(run.outcome):run.status==='ready'?'Готов к запуску':run.status==='running'?'В работе':label(run.status))}</small></a>`;
 });
 preserve(box,links.join('') || '<p class="muted">Run не найдены.</p>');
 const current=box.querySelector('[aria-current="page"]'),open=$('neighbor-open');
 open.hidden=!!current;
 if(!current)open.textContent='Открыт Run '+short(selected)+' · вне этой страницы выборки';
 const key=JSON.stringify([source,selected,neighborPage,$('neighbor-query').value]);
 if(current && neighborRevealed!==key){
  neighborRevealed=key;
  requestAnimationFrame(()=>{
   if(!current.isConnected || !$('neighbor-runs').getClientRects().length)return;
   const rect=current.getBoundingClientRect(),bounds=box.getBoundingClientRect();
   if(rect.top<bounds.top)box.scrollTop+=rect.top-bounds.top;
   else if(rect.bottom>bounds.bottom)box.scrollTop+=rect.bottom-bounds.bottom;
  });
 }
 $('neighbor-page').textContent=neighborPage+' / '+Math.max(1,neighborPages);
 $('neighbor-prev').disabled=neighborPage<=1;
 $('neighbor-next').disabled=neighborPage>=neighborPages;
}
async function readNeighbors(){
 if(document.hidden)return;
 neighborFlight?.abort();
 const flight=new AbortController();
 neighborFlight=flight;
 try {
  const params=catalogueAddress(neighborContext);
  if(!validCatalogueDates(params.get('from'),params.get('to'))){
   preserve($('neighbor-results'),'<p class="muted">Исправьте диапазон дат в каталоге.</p>');return;
  }
  params.set('q',$('neighbor-query').value.trim());
  params.set('page',String(neighborPage));
  if(!params.has('view'))params.set('view',defaultCatalogueView);
  const data=await get('/api/runs',params,flight.signal);
  const rows=[],seen=new Set();
  async function append(runs){
   for(const run of runs){
    const key=runKey(run);
    if(seen.has(key))continue;
    seen.add(key);rows.push(run);
    if(!isRelatedView(params.get('view')) || !run.children || !(run.context || (params.get('view')!=='timeline' && expandedRuns.has(runKey(run)))))continue;
    const children=new URLSearchParams(params);
    children.set('source',run.source);children.set('parent',run.run_id);
    for(let page=1;page<=(childPages.get(runKey(run))||1);page++){
     children.set('page',String(page));
     const childPage=await get('/api/runs',children,flight.signal);
     await append(childPage.runs);
     if(page>=childPage.pages)break;
    }
   }
  }
  await append(data.runs);
  if(flight.signal.aborted)return;
  neighborRows=rows;neighborPage=data.page;neighborPages=data.pages;
  renderNeighbors();
 } catch {
  if(!flight.signal.aborted)preserve($('neighbor-results'),'<button type="button" id="retry-neighbors">Повторить чтение списка</button>');
 } finally {if(neighborFlight===flight)neighborFlight=null;}
}
function syncNeighbors(embedded){
 const params=catalogueAddress(location.search),key=params.toString();
 if(!selected || key!==neighborContext){
  neighborContext=selected?key:null;
  neighborFlight?.abort();neighborFlight=null;clearTimeout(neighborTimer);neighborRevealed='';
  $('neighbor-query').value=params.get('q')||'';
  neighborPage=Number(params.get('page'))||1;
  const saved=selected&&catalogueNeighbors?.query===catalogueAddress(listParams()).toString()?catalogueNeighbors:null;
  neighborRows=saved?.rows||null;neighborPages=saved?.pages||1;
 }
 const visible=!!selected && showNeighbors && !embedded;
 $('neighbor-runs').hidden=!visible;
 $('switch-runs').setAttribute('aria-expanded',String(visible));
 $('switch-runs').textContent=visible?'Скрыть список':'Показать список';
 if(!visible){neighborFlight?.abort();neighborFlight=null;clearTimeout(neighborTimer);neighborRevealed='';return;}
 if(neighborRows)renderNeighbors();
 else if(!neighborFlight)readNeighbors();
}
$('switch-runs').onclick=()=>{
 showNeighbors=!showNeighbors;
 try {localStorage.setItem('prifly.monitor.showNeighbors',String(showNeighbors));}catch{}
 syncNeighbors(false);
 const toggle=document.querySelector('[aria-controls="run-tools"]');
 if(toggle.getClientRects().length){
  toggle.setAttribute('aria-expanded','false');
  (showNeighbors?$('neighbor-query'):toggle).focus();
 }
};
$('neighbor-query').oninput=()=>{
 clearTimeout(neighborTimer);neighborFlight?.abort();neighborPage=1;
 neighborTimer=setTimeout(readNeighbors,220);
};
$('neighbor-prev').onclick=()=>{if(neighborPage>1){neighborPage--;readNeighbors();}};
$('neighbor-next').onclick=()=>{if(neighborPage<neighborPages){neighborPage++;readNeighbors();}};
$('neighbor-results').onclick=e=>{if(e.target.closest('#retry-neighbors'))readNeighbors();};
let compareOpen=false,comparisonKey='';
function syncComparison(){
 const available=observing && pins.size===2;
 $('compare-pins').hidden=!available;
 if(!available)compareOpen=false;
 const enabled=available && compareOpen;
 $('compare-pins').setAttribute('aria-expanded',String(enabled));
 $('compare-pins').textContent=enabled?'Закрыть сравнение':'Сравнить на шкале времени';
 const box=$('compare-workspaces');
 box.hidden=!enabled;
 const key=enabled?JSON.stringify([...pins.keys()]):'';
 if(key===comparisonKey)return;
 comparisonKey=key;box.replaceChildren();
 if(enabled)for(const pin of pins.values()){
  const frame=document.createElement('iframe');
  frame.title='История Run '+(pin.title || short(pin.run_id));
  frame.src=runHash(pin.source,pin.run_id,{tab:'timeline',embedded:'1'});
  box.append(frame);
 }
}
$('compare-pins').onclick=()=>{compareOpen=!compareOpen;syncComparison();};
function renderExecutors(run){
 const rows=values(run.attempts).map(attempt=>{
  const role=executionRole(attempt),activation=run.activations?.[attempt.stage_activation_id];
  return `<tr><td><button type="button" data-node="${esc(attempt.id)}">${esc(activation?.stage_id || short(attempt.id))}</button></td><td>${esc(role.kind)}<small>${esc(role.detail)}</small></td><td>${esc(attempt.settled?label(attempt.status):role.state || label(attempt.status))}</td></tr>`;
 });
 preserve($('run-executors'),rows.length?`<div class="table-wrap"><table><thead><tr><th>Шаг</th><th>Исполнитель</th><th>Состояние попытки</th></tr></thead><tbody>${rows.join('')}</tbody></table></div>`:'<p class="muted">В этом снимке ещё нет попыток.</p>');
}
function navigateArtifactAttempt(id){
 const h=route();h.set('tab','artifacts');
 if(id)h.set('node',id);else h.delete('node');
 for(const key of ['focus','invocation','definition','event','artifact','file'])h.delete(key);
 goTo('#'+h);
}

function navigateNode(id,inv=invocation,plan=definition) {
 if(id&&graphDialog.open){graphDialog.close();restoreGraphSurface();}
 const params={tab:'workflow',graph_mode:'scheme'};
 if(id)params.node=id;
 if(inv)params.invocation=inv;
 if(plan)params.definition=plan;
 if(id)params.focus='1';
 goTo(runHash(source,selected,params));
}
function goTo(hash) {
 const current=route(),target=new URLSearchParams(hash.slice(1));
 if(current.get('embedded')==='1' && target.get('source')===source && target.get('run')===selected){target.set('embedded','1');hash='#'+target;}
 if(location.hash===hash){focusRoute=hash;focusDetailRoute();}
 else{
  const url=new URL(location.href);url.hash=hash;
  if(familyOpen)familyView.save();
  const entry={...history.state};
  if(target.has('run') && familyOpen)entry.fromFamily=location.hash;
  else if(!target.has('run') || !selected)delete entry.fromFamily;
  if(window.frameElement?.hasAttribute('data-epic-task'))history.replaceState(entry,'',url);
  else history.pushState(entry,'',url);
  useRoute();
 }
}
function revealTreePath(target){
 for(let parent=target?.parentElement;parent && parent!==$('tree');parent=parent.parentElement)if(parent.tagName==='DETAILS')parent.open=true;
}
function focusDetailRoute(){
 if(restoreTreeFocus && state && tab==='workflow' && !nodeID){
  const returnedNode=restoreTreeFocus;
  restoreTreeFocus='';
  const target=[...$('tree').querySelectorAll('[data-node]')].find(el=>el.dataset.node===returnedNode);
  revealTreePath(target);
  (target || $('execution-tree-title')).focus();
 }
 if(!focusRoute || focusRoute!==location.hash || !state)return;
 const h=route();
 if(tab==='journal' && h.has('event') && eventPending)return;
 focusRoute='';
 const exact=tab==='journal' && h.has('event')?$('events').querySelector('[data-seq="'+Number(h.get('event'))+'"] summary'):null;
 const question=tab==='facts' && decisionRoute(h)?$('decision-target'):null;
 const target=exact || question || $(tab==='workflow' && nodeID?'node-title':tab==='workflow' && !showScheme()?'work-history-title':tab==='overview'?'detail-title':tab+'-title');
 target?.focus();
}
function rememberListPosition(source,id){
 const list=$('run-list'), focus=document.activeElement;
 listScroll=window.scrollY;
 listPositions=new Map([...$('board').querySelectorAll('[data-scroll]')].map(el=>[el.dataset.scroll,[el.scrollLeft,el.scrollTop]]));
 listFocus={
  key:list.contains(focus)?focus.dataset.focus:null,
  href:list.contains(focus)?focus.getAttribute('href'):null,
  run:runKey({source,run_id:id})
 };
}
function restoreListPosition(){
 for(const el of $('board').querySelectorAll('[data-scroll]')){
  const saved=listPositions.get(el.dataset.scroll);
  if(saved){el.scrollLeft=saved[0];el.scrollTop=saved[1];}
 }
 if(!listFocus)return;
 const list=$('run-list');
 const same=[...list.querySelectorAll('[data-focus], a[href]')].find(el=>
  el.getClientRects().length && (listFocus.key?el.dataset.focus===listFocus.key:listFocus.href && el.getAttribute('href')===listFocus.href));
 const row=[...list.querySelectorAll('[data-run-key]')].find(el=>el.dataset.runKey===listFocus.run && el.getClientRects().length);
 (same || row?.querySelector('.family-root-link, .run-title-cell a, h3 a') || form.elements.q).focus({preventScroll:true});
 listFocus=null;
}
function revealActiveTab(){
 const tabs=document.querySelector('#detail .tabs');
 if(!tabs.clientWidth || tabs.scrollWidth<=tabs.clientWidth)return;
 const active=tabs.querySelector('[aria-pressed=true]');
 const start=active.offsetLeft,end=start+active.offsetWidth;
 if(start<tabs.scrollLeft)tabs.scrollLeft=start;
 else if(end>tabs.scrollLeft+tabs.clientWidth)tabs.scrollLeft=end-tabs.clientWidth;
}
window.addEventListener('resize',revealActiveTab);
function useRoute() {
 const firstLoad=currentHash===null,keyboardFocus=document.activeElement?.matches(':focus-visible');
 const h=route(),next=h.get('run')||'',nextSource=next?(h.get('source')||''):'',nextObserve=!next && h.get('observe')==='1';
 const nextCut=next?h.get('cut'):null,cutChanged=nextCut!==historyCut;
 const nextFamily=!next && !nextObserve && !!h.get('family') && !!h.get('source');
 const changed=next!==selected || nextSource!==source,screenChanged=changed || nextObserve!==observing || nextFamily!==familyOpen;
 if(!selected && !observing && !familyOpen && (next || nextObserve || nextFamily))rememberListPosition(h.get('source'),next || h.get('family'));
 if(familyOpen && !nextFamily)familyView.leave();
 familyOpen=nextFamily;
 if(observing && !nextObserve)for(const pin of pins.values())cancelPinReads(pin);
 observing=nextObserve;
 if(changed)monitorHistory.reset();
 else if(cutChanged)monitorHistory.pending();
 else if(currentHash!==location.hash)monitorHistory.stop();
 historyCut=nextCut;
 if(changed || cutChanged){
  resetWorkHistory();
  $('detail').removeAttribute('data-live-work');
  $('delete-run').disabled=true;
  $('detail').classList.add('loading-history');
  if(changed)$('run-chat-help').open=false;
  selected=next;source=nextSource;state=null;stamp='';selectedRead={at:null,stale:false};detailAux.clear();recentKey='';
  resetAnswerControls();
  resetRunNameForm();
  renderChatControls();
  restoreTreeFocus='';
  artifactCache.clear();fileCache.clear();resetEvents('recent');
  renderStepArtifacts(null,null);
  delete $('graph').dataset.graphView;
  for(const name of ['overview','activity','personal-results','work-rows','overview-metadata','recent-rows','tree','node','graph','question','facts'])preserve($(name),'');
  $('recent-events').hidden=true;
  $('overview').textContent='Загрузка прогона…';lastMarkup.delete($('overview'));
  $('detail-title').textContent='Загрузка прогона…';$('detail-id').textContent=selected;
  $('detail-error').hidden=true;$('retry-run').hidden=true;
 }
 const node=h.get('node')||'',inv=h.get('invocation')||'',plan=h.get('definition')||'';
 const previousTab=tab;
 const requested=h.get('tab'),nextTab=runTabs.includes(requested)?requested:(node || inv || plan?'workflow':'overview');
 if(screenChanged || nextTab!==tab || node!==nodeID || inv!==invocation || plan!==definition || location.hash!==currentHash){
  generation++;
  detailFlight?.abort();detailFlight=null;
  for(const flight of detailRequests.values())flight.abort();
  detailRequests.clear();detailAux.clear();
 }
 currentHash=location.hash;
 nodeID=node;invocation=inv;definition=plan;tab=nextTab;
 personalView.runChanged(source,selected,historyCut);
 if(tab==='journal' && (!eventKey || eventKey!==h.get('event'))){
  const seq=Number(h.get('event'));
  if(Number.isSafeInteger(seq) && seq>0)resetEvents('exact',seq);
  else if(eventView==='exact')resetEvents('recent');
 }
 if(tab!=='journal' && eventView==='exact')resetEvents('recent');
 const panes={artifacts:'artifacts-pane',timeline:'timeline-pane',executors:'executors-pane',overview:'overview-pane',facts:'facts-pane',workflow:'workflow',journal:'journal'};
 for(const button of document.querySelectorAll('.tabs button[data-tab]')){
  const active=button.dataset.tab===tab;button.setAttribute('aria-pressed',String(active));$(panes[button.dataset.tab]).hidden=!active;
 }
 if(graphDialog.open && (tab!=='workflow'||screenChanged)){graphDialog.close();restoreGraphSurface();}
 const embedded=!!selected && h.get('embedded')==='1';
 document.documentElement.classList.toggle('run-embedded',embedded);
 $('detail').dataset.activeTab=tab;
 syncNeighbors(embedded);
 syncComparison();
 $('workflow').classList.toggle('inspecting',!!nodeID);
 $('run-list').hidden=!!selected || observing || familyOpen;$('detail').hidden=!selected;$('observations').hidden=!observing;
 $('family-view').hidden=!familyOpen;
 if(familyOpen)familyView.select(h.get('source'),h.get('family'),h.get('path')||'',h.get('matches')==='1');
 const familyReturn=selected && history.state?.fromFamily;
 $('back-to-runs').href=familyReturn || '#';
 $('back-to-runs').textContent=familyReturn?'← К ветвям':'← Все Run';
 if(selected)revealActiveTab();
 updatePinControls();
 $('retry-list').hidden=!!selected || observing || familyOpen || !listFailed;
 $('connection').hidden=observing || familyOpen;
 if(selected)renderReadState();
 else updateMessage($('connection'),listFailed?readStatus(!!listSnapshot,'список'):listSnapshot?'Список прочитан':'Загрузка списка…');
 if(screenChanged && !familyOpen){
  window.scrollTo(0,selected || observing?0:listScroll);
  if(observing)$('observations-title').focus({preventScroll:true});
  else if(selected){if(!embedded && !firstLoad)$('back-to-runs').focus({preventScroll:true});}
  else restoreListPosition();
 }
 if(h.get('focus')==='1')focusRoute=location.hash;
 if(state)renderDetail();
 if(screenChanged || previousTab!==tab){
  enterAfterRead=false;
  if(!firstLoad && !keyboardFocus){
   if(selected && !state)enterAfterRead=true;
   else enterScreen(selected?$(panes[tab]):$(familyOpen?'family-view':observing?'observations':'run-list'));
  }
 }
 notifyEpicReader();
 schedule();
}
let currentHash=null,enterAfterRead=false;
const recentAfter=seq=>Math.max(0,seq-50);
function eventHTML(event,exact=false) {
 return `<details class="event" data-key="event:${esc(event.seq)}" data-seq="${esc(event.seq)}"${exact?' open':''}><summary data-focus="event:${esc(event.seq)}"><small>#${esc(event.seq)} · v${esc(event.run_version)} · ${esc(event.actor)}</small>${esc(event.type)}</summary>${readable(event.data,'event:'+event.seq)}</details>`;
}
function resetEvents(view,seq=0){
 eventView=view;eventKey=seq?String(seq):'';eventCursor=seq?seq-1:0;eventMore=false;eventPending=true;
 $('events').replaceChildren();$('event-status').textContent='';
 $('more-events').hidden=true;
 $('event-recent').setAttribute('aria-pressed',String(view==='recent'));
 $('event-history').setAttribute('aria-pressed',String(view==='history'));
}
async function refreshRecent(g,signal) {
 const seq=state.event_sequence;
 const key=JSON.stringify([source,selected,seq]);
 if(recentKey===key)return;
 $('recent-events').hidden=false;
 const data=await get('/api/events',{source,id:selected,...sliceParams(),after:recentAfter(seq)},signal);
 if(g!==generation)return;
 const events=data.events.slice(-3).reverse();
 const boundary=data.more || (data.events.at(-1)?.seq || 0)<seq;
 preserve($('recent-rows'),events.map(event=>`<p><a href="${esc(runHash(source,selected,{tab:'journal',event:event.seq,focus:'1'}))}">#${esc(event.seq)} · ${esc(event.type)}</a></p>`).join('')+(boundary?'<p class="muted">Недавние события прочитаны частично.</p>':events.length?'':'<p class="muted">События не записаны.</p>'));
 recentKey=key;
}
async function refreshEvents(g,signal) {
 if(!eventPending && (!$('event-follow').checked || eventMore || eventView==='exact'))return;
 const initial=eventPending && !$('events').childElementCount;
 const after=initial && eventView==='recent'?recentAfter(state.event_sequence):eventCursor;
 if(!eventPending && state.event_sequence<=after)return;
 const mode=eventView,exact=Number(eventKey);
 const data=await get('/api/events',{source,id:selected,...sliceParams(),after},signal);
 if(g!==generation || mode!==eventView || exact!==Number(eventKey))return;
 if(mode==='exact'){
  const match=data.events.find(e=>e.seq===exact);
  $('events').innerHTML=match?eventHTML(match,true):'';
  $('event-status').textContent=match?`Событие #${exact}`:`Событие #${exact} в этом Run не прочитано.`;
  eventMore=false;
 }else{
  const rows=data.events.filter(e=>e.seq>after);
  const recent=mode==='recent',list=$('events');
  const first=list.firstElementChild,last=list.lastElementChild;
  const lastBottom=last?.getBoundingClientRect().bottom;
  const atEnd=lastBottom>0&&lastBottom<=window.innerHeight;
  const anchor=recent&&first&&first.getBoundingClientRect().top<0?first:null;
  const before=anchor?.getBoundingClientRect().top;
  const ordered=recent?rows.slice().reverse():rows;
  list.insertAdjacentHTML(recent?'afterbegin':'beforeend',ordered.map(e=>eventHTML(e)).join(''));
  if(anchor)window.scrollBy(0,anchor.getBoundingClientRect().top-before);
  eventCursor=rows.at(-1)?.seq || after;
  eventMore=data.more;
  $('event-status').textContent=eventMore?'Есть следующая страница.':eventCursor<state.event_sequence?'Прочитана часть журнала.':eventCursor?'Достигнут последний прочитанный номер.':'События не записаны.';
  if(!recent && atEnd && rows.length && $('event-follow').checked && !initial)list.lastElementChild.scrollIntoView({block:'nearest'});
 }
 eventPending=false;$('more-events').hidden=!eventMore;focusDetailRoute();
}
let listSnapshot='', listRequest='',listFailed=false;
function readStatus(saved,object){
 return saved?`Не удалось обновить ${object}. Показаны устаревшие данные.`:`Не удалось прочитать ${object}.`;
}
function listParams(){
 const params=query();
 params.set('page',page);
 return params;
}
function clearListSnapshot(){
 listSnapshot='';
 for(const id of ['runs','board','family-roots','totals','matches','page','sources'])preserve($(id),'');
}
function prepareListRead(params){
 const key=params.toString();
 if(!validCatalogueDates(params.get('from'),params.get('to')) || key===listRequest)return;
 listRequest=key;
 const previous=new URLSearchParams(listSnapshot);
 for(const field of ['from','to'])previous.set(field,params.get(field));
 if(previous.toString()!==key)clearListSnapshot();
 childCache.clear();currentRead=null;$('current').hidden=true;
 updateMessage($('connection'),'Загрузка списка…');
 $('retry-list').hidden=true;
 for(const suffix of ['','-top']){$('next'+suffix).disabled=true;$('previous'+suffix).disabled=page<=1;}
}
async function refreshList(g){
 const params=listParams();
 prepareListRead(params);
 const key=listRequest;
 try{
  const data=await get('/api/runs',params);
  if(g!==generation)return;
  let relatedError=false;
  if(isRelatedView(form.elements.view.value) && form.elements.view.value!=='timeline'){
   if(expandSearch)for(const run of data.runs)if(run.context && run.children)expandedRuns.add(runKey(run));
   try{await loadRelated(data.runs,params,g,expandSearch);}
   catch{relatedError=true;}
   if(g!==generation)return;
   expandSearch=false;
  }
  renderList(data);
  listSnapshot=key;
  listRequest=listParams().toString();
  if(listRequest!==key)listSnapshot=listRequest;
  const partial=data.sources.some(s=>s.error);
  updateMessage($('connection'),relatedError?'Список прочитан. Часть связанных Run недоступна.':partial?'Список прочитан. Есть недоступные источники.':'Список прочитан');
  listFailed=relatedError;$('run-list').toggleAttribute('data-stale',relatedError);
  if(relatedError)$('retry-list').hidden=false;
  else finishReadRetry($('retry-list'),$('runs-title'));
 }catch{
  if(g!==generation)return;
  if(listSnapshot && listSnapshot!==key)clearListSnapshot();
  updateMessage($('connection'),readStatus(listSnapshot===key,'список'));
  listFailed=true;$('run-list').setAttribute('data-stale','');$('retry-list').hidden=false;
 }
}
const detailRequests=new Map();
const unavailableNames={attachments:'вложения',brief:'название задачи',capacity:'допуск и ресурсы',progress:'ход исполнения',output:'вывод программы',journal:'журнал'};
function renderReadState(){
 updateMessage($('connection'),selectedRead.stale?'Чтение Run прервано':selectedRead.at?'Run прочитан':'Чтение Run…');
 const error=selectedRead.stale?readStatus(!!state,'прогон'):detailAux.size?'Прогон прочитан. Недоступно: '+[...detailAux].map(name=>unavailableNames[name]).join(', ')+'.':'';
 $('detail-error').hidden=!error;updateMessage($('detail-error'),error);
 if(error)$('retry-run').hidden=false;
 else finishReadRetry($('retry-run'),$('detail-title'));
}
function updateDetail() {
 if(!state)return;
 const version=JSON.stringify([state.run_name,state.taskTitle,state.run_version,state.event_sequence,state.answer_queued,state.chat_url,state.run.settled?null:executionProjection.monitorIntervalEnd(state),state.driver_live,state.capacity,state.progress?.attempts,state.progress?.as_of?.utc,state.output?.attempt_id,state.output?.state,state.attachmentSeq,detailAux.has('attachments'),(state.output?.streams||[]).map(x=>x.end_offset),selectedRead.stale,detailAux.has('progress')]);
 if(stamp!==version){stamp=version;renderDetail();}
 else renderDetailRead();
 renderReadState();
}
function readDetailPart(name,g,read,apply=()=>{}){
 if(detailRequests.has(name))return;
 const flight=new AbortController();
 detailRequests.set(name,flight);
 const valid=()=>g===generation && !flight.signal.aborted;
 (async()=>{
  try{
   const result=await read(flight.signal);
   if(!valid())return;
   apply(result);detailAux.delete(name);
  }catch{
   if(!valid())return;
   detailAux.add(name);
   if(name==='capacity' || name==='output')delete state[name];
   if(name==='journal' && tab==='overview')preserve($('recent-rows'),'<p class="muted">Недавние события недоступны.</p>');
  }finally{
   if(detailRequests.get(name)===flight)detailRequests.delete(name);
   if(valid())updateDetail();
  }
 })();
}
async function refreshDetail(g,replace=false){
 if(detailFlight && !replace)return;
 detailFlight?.abort();
 const flight=new AbortController();detailFlight=flight;
 const params={source,id:selected,...sliceParams()};
 let next;
 try{
  next=historyCut!==null && state?state:await get('/api/run',params,flight.signal);
  if(next.run?.id!==params.id)throw new Error('Mismatched Run');
 }catch{
  if(g===generation && !flight.signal.aborted){
   selectedRead.stale=true;
   if(!state){
    $('detail-title').textContent='Прогон';$('overview').textContent='';lastMarkup.delete($('overview'));
    if(historyCut!==null){const h=route();h.delete('cut');$('run-history').innerHTML='<p class="error">Снимок недоступен. <a href="#'+esc(h.toString())+'">К текущему Run</a></p>';}
   }
   updateDetail();renderReadState();
  }
  return;
 }finally{if(detailFlight===flight)detailFlight=null;}
 if(g!==generation || flight.signal.aborted)return;
 const previous=state,run=next.run,programs=programsIn(run);
 const shown=tab==='workflow' && nodeID?receivedAttempt(run,nodeID):null;
 const brief=run.brief_ref,briefRequest=brief&&artifactRequest(params.source,brief),briefKey=briefRequest?.key;
 const briefArtifact=briefKey && artifactCache.get(briefKey);
 next.taskTitle=runTaskTitle(next.input_values,parseMaybe(briefArtifact?.content),'');
 next.capacity=previous?.capacity;
 next.attachments=previous?.attachments;next.attachmentSeq=previous?.attachmentSeq;
 next.progress=matchingProgress(previous?.progress,programs);
 if(shown && previous?.output?.attempt_id===shown.id)next.output=previous.output;
 if(next.mr_approval&&!next.mr_approval.token)mrApprovalRequests.delete(mrApprovalKey(next.mr_approval));
 state=next;selectedRead={at:new Date().toISOString(),stale:false};
 updateDetail();
 pulseObservedWork();
 if(historyCut===null && runStatusChanged(previous?.run,run)){
  signalStatusChange($('overview').querySelector('.observation-heading .badge'));
 }
 if(next.attachmentSeq!==next.event_sequence)readDetailPart('attachments',g,signal=>get('/api/attachments',params,signal),value=>{
  state.attachments=value;state.attachmentSeq=next.event_sequence;
  const pane={overview:'overview-metadata',workflow:'node',artifacts:'artifact-workspace',facts:'facts'}[tab];
  if(pane)hydrate($(pane));
 });
 if(brief && !briefArtifact)readDetailPart('brief',g,signal=>get(briefRequest.path,briefRequest.params,signal),value=>{
  artifactCache.set(briefKey,value);state.taskTitle=runTaskTitle(state.input_values,parseMaybe(value.content),'');
 });
 if(historyCut===null && (tab==='overview' || tab==='facts') && (!terminalStatuses.includes(run.status) || (personalView.enabled('resources') && run.stage_resources)))readDetailPart('capacity',g,signal=>get('/api/capacity',{source:params.source},signal),value=>{state.capacity=value;});
 if(personalView.enabled('progress') && historyCut===null && programs.length && (tab==='overview' || (shown && !shown.session && shown.process)))readDetailPart('progress',g,signal=>get('/api/progress',params,signal),value=>{
  state.progress=matchingProgress(value,programsIn(state.run));
 });
 if(personalView.enabled('raw') && historyCut===null && shown && !shown.session && shown.process)readDetailPart('output',g,signal=>get('/api/output',{...params,attempt:shown.id},signal),value=>{
  if(receivedAttempt(state.run,nodeID)?.id===shown.id && value.attempt_id===shown.id)state.output=value;
 });
 if(personalView.enabled('journal') && tab==='overview' && recentKey!==JSON.stringify([source,selected,state.event_sequence]))readDetailPart('journal',g,signal=>refreshRecent(g,signal));
 if(tab==='journal')readDetailPart('journal',g,signal=>refreshEvents(g,signal));
 return true;
}
function schedule(){
 if(document.hidden)return;
 if(familyOpen){familyView.refresh();return;}
 if(observing){refreshPins();return;}
 if(selected){refreshDetail(generation);return;}
 if(readingList || filterTimer || !validCatalogueDates(form.elements.from.value,form.elements.to.value))return;
 readingList=true;
 const g=generation,params=listParams();
 Promise.all([refreshList(g),refreshCurrent(params,g)]).then(()=>pulseCatalogueWork(g)).finally(()=>{
  readingList=false;
  if(g!==generation && !selected && !observing)schedule();
 });
}
$('retry-list').onclick=schedule;$('retry-run').onclick=schedule;
form.onsubmit=e=>e.preventDefault();
$('filter-summary').onclick=()=>setFiltersOpen($('catalogue-filter-fields').hidden);
form.oninput=()=>changeCatalogue(true);
$('catalog-views').addEventListener('click',event=>{
 const control=event.target.closest('[data-view]');
 if(control)setCatalogueView(control.dataset.view);
});
$('board').addEventListener('click',event=>{
 const jump=event.target.closest('[data-column]');
 if(!jump)return;
 const column=$('board-'+jump.dataset.column);
 column.focus({preventScroll:true});
 column.scrollIntoView({block:'start',inline:'nearest'});
});
$('current-state').onchange=()=>setCatalogueView('current');
$('runs').addEventListener('click',event=>{
 const expand=event.target.closest('[data-expand]');
 if(expand){const key=expand.dataset.expand;if(expandedRuns.has(key))expandedRuns.delete(key);else expandedRuns.add(key);schedule();}
 const more=event.target.closest('[data-more]');
 if(more){childPages.set(more.dataset.more,(childPages.get(more.dataset.more)||1)+1);schedule();}
});
function turnPage(delta){
 if(!validateDateRange())return;
 page+=delta;generation++;syncCatalogueAddress();prepareListRead(listParams());schedule();
}
for(const suffix of ['','-top']){
 $('previous'+suffix).onclick=()=>turnPage(-1);
 $('next'+suffix).onclick=()=>turnPage(1);
}
$('invocation').onchange=e=>{
 const value=e.target.value;
 navigateNode('',value.startsWith('def:')?'':value,value.startsWith('def:')?value.slice(4):'');
};
$('pin-run').onclick=()=>togglePin(source,selected,state ? state.run_name || state.taskTitle || missingRunTaskTitle : '');
$('back-to-tree').onclick=()=>{restoreTreeFocus=nodeID;navigateNode('');};
document.addEventListener('click',event=>{
 const pin=event.target.closest('[data-pin]');
 if(pin){togglePin(pin.dataset.source,pin.dataset.run,pin.dataset.title);return;}
 const link=event.target.closest('a[href^="#"]');
 if(!link || event.defaultPrevented || event.button!==0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey)return;
 event.preventDefault();
 goTo(link.hash);
});
$('detail').addEventListener('click',e=>{
 if(e.target.closest('[data-approve-mr]')){approveMR();return;}
 const target=e.target.closest('[data-node]');
 if(target && state){
  const obj=nodeObject(state.run,target.dataset.node);
  navigateNode(target.dataset.node,(state.run.invocations?.[obj?.id]?obj.id:obj?.workflow_invocation_id||state.run.activations?.[obj?.stage_activation_id]?.workflow_invocation_id||invocation));
 }
 if(e.target.closest('#load-files'))loadFiles();
});
function openTab(name){
 const h=route();h.set('tab',name);h.delete('focus');h.delete('event');
 if(name==='workflow')for(const key of ['graph_mode','node','invocation','definition'])h.delete(key);
 for(const key of ['decision','decision_attempt','decision_activation','decision_digest','decision_record'])h.delete(key);
 goTo('#'+h);
}
for(const button of document.querySelectorAll('.tabs button[data-tab]'))button.onclick=()=>openTab(button.dataset.tab);
$('open-journal').onclick=()=>openTab('journal');
for(const mode of ['recent','history'])$('event-'+mode).onclick=()=>{
 resetEvents(mode);
 const h=route();
 if(h.has('event')){h.delete('event');h.delete('focus');goTo('#'+h);}
 else schedule();
};
$('event-follow').onchange=schedule;
async function cleanStorage(targetSource,run='') {
 if(maintenanceBusy || (run && historyCut!==null))return;maintenanceBusy=true;$('delete-run').disabled=true;
 const status=$('maintenance-status');status.textContent='Подготовка очистки: проверяем Run и ссылки на артефакты…';
 try {
  const {token}=await get('/api/maintenance-token');
  const request=async(action,digest='')=>{const response=await fetch(endpoint('/api/maintenance'),{method:'POST',headers:{'Content-Type':'application/json','X-PriFly-Maintenance':token},body:JSON.stringify({source:targetSource,run,action,digest}),signal:AbortSignal.timeout(120000)});const body=await response.json();if(!response.ok)throw new Error(({storage_busy:'Хранилище используется другим процессом. Дождитесь завершения операции и повторите.',run_not_deletable:'Run не завершён окончательно или защищён зависимостями.',cleanup_plan_changed:'Данные изменились после предпросмотра. Откройте очистку заново.'})[body.code]||body.message||body.detail||JSON.stringify(body));return body;};
  const plan=await request('preview');const ids=Object.keys(plan.runs),protectedCount=Object.keys(plan.protected).length;
  if(!ids.length && !plan.files){status.textContent='Удалять нечего. Защищённых Run: '+protectedCount;return;}
  const dialog=$('cleanup-dialog');$('cleanup-preview').innerHTML=`<p class="prose">${esc(plan.root)}</p><p>Будет удалено Run: <b>${ids.length}</b>. Файлов и каталогов: <b>${plan.files}</b> (${sizeText(plan.bytes)} содержимого, без оценки освобождения SQLite).</p><details open><summary>Удаляемые Run</summary><ul>${ids.map(id=>`<li>${esc(id)}</li>`).join('')}</ul></details>${protectedCount?`<details><summary>Защищённые Run: ${protectedCount}</summary><ul>${Object.entries(plan.protected).map(([id,reason])=>`<li>${esc(id)} — ${esc(reason)}</li>`).join('')}</ul></details>`:''}<p>Настройки, пакеты, импортированные и общие артефакты, audit/receipts и внешние рабочие папки сохранятся. Удаляются только служебные рабочие каталоги выбранных Run. Уплотнение базы может потребовать дополнительного свободного места.</p>`;
  dialog.returnValue='';const confirmation=new Promise(resolve=>dialog.addEventListener('close',()=>resolve(dialog.returnValue==='delete'),{once:true}));dialog.showModal();
  if(!await confirmation){status.textContent='Очистка отменена.';return;}
  status.textContent='Очистка выполняется…';const result=await request('delete',plan.digest);
  status.textContent=`Удалено Run: ${result.deleted_runs}; файлов и каталогов: ${result.deleted_files}, содержимого: ${sizeText(result.deleted_bytes)}. ${result.warnings.join(' ')} Размеры обновятся после следующего фонового измерения (интервал 30 секунд).`;
  if(run && source===targetSource && selected===run)location.hash='';schedule();refreshStorage();
 }catch(err){status.textContent='Очистка не завершена: '+err.message;}finally{maintenanceBusy=false;if(state)renderDetail();}
}
$('delete-run').onclick=()=>cleanStorage(source,selected);
$('storage-details').addEventListener('click',event=>{
 const target=event.target.closest('[data-clean-source]');
 if(target)cleanStorage(target.dataset.cleanSource);
 const epics=event.target.closest('[data-epic-source]');
 if(epics)showEpicCleanup(epics.dataset.epicSource);
});
let epicCleanupSource='';
const epicCleanupStorageKey='prifly-full-epic-cleanup';
const epicCleanupStates={ready:'Готова к удалению',blocked:'Заблокирована',absent:'Уже отсутствует',pending:'Ожидает удаления',intent:'Исход Git требует проверки',removed:'Удалена'};
async function epicMaintenance(action,fields={}){
 const {token}=await get('/api/maintenance-token');
 const response=await fetch(endpoint('/api/maintenance'),{
  method:'POST',headers:{'Content-Type':'application/json','X-PriFly-Maintenance':token},
  body:JSON.stringify({source:epicCleanupSource,action,...fields}),signal:AbortSignal.timeout(120000),
 });
 const body=await response.json();
 if(!response.ok)throw new Error(body.message||body.detail||'Запрос отклонён');
 return body;
}
function epicWorktreeRows(worktrees){
 return worktrees.map(tree=>`<li><code>${esc(tree.path)}</code> · ${esc(tree.branch)} · ${esc(epicCleanupStates[tree.status]||tree.status)}${tree.reason?` · ${esc(tree.reason)}`:''}</li>`).join('');
}
function epicCleanupRemember(operation){
 try{localStorage.setItem(epicCleanupStorageKey,JSON.stringify({source:epicCleanupSource,operation}));}catch{}
}
async function showEpicCleanup(target,operation=''){
 if(maintenanceBusy)return;
 maintenanceBusy=true;
 epicCleanupSource=target;
 $('epic-maintenance').hidden=false;
 const results=$('epic-maintenance-content');
 results.textContent='Чтение состояния эпиков…';
 try{
  if(operation){
   renderEpicCleanupOperation(await epicMaintenance('epic-status',{operation}));
  }else{
   const {epics,operations}=await epicMaintenance('epic-list');
   results.innerHTML=operations.map(op=>`<p><button type="button" data-epic-status="${esc(op.id)}">Отчёт по ${esc(op.orchestrator)}</button></p>`).join('')+
    epics.map(run=>`<p><button type="button" data-epic-preview="${esc(run)}">Удалить эпик ${esc(run)}…</button></p>`).join('');
   if(!results.innerHTML)results.textContent='В этом хранилище нет завершённых эпиков.';
  }
 }catch(err){results.textContent=err.message;}finally{maintenanceBusy=false;}
}
function renderEpicCleanupOperation(operation){
 const complete=operation.status==='completed';
 const deleted=new Set(operation.deleted_runs);
 $('epic-maintenance-content').innerHTML=`<p>Эпик <code>${esc(operation.orchestrator)}</code></p>
 <p role="status">${complete?'Удаление завершено.':esc(operation.message||'Удаление можно продолжить.')}</p>
 <ul>${operation.runs.map(id=>`<li>${esc(id)} · ${deleted.has(id)?'Удалён':'Ожидает удаления'}</li>`).join('')}</ul>
 <ul>${epicWorktreeRows(operation.worktrees)}</ul>
 ${complete?'':`<button type="button" data-epic-resume="${esc(operation.id)}"${operation.reconfirm?' data-epic-reconfirm=""':''}>${operation.reconfirm?'Проверить остаток…':'Продолжить удаление'}</button>`}
 <button type="button" data-epic-show-list>Все завершённые эпики</button>`;
 if(complete){
  if(source===epicCleanupSource && deleted.has(selected))goTo('#');
  schedule();refreshStorage();
 }
}
async function confirmEpicPreview(plan){
 const dialog=$('epic-cleanup-dialog');
 $('epic-cleanup-preview').innerHTML=`<p>Хранилище <code>${esc(plan.authority)}</code></p><p>Run</p>
 <ul>${plan.runs.map(id=>`<li>${esc(id)}</li>`).join('')}</ul>
 <p>Рабочие копии</p><ul>${epicWorktreeRows(plan.worktrees)}</ul>
 ${plan.blocked.length?`<p>Блокировки</p><ul>${plan.blocked.map(reason=>`<li>${esc(reason)}</li>`).join('')}</ul>`:''}`;
 $('epic-cleanup-confirm').disabled=plan.blocked.length>0;
 dialog.returnValue='';
 const confirmation=new Promise(resolve=>dialog.addEventListener('close',()=>resolve(dialog.returnValue==='delete'),{once:true}));
 dialog.showModal();
 return await confirmation && plan.blocked.length===0;
}
async function actOnEpicCleanup(target){
 if(maintenanceBusy)return;
 maintenanceBusy=true;
 try{
  const run=target.dataset.epicPreview;
  const operation=target.dataset.epicResume;
  if(run){
   const plan=await epicMaintenance('epic-preview',{run});
   if(await confirmEpicPreview(plan)){
    epicCleanupRemember(plan.operation);
    renderEpicCleanupOperation(await epicMaintenance('epic-delete',{run,digest:plan.digest}));
   }
  }else if(operation){
   let digest='';
   if(target.hasAttribute('data-epic-reconfirm')){
    const plan=await epicMaintenance('epic-remainder',{operation});
    if(!await confirmEpicPreview(plan))return;
    digest=plan.digest;
   }
   epicCleanupRemember(operation);
   renderEpicCleanupOperation(await epicMaintenance('epic-resume',{operation,digest}));
  }
 }catch(err){$('maintenance-status').textContent=err.message;}finally{maintenanceBusy=false;}
}
$('epic-maintenance-close').onclick=()=>{$('epic-maintenance').hidden=true;};
$('epic-maintenance-content').addEventListener('click',event=>{
 const target=event.target.closest('button');
 if(!target)return;
 if(target.hasAttribute('data-epic-show-list'))showEpicCleanup(epicCleanupSource);
 else if(target.dataset.epicStatus)showEpicCleanup(epicCleanupSource,target.dataset.epicStatus);
 else actOnEpicCleanup(target);
});
function restoreEpicCleanup(){
 try{
  const saved=JSON.parse(localStorage.getItem(epicCleanupStorageKey));
  if(saved?.source && saved?.operation)showEpicCleanup(saved.source,saved.operation);
 }catch{}
}
$('more-events').onclick=()=>{eventPending=true;schedule();};
restorePins();
history.scrollRestoration='manual';
restoreCatalogueAddress();
renderCatalogueControls();
window.addEventListener('hashchange',useRoute);
window.addEventListener('popstate',()=>{restoreCatalogueAddress();prepareListRead(listParams());useRoute();});
window.addEventListener('prifly-view-change',()=>{
 stamp='';
 if(!personalView.enabled('progress')){
  for(const pin of pins.values()){
   pin.progressFlight?.abort();pin.progressFlight=null;pin.progress=null;pin.progressError=false;
  }
 }
 if(observing)renderPins();
 if(state)renderDetail();
 if(!document.hidden){schedule();readVisibleStorage();}
});
document.addEventListener('visibilitychange',()=>{
 if(document.hidden){
  monitorHistory.suspend();neighborFlight?.abort();clearTimeout(neighborTimer);
  visibleReads.abort();detailFlight?.abort();for(const flight of detailRequests.values())flight.abort();return;
 }
 visibleReads=new AbortController();monitorHistory.resume();schedule();readVisibleStorage();
 if(selected && !$('neighbor-runs').hidden)readNeighbors();
});
if(document.hidden)visibleReads.abort();
useRoute();
restoreEpicCleanup();
setInterval(schedule,1500);
function readVisibleStorage(){
 if(!document.hidden && personalView.enabled('storage') && !observing && !selected && $('storage').closest('.list-metadata').open)refreshStorage();
}
document.addEventListener('toggle',event=>{
 if(event.target===$('storage') || event.target.classList?.contains('list-metadata'))readVisibleStorage();
},true);
setInterval(readVisibleStorage,5000);
}
