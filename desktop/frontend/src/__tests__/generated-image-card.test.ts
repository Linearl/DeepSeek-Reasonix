// Run: tsx src/__tests__/generated-image-card.test.ts
// tl2473: generate_image tool card — the result-text marker line parser and
// the ToolCard wiring (name gate + inline render block).

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { resolveGeneratedImagePaths, resolveToolImages } from "../lib/viewedImage";

let passed = 0;
let failed = 0;

function eq(actual: unknown, expected: unknown, label: string) {
  if (JSON.stringify(actual) === JSON.stringify(expected)) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}\n`);
    failed += 1;
  }
}

console.log("\ngenerate_image tool card");

eq(
  resolveGeneratedImagePaths("Generated 2 image(s) via minimax-image (MiniMax-H3-Image, 1024x1024):\ngenerated-image: .reasonix/attachments/generated-a.png\ngenerated-image: .reasonix/attachments/generated-b.png\nThe files live in the workspace attachments; mention a path with @ to attach it again."),
  [".reasonix/attachments/generated-a.png", ".reasonix/attachments/generated-b.png"],
  "parses one path per generated-image line",
);
eq(resolveGeneratedImagePaths(undefined), [], "undefined output yields no paths");
eq(resolveGeneratedImagePaths(""), [], "empty output yields no paths");
eq(
  resolveGeneratedImagePaths("error path\ngenerated-image: <save failed: disk full>"),
  [],
  "save-failure markers stay text-only",
);
eq(
  resolveGeneratedImagePaths("generated-image: .reasonix/attachments/generated-a.png\ngenerated-image: .reasonix/attachments/generated-a.png"),
  [".reasonix/attachments/generated-a.png"],
  "duplicate lines collapse to one preview",
);
eq(
  resolveGeneratedImagePaths("generated-image: .reasonix/attachments/generated-1.png\ngenerated-image: .reasonix/attachments/generated-2.png\ngenerated-image: .reasonix/attachments/generated-3.png\ngenerated-image: .reasonix/attachments/generated-4.png\ngenerated-image: .reasonix/attachments/generated-5.png"),
  [
    ".reasonix/attachments/generated-1.png",
    ".reasonix/attachments/generated-2.png",
    ".reasonix/attachments/generated-3.png",
    ".reasonix/attachments/generated-4.png",
    ".reasonix/attachments/generated-5.png",
  ],
  "five distinct paths all parse (tool cap is 4; the parser allows a small margin)",
);

const testDir = dirname(fileURLToPath(import.meta.url));
const toolCardSource = readFileSync(resolve(testDir, "../components/ToolCard.tsx"), "utf8");
const gallerySource = readFileSync(resolve(testDir, "../components/ToolImageGallery.tsx"), "utf8");
const result = { kind: "tool", id: "gen", name: "generate_image", status: "done", readOnly: false,
  args: "{}", output: "generated-image: saved.png" } as const;
eq(resolveToolImages(result), { kind: "generated", paths: ["saved.png"] }, "successful generate_image supplies the large gallery");
eq(resolveToolImages({ ...result, name: "bash" }), undefined, "output markers alone cannot create a gallery");
eq(toolCardSource.includes("<ToolImageGallery {...images} tabId={tabId} />"), true, "ToolCard forwards the current tab to the gallery");
eq(gallerySource.includes('t(generated ? "tool.generatedImages" : "tool.viewedImages", { n: paths.length })'), true, "gallery uses the generated count key");
eq(gallerySource.includes("<ViewedImageLazy paths={paths} tabId={tabId} />"), true, "the gallery rides the shared lazy channel");
const styles = readFileSync(resolve(testDir, "../styles.css"), "utf8");
eq(/\.tool__generated-images \.tool__viewed-image img\s*\{[^}]*height: auto;[^}]*max-height: min\(60vh, 560px\)/.test(styles), true, "generated images keep their aspect ratio within the viewport");
eq(/\.tool__viewed-image-grid\s*\{[^}]*display: flex;[^}]*overflow-x: auto;/.test(styles), true, "viewed thumbnails stay in a horizontally scrollable strip");

const localesDir = resolve(testDir, "../locales");
for (const locale of ["en", "zh", "zh-TW"]) {
  const source = readFileSync(resolve(localesDir, `${locale}.ts`), "utf8");
  eq(source.includes('"tool.generatedImages"'), true, `${locale} carries the tool.generatedImages key`);
}

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
