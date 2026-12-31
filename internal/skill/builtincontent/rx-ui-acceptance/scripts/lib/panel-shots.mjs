// Explicitly authorized isolated pages only. scopedSnapshot stays scroll-free.
// Return independent viewport clips and their CSS offsets, never a guessed full page.
export async function panelShots(page, region, scroller, guard) {
  const check = async () => {
    if (await guard() !== true) throw Error('isolated page changed');
  };
  const one = async locator => {
    if (await locator.count() !== 1 || !await locator.isVisible()) throw Error('ambiguous or hidden panel');
  };
  await check();
  await one(region);
  await one(scroller);
  const box = await scroller.elementHandle({timeout:2500});
  const panel = await region.elementHandle({timeout:2500});
  const same = async (locator, handle) => {
    await one(locator);
    if (!await locator.evaluate((el, before) => el === before, handle, {timeout:2500}))
      throw Error('panel changed');
  };
  const move = async top => {
    await check();
    await same(scroller, box);
    return box.evaluate(async (el, y) => {
      el.scrollTo({top:y, behavior:'instant'});
      await new Promise((done,fail) => {
        const timer = setTimeout(()=>fail(Error('panel did not repaint')),2500);
        requestAnimationFrame(() => requestAnimationFrame(() => { clearTimeout(timer); done(); }));
      });
      return el.scrollTop;
    }, top);
  };
  const measure = async () => {
    await check();
    await same(scroller, box);
    await same(region, panel);
    return panel.evaluate((el, parent) => {
      if (!parent.contains(el) || el === parent) throw Error('wrong scroll container');
      const r = el.getBoundingClientRect(), p = parent.getBoundingClientRect();
      const l = p.left + parent.clientLeft, t = p.top + parent.clientTop;
      const bounds = {left:Math.max(0,l), right:Math.min(innerWidth,l+parent.clientWidth),
        top:Math.max(0,t), bottom:Math.min(innerHeight,t+parent.clientHeight)};
      for (let a = el.parentElement; a; a = a.parentElement) {
        if (a === parent) continue;
        const style = getComputedStyle(a), b = a.getBoundingClientRect();
        if (style.overflowX !== 'visible') {
          bounds.left = Math.max(bounds.left,b.left+a.clientLeft);
          bounds.right = Math.min(bounds.right,b.left+a.clientLeft+a.clientWidth);
        }
        if (style.overflowY !== 'visible') {
          bounds.top = Math.max(bounds.top,b.top+a.clientTop);
          bounds.bottom = Math.min(bounds.bottom,b.top+a.clientTop+a.clientHeight);
        }
      }
      if (r.left < bounds.left-0.5 || r.right > bounds.right+0.5 || r.width < 2 ||
          r.height < 2 || bounds.bottom-bounds.top < 12 || el.scrollHeight > el.clientHeight+1)
        throw Error('clipped width, nested scroll or unusable viewport');
      const top = Math.max(bounds.top,r.top), bottom = Math.min(bounds.bottom,r.bottom);
      const clip = {x:Math.ceil(r.left), y:Math.ceil(top),
        width:Math.floor(r.right)-Math.ceil(r.left), height:Math.floor(bottom)-Math.ceil(top)};
      // Reject common overlays, including sticky headers, at edges and centre.
      if (clip.height > 0) for (const dx of [1,clip.width/2,clip.width-1])
        for (const dy of [1,clip.height/2,clip.height-1])
          if (!el.contains(document.elementFromPoint(clip.x+dx,clip.y+dy))) throw Error('panel obstructed');
      return {clip, scroll:parent.scrollTop, origin:r.top+parent.scrollTop-bounds.top,
        start:top-r.top, end:bottom-r.top, height:r.height, width:r.width};
    }, box);
  };
  let initial, moved = false;
  const shots = [];
  try {
    initial = await measure();
    let covered = 0;
    while (covered < initial.height) {
      if (shots.length >= 64) throw Error('panel too tall');
      moved = true;
      await move(initial.origin + covered-4);
      const frame = await measure();
      if (frame.height !== initial.height || frame.width !== initial.width ||
          Math.abs(frame.origin-initial.origin) > 1 || frame.start > covered+0.5 ||
          frame.end <= covered || frame.clip.height < 1) throw Error('panel changed or incomplete coverage');
      const png = await page.screenshot({clip:frame.clip,timeout:4500});
      if (JSON.stringify(await measure()) !== JSON.stringify(frame)) throw Error('panel moved during capture');
      shots.push({start:frame.start,end:frame.end,height:frame.height,clip:frame.clip,png});
      covered = frame.end;
    }
  } finally {
    try {
      if (moved && await move(initial.scroll) !== initial.scroll) throw Error('scroll not restored');
    } finally {
      await panel.dispose();
      await box.dispose();
    }
  }
  return shots;
}
