'use strict';

const monitorRunNames = (() => {
 function refusal(status, problem) {
  switch(problem?.code) {
  case 'invalid_run_name': return 'Введите непустое имя в одной строке.';
  case 'monitor_source_changed': return 'Источник Run изменился. Обновите страницу.';
  case 'runs_changed': return 'Run изменился во время сохранения. Повторите попытку.';
  case 'run_retired':
  case 'not_found': return 'Run больше недоступен. Вернитесь к списку.';
  default: return status===403?'Проверьте право управления Run и вход владельца.':'Не удалось сохранить имя Run. Повторите попытку.';
  }
 }

 async function save(request) {
  const tokenResponse=await fetch('api/run-name-token',{cache:'no-store',signal:AbortSignal.timeout(15000)}).catch(()=>null);
  const token=tokenResponse?.ok?(await tokenResponse.json().catch(()=>null))?.token:null;
  if(!token)throw new Error('Не удалось подготовить сохранение. Проверьте вход владельца и соединение.');
  const response=await fetch('api/run-name',{
   method:'POST',headers:{'Content-Type':'application/json','X-PriFly-Run-Name':token},
   body:JSON.stringify(request),signal:AbortSignal.timeout(15000),
  }).catch(()=>null);
  const result=await response?.json().catch(()=>null);
  if(response && !response.ok)throw new Error(refusal(response.status,result));
  if(!result?.run_name)throw new Error('Результат сохранения неизвестен. Обновите страницу.');
  return result.run_name;
 }

 return {save};
})();
