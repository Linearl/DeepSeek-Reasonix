#!/usr/bin/env node
// Run as a standalone process. It only detaches its own client connection on exit.
import {writeFile} from 'node:fs/promises';
import {connect, localEndpoint, scopedSnapshot} from './lib/cdp.mjs';

const [port, mode, flag, scope, shot, output, ...extra] = process.argv.slice(2);
const usage = 'node ui-snapshot.mjs PORT --snapshot --scope CSS [--shot NEW.png]';
const stop = setTimeout(() => { console.error('snapshot deadline reached'); process.exit(124); }, 25000);
try {
  if (mode !== '--snapshot' || flag !== '--scope' || !scope?.trim() || extra.length ||
      (shot !== undefined && (shot !== '--shot' || !output?.toLowerCase().endsWith('.png')))) throw Error(usage);
  localEndpoint(port);
  const browser = await connect(port);
  const text = await scopedSnapshot(browser, scope,
    output ? png => writeFile(output, png, {flag: 'wx', mode: 0o600}) : null);
  // Do not send Browser.close, close a user's page or press Esc.
  process.stdout.write(text + '\n', () => process.exit(0));
} catch (err) {
  clearTimeout(stop);
  console.error(String(err.message).split('\n')[0]);
  process.exit(1);
}
