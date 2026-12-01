'use strict';

const byId = id => document.getElementById(id);
const esc = value => String(value ?? '').replace(/[&<>"']/g, c => ({'&':'&amp;', '<':'&lt;', '>':'&gt;', '"':'&quot;', "'":'&#39;'}[c]));
const labels = {
 active:'В работе', paused:'Приостановлен', cancelling:'Отменяется', cancelled:'Отменён', succeeded:'Успешно', failed:'Ошибка',
 confirmed:'Результат подтверждён', closed:'Закрыта', reconcile:'Нужна сверка', waiting_human:'Нужен ответ',
 dispatching:'Запускается', waiting_confirmation:'Проверить результат', waiting_retry:'Требуется повтор', blocked:'Ждёт зависимости',
 working:'В работе', ready:'Готова к запуску', opening_chat:'Создаётся чат', choosing_workflow:'Выбирается workflow',
 waiting_capacity:'Ждёт свободный слот', waiting_resource:'Ждёт ресурс', running:'Выполняется', waiting:'Ожидание',
 completed:'Завершён', started:'Запущен', terminal:'Завершён', admitted:'Допущен', pending:'Ожидает',
 idle:'Ожидает', stalled:'Приостановлен', abandoned:'Остановлен'
};
const chatLabels = {ready:'Доступен', unavailable:'Недоступен', opening:'Создаётся', unknown:'Нужна сверка'};
const needsAction = new Set(['waiting_human','waiting_confirmation','waiting_retry','reconcile']);
function tone(status) {
 if (needsAction.has(status) || ['unavailable','unknown','paused'].includes(status)) return 'attention';
 if (['failed','abandoned'].includes(status)) return 'bad';
 if (['confirmed','succeeded','completed'].includes(status)) return 'good';
 if (['active','working','running','dispatching'].includes(status)) return 'active';
 return '';
}
function badge(status, text) {
 return '<span class="ep-status '+tone(status)+'">'+esc(text || labels[status] || status)+'</span>';
}
function link(url, label) {return '<a href="'+esc(url)+'">'+esc(label)+'</a>';}
function epicName(epic) {
 if(epic.subject) return epic.subject;
 return 'Эпик '+epic.orchestrator_run_id.replace(/^run:/,'').slice(0,12);
}
function route(source, epic, task='', reader) {
 const p = new URLSearchParams({source,epic});
 if (task) p.set('task',task);
 if(reader){p.set('child',reader.get('run'));copyReaderFields(p,reader);}
 return '#'+p;
}
const readerFields=['tab','cut','node','invocation','definition','artifact','file','event','decision','decision_attempt','decision_activation','decision_digest','decision_record'];
function copyReaderFields(to,from){
 for(const key of readerFields){
  if(from.has(key))to.set(key,from.get(key));
 }
}
function runURL(source, run, tab='overview', embedded=false, selection) {
 const p = new URLSearchParams({source,run,tab});
 if (embedded) p.set('embedded','1');
 if(selection)copyReaderFields(p,selection);
 return './#'+p;
}
function chatURL(chat) {
 try {
  const url = new URL(chat.url);
  if (url.protocol==='https:' || (url.protocol==='codex:' && url.hostname==='threads')) return url.href;
 } catch {}
 return '';
}
async function api(path, params, signal) {
 const response = await fetch(path+'?'+new URLSearchParams(params),{signal, cache:'no-store'});
 const data = await response.json();
 if (!response.ok) throw new Error(data.detail || data.title || data.code || 'HTTP '+response.status);
 return data;
}
let request, pageKey='', catalogRows=[], failures=[], loading=false, detail, sharedSource='', selected='', displaySignature='', busy=false;
let focusTask=false,returnToCatalogue=null;
function showCatalogue() {
 const query = byId('search').value.trim().toLocaleLowerCase();
 const status = byId('status-filter').value;
 const rows = catalogRows.filter(r=>(!status || r.status===status) && [r.subject,r.orchestrator_run_id,r.project,r.source].some(v=>String(v||'').toLocaleLowerCase().includes(query)));
 rows.sort((a,b)=>(a.project||'').localeCompare(b.project||'')||(a.subject||a.orchestrator_run_id).localeCompare(b.subject||b.orchestrator_run_id));
 byId('catalogue-status').textContent=loading?'Чтение источников…':('Найдено эпиков · '+rows.length);
 byId('failures').innerHTML=failures.length?'<details class="ep-subsection"><summary>Недоступные источники · '+failures.length+'</summary><ul>'+failures.map(s=>'<li>'+esc(s)+'</li>').join('')+'</ul></details>':'';
 byId('rows').innerHTML=rows.length?'<div class="ep-scroll"><table class="ep-table"><thead><tr><th>Эпик</th><th>Проект</th><th>Состояние</th><th>Подтверждено задач</th></tr></thead><tbody>'+rows.map(r=>'<tr><th>'+link(route(r.source,r.orchestrator_run_id),epicName(r))+'<small class="ep-meta">'+esc(r.orchestrator_run_id)+'</small></th><td>'+esc(r.project)+'</td><td>'+badge(r.status)+'</td><td>'+r.confirmed+' / '+r.task_count+'</td></tr>').join('')+'</tbody></table></div>':
 (loading?'':'<p class="ep-empty">'+(query||status?'Нет эпиков с такими параметрами.':(failures.length?'В доступных источниках эпиков нет.':'В подключённых источниках пока нет эпиков.'))+'</p>');
}
async function loadCatalogue(signal) {
 catalogRows=[]; failures=[]; loading=true; showCatalogue();
 try {
  const sources=await api('api/epic-sources',{},signal);
  let index=0;
  async function readSources() {
   while(index<sources.length && !signal.aborted) {
    const s=sources[index++];
    try {
     if(s.error || s.conflict) throw new Error(s.error || 'Конфликт источников');
     let after='';
     do {
      const page=await api('api/epics',{source:s.id,after},signal);
      if(signal.aborted) return;
      for(const item of page.epics) catalogRows.push({...item,source:s.id,project:item.project || s.project || s.id});
      after=page.next;
      if(page.epics.length) showCatalogue();
     } while(after && !signal.aborted);
    } catch(error) {if(!signal.aborted) failures.push((s.project || s.id)+' · '+error.message);}
   }
  }
  await Promise.all(Array.from({length:Math.min(3,sources.length)},readSources));
 } catch(error) {
  if(!signal.aborted) failures.push('Каталог · '+error.message);
 } finally {
  if(!signal.aborted){
   loading=false;showCatalogue();
   if(returnToCatalogue){
    const {scroll,href}=returnToCatalogue;
    returnToCatalogue=null;
    if(href)Array.from(byId('rows').querySelectorAll('a')).find(a=>a.getAttribute('href')===href)?.focus({preventScroll:true});
    window.scrollTo(0,scroll);
   }
  }
 }
}

function chatState(t) {
 return t.state.chat ? badge(t.state.chat.status,chatLabels[t.state.chat.status] || t.state.chat.status) : '<span class="muted">Нет чата</span>';
}
function runState(t) {
 if(!t.state.run_id) return '<span class="muted">Нет Run</span>';
 const status=t.run_outcome || t.run_status;
 return status?badge(status):'<span class="muted">Нет статуса</span>';
}
function taskLink(id) {return link(route(sharedSource,detail.orchestrator_run_id,id),id);}
function dependencyMap(selectedTask) {
 const nodes = new Map(detail.tasks.map(t=>[t.definition.id,t]));
 const ranks=new Map(), positions=new Map(), counts=[];
 function rank(task) {
  const id=task.definition.id;
  if(!ranks.has(id)){
   const parents=task.definition.depends_on || [];
   ranks.set(id,parents.length?1+Math.max(...parents.map(p=>rank(nodes.get(p)))):0);
  }
  return ranks.get(id);
 }
 const boxWidth=155, boxHeight=40, column=195, row=56;
 for(const task of detail.tasks){
  const depth=rank(task), lane=counts[depth] || 0;
  positions.set(task.definition.id,{x:12+depth*column,y:10+lane*row});
  counts[depth]=lane+1;
 }
 const width=Math.max(1,counts.length)*column-15, height=Math.max(1,...counts)*row+8;
 let paths='', boxes='';
 for(const task of detail.tasks) {
  const id=task.definition.id, pos=positions.get(id), y=pos.y+boxHeight/2;
  for(const parent of task.definition.depends_on || []) {
   const start=positions.get(parent), fromX=start.x+boxWidth, fromY=start.y+boxHeight/2;
   paths+='<path d="M'+fromX+' '+fromY+' C'+(fromX+20)+' '+fromY+' '+(pos.x-20)+' '+y+' '+pos.x+' '+y+'" marker-end="url(#ep-arrow)"/>';
  }
  const label=Array.from(id); const title=id+' · '+(labels[task.status]||task.status);
  boxes+='<a class="ep-node '+tone(task.status)+'" href="'+esc(route(sharedSource,detail.orchestrator_run_id,id))+'" aria-label="'+esc(title)+'" aria-current="'+(task===selectedTask)+'"><title>'+esc(title)+'</title><rect x="'+pos.x+'" y="'+pos.y+'" width="'+boxWidth+'" height="'+boxHeight+'" rx="5"/><text x="'+(pos.x+10)+'" y="'+(y+4)+'">'+esc(label.length>17?label.slice(0,16).join('')+'…':id)+'</text></a>';
 }
 return '<details class="ep-subsection" id="ep-map"><summary>Граф зависимостей</summary><div class="ep-map"><svg role="group" aria-label="Связи между задачами эпика" width="'+width+'" height="'+height+'" viewBox="0 0 '+width+' '+height+'"><defs><marker id="ep-arrow" viewBox="0 0 7 7" refX="6" refY="3.5" markerWidth="7" markerHeight="7" orient="auto"><path d="M0 0 L7 3.5 L0 7Z"/></marker></defs><g class="ep-edges">'+paths+'</g>'+boxes+'</svg></div></details>';
}
function detailSummary() {
 const tasks=detail.tasks;
 const attention=tasks.filter(t=>needsAction.has(t.status));
 const count=tasks.filter(t=>t.state.confirmation).length;
 const id=detail.orchestrator_run_id;
 return '<div class="ep-heading"><h1>'+esc(epicName(detail))+'</h1>'+badge(detail.status)+'</div><div class="ep-facts"><b>'+esc(detail.project || detail.project_id)+'</b><span>Подтверждено задач <b>'+count+' / '+tasks.length+'</b></span><span>Лимит параллельных задач <b>'+detail.parallelism+'</b></span><span>Хост <b>'+esc(detail.host)+'</b></span>'+link(runURL(sharedSource,id),'Run координатора ↗')+'</div>'+
 (attention.length?'<div class="ep-callout"><b>Требуют внимания</b><div class="ep-links">'+attention.map(t=>link(route(sharedSource,id,t.definition.id),t.definition.id+' · '+(labels[t.status]||t.status))).join('')+'</div></div>':'');
}
function taskDependencies(task){
 const blocked=new Set(task.blocked_by||[]);
 return (task.definition.depends_on||[]).map(id=>taskLink(id)+(blocked.has(id)?' (ожидается)':'')).join(', ')||'—';
}
function renderTasks(task) {
 return '<div class="ep-heading"><h2>Задачи эпика</h2></div><div class="ep-scroll"><table class="ep-table ep-task-table"><thead><tr><th scope="col">Задача</th><th scope="col">Состояние</th><th scope="col">Чат</th><th scope="col">Run</th><th scope="col" class="ep-dependency-cell">Зависит от</th></tr></thead><tbody>'+
 detail.tasks.map(t=>'<tr aria-current="'+(task===t)+'"><th scope="row">'+taskLink(t.definition.id)+'<small class="ep-description">'+esc(t.definition.description)+'</small></th><td data-label="Состояние">'+badge(t.status)+'</td><td data-label="Чат">'+chatState(t)+'</td><td data-label="Run">'+runState(t)+'</td><td data-label="Зависит от" class="ep-dependency-cell">'+taskDependencies(t)+'</td></tr>').join('')+'</tbody></table></div>'+dependencyMap(task);
}
function reason(t) {
 if(t.pending_decision) return 'Нужен ответ на запрос '+t.pending_decision.decision_id+'. Откройте вопрос или ответьте в привязанном чате задачи.';
 if(t.resource_wait) return 'Ожидает ресурсы · '+t.resource_wait.resources.map(r=>r.name+' (лимит '+r.limit+')').join(', ');
 if(t.state.wait_reason || t.state.closed_reason) return t.state.wait_reason || t.state.closed_reason;
 if(t.blocked_by?.length) return 'Для продолжения нужны подтверждённые результаты · '+t.blocked_by.join(', ');
 return ({waiting_confirmation:'Run завершился успешно. Требуется подтверждение результата.', waiting_retry:'Run завершился без подтверждённого результата.',waiting_capacity:'Все слоты эпика заняты.',reconcile:t.state.chat?.status==='unknown'?'Хост ещё не подтвердил создание чата.':'Проверьте результат операции Run.',waiting_human:'Предыдущий чат недоступен.'})[t.status] || t.reason || '';
}
function renderTask(t) {
 const state=t.state, def=t.definition;
 const child=state.run_id, chat=state.chat, chatHref=chat && chatURL(chat);
 const downstream=detail.tasks.filter(x=>x.definition.depends_on?.includes(def.id));
 const why=reason(t);
 const pending=t.pending_decision;
 const question=child && pending ? './#'+new URLSearchParams({source:sharedSource,run:child,tab:'facts',decision:pending.decision_id,...(pending.owner_target?{decision_activation:pending.owner_target.stage_activation_id,decision_record:String(pending.owner_target.record_number)}:{decision_attempt:pending.attempt_id}),decision_digest:pending.definition_digest,focus:'1'}) : '';
 const previous=(state.run_history||[]).filter(id=>id!==child);
 const chatHistory=(state.chat_history||[]).map(c=>{const url=chatURL(c);return '<li>'+esc(chatLabels[c.status]||c.status)+' · '+(url?link(url,c.id || c.operation_id):esc(c.id || c.operation_id))+'</li>';}).join('');
 let info='<div class="ep-heading"><h2 id="selected-title" tabindex="-1">Задача '+esc(def.id)+'</h2>'+badge(t.status)+'</div><p>'+esc(def.description)+'</p>'+
 '<div class="ep-facts"><span>Чат · '+chatState(t)+'</span><span>Run · '+runState(t)+'</span>'+(chatHref?link(chatHref,'Открыть чат ↗'):(chat?.id?'<code>'+esc(chat.id)+'</code>':''))+(child?link(runURL(sharedSource,child),'Открыть Run ↗'):'')+'</div>'+
 (why?'<p class="ep-callout">'+esc(why)+(question?' '+link(question,'Открыть вопрос ↗'):'')+'</p>':'')+
 (def.depends_on?.length?'<div class="ep-deps"><b>Зависит от</b>'+def.depends_on.map(taskLink).join('')+'</div>':'')+
 (downstream.length?'<div class="ep-deps"><b>От этой задачи зависят</b>'+downstream.map(d=>taskLink(d.definition.id)).join('')+'</div>':'')+
 '<details class="ep-subsection"><summary>Условия задачи и результат</summary><p>Допустимые запуски · '+esc((def.launches||[]).join(', '))+'</p><p>Ожидаемый результат · '+esc(def.result.output)+' · '+esc(def.result.verifier)+'</p>'+
 (state.confirmation?'<p>Подтверждённый артефакт · <code>'+esc(state.confirmation.result.artifact_id)+'</code> · ревизия '+esc(state.confirmation.result.revision)+'</p>':'')+'</details>';
 if(previous.length || chatHistory) info+='<details class="ep-subsection"><summary>Предыдущие Run и чаты</summary><ul>'+previous.map(id=>'<li>'+link(runURL(sharedSource,id),id)+'</li>').join('')+chatHistory+'</ul></details>';
 info+='<h3>Артефакты Run задачи</h3>';
 const expanded=Array.from(byId('task-info').querySelectorAll('details')).map(d=>d.open);
 byId('task-info').innerHTML=info;
 byId('task-info').querySelectorAll('details').forEach((d,i)=>d.open=Boolean(expanded[i]));
 syncReader(t);
}
function syncReader(task){
 const reader=byId('run-reader'),params=new URLSearchParams(location.hash.slice(1));
 const requested=params.get('task')===task.definition.id && params.get('child');
 const state=task.state;
 const previous=requested && requested!==state.run_id;
 const origin=byId('reader-origin');
 origin.hidden=!previous;
 if(previous){
  const current=link(route(sharedSource,detail.orchestrator_run_id,task.definition.id),'К текущему состоянию задачи');
  if(!state.run_history?.includes(requested)){
   origin.innerHTML='Run из ссылки отсутствует в истории этой задачи. '+current;
   reader.replaceChildren();return;
  }
  origin.innerHTML='Показан предыдущий Run задачи · '+esc(requested)+' · '+current;
 }
 const run=requested || state.run_id;
 if(!run){
  reader.innerHTML='<p class="ep-empty">У задачи пока нет связанного Run. Здесь появятся шаги и их артефакты после запуска.</p>';return;
 }
 const url=runURL(sharedSource,run,'artifacts',true,requested===run?params:null);
 const old=reader.querySelector('iframe');
 if(old?.dataset.epicTask===task.definition.id && old.dataset.readerUrl===url)return;
 const frame=document.createElement('iframe');
 frame.dataset.epicTask=task.definition.id;frame.dataset.readerUrl=url;
 frame.src=url;frame.title='Шаги и артефакты Run задачи '+task.definition.id;
 frame.addEventListener('readerlocation',event=>{
  if(frame!==reader.firstElementChild)return;
  const child=new URLSearchParams(event.detail.slice(1));
  if(child.get('source')!==sharedSource || child.get('run')!==run)return;
  frame.dataset.readerUrl=runURL(sharedSource,run,'artifacts',true,child);
  if(!selected && !readerFields.some(key=>key!=='tab' && child.has(key)))return;
  selected=task.definition.id;
  const next=route(sharedSource,detail.orchestrator_run_id,selected,child);
  if(next!==location.hash){
   history.replaceState(history.state,'',next);
   byId('task-link-status').textContent='';byId('task-link-fallback').hidden=true;
  }
 });
 reader.replaceChildren(frame);
}
async function copyTaskAddress(){
 const frame=byId('run-reader').querySelector('iframe'),id=frame?.dataset.epicTask||byId('task-reader').dataset.task;
 if(!id||!detail)return;
 const child=frame?new URLSearchParams(new URL(frame.dataset.readerUrl,location.href).hash.slice(1)):null;
 const url=new URL(route(sharedSource,detail.orchestrator_run_id,id,child),location.href).href;
 const fallback=byId('task-link-fallback'),status=byId('task-link-status');
 try{
  await navigator.clipboard.writeText(url);
  fallback.hidden=true;status.textContent='Ссылка скопирована';
 }catch{
  status.textContent='Скопируйте выделенную ссылку';
  fallback.value=url;fallback.hidden=false;fallback.focus();fallback.select();
 }
}
function renderDetail() {
 if(!detail) return;
 const target=detail.tasks.find(t=>t.definition.id===selected);
 const task=selected?target:(detail.tasks.find(t=>needsAction.has(t.status)) || detail.tasks.find(t=>t.status==='working') || detail.tasks[0]);
 byId('detail-status').textContent=selected && !target?'Задача '+selected+' отсутствует в этом эпике.':'';
 const signature=JSON.stringify([detail,selected]);
 if(signature===displaySignature) return;
 displaySignature=signature;
 const focused=document.activeElement;
 const focusedLink=focused?.closest('#summary a,#tasks a,#task-info a')?.getAttribute('href');
 const mapOpen=byId('ep-map')?.open;
 const tableScroll=byId('tasks').querySelector('.ep-scroll')?.scrollTop || 0;
 byId('summary').innerHTML=detailSummary();
 byId('tasks').innerHTML=renderTasks(task);
 byId('ep-map').open=Boolean(mapOpen);
 byId('tasks').querySelector('.ep-scroll').scrollTop=tableScroll;
 byId('task-reader').hidden=!task;
 if(task){byId('task-reader').dataset.task=task.definition.id;renderTask(task);} else {
  byId('run-reader').replaceChildren(); byId('task-info').replaceChildren();
 }
 if(focusedLink && !focused.isConnected) Array.from(document.querySelectorAll('#detail a')).find(a=>a.getAttribute('href')===focusedLink)?.focus({preventScroll:true});
 if(focusTask&&target){
  focusTask=false;
  const title=byId('selected-title');
  title.focus({preventScroll:true});title.scrollIntoView({block:'start'});
 }
 document.title=(detail.subject || detail.orchestrator_run_id)+' · Эпики · Pri-Fly';
}
async function loadDetail(source,id,signal) {
 if(busy) return;
 busy=true;
 try {
  const data=await api('api/epic',{source,id},signal);
  if(signal.aborted) return;
  // Authority cut changes for unrelated commands. Only redraw when displayed facts change.
  delete data.cut;
  detail=data; renderDetail();
 } catch(error) {
  if(!signal.aborted) byId('detail-status').textContent='Не удалось обновить эпик. '+error.message;
 } finally {if(!signal.aborted) busy=false;}
}
function navigate(force=false) {
 const params=new URLSearchParams(location.hash.slice(1));
 const source=params.get('source')||'', id=params.get('epic')||'', task=params.get('task')||'';
 const next=id?JSON.stringify([source,id]):'catalogue';
 const taskChanged=selected!==task;
 if(taskChanged||next!==pageKey){
  focusTask=Boolean(task);
  byId('task-link-status').textContent='';byId('task-link-fallback').hidden=true;
 }
 if(pageKey==='catalogue' && id) returnToCatalogue={scroll:window.scrollY,href:document.activeElement.closest('#rows a')?.getAttribute('href')};
 selected=task;
 if(!force && pageKey===next) {
  renderDetail();
  if(!taskChanged&&detail){
   const current=detail.tasks.find(t=>t.definition.id===task);
   if(current)syncReader(current);
  }
  return;
 }
 request?.abort();
 request=new AbortController(); pageKey=next; sharedSource=source; displaySignature=''; busy=false; detail=null;
 byId('catalogue').hidden=!!id; byId('detail').hidden=!id;
 for(const container of ['summary','tasks','task-info','run-reader']) byId(container).replaceChildren();
 byId('task-reader').hidden=true;
 if(!id){ document.title='Эпики · Pri-Fly'; loadCatalogue(request.signal);return;}
 if(!source){byId('detail-status').textContent='В ссылке на эпик отсутствует источник.';return;}
 byId('detail-status').textContent='Чтение состояния эпика…'; loadDetail(source,id,request.signal);
}
if(typeof module!=='undefined')module.exports={route,runURL};
if(typeof document!=='undefined'){
 byId('copy-task-link').addEventListener('click',copyTaskAddress);
 byId('refresh').addEventListener('click',()=>navigate(true));
 byId('search').addEventListener('input',showCatalogue);
 byId('status-filter').addEventListener('change',showCatalogue);
 window.addEventListener('hashchange',()=>navigate());
 function refreshDetail(){
  if(document.hidden || pageKey==='catalogue' || !sharedSource) return;
  const params=new URLSearchParams(location.hash.slice(1));
  loadDetail(sharedSource,params.get('epic'),request.signal);
 }
 document.addEventListener('visibilitychange',refreshDetail);
 setInterval(refreshDetail,5000);
 navigate();
}
