// tl1883（巡检 C-6）：bridge mock 与 AppBindings 必选方法对账——mock 漏实现
// 的后果是 dev shell 按钮 TypeError（ChannelRemoveMember 判例：接口/Go/wailsjs
// 三层都有、唯独 mock 缺，Proxy realApp()??getMock() 直通环境下不炸，dev shell
// 炸）。本断言把「15 必选方法只实现 14」这类缺口钉成红。
import assert from "node:assert/strict";
import { readFileSync } from "node:fs";
import { fileURLToPath } from "node:url";

const src = readFileSync(fileURLToPath(new URL("../lib/bridgeBrowserMock.ts", import.meta.url)), "utf8");

// 对账口径（tl1883）：**Channel 系必选**逐名点查 makeMockApp 函数体——
// 漏一个 = dev shell 频道按钮 TypeError（ChannelRemoveMember 判例：接口/Go/
// wailsjs 三层都有、唯独 mock 缺）。其余接口方法（ManageSessions/CreateGroup
// 等）属 non-goal「不扩 mock 覆盖面」，由 _CheckGenToApp 生成面防线负责。
// tl2099 随件：ChannelUnsetDeputy 并入 ChannelSetDeputy（空串=撤销，Go 绑定
// 壳收敛一个方法），ChannelSetHumanMuted（人类免扰开关）补入必选清单。
// tl2117 随件：mock 实现体随浏览器 dev mock 拆分迁至 bridgeBrowserMock.ts
// （bridge.ts 仅留懒加载缝），契约测试随实现走，锚点口径不变。
// 边界教训：花括号配对被嵌套 } 骗过、行首 export 截断被提前 export 骗过
// （哨兵曾实测拦下 6 个的假绿）——直接用两个锚的源码子串点名查，不解析全量。
const mockStart = src.indexOf("export function makeMockApp(");
assert.ok(mockStart >= 0, "makeMockApp exists");
const mockEnd = src.indexOf("\nexport ", mockStart + 10);
const mockBody = src.slice(mockStart, mockEnd > 0 ? mockEnd : undefined);

const requiredChannelMethods = [
  "ChannelAttachmentDataURL", "ChannelCreateForHuman", "ChannelJoinHuman",
  "ChannelLeaveHuman", "ChannelDissolveForHuman", "ChannelClearHistoryForHuman",
  "ChannelRestoreHistoryForHuman", "ChannelSendFromHuman", "ChannelInvite",
  "ChannelRemoveMember", "ChannelSetDeputy", "ChannelSetHumanMuted",
  "ChannelMessagesForHuman", "ChannelCancelFromHuman",
];
const missing = requiredChannelMethods.filter((n) => !mockBody.includes("async " + n + "("));
assert.deepEqual(
  missing,
  [],
  `mock missing ${missing.length} required Channel method(s): ${missing.join(", ")}`,
);

// 哨兵：mock 体锚点解析非空且量级合理（防锚点失配成空串的假绿）。
assert.ok(mockBody.length > 50_000, `mockBody parsed = ${mockBody.length} bytes, expected > 50K`);

console.log(`  PASS  bridge mock contract (required Channel=${requiredChannelMethods.length}, mockBody=${mockBody.length}B)`);
