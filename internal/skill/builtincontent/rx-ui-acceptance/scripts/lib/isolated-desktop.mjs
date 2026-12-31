// Windows only. This module never launches RX or searches for a target.
import {execFileSync} from 'node:child_process';
import {realpathSync} from 'node:fs';
import {get} from 'node:http';
import {createRequire} from 'node:module';
import {tmpdir} from 'node:os';
import {win32 as path} from 'node:path';
import {localEndpoint} from './cdp.mjs';

export function isolatedArgs(args) {
  const [mode, frontend, root, pid, ticks, port, sha256, shots, ...extra] = args;
  if (mode !== '--authorized-isolated' || !/^[A-Z]:\\/i.test(frontend) || !/^[A-Z]:\\/i.test(root) ||
      !/^[1-9]\d{0,9}$/.test(pid) || Number(pid)>4294967295 || !/^[1-9]\d{17}$/.test(ticks) ||
      !/^[\da-f]{64}$/i.test(sha256) || (shots !== undefined && shots !== '--shots') || extra.length)
    throw Error('usage: node smoke-cache.mjs --authorized-isolated FRONTEND ROOT PID START_UTC_TICKS PORT EXE_SHA256 [--shots]');
  const endpoint = localEndpoint(port);
  if (!/^tl2583-iso-[\w-]+$/i.test(path.basename(root)) ||
      !/\\desktop\\frontend$/i.test(path.normalize(frontend).replace(/\\$/,'')))
    throw Error('expected a tl2583 isolation root and desktop/frontend');
  return {frontend, root, pid, ticks, port, sha256, endpoint, shots:!!shots};
}

// No interpolation of caller input in PowerShell. Do not print process command
// lines, settings, or the WebSocket URL. Query only this PID and this listener.
const attest = String.raw`
$ErrorActionPreference = 'Stop'
$rx = Get-Process -Id ([int]$env:RXQ_PID)
if ($rx.Path -ne $env:RXQ_EXE -or $rx.StartTime.ToUniversalTime().Ticks.ToString() -ne $env:RXQ_TICKS) { throw 'identity' }
if ((Get-FileHash -LiteralPath $rx.Path -Algorithm SHA256).Hash -ne $env:RXQ_HASH) { throw 'build' }
$socket = @(Get-NetTCPConnection -State Listen -LocalPort ([int]$env:RXQ_PORT))
if ($socket.Count -ne 1 -or $socket[0].LocalAddress -ne '127.0.0.1') { throw 'not exclusive' }
$owner = Get-CimInstance -ClassName Win32_Process -Filter ('ProcessId=' + $socket[0].OwningProcess)
if ($owner.Name -ne 'msedgewebview2.exe' -or $owner.ParentProcessId -ne $rx.Id -or $owner.CreationDate -lt $rx.StartTime) { throw 'parent' }
$dirs = [regex]::Matches($owner.CommandLine, '(?:^|\s)(?:"--user-data-dir=([^"]+)"|--user-data-dir="([^"]+)"|--user-data-dir=([^\s"]+))(?=\s|$)')
if ($dirs.Count -ne 1 -or ($dirs[0].Groups[1].Value + $dirs[0].Groups[2].Value + $dirs[0].Groups[3].Value) -ne $env:RXQ_PROFILE) { throw 'profile' }
if ($owner.CommandLine -notmatch ('(?:^|\s)"?--remote-debugging-port=' + $env:RXQ_PORT + '"?(?=\s|$)')) { throw 'port' }
if ($rx.HasExited) { throw 'exited' }
[Console]::Write($owner.ProcessId.ToString())
`;

function ownerOf(target) {
  const {frontend,root,pid,ticks,port,sha256} = target;
  const exe = path.resolve(frontend,'../build/bin/reasonix-desktop.exe');
  const profile = path.join(root,'home/webview2/EBWebView');
  const shell = path.join(process.env.SystemRoot,'System32/WindowsPowerShell/v1.0/powershell.exe');
  let owner;
  try {
    owner = execFileSync(shell,['-NoProfile','-NonInteractive','-Command',attest],{
      windowsHide:true, timeout:15000, stdio:['ignore','pipe','pipe'], encoding:'utf8',
      env:{...process.env,RXQ_PID:pid,RXQ_TICKS:ticks,RXQ_PORT:port,
        RXQ_EXE:exe,RXQ_HASH:sha256,RXQ_PROFILE:profile}
    }).trim();
  } catch {
    throw Error('could not verify PID/start/build, exclusive loopback listener or child WebView2 profile');
  }
  if (!/^[1-9]\d*$/.test(owner)) throw Error('missing WebView2 owner');
  return owner;
}

// Avoid following HTTP redirects or accepting a different host/port from discovery.
async function browserSocket({endpoint,port}) {
  const response = await new Promise((resolve,reject)=>{
    const req = get(endpoint+'/json/version',{agent:false,signal:AbortSignal.timeout(4000)},resolve);
    req.on('error',reject);
  });
  if (response.statusCode !== 200) {
    response.destroy();
    throw Error('unexpected CDP response');
  }
  let data = '';
  for await (const chunk of response) {
    data += chunk;
    if (data.length>65536) throw Error('invalid version response');
  }
  const ws = JSON.parse(data).webSocketDebuggerUrl;
  if (typeof ws !== 'string' || !ws.startsWith('ws://127.0.0.1:'+port+'/devtools/browser/') ||
      !/^ws:\/\/127\.0\.0\.1:\d+\/devtools\/browser\/[a-f0-9-]+$/i.test(ws))
    throw Error('unexpected CDP WebSocket endpoint');
  return ws;
}

export async function attachIsolated(args) {
  const target = isolatedArgs(args);
  if (process.platform !== 'win32') throw Error('requires Windows process verification');
  const {root,frontend} = target;
  const temp = realpathSync.native(tmpdir());
  if (path.dirname(path.resolve(root)).toLowerCase() !== temp.toLowerCase())
    throw Error('isolation root must be a direct child of TEMP');
  for (const dir of ['','home','appdata','localappdata','cwd','home/webview2','home/webview2/EBWebView']) {
    const expected = path.resolve(root,dir);
    if (realpathSync.native(expected).toLowerCase() !== expected.toLowerCase())
      throw Error('redirected isolation directory');
  }
  const owner = ownerOf(target);
  const verify = () => {
    if (ownerOf(target) !== owner) throw Error('WebView2 changed');
  };
  const {chromium} = createRequire(path.join(frontend,'package.json'))('playwright');
  const ws = await browserSocket(target);
  verify();
  const browser = await chromium.connectOverCDP(ws,{timeout:8000,noDefaults:true});
  verify();
  return {browser,owner,verify,target};
}
