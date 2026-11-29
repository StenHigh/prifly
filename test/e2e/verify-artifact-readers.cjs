'use strict';
const assert=require('node:assert/strict');

module.exports=async function verifyArtifactReaders(context,base){
 const page=await context.newPage();
 try{
  await page.route('**/reader-fixture',route=>route.fulfill({contentType:'text/html',body:'<!doctype html><title>Reader fixture</title><main></main><script src="monitor-artifacts.js"></script>'}));
  await page.goto(new URL('reader-fixture',base+'/').href);
  await page.evaluate(()=>{
   const files=['a.md','b.md'].map(name=>({status:'M',new_path:name,patch:'@@ -1 +1 @@\n-old\n+repaired '+name}));
   const pixel='data:image/gif;base64,R0lGODlhAQABAIAAAAAAAP///ywAAAAAAQABAAACAUwAOw==';
   const main=document.querySelector('main');
   main.innerHTML=artifactReader.diff({complete:true,files:[...files,{status:'A',new_path:'binary.bin',binary:true}]})+
    artifactReader.gallery([{name:'first.gif',src:pixel},{name:'last.gif',src:pixel}]);
   // The monitor records this event in the artifact permalink.
   main.addEventListener('artifactfile',event=>main.dataset.file=event.detail);
   artifactReader.mountDiff(main.querySelector('.dv'));
  });
  const main=page.locator('main');
  await main.getByRole('button',{name:/binary.bin/}).click();
  assert.equal(await main.getAttribute('data-file'),'binary.bin');
  await main.getByRole('searchbox').fill('repaired');
  assert.equal(await main.getAttribute('data-file'),'a.md');
  await main.getByRole('button',{name:'Следующее совпадение'}).click();
  assert.equal(await main.getAttribute('data-file'),'b.md');
  assert.match(await main.locator('.dv-file-title').innerText(),/b\.md/);

  const first=main.getByRole('button',{name:'Увеличить first.gif'});
  await first.click();
  const dialog=page.getByRole('dialog');
  await dialog.getByRole('button',{name:'Следующий скриншот'}).click();
  assert.equal(await dialog.getByRole('button',{name:'Предыдущий скриншот'}).evaluate(el=>el===document.activeElement),true);
  await page.keyboard.press('ArrowLeft');
  assert.equal(await dialog.locator('.pic-pos').innerText(),'1 / 2');
  await page.keyboard.press('Escape');
  assert.equal(await first.evaluate(el=>el===document.activeElement),true);
 }finally{await page.close();}
};
