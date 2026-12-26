import { JSDOM } from 'jsdom';
import { act } from 'react';
import assert from 'node:assert/strict';
const dom = new JSDOM('<div id="root"></div>', { url: 'http://localhost', pretendToBeVisual: true });
// 锁定 en 语区:LocaleProvider.detectLocale 读 navigator.language,zh-CN 机器上
// Node 原生 navigator 是 zh-CN,不钉则三语文案随机器漂(既有模式见 approval-modal-file-reference)。
Object.defineProperty(dom.window.navigator, "language", { configurable: true, value: "en-US" });
Object.defineProperty(globalThis, "navigator", { configurable: true, value: dom.window.navigator });
Object.assign(globalThis, { window: dom.window, document: dom.window.document, localStorage: dom.window.localStorage, Node: dom.window.Node, HTMLElement: dom.window.HTMLElement, requestAnimationFrame: dom.window.requestAnimationFrame.bind(dom.window), cancelAnimationFrame: dom.window.cancelAnimationFrame.bind(dom.window), IS_REACT_ACT_ENVIRONMENT: true });
window.HTMLDialogElement.prototype.showModal = function() { this.setAttribute('open',''); this.querySelector('input')?.focus(); };
const { createRoot } = await import('react-dom/client');
await import('../components/ProviderModelDialog');
const { ProviderEditor } = await import('../components/SettingsPanel');
const { LocaleProvider } = await import('../lib/i18n');
const root = createRoot(document.getElementById('root')!);
let reject = true, saved: any;
const provider = { name:'custom', kind:'openai', baseUrl:'https://example.com/v1', models:['model-a'], default:'model-a', apiKeyEnv:'TEST_KEY', keySet:true, added:true, builtIn:false, visionModels:[], supportedEfforts:[], modelsUrl:'', balanceUrl:'', contextWindow:1000000, modelOverrides:[{model:'model-a',reasoningProtocol:'deepseek',supportedEfforts:['high'],defaultEffort:'high',maxOutputTokens:8192}] };
await act(async () => root.render(<LocaleProvider><ProviderEditor initial={provider as any} kinds={['openai']} busy={false} onCancel={()=>{}} onSave={async p => { if (reject) throw new Error('save failed'); saved=p; }}/></LocaleProvider>));
const save = document.querySelector('.provider-editor-footer .btn--primary') as HTMLButtonElement;
const edit = () => (document.querySelector('.provider-model-draft__option button') as HTMLButtonElement).click();
async function change(input: HTMLInputElement,value:string) { await act(async()=>{Object.getOwnPropertyDescriptor(window.HTMLInputElement.prototype,'value')!.set!.call(input,value);input.dispatchEvent(new window.Event('input',{bubbles:true}));}); }
const dialog = () => document.querySelector('dialog')!;
const submit = async () => act(async()=>{dialog().querySelector('form')!.dispatchEvent(new window.Event('submit',{bubbles:true,cancelable:true}));});
assert.equal(save.disabled,true);
await act(async()=>{edit();await new Promise(r=>setTimeout(r,30));});
assert.ok(dialog());
assert.equal(dialog().querySelector('.provider-model-dialog__id input'),null,'existing model ID is immutable');
assert.ok(!document.querySelector('.provider-model-draft__list')!.contains(dialog()));
await change(dialog().querySelector('input[type="number"]')!,'128000');
assert.equal(save.disabled,true,'dialog changes remain isolated until applied');
await act(async()=>dialog().dispatchEvent(new window.Event('cancel',{cancelable:true})));
assert.equal(document.querySelector('dialog'),null);
assert.equal(save.disabled,true,'cancel discards dialog edits');
await act(async()=>edit());
const numbers=dialog().querySelectorAll<HTMLInputElement>('input[type="number"]');
assert.equal(numbers[0].value,'','cancel restored inherited context');
await change(numbers[0],'128000');await change(numbers[1],'4096');
const image=dialog().querySelector<HTMLInputElement>('aside input:not(:disabled)')!;
await act(async()=>image.click());
// tl1767: the video chip joins the editable trio (MODEL gate driven; the
// capability probe is absent here, so unknown stays editable). tl2526: the
// OUTPUT trio (Text/Image/Audio) is editable too — Text unforced so an
// output-only model may uncheck it. The only remaining locks are the input
// Text chip and the PDF chip.
const videoLabel = Array.from(dialog().querySelectorAll('aside label')).find((label) => label.textContent?.trim() === 'Video')!;
const videoToggle = videoLabel.querySelector<HTMLInputElement>('input')!;
assert.ok(videoToggle, 'tl1767: video input chip present');
assert.ok(!videoToggle.disabled, 'tl1767: video input checkbox editable');
assert.equal(dialog().querySelectorAll('aside input:disabled').length,2,'tl2526: only input-Text and PDF stay locked; output trio editable (tl1767 unlocked video)');
await submit();
assert.equal(save.disabled,false);
assert.equal(document.querySelector('.provider-context-badge')!.textContent,'128K');
await act(async()=>save.click());
assert.equal(save.disabled,false,'failed save retains complete model draft');
reject=false;await act(async()=>save.click());
assert.equal(save.disabled,true);
assert.equal(saved.modelOverrides[0].contextWindow,128000);
assert.equal(saved.modelOverrides[0].maxOutputTokens,4096);
assert.equal(saved.modelOverrides[0].vision,true);
assert.equal(saved.modelOverrides[0].reasoningProtocol,'deepseek','preserves unrelated reasoning configuration');
await act(async()=>edit());
await act(async()=>{
  dialog().querySelectorAll<HTMLButtonElement>('section label button').forEach(button=>button.click());
  (dialog().querySelector('aside > button') as HTMLButtonElement).click();
});
await submit();await act(async()=>save.click());
assert.equal(saved.modelOverrides[0].maxOutputTokens,0,'reset output restores inheritance');
assert.equal(saved.modelOverrides[0].contextWindow,0,'reset context restores inheritance');
assert.equal(saved.modelOverrides[0].vision,null,'automatic capability removes manual override');
const add=document.querySelector('.provider-model-toolbar .provider-model-draft__tools > button:nth-child(2)') as HTMLButtonElement;
await act(async()=>add.click());
await change(dialog().querySelector('.provider-model-dialog__id input')!,'model-a');await submit();
assert.ok(dialog().querySelector('[role="alert"]'),'duplicate IDs rejected');
assert.equal(dialog().querySelector('[role="alert"]')!.textContent,'This model ID is already added.');
await change(dialog().querySelector('.provider-model-dialog__id input')!,'Model-A');await submit();
assert.equal(document.querySelectorAll('.provider-model-draft__option').length,2);
assert.equal(document.querySelectorAll('.provider-model-draft__option input:checked').length,2,'added model enabled in draft');
await act(async()=>save.click());
assert.deepEqual(saved.models,['model-a','Model-A'],'save preserves exact model IDs');
// Deletion is a draft edit and clears only the exact model's state.
const deletionProvider = {...provider, models:['model-a','Model-A'], visionModels:['model-a','Model-A'],
  modelCapabilities:[{model:'model-a',state:'supported',inputModalities:['text','image']},{model:'Model-A',state:'supported',inputModalities:['text','image']}],
  modelOverrides:['model-a','Model-A'].map(model=>({...provider.modelOverrides[0],model,contextWindow:128000,vision:true}))};
saved=undefined;
await act(async()=>root.render(<LocaleProvider><ProviderEditor key="deletion" initial={deletionProvider as any} kinds={['openai']} busy={false} onCancel={()=>{}} onSave={p=>{saved=p;}}/></LocaleProvider>));
await act(async()=>edit());
await act(async()=>(dialog().querySelector('footer .btn--danger') as HTMLButtonElement).click());
assert.equal(document.querySelector('dialog'),null);
assert.equal(document.querySelectorAll('.provider-model-draft__option').length,1);
assert.equal(saved,undefined,'delete does not persist until the connection is saved');
assert.ok(document.querySelector('.provider-model-draft__option')!.textContent!.includes('Model-A'));
const deletionSave=document.querySelector('.provider-editor-footer .btn--primary') as HTMLButtonElement;
await act(async()=>deletionSave.click());
assert.deepEqual(saved.models,['Model-A']);
assert.deepEqual(saved.visionModels,['Model-A']);
assert.deepEqual(saved.modelOverrides.map((item:any)=>item.model),['Model-A']);
assert.deepEqual(saved.modelCapabilities.map((item:any)=>item.model),['Model-A']);
await act(async()=>(document.querySelector('.provider-model-toolbar .provider-model-draft__tools > button:nth-child(2)') as HTMLButtonElement).click());
assert.equal(dialog().querySelector('footer .btn--danger'),null,'add dialog has no delete action');
await change(dialog().querySelector('.provider-model-dialog__id input')!,'model-a');await submit();
await act(async()=>deletionSave.click());
assert.deepEqual(saved.visionModels,['Model-A'],'re-adding does not revive legacy vision');
const restored=saved.modelOverrides.find((item:any)=>item.model==='model-a');
assert.equal(restored?.contextWindow ?? 0,0);
assert.equal(restored?.maxOutputTokens ?? 0,0);
assert.equal(restored?.vision ?? null,null);
await act(async()=>root.unmount());
console.log('PASS: unified add/edit, isolated cancel, duplicate validation, complete model overrides and failed/successful save');
