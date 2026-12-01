'use strict';
const assert = require('node:assert/strict');
const fs = require('node:fs');
const path = require('node:path');
const [base, target, , modulePath, executablePath] = process.argv.slice(2);
const {chromium, devices} = require(modulePath);
const fixture = name => JSON.parse(fs.readFileSync(path.join(target, 'authorities', name + '.json')));
const cardURL = row => base + '/#' + new URLSearchParams({source:row.source, run:row.run_id});
const runAPI = row => base + '/api/run?' + new URLSearchParams({source:row.source, id:row.run_id});

async function waitForCard(page, row) {
 await page.waitForFunction(id => document.querySelector('#detail-id').textContent.endsWith(' · ' + id), row.run_id);
}
async function openCard(page, row) {
 await page.goto(cardURL(row));
 await waitForCard(page, row);
}
async function followHTTPS(page, href) {
 const link = page.locator('#run-chat');
 const opensTab = await link.getAttribute('target') === '_blank';
 const destination = opensTab ? page.waitForEvent('popup') : Promise.resolve(page);
 await link.click();
 const opened = await destination;
 await opened.waitForURL(href);
 if (opensTab) await opened.close();
}
async function selectedText(locator) {
 return locator.evaluate(node => {
  const selection = window.getSelection(), range = document.createRange();
  range.selectNodeContents(node);
  selection.removeAllRanges();
  selection.addRange(range);
  return selection.toString();
 });
}
async function waitForPoll(page) {
 const previous = await page.locator('#overview .read-facts time').textContent();
 await page.waitForFunction(last => document.querySelector('#overview .read-facts time')?.textContent !== last, previous);
}
async function checkManualSearch(page, cards) {
 const link = page.locator('#run-chat'), help = page.locator('#run-chat-help');
 const project = help.locator('#run-chat-project'), title = help.locator('#run-chat-title');
 // Only unsupported input and an optional, independently known chat title need a synthetic response.
 const chatTitle = 'Исходная беседа <команды>';
 let overrides = {chat_title:chatTitle}, resume;
 const hold = new Promise(resolve => { resume = resolve; });
 await page.route('**/api/run?**', async route => {
  const id = new URL(route.request().url()).searchParams.get('id');
  if (id === cards.missing.run_id) await hold;
  if (id !== cards.child.run_id) return route.continue();
  const response = await route.fetch();
  await route.fulfill({response, json:{...await response.json(), ...overrides}});
 });

 await openCard(page, cards.child);
 assert.equal(await help.getAttribute('open'), null);
 const location = page.url();
 await help.locator('summary').click();
 assert.match(await help.innerText(), /ChatGPT → Codex \/ Remote → подключённый компьютер/);
 assert.equal(await selectedText(project), cards.child.project_title || cards.child.project);
 assert.equal(await help.locator('#run-chat-title-label').textContent(), 'Беседа');
 assert.equal(await selectedText(title), chatTitle);
 assert.equal(page.url(), location);
 assert.equal(page.context().pages().length, 1);

 try {
  await page.goto(cardURL(cards.missing));
  await page.waitForFunction(() => document.querySelector('#run-chat-note').textContent === 'Загрузка ссылки…');
  assert.equal(await link.getAttribute('href'), null);
  assert.equal(await help.isHidden(), true);
 } finally { resume(); }
 await waitForCard(page, cards.missing);
 assert.equal(await link.getAttribute('aria-disabled'), 'true');
 assert.equal(await link.getAttribute('href'), null);
 assert.match(await page.locator('#run-chat-note').innerText(), /адрес чата не записан/);
 assert.equal(await help.getAttribute('open'), null);
 await help.locator('summary').tap();
 await waitForPoll(page);
 assert.equal(await help.locator('p').isVisible(), true);
 assert.equal(await selectedText(project), cards.missing.project_title || cards.missing.project);
 await page.waitForFunction(task => document.querySelector('#detail-title').textContent === task, cards.missing.subject);
 assert.equal(await title.isVisible(), false);
 await help.locator('summary').tap();
 await waitForPoll(page);
 assert.equal(await help.getAttribute('open'), null);

 overrides = {chat_url:'codex://threads/', chat_title:cards.missing.subject};
 await openCard(page, cards.child);
 assert.equal(await link.getAttribute('href'), null);
 assert.match(await page.locator('#run-chat-note').innerText(), /Не удалось определить адрес/);
 assert.equal(await help.getAttribute('open'), null);
 await help.locator('summary').tap();
 assert.equal(await help.locator('p').isVisible(), true);
 overrides.chat_title = await page.locator('#detail-title').textContent();
 await page.waitForFunction(text => document.querySelector('#run-chat-title').textContent === text, overrides.chat_title);
 assert.equal(await title.isVisible(), false);
}

async function verify() {
 const browser = await chromium.launch({executablePath, headless:true, args:['--no-sandbox','--disable-dev-shm-usage']});
 try {
  const reader = await browser.newContext();
  const cli = fixture('cli-fixtures'), runtime = fixture('runtime-fixtures');
  const cards = {};
  for (const [name,id] of Object.entries({original:cli.partial, child:cli.cancelled, explicit:fixture('live-fixture').run_id, missing:runtime.holder.run_id})) {
   const response = await reader.request.get(base + '/api/runs?' + new URLSearchParams({view:'flat', q:id}));
   cards[name] = (await response.json()).runs.find(row => row.run_id === id);
   assert.ok(cards[name], 'missing fixture ' + name);
  }
  const stored = async row => (await (await reader.request.get(runAPI(row))).json()).chat_url;
  const saved = await stored(cards.original);
  const thread = /^codex:\/\/threads\/([A-Za-z0-9][A-Za-z0-9_.:-]*)$/.exec(saved);
  assert.ok(thread, 'chat replay requires a saved Codex thread in the source fixture; generate fixtures with --scenario chat');
  const remote = 'https://chatgpt.com/codex/remote/thread/' + thread[1];
  const explicit = 'https://chat.example/room/%37?hostId=saved&tag=a%2Fb#message';
  assert.equal(await stored(cards.child), saved);
  assert.equal(await stored(cards.explicit), explicit);
  assert.equal(await stored(cards.missing), undefined);
  assert.ok(cards.missing.subject);

  const profiles = ['desktop', 'narrow-desktop', 'Android', 'Android without client hints'];
  for (const profile of profiles) {
   const phone = profile.startsWith('Android'), pixel = devices['Pixel 7'];
   const context = await browser.newContext({...(phone ? pixel : {}), viewport:{width:profile === 'desktop' ? 1280 : 390, height:844}});
   try {
    // Exercise the actual anchor without sending the fixture thread ID to any external host.
    await context.route(/^https:\/\/(?:chatgpt\.com|chat\.example)\//, route => route.fulfill({contentType:'text/plain', body:'fixture chat'}));
    if (profile === 'Android without client hints') {
     await context.addInitScript(() => Object.defineProperty(navigator, 'userAgentData', {value:undefined}));
    }
    const page = await context.newPage();
    if (profile === 'Android') {
     const cdp = await context.newCDPSession(page);
     await cdp.send('Emulation.setUserAgentOverride', {userAgent:pixel.userAgent,
      userAgentMetadata:{platform:'Android', platformVersion:'14', architecture:'', model:'Pixel 7', mobile:true}});
    }
    for (const row of [cards.original, cards.child]) {
     await openCard(page, row);
     const link = page.locator('#run-chat');
     assert.equal(await link.getAttribute('href'), phone ? remote : saved, profile);
     assert.equal(await link.getAttribute('target'), phone ? '_self' : '_blank', profile);
     if (phone && row === cards.child) await followHTTPS(page, remote);
    }
    await openCard(page, cards.explicit);
    assert.equal(await page.locator('#run-chat').getAttribute('href'), explicit, profile);
    if (phone) {
     const help = page.locator('#run-chat-help');
     assert.equal(await help.getAttribute('open'), null);
     await help.locator('summary').tap();
     await waitForPoll(page);
     assert.equal(await help.locator('p').isVisible(), true);
     await help.locator('summary').tap();
     assert.equal(await help.getAttribute('open'), null);
    }
    await followHTTPS(page, explicit);
    if (profile === 'Android') {
     await checkManualSearch(page, cards);
     await require('./verify-monitor-mobile.cjs')(page, base, cards.original, target);
    }
   } finally { await context.close(); }
  }
  assert.equal(await stored(cards.original), saved);
  assert.equal(await stored(cards.child), saved);
  const checks = [...profiles, 'source and continuation keep their stored chat URL', 'HTTPS clicks reach the exact test destination',
   'manual search, missing and unsupported addresses, clearing the previous Run and selecting search text',
   'mobile layout, menus, touch controls, snapshot navigation and direct tab links',
   'mobile catalogue search, filter count and keyboard controls'];
  fs.writeFileSync(path.join(target, 'browser.json'), JSON.stringify({checks}));
 } finally { await browser.close(); }
}
verify().catch(error => { console.error(error); process.exitCode = 1; });
