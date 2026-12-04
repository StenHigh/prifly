'use strict';

const monitorFamilies = (() => {
 const pageSize = 4;
 const compareID = (a,b) => a<b ? -1 : a>b ? 1 : 0;
 const plural = new Intl.PluralRules('ru');
 const branches = n => n+' '+({one:'ветвь',few:'ветви',many:'ветвей'}[plural.select(n)] || 'ветви');
 const relations = {'project continuation':'Продолжение',recover_failed_stage:'Восстановление',resume_stopped_run:'Возобновление'};
 const relation = row => relations[row.fork_reason] || (row.fork_source_run_id?'Производный Run':'Исходный Run');
 const glyphs = {
  branch:'<circle cx="6" cy="5" r="2"/><circle cx="6" cy="19" r="2"/><circle cx="18" cy="8" r="2"/><path d="M6 7v10m0-2c7 0 12-1 12-5"/>',
  run:'<circle cx="12" cy="12" r="8"/><path d="M12 7v5l3 2"/>',
  right:'<path d="m9 5 7 7-7 7"/>', down:'<path d="m5 9 7 7 7-7"/>',
  plus:'<path d="M12 5v14M5 12h14"/>',
  ok:'<circle cx="12" cy="12" r="8"/><path d="m8 12 3 3 5-6"/>',
  partial:'<circle cx="12" cy="12" r="8"/><path fill="currentColor" stroke="none" d="M12 4a8 8 0 0 0 0 16Z"/>',
  failed:'<circle cx="12" cy="12" r="8"/><path d="m9 9 6 6m0-6-6 6"/>',
  question:'<path d="M4 4h16v12h-8l-5 4v-4H4z"/><path d="M10 8a2 2 0 0 1 4 0c0 2-2 1-2 3m0 2v.1"/>',
  active:'<path d="M2 12h5l3-7 4 14 3-7h5"/>',
  stopped:'<circle cx="12" cy="12" r="8"/><path d="m7 17 10-10"/>'
 };
 const icon = name => '<svg class="family-icon" aria-hidden="true" viewBox="0 0 24 24">'+glyphs[name]+'</svg>';
 const address = (source,root,path='',matches=false) => '#'+new URLSearchParams({
  source,family:root,...(path?{path}:{}),...(matches?{matches:'1'}:{})
 });

 // Compare the saved instants, including the fraction beyond JavaScript's milliseconds.
 function instant(value) {
  const millis=Date.parse(value),tail=/\.(\d+)/.exec(value || '')?.[1] || '';
  return Number.isFinite(millis)?[millis,Number(tail.padEnd(9,'0').slice(3,9))]:[-Infinity,0];
 }
 const compareTime = (a,b) => (a[0]<b[0]?-1:a[0]>b[0]?1:0) || a[1]-b[1];
 function index(rows,rootID) {
  const nodes=new Map(rows.map(row=>[row.run_id,{row,children:[],time:instant(row.created),observed:instant(row.last_observed),depth:0,count:0,latest:null}]));
  const root=nodes.get(rootID);
  if(!root)return null;
  for(const node of nodes.values()){
   if(node===root || node.row.missing_parent)continue;
   node.parent=nodes.get(node.row.fork_source_run_id);
   if(node.parent)node.parent.children.push(node);
  }
  const byCreated=(a,b)=>compareTime(a.time,b.time)||compareID(a.row.run_id,b.row.run_id);
  const order=[root];
  root.orderTime=root.time;
  for(let i=0;i<order.length;i++){
   const node=order[i];
   node.children.sort(byCreated);
   for(const child of node.children){
    child.depth=node.depth+1;
    child.orderTime=compareTime(child.time,node.orderTime)<0?node.orderTime:child.time;
    order.push(child);
   }
  }
  for(let i=order.length-1;i>0;i--){
   const node=order[i],parent=node.parent;
   parent.count+=node.count+1;
   for(const tip of [node,node.latest]){
    if(!tip)continue;
    const prior=parent.latest,cmp=prior?compareTime(tip.observed,prior.observed):1;
    if(cmp>0 || (cmp===0 && compareID(tip.row.run_id,prior.row.run_id)>0))parent.latest=tip;
   }
  }
  const chronological=order.sort((a,b)=>compareTime(a.orderTime,b.orderTime)||a.depth-b.depth||compareID(a.row.run_id,b.row.run_id));
  const ids=order.map(n=>n.row.run_id).sort();
  for(let i=0;i<ids.length;i++){
   const id=ids[i],name=id.replace(/^run:/,''),offset=id.length-name.length;
   let length=7;
   while(length<name.length && [ids[i-1],ids[i+1]].some(other=>other?.startsWith(id.slice(0,offset+length))))length++;
   nodes.get(id).short=name.slice(0,length);
  }
  return {root,nodes,chronological};
 }
 function pathTo(node) {
  const path=[];
  for(;node;node=node.parent)path.push(node);
  return path.reverse();
 }
 function visible(model,limits,all,path) {
  if(path)return {rows:pathTo(model.nodes.get(path)),more:new Map()};
  const shown=new Set([model.root]),more=new Map();
  for(const node of model.chronological){
   if(!shown.has(node))continue;
   const limit=limits.get(node.row.run_id)??(all?node.children.length:node===model.root?pageSize:0);
   const count=Math.min(limit,node.children.length);
   for(let i=0;i<count;i++)shown.add(node.children[i]);
   if(count && count<node.children.length)more.set(node.children[count-1],{node,count});
  }
  return {rows:model.chronological.filter(node=>shown.has(node)),more};
 }
 // Only an actual parent occupies a lane, until its last visible child.
 function rails(rows,capacity) {
  const families=new Map(),ends=Array(capacity).fill(-1);
  rows.forEach((node,i)=>{
   if(!node.parent)return;
   let family=families.get(node.parent);
   if(!family){family={lane:-1,end:i,children:[]};families.set(node.parent,family);}
   family.children.push(node);family.end=i;
  });
  let used=0,folded=false;
  rows.forEach((node,i)=>{
   const family=families.get(node);
   if(!family)return;
   const incoming=families.get(node.parent)?.lane;
   const lane=incoming>=0 && ends[incoming]<=i?incoming:ends.findIndex(end=>end<=i);
   if(lane<0){folded=true;return;}
   family.lane=lane;ends[lane]=family.end;used=Math.max(used,lane+1);
  });
  return {families,used,folded};
 }

 function create({get,esc,label,date,short,runHash,runKey,outcomeBadge,stagePositionHTML,branchStatus,currentQuestionStatus,listReasons,reasonsHTML,boardAction,reasonLink,preserve,params}){
  const $=id=>document.getElementById(id),box=$('family-view'),graph=$('family-graph'),dialog=$('family-search');
  const positions=new Map(),sessions=new Map();
  const clock=new Intl.DateTimeFormat('ru-RU',{hour:'2-digit',minute:'2-digit'});
  const day=new Intl.DateTimeFormat('ru-RU',{day:'numeric',month:'long',year:'numeric'});
  let active=null,session=null,flight=null,stamp='',model=null,layout=null,frame=0,restore=false,showMatches=false,pollAnchor=null;
  const idText=id=>'#'+(model?.nodes.get(id)?.short || short(id).slice(0,7) || id);
  const link=(url,text,focus,cls='',attrs='')=>`<a href="${esc(url)}" class="${cls}" data-focus="${esc(focus)}" ${attrs}>${text}</a>`;
  const titleOf=run=>run.run_name || run.subject;
  const rootName=run=>titleOf(run) || 'Название задачи не записано';
  function timeHTML(value,compact=false){
   if(!Number.isFinite(Date.parse(value)))return '<span class="family-date">Время не записано</span>';
   return `<time datetime="${esc(value)}" title="${esc(date(value))}">${esc(compact?clock.format(new Date(value)):date(value))}</time>`;
  }
  function stateMark(row){
   const state=row.reason?.question || row.branch_facts?.reason?.question || row.board?.category==='decision'?'question':row.outcome || row.status;
   return ({succeeded:'ok',completed:'ok',partial:'partial',failed:'failed',rejected:'rejected',uncertain:'failed',running:'active',cancelled:'stopped',question:'question'})[state] || 'run';
  }
  function stateHTML(row){
   const own=label(row.status)+(row.outcome?' · '+label(row.outcome):'');
   const mark=stateMark(row);
   return '<span class="family-state" data-mark="'+mark+'" title="'+esc(own)+'">'+icon(mark==='rejected'?'failed':mark)+outcomeBadge(row)+'<span class="family-sr"> · '+esc(own)+'</span></span>';
  }
  function latestHTML(source,tip){
   if(!tip)return '';
   const target=link(runHash(source,tip.run_id),esc(idText(tip.run_id))+' '+stateHTML(tip)+' '+stagePositionHTML(tip.stage_position),'tip:'+source+':'+tip.run_id,'family-tip-link');
   return '<div class="family-tip"><span>Последний производный Run</span> '+target+'</div>';
  }
  function rootsHTML(runs,filtered){
   if(!runs.length)return '<p class="empty">Прогоны не найдены в прочитанной области.</p>';
   return '<ul class="family-list" aria-label="Исходные Run">'+runs.map(run=>{
    const key=runKey(run),children=run.total_children??run.children,family=children>0,own=runHash(run.source,run.run_id);
    const url=family?address(run.source,run.run_id,'',filtered):own;
    const project=run.project_title || run.project_fallback || '';
    const meta=stateHTML(run)+stagePositionHTML(run.stage_position)+(family?'<span>'+branches(children)+'</span>':'')+(project?'<span>'+esc(project)+'</span>':'')+timeHTML(run.created);
    const title=link(url,icon(family?'branch':'run')+'<span class="family-main"><b>'+esc(rootName(run))+'</b><span class="family-meta">'+meta+'</span></span>'+icon('right'),key,'family-root-link');
    const ownLink=family?link(own,'Исходный Run '+esc(idText(run.run_id)),'own:'+key,'family-own'):'';
    const hit=family && filtered?link(url,'Совпадений в ветви · '+run.matches,'matches:'+key,'family-own'):'';
    const missing=run.missing_parent?'<p class="family-missing">Исходный Run недоступен · '+esc(run.fork_source_run_id)+'</p>':'';
    const outcomes=run.branch_outcomes || [],questions=run.branch_questions || [];
    const ownQuestion=outcomes.some(b=>b.run_id===run.run_id)?'':currentQuestionStatus(run);
    const facts=ownQuestion+questions.map(q=>'<small>Вопрос Run '+esc(idText(q.run_id))+'</small>'+currentQuestionStatus({...q,source:run.source,showQuestionStage:true})).join('')+
     outcomes.map(b=>branchStatus(run.source,b.run_id===run.run_id?{...b,stage_position:null}:b,outcomes.length>1)).join('');
    const question=questions[0] || outcomes.find(b=>b.reason?.question);
    const why=run.branch_facts?.reason?.question?{id:run.run_id,reason:run.branch_facts.reason}:question?{id:question.run_id,reason:question.branch_facts?.reason || question.reason}:null;
    const answer=why?link(reasonLink(run.source,why.id,why.reason),'Ответить '+esc(idText(why.id)),'answer:'+key,'family-answer'):'';
    const details=family && facts?'<details class="family-outcomes" data-key="outcomes:'+esc(key)+'"><summary data-focus="outcomes:'+esc(key)+'">Итоги ветвей</summary>'+facts+'</details>':'';
    const leafAction=family?'':facts || reasonsHTML(listReasons(run),run.source,run.run_id,boardAction(run.board));
    return '<li data-run-key="'+esc(key)+'">'+title+missing+(run.error?'<p class="error">'+esc(run.error)+'</p>':'')+
     latestHTML(run.source,run.latest_descendant)+(ownLink||hit||answer||details?'<div class="family-links">'+ownLink+hit+(family?answer:'')+details+'</div>':'')+
     (leafAction?'<div class="family-leaf-action">'+leafAction+'</div>':'')+'</li>';
   }).join('')+'</ul>';
  }

  function rowHTML(node,more,dayHeading){
   const r=node.row,id=r.run_id,trace=!!active.path,root=node===model.root;
   const name=root?relation(r):(titleOf(r) && titleOf(r)!==titleOf(model.root.row)?titleOf(r):relation(r));
   const meta='<span>'+esc(idText(id))+'</span>'+timeHTML(r.created,true)+stateHTML(r)+stagePositionHTML(r.stage_position)+stagePositionHTML({kind:'parent',stages:r.parent_stages});
   const title=link(runHash(active.source,id),'<b>'+esc(name)+'</b><span class="family-meta">'+meta+'</span>','run:'+id,'family-row-link','title="'+esc(rootName(r)+' · '+id+' · '+date(r.created))+'"');
   const origin=node.parent && !trace?link(address(active.source,active.root,id),'<span>из</span>'+esc(idText(node.parent.row.run_id)),'path:'+id,'family-origin','aria-label="'+esc('Путь к '+id+' через родителя '+node.parent.row.run_id)+'"'):'';
   const open=!!(session.limits.get(id)??(session.all || root));
   const toggle=node.children.length && !trace?`<button type="button" class="family-toggle" data-toggle="${esc(id)}" data-focus="toggle:${esc(id)}" aria-expanded="${open}" aria-label="${open?'Свернуть':'Раскрыть'} ветви ${esc(id)} (${node.count} связанных Run)">${icon(open?'down':'right')}${open?'':'<span>'+node.count+'</span>'}</button>`:'';
   const missing=r.missing_parent?'<p class="family-missing">Исходный Run недоступен · '+esc(r.fork_source_run_id)+'</p>':'';
   const selected=active.path===id;
   let html='<li class="family-line'+(selected?' family-destination':'')+'" data-id="'+esc(id)+'"'+(selected?' aria-current="true"':'')+'>'+
    (dayHeading?'<div class="family-day">'+esc(dayHeading)+'</div>':'')+'<div class="family-row"><span class="family-dot" aria-hidden="true"></span>'+title+origin+toggle+'</div>'+missing;
   if(!open && !trace && node.latest)html+=latestHTML(active.source,node.latest.row);
   if(r.reason?.question)html+=link(reasonLink(active.source,id,r.reason),'Ответить на вопрос','answer:'+id,'family-row-answer');
   if(more){
    const parent=more.node.row.run_id,total=more.node.children.length;
    html+='<button type="button" class="family-more" data-more-branches="'+esc(parent)+'" data-focus="more:'+esc(parent)+'">'+icon('plus')+'Ещё '+branches(Math.min(pageSize,total-more.count))+' из '+esc(idText(parent))+' <small>'+more.count+'/'+total+'</small></button>';
   }
   return html+'</li>';
  }
  const svg=$('family-rails'),reduced=window.matchMedia('(prefers-reduced-motion: reduce)');
  const svgNS='http://www.w3.org/2000/svg';
  const ink=document.createElementNS(svgNS,'g'),glow=document.createElementNS(svgNS,'g');
  glow.setAttribute('class','family-glow');
  glow.innerHTML='<circle r="5.5" opacity=".16"/><circle r="3.5" opacity=".4"/><circle r="1.8" class="family-glow-core"/>';
  svg.append(ink,glow);
  let inkMarkup=null,knownRails=new Set(),routes=[],cursor=0,travel=null,introUntil=0,inView=false;
  const motionAllowed=()=>active && !document.hidden && !reduced.matches;
  function stopGlow(){
   if(travel){travel.onfinish=null;travel.cancel();travel=null;}
   glow.style.visibility='hidden';
  }
  function startGlow(){
   if(travel || !motionAllowed() || !inView || !routes.length || !glow.animate)return;
   const top=svg.getBoundingClientRect().top;
   for(let i=0;i<routes.length;i++){
    const edge=routes[cursor++ % routes.length];
    if(top+edge.end<0 || top+edge.start>innerHeight)continue;
    glow.dataset.mark=edge.mark;
    glow.dataset.toRun=edge.id;
    glow.style.offsetPath='path("'+edge.d+'")';
    glow.style.visibility='visible';
    travel=glow.animate([
     {offsetDistance:'0%',opacity:0},{offsetDistance:'12%',opacity:1,offset:.12},
     {offsetDistance:'88%',opacity:1,offset:.88},{offsetDistance:'100%',opacity:0}
    ],{duration:Math.min(2200,Math.max(850,(edge.end-edge.start)*6)),delay:Math.max(160,introUntil-performance.now()),easing:'linear',fill:'both'});
    travel.onfinish=()=>{stopGlow();startGlow();};
    return;
   }
  }
  function syncMotion(){
   if(!motionAllowed() || !inView){
    stopGlow();
    if(reduced.matches || document.hidden)for(const a of graph.getAnimations({subtree:true}))a.cancel();
   }else startGlow();
  }
  new IntersectionObserver(([entry])=>{inView=entry.isIntersecting;syncMotion();}).observe(graph);
  reduced.addEventListener('change',syncMotion);
  document.addEventListener('visibilitychange',syncMotion);
  window.addEventListener('scroll',startGlow,{passive:true});
  function paintRails(markup,edges,parts){
   routes=edges;
   if(markup===inkMarkup){
    // A new Run status can arrive while the geometry and the moving pulse stay in place.
    const current=travel && edges.find(edge=>edge.id===glow.dataset.toRun);
    if(current)glow.dataset.mark=current.mark;
    startGlow();return;
   }
   stopGlow();inkMarkup=markup;ink.innerHTML=markup;
   const next=new Set(),top=svg.getBoundingClientRect().top;
   let first=Infinity,last=-Infinity;
   for(const part of parts.values()){
    if(top+part.end<0 || top+part.start>innerHeight)continue;
    first=Math.min(first,Math.max(-top,part.start));last=Math.max(last,Math.min(innerHeight-top,part.end));
   }
   const speed=Math.min(2,600/Math.max(1,last-first));
   const at=y=>Math.min(600,Math.max(0,(y-first)*speed));
   let finish=0;
   for(const path of ink.querySelectorAll('[data-rail]')){
    const key=path.dataset.rail,part=parts.get(key);
    next.add(key);
    if(knownRails.has(key) || !motionAllowed() || top+part.end<0 || top+part.start>innerHeight)continue;
    const delay=at(part.start),duration=part.tap?100:Math.max(100,at(part.end)-delay);
    const frames=part.folded?[{opacity:0},{opacity:1}]:
     [{strokeDasharray:'100 100',strokeDashoffset:100},{strokeDasharray:'100 100',strokeDashoffset:0}];
    path.animate?.(frames,{duration,delay,easing:'ease-out',fill:'backwards'});
    finish=Math.max(finish,delay+duration);
   }
   knownRails=next;introUntil=performance.now()+finish;startGlow();
  }
  function draw(){
   cancelAnimationFrame(frame);
   frame=requestAnimationFrame(()=>{
    if(!active || !layout || !graph.clientWidth)return;
    const {rows}=layout,trace=!!active.path;
    const {families,used,folded}=rails(rows,graph.clientWidth<340?3:graph.clientWidth<560?4:5);
    const laneX=i=>8+i*11,x=trace?15:laneX(Math.max(0,used-1))+16;
    graph.style.setProperty('--family-x',x+'px');
    $('family-hint').hidden=!folded || trace;
    const elements=graph.querySelectorAll('.family-line'),ys=new Map();
    const top=graph.getBoundingClientRect().top+graph.clientTop;
    elements.forEach((el,i)=>{
     const node=rows[i],incoming=families.get(node.parent)?.lane;
     el.dataset.lane=trace?0:(incoming??families.get(node)?.lane??0);
    });
    elements.forEach((el,i)=>{
     const dot=el.querySelector('.family-dot').getBoundingClientRect();
     ys.set(rows[i],dot.top+dot.height/2-top);
    });
    const spines=[],taps=[],edges=[],parts=new Map();
    function rail(node,type,lane,d,start,end){
     const key=type+node.row.run_id;
     parts.set(key,{start,end,tap:type==='tap',folded:lane<0});
     return `<path data-rail="${esc(key)}" data-lane="${lane}" d="${d}" ${lane<0?'stroke-dasharray="2 3"':'pathLength="100"'}/>`;
    }
    for(const [parent,family] of families){
     const {lane,children}=family,y=ys.get(parent),end=ys.get(children.at(-1));
     const left=lane<0?x-13:laneX(lane);
     const trunk=trace?`M${x} ${y}`:`M${x} ${y}C${x} ${y+12} ${left} ${y+7} ${left} ${y+20}`;
     if(trace || lane>=0)spines.push(rail(parent,'spine',trace?0:lane,trunk+'V'+end,y,end));
     for(const child of children){
      const cy=ys.get(child),tap=`M${left} ${cy}H${x-3}`;
      if(!trace)taps.push(`<path class="family-crossing" d="${tap}"/>`+rail(child,'tap',lane,tap,cy,cy));
      // A folded lane shows only a dashed stub. Keep its pulse on that stub.
      const d=lane<0 && !trace?tap:trunk+'V'+cy+(trace?'':'H'+(x-3));
      edges.push({id:child.row.run_id,mark:stateMark(child.row),d,start:lane<0 && !trace?cy:y,end:cy});
     }
    }
    paintRails(spines.join('')+taps.join(''),edges,parts);
    if(restore){
     restore=false;
     const saved=positions.get(active.route);
     const target=saved?.focus && [...box.querySelectorAll('[data-focus]')].find(el=>el.dataset.focus===saved.focus);
     (target || $('family-title')).focus({preventScroll:true});
     window.scrollTo(0,target && saved.offset!=null?window.scrollY+target.getBoundingClientRect().top-saved.offset:saved?.scroll || 0);
     if(showMatches){showMatches=false;openSearch(true);}
    }else if(pollAnchor){
     const anchor=[...elements].find(el=>el.dataset.id===pollAnchor.id);
     if(anchor)window.scrollBy(0,anchor.getBoundingClientRect().top-pollAnchor.top);
    }
    pollAnchor=null;
   });
  }
  function render(expanding=false){
   if(!active || !model)return;
   const previous=expanding && layout && motionAllowed()?new Set(layout.rows.map(n=>n.row.run_id)):null;
   layout=visible(model,session.limits,session.all,active.path);
   const trace=!!active.path,root=model.root,rows=layout.rows;
   $('family-title').textContent=trace?'Путь к Run '+idText(active.path):'История ветвей';
   $('family-subject').textContent=rootName(root.row);
   $('family-count').textContent=trace?'Уровней в пути · '+rows.length:
    branches(root.children.length)+' у корня · показано '+rows.length+' из '+(root.count+1)+' Run';
   $('family-find').hidden=trace || !root.count;
   $('family-all').hidden=trace || !root.count;
   const allLabel=session.all?'Свернуть всё':'Развернуть всё';
   $('family-all-text').textContent=allLabel;
   $('family-all').setAttribute('aria-label',allLabel);$('family-all').title=allLabel;
   $('family-all').setAttribute('aria-expanded',String(session.all));
   let previousDay='';
   const html=rows.map(node=>{
    const current=Number.isFinite(node.time[0])?day.format(node.time[0]):'Дата не записана';
    const heading=current!==previousDay?current:'';
    previousDay=current;
    return rowHTML(node,layout.more.get(node),heading);
   }).join('');
   preserve($('family-rows'),html);
   if(previous){
    let entered=0;
    for(const el of graph.querySelectorAll('.family-line')){
     if(previous.has(el.dataset.id))continue;
     const rect=el.getBoundingClientRect();
     if(rect.bottom<0 || rect.top>innerHeight)continue;
     el.querySelector('.family-row-link').animate?.(
      [{opacity:.35,transform:'translateX(-5px)'},{opacity:1,transform:'none'}],
      {duration:180,delay:Math.min(entered++,5)*24,fill:'backwards',easing:'cubic-bezier(0.23,1,0.32,1)'});
    }
   }
   graph.hidden=!rows.length;
   if(trace && !rows.length)$('family-error').textContent='Этот Run отсутствует в доступной истории.';
   draw();
  }
  function remember(){
   if(!active)return;
   const focused=document.activeElement,inside=box.contains(focused) && focused.dataset.focus;
   positions.set(active.route,{scroll:window.scrollY,focus:inside || '',offset:inside?focused.getBoundingClientRect().top:null});
  }
  function save(){
   if(!active)return;
   remember();
   const overview=address(active.source,active.root,'',session.matches);
   history.replaceState({...history.state,familyView:{key:active.key,all:session.all,limits:[...session.limits],
    matches:session.matches,positions:[[overview,positions.get(overview)],[active.route,positions.get(active.route)]]}},'');
  }
  function select(source,root,path,matches){
   const route=address(source,root,path,matches),query=new URLSearchParams(params());
   query.delete('page');query.delete('sort');query.set('view','timeline');query.set('family',root);query.set('source',source);
   const key=query.toString();
   if(active?.route===route && active.key===key)return;
   stopGlow();knownRails.clear();inkMarkup=null;routes=[];cursor=0;
   if(active)remember();
   if(dialog.open)dialog.close();
   if(active?.key!==key){
    flight?.abort();flight=null;model=null;layout=null;stamp='';
    session=sessions.get(key);
    if(!session){
     const saved=history.state?.familyView;
     session=saved?.key===key?{limits:new Map(saved.limits),all:saved.all,matches:saved.matches}:{limits:new Map(),all:false,matches:false};
     if(saved?.key===key)for(const [route,position] of saved.positions)if(position)positions.set(route,position);
     sessions.set(key,session);
    }
   }
   if(!path)session.matches=matches;
   active={source,root,path,route,key,query};restore=true;showMatches=matches && !positions.has(route) && !path;
   $('family-back').href=path?address(source,root,'',session.matches):'#';
   $('family-back-text').textContent=path?'Ко всем ветвям':'К исходным Run';
   $('family-error').textContent='';$('family-retry').hidden=true;
   if(model){render();return;}
   $('family-title').textContent='История ветвей';$('family-subject').textContent='Загрузка Run…';$('family-count').textContent='';
   for(const el of [graph,$('family-hint'),$('family-find'),$('family-all')])el.hidden=true;
   $('family-title').focus({preventScroll:true});window.scrollTo(0,0);
  }
  function leave(){
   if(!active)return;
   stopGlow();routes=[];
   remember();if(dialog.open)dialog.close();
   flight?.abort();flight=null;active=null;layout=null;pollAnchor=null;cancelAnimationFrame(frame);
  }
  async function refresh(){
   if(!active || flight || document.hidden)return;
   const key=active.key,request=new AbortController();
   flight=request;
   try{
    const data=await get('/api/runs',active.query,request.signal);
    if(active?.key!==key || request.signal.aborted)return;
    const next=JSON.stringify(data.runs);
    $('family-retry').hidden=true;$('family-error').textContent='';
    if(next!==stamp || !model){
     if(model && !restore){
      const anchor=[...graph.querySelectorAll('.family-line')].find(el=>el.getBoundingClientRect().bottom>0);
      if(anchor)pollAnchor={id:anchor.dataset.id,top:anchor.getBoundingClientRect().top};
     }
     model=index(data.runs,active.root);stamp=next;
     if(!model)throw Error('missing root');
     render();
     if(dialog.open)renderSearch();
    }else if(active.path && !model.nodes.has(active.path))$('family-error').textContent='Этот Run отсутствует в доступной истории.';
   }catch{
    if(active?.key===key && !request.signal.aborted && !document.hidden){
     $('family-error').textContent=model?'Чтение прервано. Показана последняя прочитанная история.':'Не удалось прочитать историю ветвей.';
     if(!model)$('family-subject').textContent='';
     $('family-retry').hidden=false;
    }
   }finally{if(flight===request)flight=null;}
  }
  let onlyMatches=false,searchLimit=0;
  function renderSearch(){
   if(!model)return;
   const q=$('family-query').value.trim().replace(/^#/,'').toLocaleLowerCase('ru');
   const hits=model.chronological.filter(({row:r})=>{
    if(!q)return !onlyMatches || r.matched;
    return [r.run_id,r.run_name,r.subject,r.status,label(r.status),r.outcome,label(r.outcome),r.outcome==='succeeded'?'Успешно':'',relation(r),r.reason?.question?'Нужен ответ':''].join(' ').toLocaleLowerCase('ru').includes(q);
   });
   $('family-search-count').textContent=hits.length?'Найдено · '+hits.length:'Совпадений нет';
   const links=hits.slice(0,searchLimit).map(({row:r})=>'<li>'+link(address(active.source,active.root,r.run_id),'<b>'+esc(titleOf(r) || relation(r))+'</b><span class="family-meta">'+esc(idText(r.run_id))+' '+esc(relation(r))+' '+stateHTML(r)+'</span>','find:'+r.run_id,'family-hit')+'</li>').join('');
   preserve($('family-hits'),links);
   $('family-find-more').hidden=hits.length<=searchLimit;
  }
  function openSearch(matches=false){
   if(!model)return;
   onlyMatches=matches;searchLimit=16;$('family-query').value='';
   $('family-search-title').textContent=matches?'Совпадения в ветвях':'Найти Run в ветвях';
   renderSearch();dialog.showModal();$('family-query').focus();
  }
  $('family-find').onclick=()=>openSearch();
  $('family-search-close').onclick=()=>dialog.close();
  $('family-query').oninput=()=>{searchLimit=16;renderSearch();};
  $('family-find-more').onclick=()=>{const first=searchLimit;searchLimit+=16;renderSearch();$('family-hits').children[first]?.querySelector('a')?.focus();};
  $('family-hits').addEventListener('click',e=>{if(e.target.closest('a') && !e.ctrlKey && !e.metaKey && !e.shiftKey && !e.altKey)dialog.close();});
  $('family-all').onclick=()=>{session.all=!session.all;session.limits.clear();if(!session.all)session.limits.set(active.root,0);render(session.all);save();};
  $('family-retry').onclick=refresh;
  graph.addEventListener('click',event=>{
   const button=event.target.closest('[data-toggle],[data-more-branches]');
   if(!button || !model)return;
   const id=button.dataset.toggle || button.dataset.moreBranches,node=model.nodes.get(id);
   if(!node)return;
   const more=button.hasAttribute('data-more-branches');
   const count=session.limits.get(id)??(session.all?node.children.length:node===model.root?pageSize:0);
   const next=more?count+pageSize:count?0:pageSize;
   session.limits.set(id,next);render(next>count);
   if(more){
    const target=node.children[count];
    [...graph.querySelectorAll('.family-row-link')].find(el=>el.dataset.focus==='run:'+target?.row.run_id)?.focus();
   }
   save();
  });
  window.addEventListener('pagehide',save);
  new ResizeObserver(draw).observe(graph);
  return {rootsHTML,select,leave,refresh,save};
 }
 return {index,visible,rails,pathTo,create};
})();
if(typeof module!=='undefined')module.exports=monitorFamilies;
