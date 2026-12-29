// Read only discovery for an explicitly authorized local Reasonix WebView2.
// Endpoint ownership and the build/session guard must be verified by the caller.
import {createRequire} from 'node:module';
import {join} from 'node:path';

export function localEndpoint(port) {
  if (!/^[1-9]\d{0,4}$/.test(String(port)) || Number(port) > 65535) {
    throw Error('expected the verified numeric port, no default');
  }
  return 'http://127.0.0.1:' + port;
}

export function singleDesktop(browser) {
  const pages = browser.contexts().flatMap(context => context.pages()).filter(p => {
    if (p.isClosed()) return false;
    let u;
    try { u = new URL(p.url()); } catch { return false; }
    return ['http:', 'https:'].includes(u.protocol) && u.hostname === 'wails.localhost'
      && !u.username && !u.password && !u.port && ['/', '/index.html'].includes(u.pathname);
  });
  if (pages.length !== 1) throw Error('expected one Wails desktop page, found ' + pages.length);
  return pages[0];
}

export async function scopedSnapshot(browser, scope, capture = null) {
  if (!scope?.trim()) throw Error('provide an explicit region');
  const page = singleDesktop(browser);
  const initial = page.url();
  async function check() {
    if (singleDesktop(browser) !== page || page.url() !== initial) throw Error('desktop changed');
    const title = await page.title();
    if (!/\bReasonix\b/i.test(title) || await page.locator('#root').count() !== 1)
      throw Error('unverified Reasonix document');
    if (await page.locator('.boot-shell').count()) throw Error('desktop still starting');
  }
  await check();
  const region = page.locator(scope);
  if (await region.count() !== 1 || !await region.isVisible()) throw Error('expected one visible region');
  const node = await region.elementHandle({timeout: 2500});
  try {
    const snapshot = await region.ariaSnapshot({timeout: 3500});
    if (!snapshot.trim()) throw Error('empty snapshot');
    // Only capture an already visible region. ElementHandle.screenshot can scroll a live UI.
    let png;
    if (capture) {
      const box = await node.boundingBox();
      const size = await page.evaluate(() => [innerWidth, innerHeight]);
      if (!box || box.x < 0 || box.y < 0 || box.x + box.width > size[0] || box.y + box.height > size[1])
        throw Error('region outside the viewport');
      png = await page.screenshot({clip: box, timeout: 4500});
    }
    await check();
    if (await region.count() !== 1 || !await region.isVisible() ||
        !await region.evaluate((cur, before) => cur === before, node, {timeout: 2500}))
      throw Error('region changed');
    if (png) await capture(png);
    return snapshot;
  } finally { await node.dispose(); }
}

export async function connect(port) {
  const url = localEndpoint(port);
  const {chromium} = createRequire(join(process.cwd(), 'package.json'))('playwright');
  return chromium.connectOverCDP(url, {timeout: 8000});
}
