// Run: tsx --tsconfig tsconfig.tsx-runner.json src/__tests__/generated-audio-card.test.ts
// tl2528: generate_speech tool card — the result-text marker line parser and
// the ToolCard wiring (name gate + inline render block), the audio twin of
// generated-image-card.test.ts.

import { readFileSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath } from "node:url";
import { resolveGeneratedAudioPaths } from "../lib/viewedImage";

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

console.log("\ngenerate_speech tool card");

eq(
  resolveGeneratedAudioPaths("Generated audio via openai-speech (gpt-4o-mini-tts, voice alloy, wav):\ngenerated-audio: .reasonix/attachments/generated-20261227-000000-000001.wav\nThe file lives in the workspace attachments; mention the path with @ to attach it again."),
  [".reasonix/attachments/generated-20261227-000000-000001.wav"],
  "parses the generated-audio line",
);
eq(resolveGeneratedAudioPaths(undefined), [], "undefined output yields no paths");
eq(resolveGeneratedAudioPaths(""), [], "empty output yields no paths");
eq(
  resolveGeneratedAudioPaths("error path\ngenerated-audio: <save failed: disk full>"),
  [],
  "save-failure markers stay text-only",
);
eq(
  resolveGeneratedAudioPaths("generated-audio: .reasonix/attachments/generated-a.wav\ngenerated-audio: .reasonix/attachments/generated-a.wav"),
  [".reasonix/attachments/generated-a.wav"],
  "duplicate lines collapse to one player",
);
eq(
  resolveGeneratedAudioPaths("generated-audio: .reasonix/attachments/generated-1.wav\ngenerated-audio: .reasonix/attachments/generated-2.mp3\ngenerated-audio: .reasonix/attachments/generated-3.flac\ngenerated-audio: .reasonix/attachments/generated-4.ogg\ngenerated-audio: .reasonix/attachments/generated-5.wav"),
  [
    ".reasonix/attachments/generated-1.wav",
    ".reasonix/attachments/generated-2.mp3",
    ".reasonix/attachments/generated-3.flac",
    ".reasonix/attachments/generated-4.ogg",
  ],
  "the parser caps at four paths (the tool emits one per call; margin for history payloads)",
);

const testDir = dirname(fileURLToPath(import.meta.url));
const toolCardSource = readFileSync(resolve(testDir, "../components/ToolCard.tsx"), "utf8");
eq(toolCardSource.includes('item.name === "generate_speech" ? resolveGeneratedAudioPaths(effectiveOutput) : []'), true, "ToolCard parses generated-audio paths only for generate_speech");
eq(toolCardSource.includes('{t("tool.generatedAudio")}'), true, "the render block titles with the generated-audio key");
eq(toolCardSource.includes("<ViewedAudio key={path} path={path} tabId={tabId} />"), true, "the render block rides the ViewedAudio player channel");
// Break-on-red: removing the ToolCard render block turns the three wiring
// assertions above red; removing the parser turns every case above red.

const viewedAudioSource = readFileSync(resolve(testDir, "../components/ViewedAudio.tsx"), "utf8");
eq(viewedAudioSource.includes('preview.kind === "audio"'), true, "ViewedAudio only plays the audio media kind");
eq(viewedAudioSource.includes("download=1"), true, "ViewedAudio carries the download entry via the media route attachment semantics");

const mediaPreviewSource = readFileSync(resolve(testDir, "../components/WorkspaceMediaPreview.tsx"), "utf8");
eq(mediaPreviewSource.includes('preview.kind === "audio"'), true, "the workspace media panel renders the audio kind too (same route, no second system)");

const localesDir = resolve(testDir, "../locales");
for (const locale of ["en", "zh", "zh-TW"]) {
  const source = readFileSync(resolve(localesDir, `${locale}.ts`), "utf8");
  for (const key of ['"settings.tts"', '"settings.ttsHint"', '"settings.tts.on"', '"settings.tts.off"', '"tool.generatedAudio"', '"tool.downloadAudio"']) {
    eq(source.includes(key), true, `${locale} carries ${key}`);
  }
}

// Lab wiring: the toggle and the tier registration (mirror of the imageGen face).
const labSectionSource = readFileSync(resolve(testDir, "../components/ExperimentalLabSection.tsx"), "utf8");
eq(labSectionSource.includes('testId="lab-toggle-tts"'), true, "the lab panel carries the tts toggle");
eq(labSectionSource.includes("app.SetExperimentalTTS(on)"), true, "the tts toggle calls the SetExperimentalTTS binding");
const layoutSource = readFileSync(resolve(testDir, "../lab/labLayoutDefault.ts"), "utf8");
eq(layoutSource.includes('{ id: "tts", labelKey: "settings.tts", tier: "optional" }'), true, "the lab layout registers the tts member row");
const tiersSource = readFileSync(resolve(testDir, "../lib/experimentTiers.ts"), "utf8");
eq(tiersSource.includes('"tts"'), true, "the experiment tier union registers tts");

process.stdout.write(`\n${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exit(1);
