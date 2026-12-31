#!/usr/bin/env node
// Explicit attach only. No fallback, app launch, browser.close(), config or service actions.
import {mkdtempSync,writeFileSync} from 'node:fs';
import {join} from 'node:path';
import {attachIsolated} from './lib/isolated-desktop.mjs';
import {cacheTrial} from './lib/cache-trial.mjs';

const report = {pass:false,level:'isolated UI only'};
try {
  const {browser,owner,verify,target} = await attachIsolated(process.argv.slice(2));
  report.process = {pid:target.pid,startTicks:target.ticks,sha256:target.sha256,webview:owner,port:target.port};
  const shots = await cacheTrial(browser,report,target.shots);
  verify();
  if (target.shots) {
    if (!shots.length) throw Error('no screenshots');
    const dir = mkdtempSync(join(target.root,'q1-'));
    report.directory = dir;
    report.shots = shots.map(({png,...geometry},index)=>{
      const file = 'pane-'+String(index+1).padStart(2,'0')+'.png';
      writeFileSync(join(dir,file),png,{flag:'wx',mode:0o600});
      return {file,...geometry};
    });
  }
  report.pass = true;
} catch (err) {
  report.error = String(err.message).split('\n')[0].replace(/ws:\/\/\S+/g,'[CDP]');
}
// A standalone client exits without closing the browser, context or page.
process.stdout.write(JSON.stringify(report,null,2)+'\n',()=>process.exit(report.pass ? 0 : 1));
