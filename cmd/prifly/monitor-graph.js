// The overview and the detailed diagram share stage IDs, the read snapshot and the inspector.
const workflowGraph = (() => {
 const captions = {
  answer:'Нужен ответ', reconcile:'Нужна сверка', failed:'Ошибка', retry:'Автоматический повтор',
  done:'Завершено', reused:'Из исходного Run', active:'В работе', waiting:'Ожидание',
  skipped:'Пропуск', cancelled:'Отменено', idle:'Без исполнения'
 };
 const icons = {
  answer:'<path d="M2 3h12v8H7l-4 3v-3H2z"/>',
  reconcile:'<path d="m8 1 7 13H1z M8 6v3 M8 11v1"/>',
  failed:'<circle cx="8" cy="8" r="6.5"/><path d="M8 4v5 M8 11v1"/>',
  retry:'<path d="M13 6a5.2 5.2 0 1 0 .3 4 M13 2v4H9"/>'
 };
 function tone(node){
  if(node.state==='needs_answer')return 'answer';
  if(node.signals?.length)return node.signals[0].tone;
  if(['failed','rejected'].includes(node.state))return 'failed';
  if(node.state==='cancelled')return 'cancelled';
  if(['uncertain','disconnected'].includes(node.state))return 'reconcile';
  if(['reused','revalidated'].includes(node.state))return 'reused';
  if(node.live)return 'active';
  if(['waiting','awaiting_host','pending','host_taken'].includes(node.state))return 'waiting';
  return ({completed:'done',current:'active',reachable:'active',skipped:'skipped'})[node.visual]||'idle';
 }
 function retryInfo(run,step,attemptID){
  const ids=step?.attempt_ids||[],index=ids.indexOf(attemptID);
  if(index<1)return null;
  const previous=run.attempts?.[ids[index-1]];
  if(!previous)return null;
  const activation=run.activations?.[step.stage_activation_id];
  const budget=activationWorkflow(run,activation)?.definition?.stages?.[activation?.stage_id]?.technical_retries||0;
  const fault=run.diagnostics?.find(d=>d.attempt_id===previous.id && d.severity==='error' && ['dispatch','settlement'].includes(d.phase));
  return {previous,index,budget,fault,automatic:!!(previous.settled && previous.status==='failed' && index<=budget && fault)};
 }
 function mark(data,run,invocation){
  const nodes=new Map(data.nodes.map(n=>[n.id,n]));
  const branches=new Map(data.nodes.filter(n=>n.invocation).map(n=>[n.invocation,n]));
  const childByCaller=new Map();
  for(const child of values(run.invocations)){
   if(child.parent_invocation_id===invocation && !child.branch_id)childByCaller.set(child.caller_stage_activation_id,child.id);
  }
  for(const node of data.nodes){
   if(node.kind==='call'&&!node.invocation)node.invocation=childByCaller.get(node.actual?.at(-1)?.id);
  }
  function owner(activation){
   const visited=new Set();
   while(activation&&!visited.has(activation.id)){
    visited.add(activation.id);
    if((activation.workflow_invocation_id||'')===invocation)return nodes.get(activation.stage_id);
    const child=run.invocations?.[activation.workflow_invocation_id];
    if(!child)break;
    if(branches.has(child.id))return branches.get(child.id);
    activation=run.activations?.[child.caller_stage_activation_id];
   }
  }
  for(const step of values(run.steps)){
   const activation=run.activations?.[step.stage_activation_id];
   const node=owner(activation);
   if(!node)continue;
   const ids=step.attempt_ids||[],attempt=run.attempts?.[ids.at(-1)];
   if(!attempt)continue;
   let signal;
   if(run.pending_decision?.attempt_id===attempt.id)signal={tone:'answer',detail:run.pending_decision.decision_id};
   else if(attempt.status==='uncertain' && run.has_unresolved_effects)signal={tone:'reconcile',detail:'Исход попытки требует проверки'};
   else if(['ready','failed'].includes(step.status)&&attempt.status==='failed')signal={tone:'failed',detail:'Попытка '+ids.length};
   else if(!attempt.settled){
    const retry=retryInfo(run,step,attempt.id);
    if(retry?.automatic)signal={tone:'retry',detail:'Попытка '+ids.length+' · '+retry.fault.code};
   }
   if(signal){signal.stage=activation.stage_id;signal.attempt=attempt.id;(node.signals??=[]).push(signal);}
  }
  const priority=['answer','reconcile','failed','retry'];
  for(const node of data.nodes)node.signals?.sort((a,b)=>priority.indexOf(a.tone)-priority.indexOf(b.tone));
 }
 function glyph(node,selected,x,y,width,height){
  const state=tone(node),icon=icons[state],inset=icon?17:0;
  const name=node.title,fit=width-14-inset;
  const symbol=icon?`<g aria-hidden="true" class="stage-symbol" transform="translate(${x+5} ${y+height/2-6}) scale(.8)">${icon}</g>`:'';
  const caption=node.signals?.[0] || node.live ? captions[state] : label(node.state);
  return `<g data-stage="${esc(node.id)}" data-focus="stage:${esc(node.id)}" class="stage-glyph${selected?' selected':''}" data-tone="${state}" tabindex="0" role="button" aria-label="${esc([name,label(node.kind),caption].join(' · '))}"><rect x="${x}" y="${y}" width="${width}" height="${height}" rx="5"/>${node.live?`<circle class="stage-live-dot" aria-hidden="true" cx="${x+width-7}" cy="${y+8}" r="4"/>`:''}${symbol}<text x="${x+(width+inset)/2}" y="${y+height/2}" text-anchor="middle" dominant-baseline="central"${name.length*7.8>fit?` textLength="${fit}" lengthAdjust="spacingAndGlyphs"`:''}>${esc(name)}</text></g>`;
 }
 function overview(data,entry,width,isSelected){
  if(!data.nodes.length)return '<p>В этом workflow нет стадий.</p>';
  const outgoing=new Map(data.nodes.map(n=>[n.id,new Map()]));
  for(const edge of data.edges){
   const group=outgoing.get(edge.from);
   const item=group.get(edge.to)||{to:edge.to,labels:[],active:false,muted:true};
   item.labels.push(edge.label);item.active||=edge.path&&!edge.unchosen;item.muted&&=edge.muted;
   group.set(edge.to,item);
  }
  const seen=new Set(),ordered=[];
  function weight(e){return (e.muted?4:0)+(e.labels.some(x=>['pass','succeeded','continue','next'].includes(x))?0:1);}
  function visit(start){
   const stack=[start];
   while(stack.length){
    const id=stack.pop();
    if(seen.has(id)||!outgoing.has(id))continue;
    seen.add(id);ordered.push(id);
    const edges=[...outgoing.get(id).values()].sort((a,b)=>weight(a)-weight(b));
    for(let i=edges.length-1;i>=0;i--)stack.push(edges[i].to);
   }
  }
  visit(entry);data.nodes.forEach(n=>visit(n.id));
  const cols=Math.min(ordered.length,Math.max(2,Math.min(6,width<450?(width<290?2:3):Math.floor(width/155))));
  const pitch=Math.max(70,Math.min(202,(width-4)/cols)),w=pitch-(width<450?16:28),h=38,rowHeight=68;
  const positions=new Map(ordered.map((id,i)=>{
   const row=Math.floor(i/cols),col=row%2?cols-1-i%cols:i%cols;
   return [id,{row,col,x:8+col*pitch,y:10+row*rowHeight}];
  }));
  const paths=[];
  for(const [id,edges] of outgoing){
   const a=positions.get(id);
   for(const edge of edges.values()){
    const b=positions.get(edge.to),cx=n=>n.x+w/2,cy=n=>n.y+h/2;
    let path;
    if(a.row===b.row&&Math.abs(a.col-b.col)===1){
     const right=b.col>a.col;path=`M ${right?a.x+w:a.x} ${cy(a)} H ${right?b.x:b.x+w}`;
    }else if(a.col===b.col&&Math.abs(a.row-b.row)===1){
     const down=b.row>a.row;path=`M ${cx(a)} ${down?a.y+h:a.y} V ${down?b.y:b.y+h}`;
    }else{
     const channel=a.y+h+7+3*(paths.length%4),target=b.row>a.row?b.y:b.y+h;
     const lane=b.x-4,approach=target+(b.row>a.row?-7:7);
     path=`M ${cx(a)} ${a.y+h} V ${channel} H ${lane} V ${approach} H ${cx(b)} V ${target}`;
    }
    paths.push(`<path class="${edge.active?'active-path':edge.muted?'muted-path':''}" marker-end="url(#overview-arrow)" d="${path}"><title>${esc(id+' → '+edge.to+' · '+edge.labels.join(', '))}</title></path>`);
   }
  }
  const nodes=data.nodes.map(n=>{const p=positions.get(n.id);return glyph(n,isSelected(n),p.x,p.y,w,h);});
  const viewWidth=cols*pitch+2,viewHeight=Math.ceil(ordered.length/cols)*rowHeight;
  return `<svg role="group" aria-label="Все стадии workflow" width="${viewWidth}" height="${viewHeight}" viewBox="0 0 ${viewWidth} ${viewHeight}"><defs><marker id="overview-arrow" viewBox="0 0 8 8" refX="7" refY="4" markerWidth="5" markerHeight="5" orient="auto"><path d="M0 0L8 4L0 8Z"/></marker></defs>${paths.join('')}${nodes.join('')}</svg>`;
 }
 return {captions,tone,mark,retryInfo,glyph,overview};
})();
