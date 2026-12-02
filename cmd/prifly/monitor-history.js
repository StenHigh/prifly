'use strict';

// Project the current attempts onto their recorded owners in this snapshot.
function monitorExecutionStates(run){
 const states=new Map(),branches=new Map();
 const open=object=>object&&!object.settled&&['pending','ready','running','waiting'].includes(object.status);
 for(const attempt of Object.values(run.attempts||{})){
  if(attempt.settled)continue;
  let status=attempt.status;
  if(attempt.id===run.pending_decision?.attempt_id)status='needs_answer';
  else if(status==='pending' && attempt.session?.host_state==='awaiting_host' && attempt.session.taken)status='host_taken';
  if(!status)continue;
  states.set(attempt.id,status);
  const step=run.steps?.[attempt.step_instance_id];
  if(step?.attempt_ids?.length&&step.attempt_ids.at(-1)!==attempt.id)continue;
  const activation=run.activations?.[attempt.stage_activation_id||step?.stage_activation_id];
  if(open(step))states.set(step.id,status);
  if(open(activation))states.set(activation.id,status);
  const seen=new Set();
  for(let inv=run.invocations?.[activation?.workflow_invocation_id]; inv&&!seen.has(inv.id); inv=run.invocations?.[inv.parent_invocation_id]){
   seen.add(inv.id);
   if(!open(inv))break;
   if(!inv.branch_id)continue;
   if(!branches.has(inv.id))branches.set(inv.id,new Set());
   branches.get(inv.id).add(status);
  }
 }
 for(const [id,statuses] of branches){
  if(statuses.has('needs_answer'))states.set(id,'needs_answer');
  else if(statuses.size===1)states.set(id,statuses.values().next().value);
 }
 return states;
}

function monitorIntervalEnd(snapshot){
 return snapshot.run.settled?.utc||snapshot.timing?.as_of?.utc||snapshot.as_of?.utc||snapshot.run.last_observed?.utc;
}

// Wall-clock positions let simultaneous branches share one axis. The recorded
// timing tree supplies durations (including "unknown") independently of UTC.
function timelineRows(run) {
 const states=monitorExecutionStates(run),rows=[], byStep=new Map();
 for(const attempt of Object.values(run.attempts||{})){
  const key=attempt.step_instance_id;
  if(!byStep.has(key))byStep.set(key,[]);
  byStep.get(key).push(attempt);
 }
 const laneName=invocationID=>{
  const path=[],seen=new Set();
  for(let inv=run.invocations?.[invocationID];inv&&!seen.has(inv.id);inv=run.invocations?.[inv.parent_invocation_id]){
   seen.add(inv.id);
   if(inv.branch_id)path.unshift(inv.branch_id);
   if(inv.iteration){
    const caller=run.activations?.[inv.caller_stage_activation_id]?.stage_id;
    path.unshift((caller?caller+' · ':'')+'Итерация '+inv.iteration);
   }
  }
  return path.join(' / ');
 };
 const append=(activation,step,object,attemptNumber)=>{
  const isAttempt=attemptNumber>0,status=states.get(object.id)||object.status;
  const start=(isAttempt?object.admitted:object.created)?.utc;
  const end=object.settled?.utc;
  rows.push({id:object.id,stage:activation?.stage_id||step?.definition_ref?.id||object.id,invocation:activation?.workflow_invocation_id||'',
   branch:laneName(activation?.workflow_invocation_id),status,attemptNumber,start,end,
   tone:['needs_answer','waiting','pending','awaiting_host','host_taken'].includes(status)?'waiting':/failed|rejected|error|uncertain/.test(status)?'failed':/cancel|skip/.test(status)?'idle':end?'done':'active'});
 };
 const seenAttempts=new Set(),seenStages=new Set();
 for(const step of Object.values(run.steps||{})){
  const activation=run.activations?.[step.stage_activation_id];
  seenStages.add(step.stage_activation_id);
  const attempts=byStep.get(step.id)||[];
  const order=new Map((step.attempt_ids||[]).map((id,i)=>[id,i]));
  attempts.sort((a,b)=>(order.get(a.id)??Infinity)-(order.get(b.id)??Infinity)||a.admitted_run_version-b.admitted_run_version||a.id.localeCompare(b.id));
  if(!attempts.length)append(activation,step,step,0);
  attempts.forEach((attempt,i)=>{seenAttempts.add(attempt.id);append(activation,step,attempt,i+1);});
 }
 for(const attempt of Object.values(run.attempts||{}))if(!seenAttempts.has(attempt.id))append(run.activations?.[attempt.stage_activation_id],null,attempt,1);
 for(const activation of Object.values(run.activations||{}))if(!seenStages.has(activation.id))append(activation,null,activation,0);
 return rows.sort((a,b)=>(Date.parse(a.start)||0)-(Date.parse(b.start)||0)||a.stage.localeCompare(b.stage)||a.attemptNumber-b.attemptNumber);
}

function createMonitorHistory({historyBox,timelineBox,readIndex,navigate,link,esc,label,duration,date}){
 let key='',frames=[],through=0,controller=null,indexError=false,view=null,cut=null,playing=false,timer=0,dragging=false,suspended=false;
 const stop=()=>{playing=false;clearTimeout(timer);};
 const reset=()=>{
  stop();controller?.abort();controller=null;key='';frames=[];through=0;indexError=false;view=null;cut=null;dragging=false;
  historyBox.replaceChildren();timelineBox.replaceChildren();
 };
 const chosen=()=>cut===null?frames.length-1:frames.findLastIndex(frame=>frame<=Number(cut));
 const move=index=>{if(frames[index]!==undefined)navigate(String(frames[index]),playing);};
 function show(){
  if(!view)return;
  if(!historyBox.querySelector('.history-controls')){
   historyBox.innerHTML=`<div class="history-controls">
    <b>История Run</b>
    <button type="button" class="history-toggle" data-h="expand" aria-expanded="false" aria-controls="history-playback">История Run <span class="history-position"></span></button>
    <div id="history-playback">
     <button type="button" data-h="prev" aria-label="Предыдущий снимок">‹</button>
     <input type="range" aria-label="Снимок Run" min="1" step="1">
     <button type="button" data-h="next" aria-label="Следующий снимок">›</button>
     <output></output><button type="button" data-h="play"></button>
     <button type="button" data-h="retry" hidden>Повторить чтение</button>
    </div>
    <button type="button" data-h="live">К текущему Run</button>
   </div>`;
  }
  const control=name=>historyBox.querySelector('[data-h="'+name+'"]');
  const index=chosen(),range=historyBox.querySelector('input'),rows=frames.length;
  control('prev').disabled=index<=0;control('next').disabled=index<0 || index>=rows-1;
  control('play').disabled=rows<2;control('play').textContent=playing?'Пауза':'Воспроизвести';
  control('play').setAttribute('aria-pressed',String(playing));control('live').hidden=cut===null;control('retry').hidden=!indexError;
  range.max=String(Math.max(1,rows));if(!dragging)range.value=String(Math.max(1,index+1));range.disabled=rows<2;
  const at=date(view.run.last_observed?.utc),position=rows&&index>=0?(index+1)+' / '+rows:'…';
  const text=indexError?'История недоступна':(cut===null?'Текущий':'Снимок')+' · '+position+' · '+at;
  historyBox.querySelector('.history-position').textContent=cut!==null?'Снимок · '+at:indexError?'Недоступна':position;
  if(!dragging)historyBox.querySelector('output').textContent=text;range.setAttribute('aria-valuetext',text);
  clearTimeout(timer);
  if(playing){
   if(index>=rows-1){stop();control('play').textContent='Воспроизвести';control('play').setAttribute('aria-pressed','false');}
   else timer=setTimeout(()=>move(index+1),900);
  }
 }
 async function extend(){
  if(!view||controller||suspended)return;
  const flight=new AbortController();controller=flight;
  const staged=[];
  try {
   let cursor=through,bound;
   for(;;){
    const page=await readIndex(cursor,bound,flight.signal);
    if(flight.signal.aborted)return;
    staged.push(...page.cuts);bound=page.through;
    if(!page.more)break;
    if(page.after<=cursor)throw new Error('History cursor did not advance');
    cursor=page.after;
   }
   frames=frames.concat(staged);through=bound;indexError=false;
  }catch{if(!flight.signal.aborted){indexError=true;stop();}}
  finally{if(controller===flight){controller=null;show();}}
 }
 historyBox.addEventListener('change',event=>{if(event.target.matches('input[type="range"]')){dragging=false;stop();move(Number(event.target.value)-1);}});
 historyBox.addEventListener('input',event=>{if(event.target.matches('input[type="range"]')){dragging=true;stop();historyBox.querySelector('output').textContent='Снимок '+event.target.value+' / '+frames.length;}});
 historyBox.addEventListener('click',event=>{
  const action=event.target.closest('[data-h]')?.dataset.h;
  if(!action)return;
  const index=chosen();
  if(action==='expand'){
   const toggle=historyBox.querySelector('.history-toggle'),open=toggle.getAttribute('aria-expanded')==='true';
   toggle.setAttribute('aria-expanded',String(!open));
   if(open){stop();show();}
   return;
  }
  if(action==='play'){
   if(playing){stop();show();return;}
   playing=true;
   move(index>=frames.length-1?0:index+1);
   return;
  }
  stop();
  if(action==='live')navigate(null,false);
  if(action==='prev')move(index-1);
  if(action==='next')move(index+1);
  if(action==='retry')extend();
 });
 function sync(next,nextKey,nextCut){
  if(nextKey!==key){reset();key=nextKey;}
  view=next;cut=nextCut;show();
  if(!indexError&&(!through||through<view.event_sequence))extend();
 }
 function pending(){
  clearTimeout(timer);view=null;
  const status=historyBox.querySelector('output');if(status)status.textContent='Читаем снимок…';
  timelineBox.replaceChildren();
 }
 function timeline(state,liveAttempts=new Set()){
  const rows=timelineRows(state.run);
  if(!rows.length){timelineBox._markup='';timelineBox.innerHTML='<p class="muted">Исполнения ещё не записаны.</p>';return;}
  const timings=new Map();
  function index(node){if(node){timings.set(node.id,node.metrics?.elapsed);for(const child of node.children||[])index(child);}}
  index(state.timing?.root);
  const latest=Date.parse(monitorIntervalEnd(state));
  let start=Date.parse(state.run.created?.utc),end=latest;
  for(const row of rows){
   const from=Date.parse(row.start),to=Date.parse(row.end);
   if(Number.isFinite(from))start=Number.isFinite(start)?Math.min(start,from):from;
   if(Number.isFinite(to))end=Number.isFinite(end)?Math.max(end,to):to;
  }
  const timeTag=n=>{
   if(!Number.isFinite(n))return '<time>—</time>';
   const time=new Date(n),sameDay=new Date(start).toDateString()===new Date(end).toDateString();
   const options={hour:'2-digit',minute:'2-digit',second:'2-digit'};
   if(!sameDay)Object.assign(options,{year:'numeric',month:'2-digit',day:'2-digit'});
   if(end-start<1000)options.fractionalSecondDigits=3;
   return '<time datetime="'+time.toISOString()+'">'+esc(time.toLocaleString('ru-RU',options))+'</time>';
  };
  const span=end-start,pos=n=>span>0?Math.min(100,Math.max(0,100*(n-start)/span)):0;
  const axis='<div class="timeline-axis"><b>Шаг и попытка</b><div>'+timeTag(start)+timeTag(end)+'</div><span>Длительность</span></div>';
  const observed=state.run.last_observed?.utc;
  const boundary=!state.run.settled&&Number.isFinite(latest)&&rows.some(row=>!row.end)
   ? '<p class="muted">Последнее наблюдение Run · '+esc(date(observed))+' · Открытые интервалы рассчитаны на '+esc(date(monitorIntervalEnd(state)))+'</p>' : '';
  const markup=boundary+axis+rows.map(row=>{
   const from=Date.parse(row.start),to=row.end?Date.parse(row.end):latest;
   const recorded=Number.isFinite(from)&&Number.isFinite(to)&&to>=from;
   const tip=liveAttempts.has(row.id)?'<line class="timeline-live-tip" x1="'+pos(to)+'%" x2="'+pos(to)+'%" y1="15%" y2="85%"/>':'';
   const bar=recorded?'<svg class="timeline-bar '+row.tone+'" aria-hidden="true" width="100%" height="100%"><rect x="'+pos(from)+'%" y="20%" width="'+Math.max(0,pos(to)-pos(from))+'%" height="60%" rx="2"/><line x1="'+pos(from)+'%" x2="'+pos(from)+'%" y1="23%" y2="77%"/>'+tip+'</svg>':'';
   const caption=[row.branch,row.attemptNumber?'Попытка '+row.attemptNumber:'',label(row.status)].filter(Boolean).join(' · ');
   const timing=timings.get(row.id);
   return '<a class="timeline-row" href="'+esc(link(row))+'"><span><strong>'+esc(row.stage)+'</strong><small>'+esc(caption)+'</small></span><span class="timeline-track" title="'+esc((row.start?date(row.start):'Начало не записано')+' → '+(row.end?date(row.end):'На момент расчёта · '+date(monitorIntervalEnd(state))))+'">'+bar+'</span><span class="timeline-duration">'+esc(timing?duration(timing):'Нет замера')+'</span></a>';
  }).join('');
  // A live refresh must not discard keyboard focus when the lanes are unchanged.
  if(timelineBox._markup!==markup||!timelineBox.childElementCount){const focus=timelineBox.contains(document.activeElement)?document.activeElement.getAttribute('href'):null;timelineBox.innerHTML=markup;timelineBox._markup=markup;if(focus)[...timelineBox.querySelectorAll('a')].find(a=>a.getAttribute('href')===focus)?.focus({preventScroll:true});}
 }
 function suspend(){
  suspended=true;stop();controller?.abort();controller=null;
 }
 function resume(){
  suspended=false;
  if(view && (!through || through<view.event_sequence)){indexError=false;extend();}
 }
 return {sync,timeline,pending,reset,stop,suspend,resume};
}
if(typeof module!=='undefined')module.exports={monitorExecutionStates,monitorIntervalEnd,timelineRows,createMonitorHistory};

// Event captions use facts from the event. The selected snapshot supplies only
// immutable identities, branch membership and the pinned workflow vocabulary.
const historyCaptions={
 'run.created':['Задача создана','Создан'],
 'run.restricted':['Для задачи появилось ограничение','Ограничение','waiting'],
 'run.reopened':['Задачу открыли снова','Возобновлён','running'],
 'run.recovered':['Работу по задаче восстановили','Восстановлен','running'],
 'stop.released':['Снята причина остановки','Можно продолжать'],
 'attempt.resolved':['Стало известно, чем закончилось задание','Итог известен'],
 'attempt.observed':['Появились новые сведения о работе','Наблюдение'],
 'attempt.cost_reported':['Исполнитель сообщил о расходах','Данные получены'],
 'check.admitted':['Проверка готова начаться','Можно начать'],
 'check.dispatching':['Исполнителю передают проверку','Передаётся','running'],
 'check.started':['Проверка началась','В работе','running'],
 'check.observed':['Появились новые сведения о проверке','Наблюдение'],
 'check.settled':['Проверка закончилась','Проверка завершена','completed'],
 'check.resolved':['Стало известно, чем закончилась проверка','Итог известен'],
 'check.recovered':['Работу над проверкой восстановили','Восстановлено'],
 'step.publication':['Результат шага теперь доступен','Опубликовано'],
 'artifact.publication_prepared':['Материал готов к публикации','Подготовлено'],
 'artifact.publication_checked':['Материал проверили перед публикацией','Проверено','completed'],
 'artifact.publication_checks_failed':['Материал не прошёл проверку','Ошибка','failed'],
 'action.intent_proposed':['Появилось предложение о следующем действии','На рассмотрении','waiting'],
 'action.admitted':['Действие можно выполнить','Разрешено'],
 'diagnostic.recorded':['Появилось сообщение о ходе работы','Диагностика'],
 'stage.error_handled':['Сработало правило на случай ошибки','Ошибка обработана'],
 'stage.call_returned':['Получен результат вложенной работы','Результат получен','completed'],
 'stage.owner_finished':['Шаг с участием владельца завершён','Завершено','completed'],
 'stage.map_entered':['Началась работа со списком','В работе','running'],
 'stage.map_empty':['Список пуст. Обрабатывать нечего','Нет элементов'],
 'wait.event_received':['Пришёл сигнал','Сигнал получен'],
 'wait.reserved':['Сигнал закреплён за шагом','Зарезервировано'],
 'guard.observed':['Система проверила, можно ли продолжать','Проверено','completed'],
 'guard.processed':['Система применила правило продолжения','Обработано'],
 'run.context_pinned':['Система сохранила исходные данные задачи','Сохранено'],
 'acceptance.prepared':['Результат отправлен на проверку','Проверяется','waiting'],
 'acceptance.passed':['Результат прошёл проверку','Принято','completed'],
 'acceptance.failed':['Результат не прошёл проверку','Ошибка','failed'], 'run.recovery_created':['Создана задача для восстановления работы','Создан'],
 'attempt.session_taken':['Исполнитель взял задание','Принято','awaiting_host'],
 'attempt.admitted':['Задание готово к работе','Можно начать'],
 'attempt.dispatching':['Система передаёт задание исполнителю','Передаётся','running'],
 'attempt.started':['Исполнитель начал работу','В работе','running'],
 'attempt.result_candidate':['Исполнитель передал результат','Получен результат','completed'],
 'attempt.settled':['Работа над заданием закончилась','Работа закончена','completed'],
 'attempt.accepted':['Результат шага принят','Принято','completed'],
 'decision.requested':['Нужен ответ владельца','Нужен ответ','needs_answer'],
 'decision.answered':['Ответ получен','Ответ получен','completed'],
 'decision.defaulted':['Система выбрала ответ по умолчанию','Ответ получен','completed'],
 'stage.parallel_entered':['Работа разделилась на ветви','Параллельно','running'],
 'stage.join_decided':['Учтён результат работы ветви','Переход'],
 'stage.choice_decided':['Выбран следующий шаг','Маршрут выбран'],
 'stage.repeat_entered':['Начался новый круг работы','В работе','running'],
 'stage.repeat_decided':['Проверено, нужен ли ещё один повтор','Переход'],
 'stage.wait_entered':['Шаг ждёт сигнала','Ожидание','waiting'],
 'stage.wait_resolved':['Ожидание сигнала закончилось','Сигнал обработан','completed'],
 'stage.failed':['На шаге произошла ошибка','Ошибка','failed'],
 'stage.activated':['Открыт следующий шаг','Шаг открыт','running'],
 'run.finished':['Работа по задаче закончилась','Завершён','completed'],
 'run.resumed':['Работа по задаче продолжилась','Возобновлён','running'],
 'invocation.created':['Сценарий готов к запуску','Создано'],
 'invocation.finished':['Работа по сценарию закончилась','Завершён','completed']
};
function hostName(id){
 const names={'codex-app':'Codex App','codex-cli':'Codex CLI',codex:'Codex','claude-code':'Claude Code'};
 return Object.hasOwn(names,id)?names[id]:id;
}

function executorHistoryTitle(event,attempt,view){
 const d=event.data || {};
 if(attempt?.session || event.type==='attempt.session_taken'){
  if(event.type==='attempt.admitted')return view.launch_host?'Задание отправлено ИИ-агенту «'+hostName(view.launch_host)+'»':'Задание отправлено ИИ-агенту';
  if(event.type==='attempt.session_taken')return d.host?'ИИ-агент «'+hostName(d.host)+'» взял задание':'ИИ-агент взял задание';
  return '';
 }
 if(!['attempt.admitted','attempt.dispatching','attempt.started'].includes(event.type))return '';
 const executor=view.program_executors?.[d.attempt_id];
 const script=executor?.kind==='script';
 const name=executor?.name || d.process_observation?.identity?.executable?.split('/').pop();
 const who=(script?'скрипт':'программа')+(name?' «'+name+'»':'');
 if(event.type==='attempt.admitted')return attempt || executor?'Задание выполнит '+who:'Задание передано';
 if(event.type==='attempt.dispatching')return (script?'Скрипт':'Программа')+(name?' «'+name+'»':'')+' готовится к запуску';
 return (script?'Запущен ':'Запущена ')+who;
}

// Only the recorded aggregate can say which branches contributed, including
// when a quorum left completed or cancelled branches outside its selection.
function selectedHistoryBranches(run,decision,manifest){
 if(manifest?.stage_activation_id!==decision.stage_activation_id || manifest.join_result!=='satisfied')return null;
 if(!Array.isArray(manifest.branches) || !Array.isArray(manifest.selected_branch_ids))return null;
 const branches=new Map(manifest.branches.map(b=>[b.id,b]));
 const ids=[];
 for(const name of manifest.selected_branch_ids){
  const b=branches.get(name),inv=run.invocations?.[b?.workflow_invocation_id];
  if(!inv || b.run_id!==run.id || inv.branch_id!==name || inv.caller_stage_activation_id!==decision.stage_activation_id)return null;
  ids.push(inv.id);
 }
 return new Set(ids).size===ids.length?ids:null;
}

function workHistoryRows(run,events,scope,label,findDecision,view={},joins=new Map()){
 const rows=[];
 const changedByCut=new Map();
 for(const event of events){
  if(event.type!=='state.changed')continue;
  const changes=changedByCut.get(event.cut)||new Map();
  for(const t of event.data?.transitions||[])changes.set(t.id,t);
  changedByCut.set(event.cut,changes);
 }
 const namedByCut=new Map();
 function subject(d){
  const decision=d.request||d.answer||{};
  return d.check_execution_id || d.attempt_id || decision.attempt_id || decision.owner_target?.stage_activation_id || d.stage_activation_id || d.step_instance_id || d.workflow_invocation_id || d.caller_stage_activation_id;
 }
 for(const event of events){
  if(!historyCaptions[event.type])continue;
  const ids=namedByCut.get(event.cut)||new Set();
  ids.add(subject(event.data||{}) || (event.type.startsWith('run.')?run.id:null));
  namedByCut.set(event.cut,ids);
 }
 function statusName(t){
  if(t.to==='ready')return t.kind==='activation'?'Можно начать':'Готов';
  if(t.to==='pending')return t.kind==='attempt'?'Задание передано':'Ожидание';
  return ({running:'В работе',skipped:'Пропущен'})[t.to] || label(t.to);
 }
 for(const event of events){
  const d=event.data||{},time=d.observation?.utc;
  function append(title,status,statusKey,id,at=time){
   const attempt=run.attempts?.[id],step=run.steps?.[attempt?.step_instance_id||id];
   const check=run.check_executions?.[id]?.request;
   const activation=run.activations?.[attempt?.stage_activation_id || step?.stage_activation_id || check?.stage_activation_id || d.stage_activation_id || id];
   const invocation=run.invocations?.[d.workflow_invocation_id || activation?.workflow_invocation_id || check?.workflow_invocation_id || id];
   const parts=scope(run,activation,attempt,invocation);
   const runEvent=event.type.startsWith('run.') || (run.id && id===run.id);
   const lane=invocation?.id || (runEvent && (run.root_workflow_invocation_id || run.id)) || '';
   const context=parts.join(' / ') || d.stage_id || (runEvent?'Вся задача':'');
   const branch=invocation?.branch_id;
   const stepTitle=activation && (attempt?scope(run,activation,null,invocation):parts).at(-1);
   if(stepTitle && event.type==='state.changed' && activation.id===id){
    const name='«'+stepTitle+'»';
    const action={ready:'Можно начать шаг '+name,running:'Начался шаг '+name,completed:'Завершён шаг '+name,skipped:'Пропущен шаг '+name,failed:'Ошибка на шаге '+name};
    title=action[statusKey] || title;
   }
   if(stepTitle && event.type==='stage.activated')title='Открыт шаг «'+stepTitle+'»';
   title=executorHistoryTitle(event,attempt,view) || title;
   if(event.type==='stage.repeat_decided' && d.route==='continue')title='Шаг нужно повторить';
   if(event.type==='stage.join_decided' && d.route==='next_branch' && d.next_branch_id)title='Следующая ветвь — «'+d.next_branch_id+'»';
   if(['stage.repeat_decided','stage.choice_decided','stage.join_decided'].includes(event.type) && d.next_stage_id){
    const next=scope(run,{stage_id:d.next_stage_id,workflow_invocation_id:d.workflow_invocation_id}).at(-1) || d.next_stage_id;
    title='Следующий шаг — «'+next+'»';
   }
   if(event.type==='invocation.created' && branch)title='Открыта ветвь «'+branch+'»';
   if(event.type==='invocation.finished' && branch)title='Работа в ветви «'+branch+'» закончилась';
   if(event.type==='decision.requested'){
    const question=findDecision?.(run,d.request?.decision_id)?.title;
    if(question)title='Вопрос владельцу — «'+question+'»';
   }
   let track=lane,caption=context,path=parts;
   let connections=[];
   if(event.type==='invocation.created' && invocation?.parent_invocation_id)connections=[invocation.parent_invocation_id];
   if(event.type==='stage.join_decided'){
    const finished=['satisfied','unsatisfied'].includes(d.route);
    const branchRun=run.invocations?.[d.branch_workflow_invocation_id];
    if(finished){
     connections=d.route==='satisfied'?(joins.get(d.id) || []):[];
     if(d.route==='unsatisfied')title='Условие сбора результатов ветвей не выполнено';
     else if(connections.length===2)title='Собраны результаты двух ветвей';
     else title=connections.length===1?'В общий результат вошла одна ветвь':'Собраны результаты ветвей';
     if(connections.length)caption=connections.map(id=>run.invocations[id].branch_id).join(' + ');
     else if(d.route==='satisfied')caption='Список выбранных ветвей недоступен';
     path=[];
    }else if(branchRun){
     track=branchRun.id;path=scope(run,null,null,branchRun);caption=path.join(' / ');
     if(d.route==='recorded')title='Результат ветви учтён. Ждём остальные ветви';
    }
   }
   rows.push({event,title,status,statusKey,context:caption,parts:path,id,time:at,branch:track,connections});
  }
  if(event.type==='state.changed' && Array.isArray(d.transitions) && d.transitions.length){
   const named=namedByCut.get(event.cut);
   const changes=d.transitions.filter(t=>['activation','attempt','run','check_execution'].includes(t.kind));
   for(const t of changes.length?changes:d.transitions){
    if(named?.has(t.id))continue;
    const name={activation:'Шаг',attempt:'Задание',run:'Задача',check_execution:'Проверка',invocation:'Сценарий',step:'Шаг'}[t.kind]||'Работа';
    const stageAction={ready:'Задание готово к работе',running:'Работа над шагом началась',completed:'Шаг завершён',failed:'На шаге произошла ошибка',skipped:'Шаг пропущен'};
    const runAction={ready:'Всё готово к началу работы',running:'Работа по задаче началась',completed:'Работа по задаче завершена',failed:'Задача завершилась ошибкой',cancelled:'Задачу отменили',waiting:'Работа по задаче приостановлена'};
    const title=(t.kind==='activation' && stageAction[t.to]) || (t.kind==='run' && runAction[t.to]) || name+' · '+statusName(t);
    append(title,statusName(t),t.to,t.id,t.at?.utc||time);
   }
   continue;
  }
  if(!historyCaptions[event.type] && namedByCut.has(event.cut))continue;
  const [title,status,badgeStatus]=historyCaptions[event.type]||['Записано событие','Записано'];
  const id=subject(d) || (event.type.startsWith('run.')?run.id:null);
  const change=changedByCut.get(event.cut)?.get(id);
  const recordedStatus=change || (d.status?{kind:d.check_execution_id?'check_execution':'',to:d.status}:null);
  append(title,recordedStatus?statusName(recordedStatus):status,recordedStatus?.to || badgeStatus || '',id);
 }
 return rows;
}
if(typeof module!=='undefined')Object.assign(module.exports,{workHistoryRows,selectedHistoryBranches});
