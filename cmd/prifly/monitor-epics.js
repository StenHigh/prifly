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
 rejected:'Отклонён', partial:'Частично', idle:'Ожидает', stalled:'Приостановлен', abandoned:'Остановлен'
};
const chatLabels = {ready:'Доступен',waiting_capacity:'Доступен', unavailable:'Недоступен', opening:'Создаётся', unknown:'Нужна сверка'};
const needsAction = new Set(['waiting_human','waiting_confirmation','waiting_retry','reconcile']);
function tone(status) {
 if (needsAction.has(status) || ['unavailable','unknown','paused'].includes(status)) return 'attention';
 if (['failed','abandoned','rejected'].includes(status)) return 'bad';
 if (['confirmed','succeeded','completed'].includes(status)) return 'good';
 if (['active','working','running','dispatching'].includes(status)) return 'active';
 return '';
}
function badge(status, text) {
 const color=tone(status);
 const meter=color==='active'?'<span class="ep-meter" aria-hidden="true"><i></i><i></i><i></i></span>':'';
 return '<span class="ep-status '+color+'">'+meter+esc(text || labels[status] || status)+'</span>';
}
// Only the task state column uses these glyphs. Chat and Run have separate lifecycles.
const taskGlyphs = {
 clock: '<circle cx="10" cy="10" r="7.2"/><path class="ep-hand" d="M10 5.7V10l3 1.8"/>',
 retry: '<g class="ep-turn"><path d="M16.5 8a6.6 6.6 0 1 0-.5 5.4M16.5 3.8V8h-4.2"/></g>',
 answer: '<g class="ep-ring"><path d="M4.5 13.5h11l-1.4-2.3V8a4.1 4.1 0 0 0-8.2 0v3.2zM8.4 16a1.8 1.8 0 0 0 3.2 0"/></g>',
 review: '<circle cx="10" cy="10" r="7.2"/><path class="ep-emphasis" d="M10 6v4.6m0 3v.1"/>',
 work: '<circle cx="10" cy="10" r="7.2" opacity=".25"/><path class="ep-spin" d="M10 2.8a7.2 7.2 0 0 1 7.2 7.2"/>',
 done: '<circle cx="10" cy="10" r="7.2"/><path d="m6.3 10 2.6 2.7 4.9-5.3"/>',
 error: '<circle cx="10" cy="10" r="7.2"/><path d="m7.7 7.7 4.6 4.6m0-4.6-4.6 4.6"/>'
};
function taskBadge(status) {
 let glyph;
 if(status==='waiting_retry')glyph='retry';
 else if(status==='waiting_human')glyph='answer';
 else if(needsAction.has(status))glyph='review';
 else if(['blocked','waiting_capacity','waiting_resource','pending','waiting'].includes(status))glyph='clock';
 else if(['working','running','dispatching','opening_chat','choosing_workflow'].includes(status))glyph='work';
 else if(tone(status)==='good')glyph='done';
 else if(tone(status)==='bad')glyph='error';
 else return badge(status);
 return '<span class="ep-status ep-task-state '+tone(status)+'"><svg aria-hidden="true" focusable="false" viewBox="0 0 20 20">'+taskGlyphs[glyph]+'</svg>'+esc(labels[status] || status)+'</span>';
}
function link(url, label) {return '<a href="'+esc(url)+'">'+esc(label)+'</a>';}
function epicName(epic) {
 if(epic.run_name || epic.subject) return epic.run_name || epic.subject;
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
 const rows = catalogRows.filter(r=>(!status || r.status===status) && [epicName(r),r.orchestrator_run_id,r.project,r.source].some(v=>String(v||'').toLocaleLowerCase().includes(query)));
 rows.sort((a,b)=>(a.project||'').localeCompare(b.project||'')||epicName(a).localeCompare(epicName(b)));
 byId('catalogue-status').textContent=loading?'Чтение источников…':('Найдено эпиков · '+rows.length);
 byId('failures').innerHTML=failures.length?'<details class="ep-subsection"><summary>Недоступные источники · '+failures.length+'</summary><ul>'+failures.map(s=>'<li>'+esc(s)+'</li>').join('')+'</ul></details>':'';
 byId('rows').innerHTML=rows.length?'<div class="ep-scroll"><table class="ep-table"><thead><tr><th>Эпик</th><th>Проект</th><th>Состояние</th><th>Подтверждено задач</th></tr></thead><tbody>'+rows.map(r=>'<tr><th scope="row">'+link(route(r.source,r.orchestrator_run_id),epicName(r))+'<small class="ep-meta">'+esc(r.orchestrator_run_id)+'</small>'+renameEpicButton(r)+'</th><td>'+esc(r.project)+'</td><td>'+badge(r.status)+'</td><td>'+r.confirmed+' / '+r.task_count+'</td></tr>').join('')+'</tbody></table></div>':
 (loading?'':'<p class="ep-empty">'+(query||status?'Нет эпиков с такими параметрами.':(failures.length?'В доступных источниках эпиков нет.':'В подключённых источниках пока нет эпиков.'))+'</p>');
}
function renameEpicButton(row) {
 if(!row.authority)return '';
 return '<button class="ep-rename" type="button" data-rename-epic="'+esc(route(row.source,row.orchestrator_run_id))+'" aria-label="'+esc('Переименовать эпик '+epicName(row))+'">Переименовать</button>';
}
function setupEpicRename() {
 const dialog=byId('rename-epic-dialog'), form=byId('rename-epic-form');
 const input=byId('epic-name-input'), status=byId('epic-name-status');
 const cancel=byId('cancel-epic-name'), submit=form.querySelector('[type=submit]');
 const notice=byId('epic-name-notice'), rows=byId('rows');
 const key=item=>route(item.source,item.orchestrator_run_id);
 let row, saving=false;
 rows.addEventListener('click',event=>{
  const button=event.target.closest('[data-rename-epic]');
  if(!button)return;
  row=catalogRows.find(item=>key(item)===button.dataset.renameEpic);
  if(!row?.authority)return;
  notice.hidden=true;
  status.textContent='';status.classList.remove('error');
  input.value=row.run_name || row.subject || '';
  dialog.showModal();
  input.focus();input.select();
 });
 cancel.addEventListener('click',()=>dialog.close());
 dialog.addEventListener('cancel',event=>{if(saving)event.preventDefault();});
 dialog.addEventListener('close',()=>{
  const button=Array.from(rows.querySelectorAll('[data-rename-epic]')).find(item=>item.dataset.renameEpic===key(row));
  (button || byId('search')).focus();
  row=null;
 });
 form.addEventListener('submit',async event=>{
  event.preventDefault();
  if(!row || saving)return;
  const name=input.value.trim();
  if(!name){status.textContent='Введите имя эпика.';status.classList.add('error');input.focus();return;}
  saving=true;input.readOnly=true;cancel.disabled=true;submit.disabled=true;
  status.textContent='Сохраняем имя…';status.classList.remove('error');
  try{
   const saved=await monitorRunNames.save({source:row.source,authority:row.authority,run_id:row.orchestrator_run_id,name});
   const current=catalogRows.find(item=>key(item)===key(row));
   if(current)current.run_name=saved;
   showCatalogue();
   notice.textContent='Имя сохранено.';notice.hidden=false;
   dialog.close();
  }catch(error){
   status.textContent=error.message;status.classList.add('error');
  }finally{
   saving=false;input.readOnly=false;cancel.disabled=false;submit.disabled=false;
  }
 });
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
      for(const item of page.epics) catalogRows.push({...item,source:s.id,authority:s.authority,project:item.project || s.project || s.id});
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
// A long dependency gets an empty lane in each column it crosses.
function dependencyMap(selectedTask) {
 const tasks=detail.tasks;
 if(!tasks.length)return '<p class="muted">В эпике пока нет задач.</p>';
 const nodes=new Map(tasks.map(task=>[task.definition.id,{task,depth:0,parents:[],children:[]}]));
 const edges=[];
 for(const node of nodes.values()){
  for(const id of node.task.definition.depends_on || []){
   const parent=nodes.get(id);
   if(!parent)return '<p class="muted">Часть зависимостей недоступна.</p>';
   parent.children.push(node);node.parents.push(parent);
   edges.push({from:parent,to:node});
  }
  node.remaining=node.parents.length;
 }
 const queue=[...nodes.values()].filter(n=>n.remaining===0);
 for(let i=0;i<queue.length;i++){
  const node=queue[i];
  for(const child of node.children){
   child.depth=Math.max(child.depth,node.depth+1);
   if(--child.remaining===0)queue.push(child);
  }
 }
 if(queue.length!==nodes.size)return '<p class="muted">Граф содержит цикл. Связи указаны в списке задач.</p>';
 const columns=[];
 for(const node of nodes.values()){
  (columns[node.depth]??=[]).push(node);
  node.before=[];node.after=[];
 }
 const focused=edges.reduce((sum,e)=>sum+e.to.depth-e.from.depth,0)>2048 ? (selectedTask || tasks[0]) : null;
 const visible=focused?edges.filter(e=>e.from.task===focused || e.to.task===focused):edges;
 for(const edge of visible){
  edge.path=[edge.from];
  for(let d=edge.from.depth+1;d<edge.to.depth;d++){
   const lane={depth:d,before:[],after:[]};
   columns[d].push(lane);edge.path.push(lane);
  }
  edge.path.push(edge.to);
  edge.path.slice(1).forEach((next,i)=>{
   const prev=edge.path[i];prev.after.push(next);next.before.push(prev);
  });
 }
 const order=col=>col.forEach((node,i)=>node.order=i);
 columns.forEach(order);
 function arrange(col,side){
  for(const n of col)n.center=n[side].length?n[side].reduce((sum,v)=>sum+v.order,0)/n[side].length:n.order;
  col.sort((a,b)=>a.center-b.center || a.order-b.order);order(col);
 }
 for(let i=1;i<columns.length;i++)arrange(columns[i],'before');
 for(let i=columns.length-2;i>=0;i--)arrange(columns[i],'after');
 const box=178, gap=72, nodeHeight=50, margin=18;
 const spacing=n=>n.task?nodeHeight+16:18;
 const heights=columns.map(col=>col.reduce((h,n)=>h+spacing(n),0));
 const height=Math.max(...heights)+margin*2;
 columns.forEach((col,d)=>{
  let y=(height-heights[d])/2;
  for(const n of col){
   n.x=margin+d*(box+gap);n.y=y+spacing(n)/2;y+=spacing(n);
  }
 });
 const port=(n,side,peer)=>{
  if(!n.task)return n.y;
  const neighbors=n[side];
  return n.y+(neighbors.indexOf(peer)-(neighbors.length-1)/2)*Math.min(6,30/Math.max(1,neighbors.length-1));
 };
 for(const n of nodes.values()){
  n.before.sort((a,b)=>a.y-b.y);n.after.sort((a,b)=>a.y-b.y);
 }
 const edgeHTML=visible.map(({from,to,path})=>{
  let d='';
  for(let i=1;i<path.length;i++){
   const a=path[i-1],b=path[i],x=a.x+box,y=port(a,'after',b),end=port(b,'before',a);
   d+=(i===1?'M':'L')+x+' '+y+' C'+(x+gap*.53)+' '+y+' '+(b.x-gap*.53)+' '+end+' '+b.x+' '+end;
  }
  return '<g class="ep-connection" data-from="'+esc(from.task.definition.id)+'" data-to="'+esc(to.task.definition.id)+'"><path class="ep-edge" pathLength="1" d="'+d+'" marker-end="url(#ep-arrow)"/><path class="ep-flow '+tone(to.task.status)+'" pathLength="1" d="'+d+'" aria-hidden="true"/></g>';
 }).join('');
 const width=columns.length*(box+gap)-gap+margin*2;
 const boxes=[...nodes.values()].map(n=>{
  const task=n.task,id=task.definition.id,chars=Array.from(id),status=labels[task.status]||task.status,title=id+' · '+status;
  return '<a class="ep-node '+tone(task.status)+'" data-task="'+esc(id)+'" href="'+esc(route(sharedSource,detail.orchestrator_run_id,id))+'" aria-label="'+esc(title)+'" aria-current="'+(task===selectedTask)+'"><title>'+esc(title)+'</title><rect x="'+n.x+'" y="'+(n.y-nodeHeight/2)+'" width="'+box+'" height="'+nodeHeight+'" rx="7"/><text x="'+(n.x+12)+'" y="'+(n.y-3)+'">'+esc(chars.length>18?chars.slice(0,17).join('')+'…':id)+'</text><text class="ep-node-status" x="'+(n.x+12)+'" y="'+(n.y+15)+'">'+esc(status)+'</text></a>';
 }).join('');
 const note=focused?'<p class="ep-map-note">Показаны связи задачи '+esc(focused.definition.id)+'</p>':'';
 return note+'<svg role="group" aria-label="Связи между задачами эпика" width="'+width+'" height="'+height+'" viewBox="0 0 '+width+' '+height+'"><defs><marker id="ep-arrow" viewBox="0 0 7 7" refX="7" refY="3.5" markerWidth="6" markerHeight="6" orient="auto"><path d="M0 0 L7 3.5 L0 7Z"/></marker><marker id="ep-arrow-selected" viewBox="0 0 7 7" refX="7" refY="3.5" markerWidth="6" markerHeight="6" orient="auto"><path d="M0 0 L7 3.5 L0 7Z"/></marker></defs><g class="ep-edges">'+edgeHTML+'</g>'+boxes+'</svg>';
}
function highlightEdges(id){
 const graph=byId('ep-map');
 if(!graph)return;
 for(const edge of graph.querySelectorAll('.ep-connection')){
  const hit=edge.dataset.from===id || edge.dataset.to===id;
  edge.classList.toggle('related',hit);
  edge.firstElementChild.setAttribute('marker-end',hit?'url(#ep-arrow-selected)':'url(#ep-arrow)');
 }
 const current=graph.querySelector('.ep-connection.flowing');
 if(!current?.classList.contains('related')){
  current?.classList.remove('flowing');
  graph.querySelector('.ep-connection.related')?.classList.add('flowing');
 }
}
// A decorative trace beside the epic status, independent of task completion.
function activityTrace() {
 const line='M0 13h20l4-4 5 8 7-14 7 19 6-9h31';
 return '<svg class="ep-trace" aria-hidden="true" viewBox="0 0 80 26"><path d="'+line+'"/><path class="ep-trace-light" pathLength="100" d="'+line+'"/></svg>';
}
function detailSummary() {
 const tasks=detail.tasks;
 const attention=tasks.filter(t=>needsAction.has(t.status));
 const count=tasks.filter(t=>t.state.confirmation).length;
 const id=detail.orchestrator_run_id;
 return '<div class="ep-heading"><h1>'+esc(epicName(detail))+'</h1><span class="ep-heading-state">'+(['active','cancelling'].includes(detail.status)?activityTrace():'')+badge(detail.status)+'</span></div><div class="ep-facts"><b>'+esc(detail.project || detail.project_id)+'</b><span>Подтверждено задач <b>'+count+' / '+tasks.length+'</b><progress class="ep-progress" aria-label="Подтверждено задач" value="'+count+'" max="'+Math.max(1,tasks.length)+'"></progress></span><span>Лимит параллельных задач <b>'+detail.parallelism+'</b></span><span>Хост <b>'+esc(detail.host)+'</b></span>'+link(runURL(sharedSource,id),'Run координатора ↗')+'</div>'+
 (attention.length?'<div class="ep-callout"><b>Требуют внимания</b><div class="ep-links">'+attention.map(t=>link(decisionURL(sharedSource,t)||route(sharedSource,id,t.definition.id),t.definition.id+' · '+(labels[t.status]||t.status))).join('')+'</div></div>':'');
}
function taskDependencies(task){
 const blocked=new Set(task.blocked_by||[]);
 return (task.definition.depends_on||[]).map(id=>taskLink(id)+(blocked.has(id)?' (ожидается)':'')).join(', ')||'—';
}
function taskHeading(t){
 const id=t.definition.id;
 const firstParagraph=(t.definition.description || '').trim().split(/\r?\n\s*\r?\n/,1)[0];
 const name=firstParagraph || id;
 return '<a class="ep-task-link" href="'+esc(route(sharedSource,detail.orchestrator_run_id,id))+'"><span class="ep-task-name">'+esc(name)+'</span>'+
  (name!==id?'<small class="ep-meta">'+esc(id)+'</small>':'')+'</a>';
}
function renderTasks(task) {
 return '<div class="ep-heading"><h2>Задачи эпика <span class="ep-count">'+detail.tasks.length+'</span></h2></div><div class="ep-scroll"><table class="ep-table ep-task-table"><thead><tr><th scope="col">Задача</th><th scope="col">Состояние</th><th scope="col">Чат</th><th scope="col">Run</th><th scope="col" class="ep-dependency-cell">Зависит от</th></tr></thead><tbody>'+
 detail.tasks.map(t=>'<tr data-task="'+esc(t.definition.id)+'" data-status="'+esc(t.status)+'" aria-current="'+(task===t)+'"><th scope="row">'+taskHeading(t)+'</th><td data-label="Состояние">'+taskBadge(t.status)+'</td><td data-label="Чат">'+chatState(t)+'</td><td data-label="Run">'+(t.state.run_id?'<a href="'+esc(runURL(sharedSource,t.state.run_id))+'">'+runState(t)+'</a>':runState(t))+'</td><td data-label="Зависит от" class="ep-dependency-cell">'+taskDependencies(t)+'</td></tr>').join('')+'</tbody></table></div>';
}
function reason(t) {
 if(t.pending_decision) return 'Нужен ответ на запрос '+t.pending_decision.decision_id+'. Откройте вопрос или ответьте в привязанном чате задачи.';
 if(t.resource_wait) return 'Ожидает ресурсы · '+t.resource_wait.resources.map(r=>r.name+' (лимит '+r.limit+')').join(', ');
 if(t.state.wait_reason || t.state.closed_reason) return t.state.wait_reason || t.state.closed_reason;
 if(t.blocked_by?.length) return 'Для продолжения нужны подтверждённые результаты · '+t.blocked_by.join(', ');
 if(t.status==='waiting_retry' && t.reason && t.reason!=='the Run ended without a confirmed result') return t.reason;
 return ({waiting_confirmation:'Run завершился успешно. Требуется подтверждение результата.', waiting_retry:'Run завершился без подтверждённого результата.',waiting_capacity:'Все слоты эпика заняты.',reconcile:t.state.chat?.status==='unknown'?'Хост ещё не подтвердил создание чата.':'Проверьте результат операции Run.',waiting_human:'Предыдущий чат недоступен.'})[t.status] || t.reason || '';
}
function decisionURL(source,t) {
 const pending=t.pending_decision, run=t.state.run_id;
 if(!run || !pending) return '';
 const owner=pending.owner_target;
 // Session requests can recur in the same Attempt. The live Run resolves the
 // current ledger record, including its number, when the operator opens Facts.
 if(!owner) return runURL(source,run,'facts');
 return './#'+new URLSearchParams({source,run,tab:'facts',decision:pending.decision_id,decision_activation:owner.stage_activation_id,decision_record:String(owner.record_number),decision_digest:pending.definition_digest,focus:'1'});
}
function continuationQuestions(t) {
 const questions=t.continuation_questions;
 if(!questions?.length)return '';
 return '<section class="ep-subsection"><h3>Вопросы в Run продолжения</h3><ul>'+questions.map(q=>{
  const href='./#'+new URLSearchParams({source:sharedSource,run:q.run_id,tab:'facts',...q.target,focus:'1'});
  return '<li>'+link(href,q.title || q.target.decision)+' · <code>'+esc(q.run_id)+'</code></li>';
 }).join('')+'</ul></section>';
}
function renderTask(t) {
 const state=t.state, def=t.definition;
 const child=state.run_id, chat=state.chat, chatHref=chat && chatURL(chat);
 const downstream=detail.tasks.filter(x=>x.definition.depends_on?.includes(def.id));
 const why=reason(t);
 const question=decisionURL(sharedSource,t);
 const previous=(state.run_history||[]).filter(id=>id!==child);
 const chatHistory=(state.chat_history||[]).map(c=>{const url=chatURL(c);return '<li>'+esc(chatLabels[c.status]||c.status)+' · '+(url?link(url,c.id || c.operation_id):esc(c.id || c.operation_id))+'</li>';}).join('');
 let info='<div class="ep-heading"><h2 id="selected-title" tabindex="-1">Задача '+esc(def.id)+'</h2>'+badge(t.status)+'</div><p>'+esc(def.description)+'</p>'+
 '<div class="ep-facts"><span>Чат · '+chatState(t)+'</span><span>Run · '+runState(t)+'</span>'+(chatHref?link(chatHref,'Открыть чат ↗'):(chat?.id?'<code>'+esc(chat.id)+'</code>':''))+(child?link(runURL(sharedSource,child),'Открыть Run ↗'):'')+'</div>'+
 (why?'<p class="ep-callout">'+esc(why)+(question?' '+link(question,'Открыть вопрос ↗'):'')+'</p>':'')+
 continuationQuestions(t)+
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
 const focusArea=focused?.closest('#ep-map,#ep-task-list,#summary,#task-info')?.id;
 const focusedLink=focused?.closest('#summary a,#tasks a,#task-info a')?.getAttribute('href');
 const previousRows=new Map(Array.from(byId('tasks').querySelectorAll('tr[data-task]'),row=>[row.dataset.task,row.dataset.status]));
 const previousTask=byId('task-reader').dataset.task;
 const previousProgress=byId('summary').querySelector('progress')?.value;
 const oldMap=byId('ep-map');
 const mapOpen=oldMap?.open;
 const mapScroll=oldMap?.querySelector('.ep-map')?.scrollLeft || 0;
 const tableScroll=byId('tasks').querySelector('.ep-scroll')?.scrollTop || 0;
 byId('summary').innerHTML=detailSummary();
 let list=byId('ep-task-list');
 if(!list){list=document.createElement('div');list.id='ep-task-list';byId('tasks').append(list);}
 list.innerHTML=renderTasks(task);
 const map=oldMap || document.createElement('details');
 if(!oldMap){
  map.id='ep-map';map.className='ep-subsection';
  map.innerHTML='<summary>Граф зависимостей</summary><div class="ep-map" tabindex="0" aria-label="Граф зависимостей задач"></div>';
  byId('tasks').append(map);
 }
 const surface=map.querySelector('.ep-map');
 const graphKey=JSON.stringify(detail.tasks.map(t=>[t.definition.id,t.definition.depends_on,t.status]));
 if(map.dataset.graph!==graphKey || (previousTask!==task?.definition.id && surface.querySelector('.ep-map-note'))){
  surface.innerHTML=dependencyMap(task);map.dataset.graph=graphKey;
 }
 for(const node of surface.querySelectorAll('.ep-node'))node.setAttribute('aria-current',String(node.dataset.task===task?.definition.id));
 highlightEdges(task?.definition.id);
 map.open=Boolean(mapOpen);surface.scrollLeft=mapScroll;
 const animate=(el,frames)=>{if(el && !document.hidden && document.documentElement.dataset.epMotion==='on')el.animate?.(frames,{duration:360,easing:'ease-out'});};
 for(const row of byId('tasks').querySelectorAll('tr[data-task]')){
  if(previousRows.has(row.dataset.task) && previousRows.get(row.dataset.task)!==row.dataset.status)
   animate(row,[{backgroundColor:'var(--tint)'},{backgroundColor:'transparent'}]);
 }
 const progress=byId('summary').querySelector('progress');
 if(progress && previousProgress!=null && previousProgress!==progress.value)animate(progress,[{opacity:.45},{opacity:1}]);
 byId('tasks').querySelector('.ep-scroll').scrollTop=tableScroll;
 byId('task-reader').hidden=!task;
 if(task){byId('task-reader').dataset.task=task.definition.id;renderTask(task);
  if(previousTask!==task.definition.id)animate(byId('task-info'),[{opacity:.55,transform:'translateY(4px)'},{opacity:1,transform:'none'}]);
 } else {
  byId('run-reader').replaceChildren(); byId('task-info').replaceChildren();
 }
 if(focusedLink && !focused.isConnected) Array.from((byId(focusArea)||byId('detail')).querySelectorAll('a')).find(a=>a.getAttribute('href')===focusedLink)?.focus({preventScroll:true});
 if(focusTask&&target){
  focusTask=false;
  const title=byId('selected-title');
  title.focus({preventScroll:true});title.scrollIntoView({block:'start'});
 }
 document.title=epicName(detail)+' · Эпики · Pri-Fly';
}
async function loadDetail(source,id,signal) {
 if(busy) return;
 busy=true;
 try {
  const data=await api('api/epic',{source,id},signal);
  if(signal.aborted) return;
  // Authority cut changes for unrelated commands. Only redraw when displayed facts change.
  delete data.cut;
  byId('detail').toggleAttribute('data-live',data.status==='active' || data.status==='cancelling');
  detail=data; renderDetail();
 } catch(error) {
  if(!signal.aborted){
   byId('detail').removeAttribute('data-live');
   byId('detail-status').textContent='Не удалось обновить эпик. '+error.message;
  }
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
if(typeof module!=='undefined')module.exports={route,runURL,decisionURL,reason};
function configureMotion() {
 const media=window.matchMedia('(prefers-reduced-motion: reduce)');
 const label=document.createElement('label');
 label.className='ep-motion-picker';
 label.innerHTML='Анимация <select><option value="system">Системная</option><option value="on">Включена</option><option value="off">Выключена</option></select>';
 const select=label.querySelector('select');
 try {
  const saved=localStorage.getItem('epic-motion');
  if(saved==='on' || saved==='off')select.value=saved;
 } catch {}
 const apply=()=>{document.documentElement.dataset.epMotion=select.value==='system'?(media.matches?'off':'on'):select.value;};
 select.addEventListener('change',()=>{
  apply();
  try {localStorage.setItem('epic-motion',select.value);} catch {}
 });
 media.addEventListener('change',apply);
 byId('monitor-menu').append(label);
 apply();
}
if(typeof document!=='undefined'){
 configureMotion();
 byId('copy-task-link').addEventListener('click',copyTaskAddress);
 const tasks=byId('tasks');
 // Send one pulse through the selected task's connections in turn.
 tasks.addEventListener('animationiteration',event=>{
  if(event.animationName!=='ep-direction')return;
  const current=event.target.closest('.ep-connection');
  const edges=Array.from(tasks.querySelectorAll('.ep-connection.related'));
  const i=edges.indexOf(current);
  if(i<0 || edges.length<2)return;
  current.classList.remove('flowing');
  edges[(i+1)%edges.length].classList.add('flowing');
 });
 const selectedNode=()=>tasks.querySelector('.ep-node[aria-current=true]')?.dataset.task;
 for(const event of ['pointerover','focusin'])tasks.addEventListener(event,e=>{
  const node=e.target.closest('.ep-node');
  if(node)highlightEdges(node.dataset.task);
 });
 for(const event of ['pointerout','focusout'])tasks.addEventListener(event,e=>{
  if(e.target.closest('.ep-node') && !e.relatedTarget?.closest?.('.ep-node'))highlightEdges(selectedNode());
 });
 setupEpicRename();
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
