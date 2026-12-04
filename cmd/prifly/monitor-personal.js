'use strict';
window.priflyPersonal = (() => {
 const byId = id => document.getElementById(id);
 const blocks={artifacts:'Артефакты',progress:'Ход выполнения',results:'Итоги шагов',workflow:'Граф и дерево исполнения',timeline:'Шкала времени',executors:'Исполнители',journal:'Журнал событий',history:'История снимков',resources:'Время, ресурсы и входы',raw:'Служебные данные и исходный JSON',sources:'Источники каталога',storage:'Хранилище'};
 const kinds={question:'Нужен ответ',inspection:'Ручная проверка',failed:'Технический сбой',partial:'Частичный результат',rejected:'Результат отклонён',wait:'Долгое ожидание исполнителя'};
 const defaults=Object.fromEntries(Object.keys(blocks).map(k=>[k,['artifacts','progress','results'].includes(k)]));
 const dialog=byId('personal-dialog'),form=byId('personal-policy'),status=byId('personal-status');
 let state=null, views={...defaults}, debugRun='',currentRun='',credential='',reading=null;
 const dataKey='prifly-personal-device/1',viewKey='prifly-personal-view/1';
 try{
  const stored=JSON.parse(localStorage.getItem(viewKey)||'{}');for(const k of Object.keys(defaults)){if(typeof stored[k]==='boolean')views[k]=stored[k];}
  credential=localStorage.getItem(dataKey);
  if(!credential){const bytes=crypto.getRandomValues(new Uint8Array(32));credential=btoa(String.fromCharCode(...bytes)).replace(/\+/g,'-').replace(/\//g,'_').replace(/=+$/,'');localStorage.setItem(dataKey,credential);}
 }catch{}
 const enabled=k=>!!views[k]||!!debugRun&&debugRun===currentRun&&!defaults[k];
 const apply=()=>{for(const k of Object.keys(blocks))document.documentElement.toggleAttribute('data-show-'+k,enabled(k));};
 function runChanged(source,run,cut){
  const key=source&&run?source+'/'+run:'';
  if(key!==currentRun){currentRun=key;debugRun='';}
  document.documentElement.toggleAttribute('data-history-cut',cut!==null);
  byId('personal-debug').setAttribute('aria-pressed',String(!!debugRun));
  const watched=!!state?.watched?.[key],watch=byId('personal-watch');
  watch.setAttribute('aria-pressed',String(watched));watch.textContent=watched?'Уведомление об успехе включено':'Уведомить об успехе';watch.disabled=!state;
  apply();
 }
 function announce(message){status.textContent=message;}
 let requests=Promise.resolve();
 function request(body){
  const next=requests.then(()=>send(body));
  requests=next.catch(()=>{});
  return next;
 }
 async function send(body){
  if(!credential)throw new Error('Для настроек нужен доступ к хранилищу браузера.');
  const headers={'X-PriFly-Device':credential};
  if(body){headers['Content-Type']='application/json';headers['X-PriFly-Settings']=state?.token||'';}
  const res=await fetch('/api/personal',{method:body?'POST':'GET',headers,body:body?JSON.stringify(body):undefined,credentials:'same-origin',cache:'no-store',signal:AbortSignal.timeout(15000)});
  if(!res.ok)throw new Error(res.status===401?'Войдите в монитор, затем снова откройте настройки.':'Не удалось '+(body?'сохранить':'прочитать')+' настройки ('+res.status+').');
  const next=await res.json(),changed=JSON.stringify(views)!==JSON.stringify(next.views);
  state=next;views=next.views;
  try{localStorage.setItem(viewKey,JSON.stringify(views));}catch{}
  apply();if(changed)window.dispatchEvent(new Event('prifly-view-change'));
  const route=new URLSearchParams(location.hash.slice(1));runChanged(route.get('source'),route.get('run'),route.has('cut')?route.get('cut'):null);
  return next;
 }
 function refresh(){if(!reading)reading=request().finally(()=>{reading=null;});return reading;}
 const input=(type,name)=>{const el=document.createElement('input');el.type=type;el.name=name;return el;};
 for(const [k,label] of Object.entries(blocks)){
  const row=document.createElement('label'),box=input('checkbox',k);row.append(box,label);byId('personal-blocks').append(row);
  box.onchange=async()=>{box.disabled=true;try{await request({action:'view',block:k,value:box.checked});announce('Вид сохранён.');}catch(e){announce(e.message);}finally{box.checked=views[k];box.disabled=false;}};
 }
 for(const [k,label] of Object.entries(kinds)){
  const row=document.createElement('label'),select=document.createElement('select');select.name=k;
  for(const [value,title] of [['off','Выключено'],['silent','Без звука'],['normal','Обычное']])select.add(new Option(title,value));
  row.append(label,select);byId('personal-modes').append(row);
 }
 function render(){
  if(!state)return;
  for(const box of byId('personal-blocks').querySelectorAll('input'))if(!box.disabled)box.checked=views[box.name];
  const p=state.policy;for(const [k,v] of Object.entries(p.modes))form.elements[k].value=v;
  form.elements.enabled.checked=p.enabled;
  form.elements.detailed.checked=p.detailed;form.elements.success.value=p.success;form.elements.waitMinutes.value=p.waitMinutes;
  renderDelivery();
 }
 function renderDelivery(){
  const p=state.policy;
  form.elements.enabled.disabled=!state.subscribed;
  const supported='serviceWorker' in navigator&&'PushManager' in window&&'Notification' in window;
  const denied=supported&&Notification.permission==='denied';
  byId('personal-delivery').textContent=!supported?'Этот браузер не поддерживает Web Push.':denied?'Показ заблокирован. Разрешите уведомления в настройках сайта.':state.subscribed?(p.enabled?'Устройство подключено.':'Доставка приостановлена.'):'После подключения браузер запросит разрешение.';
  byId('personal-connect').hidden=state.subscribed||!supported||denied;byId('personal-revoke').hidden=!state.subscribed;
 }
 async function projects(){
  const res=await fetch('/api/runs?view=flat&page=1',{signal:AbortSignal.timeout(15000)});if(!res.ok)throw new Error('Список проектов недоступен.');
  const data=await res.json(),select=form.elements.projects;select.replaceChildren();
  const sources=new Map((data.sources||[]).map(s=>[s.id,s.project||s.root||s.id]));
  for(const k of state.policy.projects||[]){if(!sources.has(k))sources.set(k,k);}
  for(const [id,title] of sources){const opt=new Option(title,id);opt.selected=(state.policy.projects||[]).includes(id);select.add(opt);}
  select.disabled=false;
 }
 byId('personal-settings').onclick=async()=>{
  dialog.showModal();byId('personal-blocks').inert=true;form.inert=true;byId('personal-connect').disabled=true;announce('Загрузка настроек…');form.elements.projects.disabled=true;
  try{await refresh();render();byId('personal-blocks').inert=false;form.inert=false;byId('personal-connect').disabled=false;announce('');await projects();}catch(e){announce(e.message);}
 };
 byId('personal-debug').onclick=()=>{debugRun=debugRun?'':currentRun;apply();byId('personal-debug').setAttribute('aria-pressed',String(!!debugRun));window.dispatchEvent(new Event('prifly-view-change'));};
 byId('personal-watch').onclick=async()=>{
  const route=new URLSearchParams(location.hash.slice(1));try{await request({action:'watch',source:route.get('source'),run:route.get('run'),value:!state?.watched?.[currentRun]});}catch(e){dialog.showModal();announce(e.message);}
 };
 let policyEdits=0;
 form.addEventListener('input',()=>{policyEdits++;});
 form.onsubmit=async event=>{
  event.preventDefault();if(!state)return;
  const submitted=policyEdits;
  const modes=Object.fromEntries(Object.keys(kinds).map(k=>[k,form.elements[k].value]));
  const selected=form.elements.projects.disabled?state.policy.projects:Array.from(form.elements.projects.selectedOptions,o=>o.value);
  try{await request({action:'device',policy:{enabled:form.elements.enabled.checked,detailed:form.elements.detailed.checked,modes,success:form.elements.success.value,waitMinutes:Number(form.elements.waitMinutes.value),projects:selected}});renderDelivery();announce(submitted===policyEdits?'Настройки уведомлений сохранены.':'Предыдущие настройки сохранены. Есть несохранённые изменения.');}catch(e){announce(e.message);}
 };
 async function worker(){await navigator.serviceWorker.register('/monitor-worker.js',{scope:'/'});return navigator.serviceWorker.ready;}
 byId('personal-connect').onclick=async()=>{
  const button=byId('personal-connect');button.disabled=true;
  try{
   const permission=await Notification.requestPermission();if(permission!=='granted')throw new Error('Разрешение на уведомления не получено.');
   const reg=await worker(),vapid=Uint8Array.from(atob(state.publicKey.replace(/-/g,'+').replace(/_/g,'/')),ch=>ch.charCodeAt(0));
   let sub=await reg.pushManager.getSubscription();
   if(sub&&(!state.subscribed||(sub.options.applicationServerKey&&String(new Uint8Array(sub.options.applicationServerKey))!==String(vapid)))){await sub.unsubscribe();sub=null;}
   if(!sub)sub=await reg.pushManager.subscribe({userVisibleOnly:true,applicationServerKey:vapid});
   const {endpoint,keys}=sub.toJSON();await request({action:'subscribe',subscription:{endpoint,keys}});render();announce('Уведомления подключены.');
  }catch(e){announce(e.message);}finally{button.disabled=false;}
 };
 byId('personal-revoke').onclick=async()=>{try{await request({action:'revoke'});const reg=await navigator.serviceWorker.getRegistration('/');const sub=await reg?.pushManager.getSubscription();if(sub)await sub.unsubscribe();render();announce('Устройство отвязано.');}catch(e){announce(e.message);}};
 if('serviceWorker' in navigator)navigator.serviceWorker.register('/monitor-worker.js',{scope:'/'}).catch(()=>{});
 apply();refresh().catch(e=>announce(e.message));
 document.addEventListener('visibilitychange',()=>{if(!document.hidden&&!dialog.open)refresh().catch(()=>{});});
 return {enabled,runChanged};
})();
