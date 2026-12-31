// Exercise discovery and evidence in memory. Never attach to a real endpoint.
import assert from 'node:assert/strict';
import {createRequire} from 'node:module';
import {resolve} from 'node:path';
import {localEndpoint, scopedSnapshot, singleDesktop} from './lib/cdp.mjs';
import {panelShots} from './lib/panel-shots.mjs';
import {isolatedArgs} from './lib/isolated-desktop.mjs';
const url = 'http://wails.localhost/';
const host = (...pages) => ({contexts: () => pages.map(p => ({pages: () => [p]}))});
const stub = u => ({url: () => u, isClosed: () => false});
for (const value of [0, undefined, '', '1234/foo', '5.5', '65536', 'localhost:9222']) {
  assert.throws(() => localEndpoint(value), /numeric/);
}
assert.equal(localEndpoint(5255), 'http://127.0.0.1:5255');
// Parser only. No PID lookup, network operation or attach in this suite.
const args = ['--authorized-isolated','C:\\build\\desktop\\frontend','C:\\Temp\\tl2583-iso-case',
  '100','640000000000000000','5255','a'.repeat(64)];
assert.equal(isolatedArgs(args).shots,false);
assert.equal(isolatedArgs([...args,'--shots']).shots,true);
for (const [index,bad] of [[0,'--user'],[1,'.'],[2,'C:\\Users\\User'],[3,'0'],[4,''],[5,'5255/other'],[6,'no'],[7,'--force']]) {
  const invalid = [...args];
  invalid[index] = bad;
  assert.throws(()=>isolatedArgs(invalid));
}
assert.throws(()=>isolatedArgs([]));
assert.throws(()=>isolatedArgs(['5255']));
const a = stub(url);
for (const u of ['about:blank', url+'child', 'http://wails.localhost.example/',
                 'https://localhost/index.html', 'file:///index.html', 'http://wails.localhost:3355/']) {
  assert.throws(() => singleDesktop(host(stub(u))),/found 0/);
  assert.equal(singleDesktop(host(stub(u),a)),a);
}
assert.throws(() => singleDesktop(host(a,stub(url+'index.html'))), /found 2/);

const {chromium} = createRequire(resolve(process.argv[2] || '.', 'package.json'))('playwright');
const browser = await chromium.launch({headless:true,channel:'chrome'});
try {
  const p = await browser.newPage();
  await p.route('**/*', route => route.fulfill({contentType:'text/html',
    body:'<title>Reasonix</title><div id="root"><nav>Settings</nav><aside hidden>Other</aside></div>'}));
  await p.goto(url);
  let writes=0;
  const capture = png => {assert.equal(png[0],137);writes++};
  const text = await scopedSnapshot(browser, 'nav',capture);
  assert.match(text,/Settings/);
  assert.equal(writes,1);
  for (const sel of ['aside','header','nav,aside']) await assert.rejects(scopedSnapshot(browser,sel,capture), /visible region/);
  await p.locator('nav').evaluate(el=>el.style.marginTop='1800px');
  await assert.rejects(scopedSnapshot(browser,'nav',capture),/outside/);
  assert.equal(await p.evaluate(()=>window.scrollY),0);
  await p.evaluate(()=>document.title='Unrelated');
  await assert.rejects(scopedSnapshot(browser,'nav',capture), /unverified/);
  await p.evaluate(()=>{document.title='Reasonix';document.querySelector('nav').className='boot-shell'});
  await assert.rejects(scopedSnapshot(browser,'nav',capture),/starting/);
  assert.equal(writes,1);
  await p.setContent('<main style="overflow:auto;height:210px;width:410px;border:1px solid">'+
    '<div style="height:60px"></div><section style="height:2834px;background:linear-gradient(red,green)">Lab</section>'+
    '<div style="height:40px"></div></main>');
  const scroller=p.locator('main'), panel=p.locator('section');
  const guard=async()=>singleDesktop(browser)===p && await scroller.count()===1;
  const position=()=>scroller.evaluate(el=>el.scrollTop);
  await scroller.evaluate(el=>el.scrollTop=113);
  await assert.rejects(panelShots(p,panel,scroller,async()=>false),/isolated page/);
  const clips=await panelShots(p,panel,scroller,guard);
  assert(clips.length>1);
  let covered=0;
  for (const {start,end,png,clip} of clips) {
    assert(start<=covered && end>covered && clip.height<=210);
    assert.equal(png[0],137);
    covered=end;
  }
  assert.equal(covered,2834);
  assert.equal(await position(),113);
  // Cover the region only after the first scroll. A failed capture must restore too.
  await scroller.evaluate(el=>el.addEventListener('scroll',()=>{
    const mask=document.createElement('aside');
    mask.style.cssText='position:fixed;inset:0;background:white;z-index:9';
    document.body.append(mask);
  },{once:true}));
  await assert.rejects(panelShots(p,panel,scroller,guard),/obstructed/);
  assert.equal(await position(),113);
  console.log('PASS strict endpoint, page ambiguity, identity, scope, boot, read-only viewport, isolated multi-clip coverage and scroll restoration');
} finally { await browser.close(); }
