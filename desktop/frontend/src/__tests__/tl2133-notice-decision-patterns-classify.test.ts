// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2133-notice-decision-patterns-classify.test.ts
// tl2133 分类器同步钉：decision-patterns（tl2136 前消息尾注入器的历史落盘块，
// tl2133 泄漏形态）折叠分类在位。tl2508 起锚点表收口 SSOT 生成件
// （injectionVisibility.generated.json），与 Go 注册表（internal/agent/
// preview.go）集合一致性由 Go 侧 TestFrontendHostBlockTagsMirrorRegistry
// （改钉生成件）钉死，本文件只钉前端行为。

import { isHostProtocolNoticeText } from "../lib/hostProtocolNotice";

let passed = 0;
let failed = 0;

function ok(value: unknown, label: string) {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}

console.log("\ntl2133：decision-patterns 历史块折叠分类");

// ① 旧消息尾注入器全文形态（含 ---/用户消息： 接缝的落盘形态）。
ok(
  isHostProtocolNoticeText(
    '<decision-patterns>\n以下是本工作区沉淀的决策模式…\n</decision-patterns>\n\n---\n\n用户消息：\n帮我看看这个报错',
  ),
  "decision-patterns 全文形态命中",
);
// ② tl1772 分层索引形态。
ok(
  isHostProtocolNoticeText("<decision-patterns>\n以下是本工作区沉淀的决策模式索引…\nDP-0001 发布前→先跑包级测试\n</decision-patterns>\n\n---\n\n用户消息：\n正文"),
  "decision-patterns 分层形态命中",
);
// ③ 普通用户正文提及标签名不误伤（无块形态）。
ok(
  isHostProtocolNoticeText("帮我对比 decision-patterns 与 memory-update 这两个标签的用法") === false,
  "普通正文提及标签名不命中",
);

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
