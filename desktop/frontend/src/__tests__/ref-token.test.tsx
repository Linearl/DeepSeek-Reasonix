// Run: tsx src/__tests__/ref-token.test.tsx
//
// Tests for the @-token escape grammar (lib/refToken) and the composer/file
// menu helpers that produce and consume it. Mirrors internal/control/refs.go:
// backslash-escaped space/tab stays in the token; other backslashes are
// literal so Windows separators keep their meaning.

import { escapeRefPath, unescapeRefPath, activeRefTokenRe } from "../lib/refToken";
import { activeFileReferenceToken, pickInlineFileReference } from "../components/FileReferenceMenu";
import { composerPickFileEntry } from "../components/Composer";
import type { DirEntry } from "../lib/types";

let passed = 0;
let failed = 0;

function eq(a: unknown, b: unknown, label: string) {
  if (JSON.stringify(a) === JSON.stringify(b)) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}: expected ${JSON.stringify(b)}, got ${JSON.stringify(a)}\n`);
    failed += 1;
  }
}

console.log("\nref token grammar");

eq(escapeRefPath("my file.txt"), "my\\ file.txt", "escapeRefPath escapes spaces");
eq(escapeRefPath("plain.txt"), "plain.txt", "escapeRefPath leaves space-free paths alone");
eq(unescapeRefPath("my\\ file.txt"), "my file.txt", "unescapeRefPath reverses escaping");
eq(unescapeRefPath("C:\\dir\\file.png"), "C:\\dir\\file.png", "unescapeRefPath keeps Windows separators literal");
eq(unescapeRefPath(escapeRefPath("a b\tc.md")), "a b\tc.md", "escape/unescape round-trips");

eq(activeRefTokenRe.exec("see @docs/my\\ file.md")?.[1], "docs/my\\ file.md", "active token keeps escaped spaces");
eq(activeRefTokenRe.exec("see @docs/x plain")?.[1], undefined, "unescaped space still ends the token");

console.log("\nfile reference menu");

// tl2409（R6c）：token 附带起止位置（识别与替换共用同一段范围）。
eq(
  activeFileReferenceToken("look at @docs/my\\ dir/fra"),
  { raw: "docs/my\\ dir/fra", start: 8, end: 25, dir: "docs/my\\ dir/", frag: "fra" },
  "token splits dir/frag with escapes intact and carries its range",
);
eq(activeFileReferenceToken("@my\\ f")?.frag, "my f", "frag is unescaped for entry matching");

const spacedFile: DirEntry = { name: "my file.md", isDir: false };
// tl2409（R6c）：pickInlineFileReference 改按 token 起止切片——传范围对象，
// 只动 [start,end)，前后文本逐字保留。
eq(
  pickInlineFileReference("see @docs/", { start: 4, end: 10, raw: "docs/" }, "docs/", spacedFile),
  "see @docs/my\\ file.md ",
  "inline pick escapes whitespace in the inserted ref",
);
eq(
  pickInlineFileReference("see @docs/my\\ dir/", { start: 4, end: 18, raw: "docs/my\\ dir/" }, "docs/my\\ dir/", spacedFile),
  "see @docs/my\\ dir/my\\ file.md ",
  "inline pick through an escaped dir stays escaped once",
);
// tl2409（B10 对偶）：句中 token 替换不得吃掉前后字符。
eq(
  pickInlineFileReference("a @docs/ b", { start: 2, end: 8, raw: "docs/" }, "docs/", spacedFile),
  "a @docs/my\\ file.md  b",
  "mid-text pick keeps both neighbours byte-for-byte",
);

console.log("\ntl2214 R2 windows backslash separators");

// 破坏即红（tl2214 R2 板面 0820 定谳）：`@D:\` 反斜杠形态必须解析为目录
// 浏览形态（dir=盘根、frag 空），否则 ListDirForTab 收到空串列 workspace 根、
// frag 过滤滤空一切 → 下拉零条目「未弹任何列表」。dir 非空是前端走
// ListDirForTab（后端 R1 externalDirListPath 分支）的唯一信号。
eq(activeFileReferenceToken("@D:\\")?.dir, "D:\\", "drive-root backslash token is a dir form");
eq(activeFileReferenceToken("@D:\\")?.frag, "", "drive-root backslash token has empty frag");
eq(activeFileReferenceToken("@D:\\1.workspace\\")?.dir, "D:\\1.workspace\\", "backslash subdir token keeps dir");
eq(activeFileReferenceToken("@D:\\1.workspace\\")?.frag, "", "backslash subdir token has empty frag");
eq(activeFileReferenceToken("@D:\\1.work")?.dir, "D:\\", "partial backslash token keeps backslash dir");
eq(activeFileReferenceToken("@D:\\1.work")?.frag, "1.work", "partial backslash token keeps search frag");
eq(activeFileReferenceToken("@D:/")?.dir, "D:/", "slash drive root unchanged");
// 对偶防误伤（用户 08:14 判 @foo OK 维持现状）：裸名与转义空格零改动。
eq(activeFileReferenceToken("@foo")?.dir, "", "bare @foo keeps dir empty");
eq(activeFileReferenceToken("@foo")?.frag, "foo", "bare @foo keeps search frag");
eq(activeFileReferenceToken("@D:")?.dir, "", "bare drive letter stays search form");
eq(activeFileReferenceToken("@my\\ f")?.dir, "", "escaped-space token keeps dir empty");
eq(activeFileReferenceToken("@my\\ f")?.frag, "my f", "escaped-space token keeps search frag");
eq(activeFileReferenceToken("@docs/my\\ dir/fra")?.dir, "docs/my\\ dir/", "slash separators unchanged");

console.log("\ncomposer pick");

const inline = composerPickFileEntry("note @sr", { start: 5, end: 8, raw: "sr" }, "", { name: "my report.pdf", isDir: false });
eq(inline.text, "note @my\\ report.pdf ", "composer inline fallback escapes whitespace");
eq(inline.workspaceRef, undefined, "no structured ref for a name-only entry");
// tl2409（R6c）：inline 选中后光标停在插入串尾（句中场景不再是全文末尾）。
eq(inline.caret, "note @my\\ report.pdf ".length, "inline pick caret lands after the inserted ref");

const structured = composerPickFileEntry("note @sr", { start: 5, end: 8, raw: "sr" }, "", {
  name: "my report.pdf",
  path: "docs/my report.pdf",
  isDir: false,
});
eq(structured.workspaceRef?.path, "docs/my report.pdf", "structured ref keeps the real unescaped path");
eq(structured.text, "note ", "structured pick removes the typed token");
eq(structured.caret, 5, "structured pick caret returns to the token start");

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
