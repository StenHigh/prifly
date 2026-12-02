// Run against the Full monitor serving the isolated acceptance Run.
const assert = require('node:assert/strict');
const [modulePath, executablePath, base, run, attempt] = process.argv.slice(2);
const { chromium } = require(modulePath);

(async () => {
  const browser = await chromium.launch({executablePath, headless:true, args:['--no-sandbox','--disable-dev-shm-usage']});
  try {
    const page = await browser.newPage();
    if (base==='record') {
      const bytes = await page.evaluate(async () => {
        const canvas=document.createElement('canvas');
        canvas.width=64; canvas.height=32;
        const ctx=canvas.getContext('2d');
        const stream=canvas.captureStream(10);
        const recorder=new MediaRecorder(stream,{mimeType:'video/webm'});
        const chunks=[];
        recorder.ondataavailable=e=>chunks.push(e.data);
        const stopped=new Promise(resolve=>{recorder.onstop=resolve;});
        recorder.start();
        for (const color of ['red','blue','green']) {
          ctx.fillStyle=color;ctx.fillRect(0,0,64,32);
          await new Promise(resolve=>setTimeout(resolve,150));
        }
        recorder.stop();await stopped;
        stream.getTracks().forEach(track=>track.stop());
        return [...new Uint8Array(await new Blob(chunks).arrayBuffer())];
      });
      require('node:fs').writeFileSync(run,Buffer.from(bytes));
      return;
    }
    const {runs} = await (await page.request.get(base+'/api/runs?view=flat')).json();
    const {source} = runs.find(item => item.run_id === run);
    const other=runs.find(item=>item.source===source&&item.run_id!==run);
    assert.ok(other);
    const external = [];
    page.on('request', req => {if (req.url().startsWith('https://example.org')) external.push(req.url());});
    const route = (tab,node=attempt) => base+'/#'+new URLSearchParams({source,run,tab,node});
    const index=await (await page.request.get(base+'/api/attachments?'+new URLSearchParams({source,id:run}))).json();
    const planning=index.attach.find(row=>row.name==='planning.html');
    assert.ok(planning.visible_from_run_version>0);
    const reads=[];
    page.on('request',req=>{
      const url=new URL(req.url());
      if(url.searchParams.get('artifact_id')===planning.ref.artifact_id)reads.push(url);
    });
    await page.goto(route('artifacts',planning.attempt_id));
    const panel = page.locator('#step-artifacts');
    const historical=panel.locator('details[data-document-path="planning.html"]').first();
    await historical.locator(':scope > summary').click();
    await historical.getByText('<h1>Review</h1>',{exact:true}).waitFor();
    assert.ok(reads.length>0&&reads.every(url=>url.pathname==='/api/attachment'&&url.searchParams.get('id')===run));
    assert.equal(await historical.locator('details[data-document-path="https://example.org/review"]').count(),0);
    assert.equal(await historical.getByRole('link',{name:/Добавил агент/}).count(),1);
    await page.goto(route('artifacts'));
    await panel.getByRole('button',{name:/^rows/}).click();
    const report = panel.locator('details[data-document-path="planning.html"]').first();
    await report.locator(':scope > summary').click();
    await report.getByText('<h1>Review</h1>',{exact:true}).waitFor();
    const link = report.locator('details[data-document-path="https://example.org/review"]');
    await link.locator('summary').click();
    await link.getByRole('link',{name:/example.org\/review/}).waitFor();
    await page.goto(route('facts'));
    const all = page.locator('details[data-key="all-attachments"]');
    await all.locator(':scope > summary').click();
    const markdown = all.locator('details[data-document-path="design.md"]').first();
    await markdown.locator(':scope > summary').click();
    await markdown.getByText('Frozen design',{exact:true}).first().waitFor();
    assert.equal(await markdown.getByRole('link',{name:/Из текста/}).count(),2);
    const image = all.locator('details[data-document-path="screen.png"]').first();
    await image.locator(':scope > summary').click();
    const pic=image.locator('img');
    await pic.waitFor();
    await page.waitForFunction(() => [...document.querySelectorAll('img.attachment-media')].some(img=>img.naturalWidth>0));
    const preview = new URL(await pic.getAttribute('src'),base);
    assert.equal(preview.pathname,'/api/attachment');
    assert.equal(preview.searchParams.get('id'),run);
    const foreign=new URL(preview);
    foreign.searchParams.set('id',other.run_id);
    const denied=await page.request.get(foreign.href);
    assert.ok([403,404].includes(denied.status()),String(denied.status()));
    const download=new URL(await image.getByRole('link',{name:'Скачать файл'}).getAttribute('href'),base);
    assert.equal(download.pathname,'/api/attachment');
    assert.equal(download.searchParams.get('id'),run);
    const partial = await page.request.get(preview.href,{headers:{Range:'bytes=0-7'}});
    assert.equal(partial.status(),206);
    assert.equal((await partial.body()).toString('hex'),'89504e470d0a1a0a');
    const recording=all.locator('details[data-document-path="session.webm"]').first();
    await recording.locator(':scope > summary').click();
    const video=recording.locator('video');
    await video.waitFor();
    await video.evaluate(async element=>{element.muted=true;await element.play();});
    await page.waitForFunction(()=>[...document.querySelectorAll('video')].some(v=>v.currentTime>0));
    assert.deepEqual(external,[]);
    await all.locator('details[data-document-path="planning.html"]').first().locator('..').locator(':scope > small').getByRole('link',{name:/Добавил агент · report/}).click();
    await panel.getByRole('button',{name:/^rows/,pressed:true}).waitFor();
    console.log('Chromium: exact parent, HTML source, nested URL, frozen Markdown, PNG, WebM playback and HTTP Range verified');
  } finally { await browser.close(); }
})().catch(err => {console.error(err); process.exitCode=1;});
