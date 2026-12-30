// Run: tsx src/__tests__/lab-restart-banner-tl2571.test.ts
//
// tl2571：实验室页里「重启生效」的开关，保存成功后必须拉起既有的重启横幅
// （restartNeeded → settings.restartRequired + 立即重启）。这些开关的后端都是启动时
// 读一次（boot 快照 / 启动时构建的采样循环），保存只写配置，不重启不生效——文案
// 写的是「重启生效」，缺的只是横幅。去掉任一处接入，本文件对应该条即红。
import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";

const testDir = dirname(fileURLToPath(import.meta.url));
const section = readFileSync(resolve(testDir, "../components/ExperimentalLabSection.tsx"), "utf8");
const localeFiles = ["zh.ts", "zh-TW.ts", "en.ts"] as const;
const locales = localeFiles.map((name) => readFileSync(resolve(testDir, `../locales/${name}`), "utf8"));

let passed = 0;
let failed = 0;
function ok(condition: boolean, label: string) {
  if (condition) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}

console.log("\ntl2571 lab restart banner wiring");

// 保存绑定 | 提示键 | 三语文案里表示「重启」的词（按 locale 下标）。
// 后端读取点（main-v2-stable 9b6593135a 上核对）：pinnedIndex / memoryIndexSlim =
// internal/boot/boot.go SetPinnedIndexMode / SetMemoryIndexSlimMode；imageGen / tts =
// boot.go 工具注册；perfMonitor = desktop/app_lifecycle.go 起采样循环；heapHigh =
// desktop/perf_monitor.go perfMonitorHeapHighSettings（monitor 构造时解析一次）。
const bootSnapshotSwitches: ReadonlyArray<readonly [setter: string, hintKey: string]> = [
  ["SetExperimentalPinnedIndex", "settings.pinnedIndex.hint"],
  ["SetMemoryIndexSlim", "settings.memoryIndexSlim.hint"],
  ["SetExperimentalImageGen", "settings.imageGenHint"],
  ["SetExperimentalTTS", "settings.ttsHint"],
  ["SetExperimentalPerfMonitor", "settings.perfMonitorHint"],
  ["SetExperimentalHeapHighProfile", "settings.perfMonitor.heapHighHint"],
];
const restartWords = ["重启", "重啟", "restart"] as const;

function localeText(index: number, key: string): string {
  const escaped = key.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
  // 值可含转义引号（如 \"Heap profile kept\"）或模板表达式：按转义对扫描，不能在第一个引号处截断。
  const match = locales[index].match(
    new RegExp(`"?${escaped}"?\\s*:\\s*(?:\`((?:[^\`\\\\]|\\\\.)*)\`|"((?:[^"\\\\]|\\\\.)*)")`),
  );
  return match ? (match[1] ?? match[2] ?? "") : "";
}

// 同一回调内、保存调用成功之后的第一条语句必须是 setRestartNeeded(true)：
// 写在 await 之后，保存失败（抛错）就不会误报「需要重启」。
function raisesBannerAfterSave(setter: string): boolean {
  const call = `await app.${setter}(on);`;
  const at = section.indexOf(call);
  if (at < 0) return false;
  const after = section.slice(at + call.length, at + call.length + 400);
  const firstStatement = after.replace(/\/\/[^\n]*\n/g, "").trimStart();
  return firstStatement.startsWith("setRestartNeeded(true);");
}

for (const [setter, hintKey] of bootSnapshotSwitches) {
  ok(raisesBannerAfterSave(setter), `${setter}: 保存成功后拉起重启横幅`);
  // 对偶：文案确实说「重启」——如果将来后端改成热生效并改了文案，这条红出来提醒把横幅接入摘掉。
  ok(
    localeFiles.every((_, index) => {
      const text = localeText(index, hintKey);
      return text.length > 0 && restartWords[index] !== undefined && text.includes(restartWords[index]);
    }),
    `${hintKey}: 三语文案都写明需要重启`,
  );
}

// 横幅本身还在（别处删了 restartNeeded 的渲染，上面的接入就成了空动作）。
ok(section.includes("setRestartNeeded(true)"), "the section still owns the restartNeeded state setter");
const restartRequiredShown =
  locales.some((text) => /"?settings\.restartRequired"?\s*:/.test(text)) &&
  section.includes('t("settings.restartRequired")');
ok(restartRequiredShown, "the banner copy settings.restartRequired is still rendered by the section");

console.log(`\n${passed} passed, ${failed} failed, ${passed + failed} total`);
if (failed > 0) process.exit(1);
