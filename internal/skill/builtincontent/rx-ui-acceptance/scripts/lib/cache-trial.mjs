// UI assertions shared with the offline negative cases. Acquisition and process
// checks belong to smoke-cache.mjs. No page selection by index or URL fallback.
import assert from 'node:assert/strict';
import actions from '../object-action.cjs';
import {singleDesktop} from './cdp.mjs';
import {panelShots} from './panel-shots.mjs';

const {objectAction, openCachePane} = actions;
const timeout = 6500;
const button = name => ({role:'button',name});
const expected = ['设置','实验室','展开提效','上下文治理','收起提效','通用','返回工作区'];

export function checkDefaults(result) {
  assert.deepEqual(result.readings,{'驻留会话状态上限':'0','正文缓存上限':'192','渲染缓存上限':'256'},'unexpected saved values');
  assert.deepEqual(result.sliders,{'正文缓存上限':'192','渲染缓存上限':'256'},'unexpected slider values');
  assert.deepEqual(result.statuses,{'驻留会话状态上限':'已保存','正文缓存上限':'已保存','渲染缓存上限':'已保存'},'unexpected save status');
  assert.equal(result.enabled,false,'cache tuning must be off');
  assert.equal(result.inactiveHint,'开关当前为关：下方数值可以保存，但当前使用默认值（24 个标签 / 192 MB / 256 MB）；打开开关后立即生效，无需重启。','unexpected default budget status');
}

// Evaluated in the original document. Keep the event recorder in a JSHandle,
// not in localStorage or on window. Never collect draft text or session titles.
function observe() {
  const one = selector => {
    const matches = document.querySelectorAll(selector);
    return matches.length===1 ? matches[0] : null;
  };
  const root = one('#root'), layout = one('#root .app--windows > .layout');
  const composer = one('textarea.composer__input:not(.composer__input--measure)');
  const initialFocus = document.activeElement;
  const hits = [];
  const valid = () => !!(root && root === one('#root') && layout && layout.isConnected &&
    document.visibilityState==='visible' && /\bReasonix\b/i.test(document.title) &&
    window.go?.main?.App && window.runtime && !document.querySelector('.boot-shell,.onboarding') &&
    one('.project-tree__folder-label')?.textContent.trim()==='Global' &&
    one('.topicbar__workspace-label')?.textContent.trim()==='Global' &&
    one('.transcript--empty .welcome') && composer && composer.isConnected &&
    composer===one('textarea.composer__input:not(.composer__input--measure)') && composer.value==='' &&
    !document.querySelector('.tabbar__tab,.project-tree__topic,.composer-context__item,.composer__pasted,.transcript__loading') &&
    ![...document.querySelectorAll('[role="dialog"],[role="alertdialog"],[aria-modal="true"]')].some(el=>el.getClientRects().length));
  const workspace = () => valid() && !layout.inert && composer.getClientRects().length>0 &&
    !document.querySelector('.settings-screen,.settings-center,.experimental-layout,[data-testid="lab-toggle-cacheTuning"]');
  if (!workspace() || (initialFocus!==document.body && initialFocus!==composer &&
      !initialFocus?.matches('nav.sidebar__nav--footer .sidebar__utility-button')))
    throw Error('requires an idle empty Global workspace, no dialogs, settings, tabs or draft');
  const record = event => {
    const b = event.target.closest?.('button');
    let name = 'unexpected';
    if (event.isTrusted && event.type==='click' && b) {
      if (b.matches('nav.sidebar__nav--footer .sidebar__utility-button') && b.textContent.trim()==='设置') name='设置';
      if (b.matches('.settings-screen .settings-center__navitem')) {
        const label = b.querySelector('.settings-center__navitem-main')?.textContent.trim();
        if (label==='实验室' || label==='通用') name=label;
      }
      if (b.matches('nav.experimental-rail [data-testid="lab-group-efficiency"]'))
        name=b.getAttribute('aria-expanded')==='false' ? '展开提效' : '收起提效';
      if (b.matches('nav.experimental-rail [data-testid="lab-entry-contextGovernance"]')) name='上下文治理';
      if (b.matches('.settings-screen #management-back')) name='返回工作区';
    }
    hits.push(name);
  };
  const events = ['click','input','change','keydown','contextmenu'];
  for (const e of events) document.addEventListener(e,record,true);
  return {
    hits, valid, workspace,
    restoreFocus() {
      if (!workspace() || !initialFocus.isConnected) return false;
      if (document.activeElement!==initialFocus) {
        if (initialFocus===document.body) document.activeElement?.blur();
        else initialFocus.focus({preventScroll:true});
      }
      return document.activeElement===initialFocus;
    },
    stop() { for (const e of events) document.removeEventListener(e,record,true); }
  };
}

export async function cacheTrial(browser, report, capture=false) {
  const page = singleDesktop(browser);
  page.setDefaultTimeout(timeout);
  const same = () => browser.isConnected() && browser.contexts().flatMap(c=>c.pages()).length===1 &&
    singleDesktop(browser)===page && page.url()==='http://wails.localhost/';
  if (!same()) throw Error('expected one isolated Wails page');
  const watch = await page.evaluateHandle(observe);
  const settings = page.locator('section.settings-screen');
  const nav = settings.locator('nav.settings-center__nav');
  const lab = settings.locator('.experimental-layout');
  const rail = lab.locator(':scope > .experimental-lab nav.experimental-rail');
  const pane = lab.locator(':scope > .experimental-pane');
  const group = rail.getByTestId('lab-group-efficiency');
  const entry = rail.getByTestId('lab-entry-contextGovernance');
  const toggle = pane.getByTestId('lab-toggle-cacheTuning');
  const visible = async loc => await loc.count()===1 && await loc.isVisible();
  const current = async name => await visible(nav.locator('button[aria-current="page"]')) &&
    await nav.getByRole('button',{name,exact:true}).getAttribute('aria-current')==='page';
  const hits = () => watch.evaluate(w=>w.hits);
  const guard = async () => same() && await watch.evaluate(w=>w.valid() && !w.hits.includes('unexpected'));
  const action = (scope,target,changed) => objectAction({scope,target,guard,changed,timeout});
  const check = async () => { if (!await guard()) throw Error('context changed or unexpected input'); };
  const restored = report.restored = {collapsed:false,general:false,workspace:false,focus:false};
  let baseline = false, enteringLab = false, openingCache = false, shots = [];
  const problems = [];
  const problem = (phase,e) => problems.push(phase+' '+String(e.message).split('\n')[0]);
  try {
    await action(page.locator('nav.sidebar__nav--footer'),button('设置'),()=>visible(nav));
    assert.deepEqual(await hits(),expected.slice(0,1));
    baseline = await current('通用') && await lab.count()===0;
    if (!baseline) throw Error('expected initial General tab');
    await settings.locator('.settings-page--general').waitFor({state:'visible'});
    enteringLab = true;
    await action(nav,button('实验室'),async()=>await visible(group) && await current('实验室'));
    assert.deepEqual(await hits(),expected.slice(0,2));
    assert(await visible(pane) && await visible(pane.getByTestId('lab-toggle-autopilot')) &&
      await group.getAttribute('aria-expanded')==='false' && await entry.count()===0 &&
      await page.getByTestId('lab-toggle-cacheTuning').count()===0,'expected default pane and collapsed group');
    report.before = {workspace:'Global',tabs:0,settings:'通用',initialPane:'autopilot',expanded:false};
    openingCache = true;
    report.cache = await openCachePane(page,guard,timeout);
    await check();
    assert.deepEqual(await hits(),expected.slice(0,4),'wrong navigation hits');
    assert(await current('实验室') && await group.getAttribute('aria-expanded')==='true' &&
      await entry.getAttribute('aria-current')==='true' && await visible(toggle) &&
      await pane.getByTestId('lab-toggle-autopilot').count()===0 &&
      await page.getByTestId('lab-toggle-cacheTuning').count()===1,'cache pane did not replace default');
    report.hit = {entry:'contextGovernance',field:'lab-toggle-cacheTuning',expanded:true};
    checkDefaults(report.cache);
    if (capture) shots = await panelShots(page,pane,settings.locator('main.settings-center__content'),guard);
  } catch (err) { problem('trial',err); }
  finally {
    // Re-read actual side effects, even after a postcondition timeout. Never retry
    // an uncertain click or close a pre-existing settings page.
    const recover = async (phase,fn) => {
      try { await check(); await fn(); } catch (err) { problem(phase,err); }
    };
    await recover('collapse',async()=>{
      if (!openingCache || !(await hits()).includes('展开提效')) return;
      const closed = async()=>await group.getAttribute('aria-expanded')==='false' && await entry.count()===0;
      if (await group.getAttribute('aria-expanded')==='true')
        await action(rail,{testId:'lab-group-efficiency'},closed);
      restored.collapsed = await closed();
    });
    await recover('tab',async()=>{
      if (!baseline || !enteringLab) return;
      const general = async()=>await current('通用') && await lab.count()===0 &&
        await visible(settings.locator('.settings-page--general'));
      if (await current('实验室') && (await hits()).includes('实验室')) await action(nav,button('通用'),general);
      restored.general = await general();
    });
    await recover('workspace',async()=>{
      if ((await hits())[0]!=='设置') return;
      const back = () => watch.evaluate(w=>w.workspace());
      if (await visible(settings))
        await action(settings.locator('.settings-screen__sidebar'),button('返回工作区'),back);
      await check();
      restored.workspace = await back();
      restored.focus = restored.workspace && await watch.evaluate(w=>w.restoreFocus());
    });
    try {
      report.clicks = await hits();
      await check();
      assert.deepEqual(report.clicks,expected,'unexpected click sequence');
      assert(Object.values(restored).every(Boolean),'incomplete restoration');
      assert(await watch.evaluate(w=>w.workspace()),'workspace changed');
    } catch (err) { problem('final',err); }
    try { await watch.evaluate(w=>w.stop()); } finally { await watch.dispose(); }
  }
  if (problems.length) throw Error(problems.join(' | '));
  return shots;
}
