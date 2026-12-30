#!/usr/bin/env node
// check-app-method-ratchet.mjs — tl2026 方法总量棘轮（G 批收官件落地）。
// 口径：desktop 根级 *.go 文件中 `func (a *App)` 声明总数（god-object 方法面）。
// 基线 2,127（2026-12-07 tl2065 binds 收拢冲刺后锁定，IMPROVEMENT -14 由主线实测报备：
// manage 簇二刷 131→105 等 D14 迁移；棘轮只减不增纪律不变）。
// 前值 2,050（2026-12-08 tl2087 effort 壳-域分离后下调锁定：20 法随域迁
// internal/desktop/effort，壳只委托；-15 由主线实测报备）。
// 前值 2,141（2026-12-06 G 批锁定，D14 tl1942/tl2026 拍板）。
// 违例形态：新增任何非委托 App 方法（域逻辑短路）即红；迁移/收拢使总量下降=绿。
// 先例：check-css-color-ratchet 形态（单值棘轮+基线文件）。
import { readFileSync, readdirSync, statSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { join } from "node:path";

const BASELINE = 2042; // tl2596 刚性+1(SetExperimentalDraftRewriteStyle——草稿优化改写风格四选一单选的 config-only 绑定壳,读侧已收 internal/config);上代=tl2167 刚性+2(DownloadRemoteFile/RemoteFileInfo——explorer 右键菜单下载/属性绑定)+主线漂移 +1(tl2116 记账 2038 后主线 tip 实测 2039,合并点欠账非本件);上代=tl2116 补记账 2038(刚性+2:DevNotifyDispatch 委托壳+dev-notify 配置 accessor) // tl2119 补记账(刚性+3:RevealRemoteMedia/SaveRemoteWorkspaceFileForTab/ReadRemoteWorkspaceFile M1/M2 binding——滚合时漏上调,tl2118 合并点 FAIL 实锤补记;上代=包144 棘轮 2033 五连降锁定
const ROOT = new URL("..", import.meta.url).pathname.replace(/^\/([A-Za-z]:)/, "$1");
const desk = join(ROOT, "desktop");

let total = 0;
const filesWith = [];
for (const fn of readdirSync(desk)) {
  if (!fn.endsWith(".go")) continue;
  const st = statSync(join(desk, fn));
  if (!st.isFile()) continue;
  const t = readFileSync(join(desk, fn), "utf8");
  const n = (t.match(/^func \(a \*App\)/gm) || []).length;
  if (n > 0) {
    total += n;
    filesWith.push([fn, n]);
  }
}
filesWith.sort((a, b) => b[1] - a[1]);

if (total > BASELINE) {
  console.error(`FAIL: root App methods ${total} > ratchet baseline ${BASELINE}`);
  console.error(`tl2026 D14 棘轮：新增非委托 App 方法即违例（域逻辑进 internal/desktop/<域>/ 子包，壳只委托）。`);
  const over = total - BASELINE;
  console.error(`over by ${over}; 最近文件（前 10）：`);
  for (const [fn, n] of filesWith.slice(0, 10)) console.error(`  ${String(n).padStart(5)} ${fn}`);
  process.exit(1);
}
console.log(`OK tl2026 ratchet: root App methods ${total} <= ${BASELINE} (files ${filesWith.length})`);
if (total < BASELINE) {
  console.log(`IMPROVEMENT: -${BASELINE - total}（可下调基线文件锁定新值，先例 check-css-color-ratchet）`);
}
