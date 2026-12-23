// Run: npx tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/notice-write-authority-tl2443.test.ts
//
// tl2443：写权限 stale 拒绝红横幅与 wa heal 实际受理绿横幅同刻矛盾的收敛——
// 「横幅=事实或撤回」互斥（绿到达撤未遂红）。破坏即红对偶（验收①②）：
//   - heal 成功（绿到达）→「未被受理」红不残留、绿恰一条（消息恰受理一次）；
//   - heal 失败（绿不到达——Go 两处 declined 均不 emit 绿，
//     turn_write_authority_retry_test.go / inbox_write_authority_retry_test.go
//     对偶锁定该 Go 契约）→ 红留存=「未被受理」事实；
//   - 红绿同刻并存=红（互斥性断言，验收②）。
// 另锁：live 单步版与投影批量版同序列等价（两通路读数一致）、多红一绿只撤最近
// 一个（更早的红对应确实未受理的消息）、水合面 historyMessagesToItems 与 live
// 同语义（重载后视图一致）。

import assert from "node:assert/strict";
import {
  appendNoticeItem,
  localizedNoticeText,
  retractStaleWriteAuthorityForRecovery,
  retractSupersededStaleWriteAuthorityNotices,
} from "../lib/controllerNotices";
import { preloadLocale } from "../lib/i18n";
import { historyMessagesToItems, type Item } from "../lib/useController";
import type { HistoryMessage } from "../lib/types";
import { en } from "../locales/en";

// tl2116 懒加载：裸 tsx 直跑环境先落定 en 字典，t() 才返回真实文案（见
// notice-write-authority-1296.test.ts 同款头部注释）。
await preloadLocale("en");

const staleKey = "notice.writeAuthorityStale";
const recoveredKey = "notice.writeAuthorityRecovered";

const STALE = "session_write_authority_stale";
const RECOVERED = "write_authority_auto_recovered";

// appendNoticeItem 通路造条目——与生产同一入口（文案映射/去重闸全走）。
function notice(items: Item[], seq: number, id: string, code: string, level: "info" | "warn" = "warn"): { items: Item[]; seq: number } {
  return appendNoticeItem(items, seq, id, level, `notice body for ${code}`, undefined, code);
}

function codesOf(items: Item[]): string[] {
  return items.filter((item) => item.kind === "notice" && (item.code === STALE || item.code === RECOVERED)).map((item) => (item as { code?: string }).code ?? "");
}

// ── 破坏即红对偶①：heal 成功（验收①前半+验收②互斥）─────────────────────────
{
  let { items, seq } = notice([], 0, "n0", STALE, "warn");
  const recovered = notice(items, seq, "n1", RECOVERED, "info");
  items = retractStaleWriteAuthorityForRecovery(recovered.items, RECOVERED);

  assert.equal(codesOf(items).filter((code) => code === STALE).length, 0, "healed path must NOT keep the stale refusal banner (未遂断言必须撤回)");
  assert.equal(codesOf(items).filter((code) => code === RECOVERED).length, 1, "healed path must keep exactly ONE recovered banner (消息恰受理一次)");
  assert.equal(items.length, 1, "retraction removes the item, not the whole stream");
}

// ── 破坏即红对偶②：heal 失败（验收①后半——红=「未被受理」事实留存）───────────
{
  let { items } = notice([], 0, "n0", STALE, "warn");
  // heal declined：绿永远不到达（Go 两处 declined 不 emit 绿）。前端只有红。
  assert.equal(codesOf(items).filter((code) => code === STALE).length, 1, "declined heal must keep the stale refusal banner (未被受理=事实)");
  assert.equal(codesOf(items).filter((code) => code === RECOVERED).length, 0, "declined heal must NOT fabricate a recovered banner");
  // 非 recovered 的其他 notice 到达绝不触发撤红。
  const noise = notice(items, 1, "n1", "turn_stalled", "warn");
  assert.equal(codesOf(retractStaleWriteAuthorityForRecovery(noise.items, "turn_stalled")).filter((code) => code === STALE).length, 1, "unrelated notices must never retract the stale banner");
}

// ── 验收②：红绿同刻并存=红（互斥性——撤红函数永不翻转成撤绿）──────────────────
{
  // 异常次序防御：绿先到、红后到，再来一条绿（最近匹配语义下第二条绿撤掉该红；
  // 互斥的硬要求=绿永远不被撤、红绿不在同刻并存）。
  let { items, seq } = notice([], 0, "n0", RECOVERED, "info");
  const lateStale = notice(items, seq, "n1", STALE, "warn");
  const secondGreen = notice(lateStale.items, lateStale.seq, "n2", RECOVERED, "info");
  const after = retractStaleWriteAuthorityForRecovery(secondGreen.items, RECOVERED);
  assert.equal(codesOf(after).filter((code) => code === RECOVERED).length, 2, "mutual exclusion never removes a recovered banner");
  assert.equal(codesOf(after).filter((code) => code === STALE).length, 0, "the latest recovery retracts the stale banner in front of it (红绿不并存)");
}

// ── 多红一绿：只撤最近一个（更早的红对应确实未受理的消息，保留）─────────────────
{
  let items: Item[] = [];
  let seq = 0;
  for (const [id, code] of [["r1", STALE], ["r2", STALE], ["r3", STALE]] as Array<[string, string]>) {
    const next = notice(items, seq, id, code, "warn");
    items = next.items;
    seq = next.seq;
  }
  const recovered = notice(items, seq, "g1", RECOVERED, "info");
  items = retractStaleWriteAuthorityForRecovery(recovered.items, RECOVERED);
  assert.deepEqual(codesOf(items), [STALE, STALE, RECOVERED], "one recovery retracts exactly the LATEST stale banner; earlier refusals (really-unaccepted messages) stay");
}

// ── 遇绿即停护栏：第二条绿到达时不得越界撤上一个 heal 对左侧的红─────────────────
{
  // live 逐条重放：R1 → G1（撤 R1）→ G2（无自己的配对红——护栏在 G1 停，
  // 不得翻回 G1 左侧）。配合 applyStepwise 等价测试共同锁护栏语义。
  let running: Item[] = [];
  let runningSeq = 0;
  for (const [id, code] of [["r1", STALE], ["g1", RECOVERED], ["g2", RECOVERED]] as Array<[string, string]>) {
    const next = notice(running, runningSeq, id, code, code === STALE ? "warn" : "info");
    running = retractStaleWriteAuthorityForRecovery(next.items, code);
    runningSeq = next.seq;
  }
  assert.deepEqual(codesOf(running), [RECOVERED, RECOVERED], "a second recovery without its own stale refusal must not reach past the first green");
  assert.equal(codesOf(running).filter((code) => code === RECOVERED).length, 2, "both recovered banners survive");
}

// ── 单步版与批量版同序列等价（live 与 record-store 投影两通路读数一致）───────────
{
  const sequences: string[][] = [
    [STALE, RECOVERED],
    [STALE, STALE, RECOVERED],
    [STALE, RECOVERED, STALE, RECOVERED],
    [STALE, STALE, STALE, RECOVERED],
    [RECOVERED],
    [STALE],
    [STALE, "turn_stalled", RECOVERED],
    [STALE, RECOVERED, "turn_stalled", STALE, RECOVERED],
    [STALE, RECOVERED, STALE, STALE, RECOVERED, RECOVERED],
  ];
  function build(seqCodes: string[]): { items: Item[]; seq: number } {
    let items: Item[] = [];
    let seq = 0;
    for (const code of seqCodes) {
      const next = notice(items, seq, `n${seq}`, code, code === STALE ? "warn" : "info");
      items = next.items;
      seq = next.seq;
    }
    return { items, seq };
  }
  function applyStepwise(seqCodes: string[]): string[] {
    // 逐条送达：每条 recovered 到达即撤（生产 live 通路逐事件执行）。
    let running: Item[] = [];
    let runningSeq = 0;
    for (const code of seqCodes) {
      const next = notice(running, runningSeq, `n${runningSeq}`, code, code === STALE ? "warn" : "info");
      running = retractStaleWriteAuthorityForRecovery(next.items, code);
      runningSeq = next.seq;
    }
    return codesOf(running);
  }
  function applyBatch(seqCodes: string[]): string[] {
    const { items } = build(seqCodes);
    return codesOf(retractSupersededStaleWriteAuthorityNotices(items));
  }
  for (const seqCodes of sequences) {
    assert.deepEqual(applyStepwise(seqCodes), applyBatch(seqCodes), `stepwise (live) and batch (projection) must converge on [${seqCodes.join(", ")}]`);
  }
  // 批量版基线抽验：成对互斥、绿不删。
  assert.deepEqual(applyBatch([STALE, RECOVERED]), [RECOVERED], "batch retracts the paired stale banner");
  assert.deepEqual(applyBatch([STALE]), [STALE], "batch keeps an unpaired stale banner");
}

// ── 水合面：historyMessagesToItems 与 live 同语义（重载后视图一致，验收③邻接）───
{
  const messages = [
    { role: "user", content: "hello" },
    { role: "notice", content: "input was not accepted", code: STALE, level: "warn" },
    { role: "notice", content: "restored automatically", code: RECOVERED, level: "info" },
    { role: "assistant", content: "the answer" },
  ];
  const { items } = historyMessagesToItems(messages as HistoryMessage[], "hyd-");
  assert.equal(codesOf(items).filter((code) => code === STALE).length, 0, "hydration must retract the stale banner the same way live does");
  assert.equal(codesOf(items).filter((code) => code === RECOVERED).length, 1, "hydration keeps exactly one recovered banner");
  // heal 失败形态的水合：孤立红留存。
  const failed = [
    { role: "notice", content: "input was not accepted", code: STALE, level: "warn" },
    { role: "assistant", content: "later answer" },
  ];
  const failedItems = historyMessagesToItems(failed as HistoryMessage[], "hyd-f-").items;
  assert.equal(codesOf(failedItems).filter((code) => code === STALE).length, 1, "hydration keeps an unpaired stale banner (未被受理=事实)");
}

// ── 文案与映射不回归（tl1296 既有钉的邻接面——互斥不碰文案映射本身）──────────────
{
  // 映射仍生效（不英文直出）；文案内容原样保留（互斥不动措辞——heal 失败时
  // 「未被受理」是事实，不软化为「恢复中」）。
  assert.equal(localizedNoticeText("input was not accepted: this session is no longer writable", STALE), en[staleKey]);
  assert.equal(localizedNoticeText("the session's write access had gone stale", RECOVERED), en[recoveredKey]);
  // appendNoticeItem 通路产出的条目带 code（撤红按 code 匹配依赖此前提）。
  const item = appendNoticeItem([], 0, "n0", "warn", "body", undefined, STALE).items[0];
  assert.equal(item.kind === "notice" && item.code, STALE);
}

console.log("  PASS  tl2443 write-authority heal mutual exclusion: healed path retracts the refusal banner (paired, latest-only), declined heal keeps it, stepwise==batch, hydration matches live");
