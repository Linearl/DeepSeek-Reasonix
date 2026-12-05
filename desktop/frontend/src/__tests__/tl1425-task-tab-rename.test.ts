// Run: tsx src/__tests__/tl1425-task-tab-rename.test.ts
//
// tl1425（用户 20261105 拍板）：右侧栏「子代理」tab 改名「任务」——为未来
// 后台任务并入做语义准备。改名只落在**入口/容器层**，面板内列表项仍是
// 子代理条目（它们本来就是子代理）。三层钉死：
// ① tab 标签三语（workspace.subagentsTab）＝ 任务/任務/Tasks；
// ② 实验室开关键三语随 tl2053 B1 页退役零残留（原开关标题/描述同步钉随
//    页退役——能力恒开无开关）；
// ③ 语义边界锁——面板内条目文案（subagentPanel.*）保持「子代理」不动；
//    Go 侧 send_message 回执指向面板处的指称同步为 task panel。

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { en } from "../locales/en";
import { zh } from "../locales/zh";
import { zhTW } from "../locales/zh-TW";

const testDir = dirname(fileURLToPath(import.meta.url));

let passed = 0;
let failed = 0;
function ok(cond: unknown, msg: string): void {
  if (cond) {
    passed += 1;
    console.log(`  ok  ${msg}`);
  } else {
    failed += 1;
    console.log(`  FAIL  ${msg}`);
  }
}

// ── ① tab 标签三语 ──────────────────────────────────────────────
ok(zh["workspace.subagentsTab"] === "任务", "zh tab 标签＝任务");
ok(zhTW["workspace.subagentsTab"] === "任務", "zh-TW tab 標籤＝任務");
ok(en["workspace.subagentsTab"] === "Tasks", "en tab label = Tasks");

// 渲染接线仍走同一键（App 计数徽标 + DockRegion 图标 tab + 面板 aria）——
// 改的是键值不是键名，接线断言防漂移。
const appSource = readFileSync(resolve(testDir, "../App.tsx"), "utf-8");
const dockRegionSource = readFileSync(
  resolve(testDir, "../app-shell/WorkspaceDockRegion.tsx"),
  "utf-8",
);
const panelSource = readFileSync(resolve(testDir, "../components/SubagentsDockPanel.tsx"), "utf-8");
ok(
  appSource.includes('subagentsTabLabel(t("workspace.subagentsTab")'),
  "App: tab 标签仍经 workspace.subagentsTab 键渲染（含已结束计数徽标）",
);
ok(
  dockRegionSource.includes('label={t("workspace.subagentsTab")}'),
  "WorkspaceDockRegion: DockTab 标签仍读 workspace.subagentsTab 键",
);
ok(
  panelSource.includes('aria-label={t("workspace.subagentsTab")}'),
  "SubagentsDockPanel: aria-label 同键跟随（改名不换键）",
);

// ── ② 实验室开关键随 tl2053 B1 页退役零残留 ─────────────────────
// tl2053 B1（用户图4「移除子代理页，相当于常开」）：「子代理」实验室页整页
// 移除——settings.subagentPanel(+Hint/.on/.off)/subagentDetail(+Hint)/
// subagentTps(+Hint)/subagentPanelTabDisabledHint/subagentSuite 等开关键三语
// 一并退役（零残留=重加死键即红）；tab 改名边界（①）与面板内条目指称（③）
// 不受影响。
{
  const retiredKeys = [
    "settings.subagentPanel",
    "settings.subagentPanelHint",
    "settings.subagentPanel.on",
    "settings.subagentPanel.off",
    "settings.subagentDetail",
    "settings.subagentDetailHint",
    "settings.subagentTps",
    "settings.subagentTpsHint",
    "settings.subagentPanelTabDisabledHint",
    "settings.subagentSuite",
  ];
  const dicts: Array<[string, Record<string, string>]> = [["zh", zh as unknown as Record<string, string>], ["zh-TW", zhTW as unknown as Record<string, string>], ["en", en as unknown as Record<string, string>]];
  for (const [label, dict] of dicts) {
    const leftover = retiredKeys.filter((k) => k in dict);
    ok(leftover.length === 0, label + ": tl2053 B1 退役开关键零残留" + (leftover.length ? "（残留 " + leftover.join(", ") + "）" : ""));
  }
}

// ── ③ 语义边界锁：面板内条目/真子代理配置面不改 ────────────────
ok(zh["subagentPanel.empty"] === "当前会话暂无子代理", "边界锁: 面板空态仍称子代理（列表项语义）");
ok(zh["subagentPanel.detailTitle"] === "子代理详情", "边界锁: 行详情标题仍称子代理");
ok(zhTW["subagentPanel.empty"] === "目前會話暫無子代理", "边界锁: zh-TW 面板空態仍稱子代理");
ok(en["subagentPanel.empty"].includes("subagents"), "boundary: en panel empty state still says subagents");
// tl2053 B1：settings.subagentSuite/subagentDetail 两边界锁随实验室页退役
// 删除（卡与开关已不存在）；面板内条目边界锁（subagentPanel.*）原样保留。
ok(zh["settings.subagentModel"] === "子代理模型", "边界锁: 子代理配置面（设置页）不动");

// ── ④ Go 侧回执指称同步（用户可见工具输出，指向此面板）────────
const goSource = readFileSync(
  resolve(testDir, "../../../../internal/agent/send_message_tool.go"),
  "utf-8",
);
ok(
  goSource.includes("read it in the task panel.") &&
    goSource.includes("can also read it in the task panel."),
  "Go: send_message 回执（queued/parked）面板指称＝task panel",
);
ok(!goSource.includes("in the subagent panel"), "Go: 回执无「subagent panel」残留");

console.log(`\n${passed} passed, ${failed} failed`);
process.exit(failed === 0 ? 0 : 1);
