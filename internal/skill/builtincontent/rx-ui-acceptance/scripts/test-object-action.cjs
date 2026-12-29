"use strict";
// Offline regression, extracts the RX LabRailItem React function from a trusted checkout.
// The surrounding lab, context and effects are fixtures, not the desktop application.
const fs = require("node:fs"), path = require("node:path"), assert = require("node:assert/strict");
const {createRequire} = require("node:module");
const {objectAction, openCachePane, readChecked} = require("./object-action.cjs");
const fe = path.resolve(process.argv[2] || "github-repo/worktrees/wt-171-hang-fix/desktop/frontend");
const from = createRequire(path.join(fe,"package.json"));
const React=from("react"), {renderToStaticMarkup}=from("react-dom/server"), ts=from("typescript");
const {chromium}=from("playwright");
const src = fs.readFileSync(path.join(fe,"src/components/ExperimentalLabSection.tsx"),"utf8");
// 5d1739d8d7, ExperimentalLabSection.tsx:859-992, 3432-3534. Independently
// check the JSX parentage; matching helper and fixture alone is insufficient.
const tree = ts.createSourceFile("lab.tsx",src,ts.ScriptTarget.Latest,true,ts.ScriptKind.TSX);
const nodes = new Map();
function visit(n) {
  if (ts.isJsxElement(n)) {
    const attr = n.openingElement.attributes.properties.find(p =>
      ts.isJsxAttribute(p) && p.name.text==="className" && p.initializer && ts.isStringLiteral(p.initializer));
    const cls = attr?.initializer.text;
    if (["experimental-layout","experimental-lab","experimental-pane"].includes(cls)) {
      assert(!nodes.has(cls), "duplicate JSX "+cls);
      nodes.set(cls,n);
    }
  }
  ts.forEachChild(n,visit);
}
visit(tree);
assert.equal(nodes.size,3,"lab JSX moved; inspect the build");
for (const cls of ["experimental-lab","experimental-pane"])
  assert(nodes.get(cls).parent===nodes.get("experimental-layout"),cls+" must be a layout child");
const part = src.match(/const LabRailItem = memo\(function LabRailItem[\s\S]+?\n\}\);/);
assert(part, "LabRailItem moved; inspect target first");
const js = ts.transpileModule(part[0],{compilerOptions:{jsx:ts.JsxEmit.React,target:ts.ScriptTarget.ES2020}}).outputText;
const item = Function("React","memo",js+"\nreturn LabRailItem;")(React,React.memo);
const card = renderToStaticMarkup(React.createElement(item, {feature:{id:"contextGovernance",label:"上下文治理",on:true,kind:"feature"},active:false,onSelect:()=>{}}));
assert.match(card,/data-testid="lab-entry-contextGovernance"/);
(async()=>{
  const browser=await chromium.launch({headless:true,channel:"chrome"});
  try {
    const p=await browser.newPage();
    function setting(name, value, slider){
      return '<div class="settings-field"><div class="settings-field__label">'+name+
             '<span class="tuning-status-badge" role="status">已保存</span></div>'+
             (slider?'<input type="range" max="512" value="'+value+'">':'')+
             '<input type="number" value="'+value+'"></div>';
    }
    await p.route("**/*",route=>route.abort());
    p.setDefaultTimeout(1100);
    await p.setContent('<main data-testid="work" data-session="A"><article>实验室 '+card+
    '<button>设置</button></article><nav id="main"><button>设置</button></nav>'+
    '<input id="native" type="checkbox" role="switch" checked><button id="aria" role="switch" aria-checked="false">ACP</button>'+
    '<div hidden class="experimental-layout"><div class="experimental-lab"><nav class="experimental-rail">'+
    '<div class="experimental-lab__group"><button data-testid="lab-group-efficiency" aria-expanded="false">提效</button></div>'+
    '</nav></div><div class="experimental-pane">默认页</div></div></main>'+
    '<template id="entry">'+card+'</template><template id="contents">'+
    '<div class="set-coldcache-card">'+setting("正文缓存上限",64,true)+'</div>'+
    '<div class="set-coldcache-card" id="cache"><div class="settings-field" data-testid="lab-toggle-cacheTuning">'+
    '<div class="set-seg"><button aria-pressed="true">关</button><button aria-pressed="false">开</button></div></div>'+
    '<p class="settings-field__hint-line">开关当前为关：下方数值可以保存，但当前使用默认值（24 个标签 / 192 MB / 256 MB）；打开开关后立即生效，无需重启。</p>'+
    setting("渲染缓存上限",256,true)+setting("驻留会话状态上限",0,false)+setting("正文缓存上限",192,true)+
    '</div><div class="set-coldcache-card">其他</div></template>');
    const shell=await p.evaluate(()=>({
      lab:document.querySelector(".experimental-layout").innerHTML,
      contents:document.querySelector("#contents").innerHTML
    }));
    await p.evaluate(()=>{
      const $=sel=>document.querySelector(sel);
      window.wrong=0; window.n=0;
      $("article").onclick=()=>window.wrong++;
      $("#main button").onclick=()=>{ $(".experimental-layout").hidden=false; window.n++; };
      const group=$(".experimental-lab__group");
      group.firstChild.onclick=()=>{
        window.n++;
        group.firstChild.setAttribute("aria-expanded","true");
        group.append($("#entry").content.cloneNode(true));
        group.lastChild.onclick=()=>{
          window.n++;
          group.lastChild.setAttribute("aria-current","true");
          $(".experimental-pane").replaceChildren($("#contents").content.cloneNode(true));
        };
      };
    });
    const guard=async()=>await p.getByTestId("work").getAttribute("data-session")==="A";
    const opts={scope:p.locator("#main"),target:{role:"button",name:"设置"},guard,changed:()=>p.locator(".experimental-lab").isVisible(),timeout:540};
    await assert.rejects(objectAction({...opts,guard:async()=>false}),/wrong window/);
    await assert.rejects(objectAction({...opts,scope:p.locator("main")}),/matched 2/);
    await assert.rejects(objectAction({...opts,target:{testId:"missing"}}),/matched 0/);
    await p.locator("#main button").evaluate(n=>n.disabled=true);
    await assert.rejects(objectAction(opts),/disabled/);
    await p.locator("#main button").evaluate(n=>n.disabled=false);
    await p.evaluate(()=>{const cover=document.createElement("section");cover.style.cssText="position:fixed;inset:0;z-index:100;background:white";document.body.append(cover)});
    await assert.rejects(objectAction(opts),/blocked/);
    assert.equal(await p.evaluate(()=>window.n),0);
    await p.locator("section").evaluate(n=>n.remove());
    await objectAction(opts);
    await assert.rejects(objectAction(opts),/initial state/);
    const native=p.locator("#native"), aria=p.locator("#aria");
    assert.deepEqual(await readChecked(native),{checked:true,aria:null,value:true});
    await native.evaluate(el=>el.checked=false); // attribute still says checked
    assert.equal((await readChecked(native)).value,false);
    assert.deepEqual(await readChecked(aria),{checked:null,aria:"false",value:false});
    await native.evaluate(el=>el.setAttribute("aria-checked","true"));
    await assert.rejects(readChecked(native),/disagree/);
    await aria.evaluate(el=>el.removeAttribute("aria-checked"));
    await assert.rejects(readChecked(aria),/unknown/);
    await aria.evaluate(el=>el.setAttribute("aria-checked","mixed"));
    await assert.rejects(readChecked(aria),/unknown/);
    const pane=p.locator(".experimental-pane");
    // The old self-confirming shell must fail BEFORE even expanding the group.
    await pane.evaluate(el=>document.querySelector(".experimental-lab").append(el));
    await assert.rejects(openCachePane(p,guard),/pane matched 0/);
    await pane.evaluate(el=>document.querySelector("main").append(el));
    await assert.rejects(openCachePane(p,guard),/pane matched 0/);
    await pane.evaluate(el=>document.querySelector(".experimental-layout").append(el,el.cloneNode(true)));
    await assert.rejects(openCachePane(p,guard),/pane matched 2/);
    await p.locator(".experimental-pane + .experimental-pane").evaluate(el=>el.remove());
    assert.equal(await p.evaluate(()=>window.n),1);
    const field=await openCachePane(p,guard);
    assert.deepEqual(field.readings,{"驻留会话状态上限":"0","正文缓存上限":"192","渲染缓存上限":"256"});
    assert.deepEqual(field.sliders,{"正文缓存上限":"192","渲染缓存上限":"256"});
    assert.deepEqual(Object.values(field.statuses),["已保存","已保存","已保存"]);
    assert.equal(field.enabled,false);
    assert.match(field.inactiveHint,/当前使用默认值/);
    await openCachePane(p,guard);
    assert.deepEqual(await p.evaluate(()=>[wrong,n]),[0,3]);
    await assert.rejects(objectAction({...opts,changed:async()=>false}),/postcondition missing/);
    assert.equal(await p.evaluate(()=>window.n),4); // single dispatch, no retry
    const on=p.locator("#cache").getByRole("button",{name:"开",exact:true});
    await on.evaluate(el=>el.setAttribute("aria-pressed","true"));
    await assert.rejects(openCachePane(p,guard),/ambiguous cache switch/);
    await on.evaluate(el=>el.setAttribute("aria-pressed","false"));
    const tabs=p.locator("#cache .settings-field").filter({hasText:"驻留会话状态上限"});
    await tabs.evaluate(el=>el.after(el.cloneNode(true)));
    await assert.rejects(openCachePane(p,guard),/驻留会话状态上限 matched 2/);
    await tabs.evaluateAll(rows=>rows[1].remove());
    await tabs.getByRole("spinbutton").evaluate(el=>el.value="20");
    assert.equal((await openCachePane(p,guard)).readings["驻留会话状态上限"],"20");
    await p.locator(".settings-field").filter({hasText:"渲染缓存上限"}).getByRole("slider").evaluate(n=>n.value=128);
    await assert.rejects(openCachePane(p,guard),/controls disagree/);
    await p.locator("#cache .settings-field").filter({hasText:"正文缓存上限"}).evaluate(el=>el.remove());
    await assert.rejects(openCachePane(p,guard),/matched 0/);
    assert.deepEqual(await p.evaluate(()=>[wrong,n]),[0,4]);
    // Exercise exactly the trial's navigation/cleanup logic on a routed mock.
    // No network, process checks or CDP. This does not satisfy the live gate.
    const {cacheTrial,checkDefaults}=await import("./lib/cache-trial.mjs");
    checkDefaults(field);
    for (const override of [{enabled:true},{statuses:{}},{sliders:{}},{readings:{}},{inactiveHint:"已保存"}])
      assert.throws(()=>checkDefaults({...field,...override}));
    const url="http://wails.localhost/";
    await p.route(url,r=>r.fulfill({contentType:"text/html; charset=utf-8",body:
      '<title>Reasonix</title><div id="root"><div class="app--windows"><div class="layout">'+
      '<span class="project-tree__folder-label">Global</span><span class="topicbar__workspace-label">Global</span>'+
      '<div class="transcript--empty"><div class="welcome">空白</div></div><textarea class="composer__input"></textarea>'+
      '<nav class="sidebar__nav--footer"><button class="sidebar__utility-button">设置</button></nav></div></div></div>'}));
    await p.goto(url);
    await p.evaluate(({lab,contents,card})=>{
      window.go={main:{App:{}}}; window.runtime={}; // offline document only
      const $=s=>document.querySelector(s);
      $(".sidebar__utility-button").onclick=()=>{
        const screen=document.createElement("section");
        screen.className="settings-screen";
        screen.innerHTML='<aside class="settings-screen__sidebar"><button id="management-back">返回工作区</button>'+
          '<nav class="settings-center__nav"><button class="settings-center__navitem" aria-current="page">'+
          '<span class="settings-center__navitem-main">通用</span></button><button class="settings-center__navitem">'+
          '<span class="settings-center__navitem-main">实验室</span></button></nav></aside>'+
          '<main class="settings-center__content"><div class="settings-page--general">常规偏好</div></main>';
        document.body.append(screen);
        $(".layout").inert=true;
        $("#management-back").onclick=()=>{screen.remove();$(".layout").inert=false;};
        const general=$(".settings-center__nav").firstChild, experiment=general.nextSibling;
        general.onclick=()=>{
          experiment.removeAttribute("aria-current");
          general.setAttribute("aria-current","page");
          $("main").innerHTML='<div class="settings-page--general">常规偏好</div>';
        };
        experiment.onclick=()=>{
          general.removeAttribute("aria-current");
          experiment.setAttribute("aria-current","page");
          $("main").innerHTML='<div class="experimental-layout">'+lab+'</div>';
          const group=$(".experimental-lab__group"), pane=$(".experimental-pane");
          pane.innerHTML='<div data-testid="lab-toggle-autopilot">默认页</div>';
          group.firstChild.onclick=()=>{
            const open=group.firstChild.getAttribute("aria-expanded")==="false";
            group.firstChild.setAttribute("aria-expanded",String(open));
            if (!open) { group.lastChild.remove(); return; }
            group.insertAdjacentHTML("beforeend",card);
            group.lastChild.onclick=()=>{
              group.lastChild.setAttribute("aria-current","true");
              pane.innerHTML=contents;
              if (window.bad) $("#cache .tuning-status-badge").textContent="保存失败";
              if (window.stuck) $("#management-back").disabled=true;
            };
          };
        };
      };
    },{...shell,card});
    await p.locator("textarea").fill("draft");
    await assert.rejects(cacheTrial(browser,{}),/idle empty/);
    assert.equal(await p.locator(".settings-screen").count(),0);
    await p.locator("textarea").fill("");
    const normal={}, bad={}, stuck={};
    await cacheTrial(browser,normal);
    assert.deepEqual(normal.restored,{collapsed:true,general:true,workspace:true,focus:true});
    await p.evaluate(()=>window.bad=true);
    await assert.rejects(cacheTrial(browser,bad),/unexpected save status/);
    assert.deepEqual(bad.restored,normal.restored);
    await p.evaluate(()=>{window.bad=false;window.stuck=true;});
    await assert.rejects(cacheTrial(browser,stuck),/target disabled/);
    assert.equal(stuck.restored.workspace,false);
    console.log("PASS JSX sibling check + LabRailItem in simulated shell only | 3 actions, 0 transcript hits, 0 repeat clicks | rejected nested/detached/duplicate panes, wrong context, disabled, covered, stale/missing results, bad rows and switches");
  } finally {await browser.close()}
})().catch(e=>{console.error(e);process.exitCode=1});
