'use strict';

// Wall-clock positions let simultaneous branches share one axis. The recorded
// timing tree supplies durations (including "unknown") independently of UTC.
function timelineRows(run) {
 const rows=[], byStep=new Map();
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
  const isAttempt=attemptNumber>0, waiting=isAttempt&&run.pending_decision?.attempt_id===object.id;
  const status=waiting?'Нужен ответ':object.status;
  const start=(isAttempt?object.admitted:object.created)?.utc;
  const end=object.settled?.utc;
  rows.push({id:object.id,stage:activation?.stage_id||step?.definition_ref?.id||object.id,invocation:activation?.workflow_invocation_id||'',
   branch:laneName(activation?.workflow_invocation_id),status,attemptNumber,start,end,
   tone:waiting?'waiting':/failed|rejected|error|uncertain/.test(status)?'failed':/cancel|skip/.test(status)?'idle':end?'done':'active'});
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
 let key='',frames=[],through=0,controller=null,indexError=false,view=null,cut=null,playing=false,timer=0,dragging=false;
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
   historyBox.innerHTML='<div class="history-controls"><b>История Run</b><button type="button" data-h="prev" aria-label="Предыдущий снимок">‹</button><input type="range" aria-label="Снимок Run" min="1" step="1"><button type="button" data-h="next" aria-label="Следующий снимок">›</button><output></output><button type="button" data-h="play"></button><button type="button" data-h="live">К текущему Run</button><button type="button" data-h="retry" hidden>Повторить чтение</button></div>';
  }
  const control=name=>historyBox.querySelector('[data-h="'+name+'"]');
  const index=chosen(),range=historyBox.querySelector('input'),rows=frames.length;
  control('prev').disabled=index<=0;control('next').disabled=index<0 || index>=rows-1;
  control('play').disabled=rows<2;control('play').textContent=playing?'Пауза':'Воспроизвести';
  control('play').setAttribute('aria-pressed',String(playing));control('live').hidden=cut===null;control('retry').hidden=!indexError;
  range.max=String(Math.max(1,rows));if(!dragging)range.value=String(Math.max(1,index+1));range.disabled=rows<2;
  const at=date(view.run.last_observed?.utc),position=rows&&index>=0?(index+1)+' / '+rows:'…';
  const text=indexError?'История недоступна':(cut===null?'Текущий':'Снимок')+' · '+position+' · '+at;
  if(!dragging)historyBox.querySelector('output').textContent=text;range.setAttribute('aria-valuetext',text);
  clearTimeout(timer);
  if(playing){
   if(index>=rows-1){stop();control('play').textContent='Воспроизвести';control('play').setAttribute('aria-pressed','false');}
   else timer=setTimeout(()=>move(index+1),900);
  }
 }
 async function extend(){
  if(!view||controller)return;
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
 function timeline(state){
  const rows=timelineRows(state.run);
  if(!rows.length){timelineBox._markup='';timelineBox.innerHTML='<p class="muted">Исполнения ещё не записаны.</p>';return;}
  const timings=new Map();
  function index(node){if(node){timings.set(node.id,node.metrics?.elapsed);for(const child of node.children||[])index(child);}}
  index(state.timing?.root);
  const latest=Date.parse(state.run.settled?.utc||state.run.last_observed?.utc);
  let start=Date.parse(state.run.created?.utc),end=latest;
  for(const row of rows){
   const from=Date.parse(row.start),to=Date.parse(row.end);
   if(Number.isFinite(from))start=Number.isFinite(start)?Math.min(start,from):from;
   if(Number.isFinite(to))end=Number.isFinite(end)?Math.max(end,to):to;
  }
  const clock=n=>Number.isFinite(n)?new Date(n).toLocaleTimeString('ru-RU'):'—';
  const span=end-start,pos=n=>span>0?Math.min(100,Math.max(0,100*(n-start)/span)):0;
  const axis='<div class="timeline-axis"><b>Шаг и попытка</b><div><time>'+esc(clock(start))+'</time><time>'+esc(clock(end))+'</time></div><span>Длительность</span></div>';
  const markup=axis+rows.map(row=>{
   const from=Date.parse(row.start),to=row.end?Date.parse(row.end):latest;
   const recorded=Number.isFinite(from)&&Number.isFinite(to)&&to>=from;
   const bar=recorded?'<svg class="timeline-bar '+row.tone+'" aria-hidden="true" width="100%" height="100%"><rect x="'+pos(from)+'%" y="20%" width="'+Math.max(0,pos(to)-pos(from))+'%" height="60%" rx="2"/><line x1="'+pos(from)+'%" x2="'+pos(from)+'%" y1="23%" y2="77%"/></svg>':'';
   const caption=[row.branch,row.attemptNumber?'Попытка '+row.attemptNumber:'',label(row.status)].filter(Boolean).join(' · ');
   const timing=timings.get(row.id);
   return '<a class="timeline-row" href="'+esc(link(row))+'"><span><strong>'+esc(row.stage)+'</strong><small>'+esc(caption)+'</small></span><span class="timeline-track" title="'+esc((row.start?date(row.start):'Начало не записано')+' → '+(row.end?date(row.end):'На момент наблюдения'))+'">'+bar+'</span><span class="timeline-duration">'+esc(timing?duration(timing):'Нет замера')+'</span></a>';
  }).join('');
  // A live refresh must not discard keyboard focus when the lanes are unchanged.
  if(timelineBox._markup!==markup||!timelineBox.childElementCount){const focus=timelineBox.contains(document.activeElement)?document.activeElement.getAttribute('href'):null;timelineBox.innerHTML=markup;timelineBox._markup=markup;if(focus)[...timelineBox.querySelectorAll('a')].find(a=>a.getAttribute('href')===focus)?.focus({preventScroll:true});}
 }
 return {sync,timeline,pending,reset,stop};
}
if(typeof module!=='undefined')module.exports={timelineRows,createMonitorHistory};
