// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/tl2155-notice-image-context-classify.test.ts
// tl2155 分类器行为钉：reasonix-image-context（图片理解摘要块，
// internal/imageinput/summary_content.go 发射，模型无原生视觉时
// AppendSummary 进用户轮 provider 文本；tl2133 同族防御性补齐）折叠分类在位。
// tl2508 起锚点表收口 SSOT 生成件（injectionVisibility.generated.json），
// 与 Go 注册表（internal/agent/preview.go）集合一致性由 Go 侧
// TestFrontendHostBlockTagsMirrorRegistry（改钉生成件）钉死，本文件只钉前端行为。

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

console.log("\ntl2155：reasonix-image-context 块折叠分类");

// ① 块形态（summary_content.go:32 发射形态：version/untrusted 属性）。
ok(
  isHostProtocolNoticeText(
    '<reasonix-image-context version="1" untrusted="true">\nImage understanding summary from vision-model:\n图表显示 Revenue 42。\n</reasonix-image-context>',
  ),
  "image-context 块形态命中折叠",
);
// ② 块+用户文字混合形态（AppendSummary 尾部 append 落盘形态）。
ok(
  isHostProtocolNoticeText(
    '帮我看这张图\n\n<reasonix-image-context version="1" untrusted="true">\nsummary\n</reasonix-image-context>',
  ),
  "块+文字混合形态命中折叠",
);
// ③ 普通用户正文提及标签名不误伤（无块形态）。
ok(
  isHostProtocolNoticeText("帮我对比 reasonix-image-context 与 session-context 这两个标签的用法") === false,
  "普通正文提及标签名不命中",
);

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
