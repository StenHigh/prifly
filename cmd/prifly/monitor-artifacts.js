// Readers for immutable artifacts from the selected monitor source.
const artifactReader = (() => {
 const esc=value=>String(value??'').replace(/[&<>"']/g,c=>({'&':'&amp;','<':'&lt;','>':'&gt;','"':'&quot;',"'":'&#39;'}[c]));
 const modes={unified:'Построчно',split:'Рядом',raw:'Патч'};
 const status={A:'Добавлен',D:'Удалён',M:'Изменён',R:'Переименован',C:'Скопирован',T:'Изменён тип'};
 const n=(v)=>'<span class="dv-num" aria-hidden="true">'+(v??'')+'</span>';
 function parse(file){
  const hunks=[];let h,old,newLine,plus=0,minus=0;
  for(const text of (file.patch||'').split('\n')){
   const m=/^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@(.*)$/.exec(text);
   if(m){old=Number(m[1]);newLine=Number(m[2]);h={old,newLine,context:m[3].trim(),rows:[]};hunks.push(h);continue}
   if(!h||!text)continue;
   const sign=text[0],body=text.slice(1);
   if(sign==='-'){h.rows.push({sign,body,old:old++});minus++}
   else if(sign==='+'){h.rows.push({sign,body,newLine:newLine++});plus++}
   else if(sign===' ')h.rows.push({sign,body,old:old++,newLine:newLine++});
   else if(sign==='\\')h.rows.push({sign:'note',body:text});
  }
  return {file,hunks,plus,minus}
 }
 function highlight(before,after){
  let start=0,end=0;const a=Array.from(before),b=Array.from(after),limit=Math.min(a.length,b.length);
  while(start<limit&&a[start]===b[start])start++;
  while(end<limit-start&&a[a.length-1-end]===b[b.length-1-end])end++;
  return [a,b].map(s=>{const stop=s.length-end;return esc(s.slice(0,start).join(''))+(stop>start?'<mark>'+esc(s.slice(start,stop).join(''))+'</mark>':'')+esc(s.slice(stop).join(''))});
 }
 function sideBySide(rows){
  const pairs=[];
  for(let i=0;i<rows.length;){
   const row=rows[i];
   if(row.sign===' '||row.sign==='note'){pairs.push([row,row]);i++;continue}
   const del=[],add=[];
   while(i<rows.length&&rows[i].sign==='-')del.push(rows[i++]);
   while(i<rows.length&&rows[i].sign==='+')add.push(rows[i++]);
   for(let j=0;j<Math.max(del.length,add.length);j++)pairs.push([del[j],add[j]]);
  }
  return pairs
 }
 function code(row,content){return '<span class="dv-sign" aria-hidden="true">'+(row.sign==='-'?'−':row.sign)+'</span><code data-line="'+(row.sign==='-'?'o'+row.old:'n'+row.newLine)+'">'+ (content??esc(row.body))+'</code>'}
 const tone=r=>r?.sign==='+'?' add':r?.sign==='-'?' del':'';
 function pane(row,left,html){return row?'<div class="dv-side'+tone(row)+'">'+n(left?row.old:row.newLine)+code(row,html)+'</div>':'<div class="dv-side void"></div>'}
 function lines(h,mode){
  const html=new Map(),pairs=sideBySide(h.rows);
  for(const [l,r] of pairs)if(l?.sign==='-'&&r?.sign==='+'){const [a,b]=highlight(l.body,r.body);html.set(l,a);html.set(r,b)}
  const note=r=>'<div class="dv-note">'+esc(r.body)+'</div>';
  return mode==='split'?pairs.map(([l,r])=>l?.sign==='note'?note(l):'<div class="dv-pair">'+pane(l,true,html.get(l))+pane(r,false,html.get(r))+'</div>').join(''):h.rows.map(r=>r.sign==='note'?note(r):'<div class="dv-row'+tone(r)+'">'+n(r.old)+n(r.newLine)+code(r,html.get(r))+'</div>').join('')
 }
 function body(parsed,mode){
  const {file,hunks}=parsed;
  if(mode==='raw'&&file.patch)return '<pre class="dv-raw">'+esc(file.patch)+'</pre>';
  if(file.kind==='binary')return '<p class="dv-note">Бинарный файл. Текстовые строки недоступны.</p>';
  if(!file.patch)return '<p class="dv-note">В архиве сохранены только сведения о файле.</p>';
  if(mode==='raw'||!hunks.length)return '<pre class="dv-raw">'+esc(file.patch)+'</pre>';
  const header=mode==='split'?'<div class="dv-labels"><span>До</span><span>После</span></div>':'';
  return header+hunks.map(h=>'<div class="dv-hunk">Строки '+h.old+' → '+h.newLine+(h.context?'　'+esc(h.context):'')+'</div>'+lines(h,mode)).join('')
 }
 function gallery(images){
  if(!images.length)return '';
  const cards=images.map(item=>{
   const name=esc(item.name),note=esc(item.src?'Открыть изображение':'Файл отсутствует в снимке');
   const caption=`<span><b>${name}</b><small>${note}</small></span>`;
   if(!item.src)return `<div class="shot absent">${caption}</div>`;
   return `<button type="button" class="shot" data-image="${esc(item.src)}" data-caption="${name}" aria-label="Увеличить ${name}"><img loading="lazy" src="${esc(item.src)}" alt="${name}">${caption}</button>`;
  });
  return `<section class="test-gallery" aria-label="Скриншоты проверок"><h3>Скриншоты <small>${images.length}</small></h3><div class="test-shots">${cards.join('')}</div></section>`;
 }
 let dialog,shots=[],index=0,trigger;
 function show(){
  const shot=shots[index],img=dialog.querySelector('img');
  img.src=shot.dataset.image;img.alt=shot.dataset.caption;
  dialog.querySelector('.pic-name').textContent=img.alt;
  dialog.querySelector('.pic-pos').textContent=(index+1)+' / '+shots.length;
  dialog.querySelector('.pic-scroller').classList.remove('actual');
  dialog.querySelector('[data-zoom]').setAttribute('aria-pressed','false');
  const previous=dialog.querySelector('[data-before]'),next=dialog.querySelector('[data-after]');
  const focused=document.activeElement;
  previous.disabled=index===0;
  next.disabled=index===shots.length-1;
  if(focused===previous&&previous.disabled&&!next.disabled)next.focus();
  if(focused===next&&next.disabled&&!previous.disabled)previous.focus();
 }
 function moveShot(delta){
  const next=index+delta;
  if(next>=0&&next<shots.length){index=next;show();}
 }
 function openShot(shot){
  if(!dialog){
   dialog=document.createElement('dialog');dialog.className='pic-box';
   dialog.setAttribute('aria-label','Просмотр скриншота');
   dialog.innerHTML='<div class="pic-tools"><b class="pic-name"></b><small class="pic-pos"></small><button type="button" data-before aria-label="Предыдущий скриншот">←</button><button type="button" data-after aria-label="Следующий скриншот">→</button><button type="button" data-zoom>Масштаб 1:1</button><button type="button" data-close>Закрыть</button></div><div class="pic-scroller"><img alt=""></div>';
   document.body.append(dialog);
   dialog.addEventListener('close',()=>{trigger?.focus({preventScroll:true});shots=[];trigger=null;});
   dialog.onkeydown=e=>{
    if(!['ArrowLeft','ArrowRight'].includes(e.key))return;
    e.preventDefault();moveShot(e.key==='ArrowLeft'?-1:1);
   };
   dialog.onclick=e=>{
    const button=e.target.closest('button');if(!button)return;
    if(button.hasAttribute('data-close'))dialog.close();
    else if(button.hasAttribute('data-before'))moveShot(-1);
    else if(button.hasAttribute('data-after'))moveShot(1);
    else if(button.hasAttribute('data-zoom')){
     const actual=dialog.querySelector('.pic-scroller').classList.toggle('actual');
     button.setAttribute('aria-pressed',String(actual));
    }
   };
  }
  trigger=shot;shots=[...shot.closest('.test-gallery').querySelectorAll('button.shot:enabled')];
  index=shots.indexOf(shot);show();dialog.showModal();dialog.querySelector('[data-close]').focus();
 }
 document.addEventListener('error',e=>{
  const shot=e.target.closest?.('button.shot');if(!shot)return;
  shot.disabled=true;shot.querySelector('small').textContent='Изображение недоступно';e.target.hidden=true;
 },true);
 document.addEventListener('click',e=>{
  const shot=e.target.closest('button.shot');if(shot){openShot(shot);return;}
  const button=e.target.closest('[data-md]');if(!button)return;
  const reader=button.closest('.md-reader'),formatted=button.dataset.md==='read';
  reader.querySelector('.md-text').hidden=!formatted;reader.querySelector('.md-source').hidden=formatted;
  for(const b of reader.querySelectorAll('[data-md]'))b.setAttribute('aria-pressed',String(b===button));
  if(reader.querySelector('select'))reader.querySelector('select').hidden=!formatted;
 });
 document.addEventListener('change',e=>{
  if(!e.target.matches('.md-tools select')||!e.target.value)return;
  const heading=e.target.closest('.md-reader').querySelectorAll('[data-section]')[Number(e.target.value)];
  heading?.scrollIntoView({block:'start'});heading?.focus({preventScroll:true});e.target.value='';
 });
 const diffStates=new WeakSet();
 const filePath=file=>file.new_path||file.old_path||'';
 function diff(diff){
  const files=Array.isArray(diff.files)?diff.files:[];
  if(!files.length)return '<p class="muted">'+(diff.complete?'В диапазоне нет изменённых файлов.':'В частичном diff нет сохранённых файлов.')+'</p>';
  return `<section class="dv" aria-label="Сохранённый diff"><template>${esc(JSON.stringify(files))}</template>
   <div class="dv-tools"><b>${diff.complete?'Сохранённый diff':'Частичный diff'} · ${files.length} файлов</b>
   <div class="dv-modes" role="group" aria-label="Вид diff">${Object.entries(modes).map(([mode,title])=>`<button type="button" data-dvm="${mode}">${title}</button>`).join('')}</div></div>
   <div class="dv-search"><input type="search" aria-label="Найти файл или строку" placeholder="Найти файл или строку"><button type="button" data-prev aria-label="Предыдущее совпадение">↑</button><button type="button" data-next aria-label="Следующее совпадение">↓</button><small aria-live="polite"></small></div>
   <div class="dv-layout"><nav class="dv-menu" aria-label="Изменённые файлы"></nav><section class="dv-content"><div class="dv-file-title"></div><div class="dv-lines" tabindex="0" aria-label="Изменения выбранного файла"></div></section></div></section>`;
 }
 function mountDiff(host){
  if(diffStates.has(host))return;
  const files=JSON.parse(host.querySelector('template').content.textContent),params=new URLSearchParams(location.hash.slice(1));
  const view={mode:'unified',selected:Math.max(0,files.findIndex(f=>filePath(f)===params.get('file'))),hits:[],cursor:-1,visible:files.map((_,i)=>i)};
  try {const mode=localStorage.getItem('prifly-diff-mode');if(Object.hasOwn(modes,mode))view.mode=mode;}catch{}
  diffStates.add(host);
  const menu=host.querySelector('.dv-menu'),linesBox=host.querySelector('.dv-lines'),field=host.querySelector('input');
  function draw(){
   for(const b of host.querySelectorAll('[data-dvm]'))b.setAttribute('aria-pressed',String(b.dataset.dvm===view.mode));
   menu.innerHTML=view.visible.map(i=>`<button type="button" data-file="${i}" aria-pressed="${i===view.selected}"><span>${esc(files[i].status)}</span> ${esc(filePath(files[i]))}</button>`).join('')||'<p>Совпадений нет.</p>';
   const file=files[view.selected],visible=view.visible.includes(view.selected);
   const rename=file.old_path&&file.new_path&&file.old_path!==file.new_path?file.old_path+' → ':'';
   host.querySelector('.dv-file-title').textContent=visible?rename+filePath(file)+' · '+(status[file.status?.[0]]||file.status||'')+(file.old_mode!==file.new_mode?' · '+file.old_mode+' → '+file.new_mode:''):'';
   const large=file.patch?.length>500000;
   linesBox.innerHTML=visible?body(large?{file,hunks:[]}:parse(file),large?'raw':view.mode):'';
   if(visible&&large&&view.mode!=='raw')linesBox.insertAdjacentHTML('afterbegin','<p class="dv-note">Большой файл показан исходным патчем.</p>');
   const hit=view.hits[view.cursor];if(hit&&hit.i===view.selected){
    let active=linesBox.querySelector('[data-line="'+hit.line+'"]');
    if(!active){const pre=linesBox.querySelector('pre');if(pre){const chunks=file.patch.split('\n');pre.innerHTML=esc(chunks.slice(0,hit.raw).join('\n'))+(hit.raw?'\n':'')+'<mark>'+esc(chunks[hit.raw])+'</mark>\n'+esc(chunks.slice(hit.raw+1).join('\n'));active=pre.querySelector('mark');}}
    if(active){active.classList.add('dv-match');linesBox.scrollTop+=active.getBoundingClientRect().top-linesBox.getBoundingClientRect().top-linesBox.clientHeight/3;}
   }
   host.querySelector('.dv-search small').textContent=field.value?`${view.visible.length} файлов · ${view.cursor>=0?view.cursor+1:0} / ${view.hits.length} строк`:'';
   host.querySelector('[data-prev]').disabled=host.querySelector('[data-next]').disabled=!view.hits.length;
  }
  function selectFile(index){
   view.selected=index;
   if(view.visible.includes(index))
    host.dispatchEvent(new CustomEvent('artifactfile',{bubbles:true,detail:filePath(files[index])}));
   draw();
  }
  function search(){
   const q=field.value.trim().toLowerCase();view.hits=[];view.visible=[];
   files.forEach((f,i)=>{
    let oldLine,newLine,matched=false;
    if(q)(f.patch||'').split('\n').forEach((line,raw)=>{
     const h=/^@@ -(\d+)(?:,\d+)? \+(\d+)(?:,\d+)? @@/.exec(line);
     if(h){oldLine=Number(h[1]);newLine=Number(h[2]);return;}
     if(oldLine==null||!['+','-',' '].includes(line[0]))return;
     if(line.slice(1).toLowerCase().includes(q)){view.hits.push({i,line:line[0]==='-'?'o'+oldLine:'n'+newLine,raw});matched=true;}
     if(line[0]!=='+')oldLine++;if(line[0]!=='-')newLine++;
    });
    if(!q||matched||[f.old_path,f.new_path].some(path=>path?.toLowerCase().includes(q)))view.visible.push(i);
   });
   view.cursor=view.hits.length?0:-1;
   selectFile(view.hits[0]?.i??(view.visible.includes(view.selected)?view.selected:view.visible[0]??view.selected));
  }
  function move(by){if(!view.hits.length)return;view.cursor=(view.cursor+by+view.hits.length)%view.hits.length;selectFile(view.hits[view.cursor].i);}
  host.addEventListener('click',e=>{
   const b=e.target.closest('button');if(!b)return;
   if(b.hasAttribute('data-file')){const index=Number(b.dataset.file);view.cursor=view.hits.findIndex(h=>h.i===index);
    selectFile(index);menu.querySelector('[aria-pressed="true"]')?.focus({preventScroll:true});}
   else if(b.dataset.dvm){view.mode=b.dataset.dvm;try{localStorage.setItem('prifly-diff-mode',view.mode);}catch{}draw();}
   else if(b.hasAttribute('data-prev'))move(-1);else if(b.hasAttribute('data-next'))move(1);
  });
  field.addEventListener('input',search);field.addEventListener('keydown',e=>{if(e.key==='Enter'){e.preventDefault();move(e.shiftKey?-1:1);}});
  draw();
 }
 function imageURL(source,ref,option){
  const query=new URLSearchParams({source,artifact_id:ref.artifact_id||ref.id,revision:ref.revision,digest:ref.digest,[option]:'1'});
  return 'api/artifact?'+query;
 }
 function screenshot(source,item,name){
  const ref=item?.ref||item;
  return {name,src:ref?.artifact_id&&ref?.revision&&ref?.digest?imageURL(source,ref,'inline'):''};
 }
 function report(source,report){
  return report.checks.filter(check=>check&&typeof check==='object').map(check=>{
   const observations=[],images=[];
   for(const evidence of Array.isArray(check?.evidence)?check.evidence:[]){
    let obs=evidence?.observation;try{obs=JSON.parse(obs);}catch{}
    const desc=typeof obs==='string'?obs:obs?.observations;
    if(typeof desc==='string'){
     observations.push('<p>'+esc(desc)+'</p>');
     for(const path of desc.match(/(?:\/[^\s"'<>]+)\.(?:png|jpe?g|webp)\b/gi)||[])images.push(screenshot(source,null,path.split('/').pop()));
    }
    for(const item of [obs?.screenshot,evidence?.screenshot,...(Array.isArray(obs?.screenshots)?obs.screenshots:[])].filter(Boolean)){
     images.push(screenshot(source,item,typeof item==='string'?item.split('/').pop():item.name||obs?.scenario||'Скриншот'));
    }
   }
   return `<section class="artifact-check"><h5>${esc(check.id)}${check.status?' · '+esc(check.status):''}</h5>${check.reason?'<p>'+esc(check.reason)+'</p>':''}${observations.join('')}${gallery(images)}</section>`;
  }).join('');
 }
 return {diff,mountDiff,report,gallery,imageURL};
})();
