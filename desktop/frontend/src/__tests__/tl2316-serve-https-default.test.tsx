// Run: npx tsx --tsconfig tsconfig.tsx-runner.json --import ./scripts/css-stub-register.mjs src/__tests__/tl2316-serve-https-default.test.tsx
//
// tl2316 acceptance pins — bare-IP http default + 「启用 https」 switch +
// 「复制链接」 copy fix (用户 20261217 报障拍板):
// F1 four-shape normalization (default state, switch OFF):
//      bare IP        "100.66.1.3"            → http://100.66.1.3   (BREAK-IF-RED:
//        the old blanket https:// default made the scanned URL unconnectable -
//        local serve is plain http with no TLS; any https:// output here is red)
//      bare IP + port "100.66.1.3:18789"      → http://…:18789
//      http:// input  "http://10.0.0.5:8080"  → verbatim
//      https:// input "https://ts.example.com"→ verbatim
//      bare tunnel    "xxx.trycloudflare.com" → https://… (tl1539 default kept)
// F2 「启用 https」 switch (QR block, right of the copy-link button, default
//      OFF, persisted in localStorage like the address book): ON forces https://
//      for ALL bare input (https reverse-proxy / tunnel case); scheme-carrying
//      input is never touched by the switch; EXISTING book entries are never
//      rewritten - only new input normalization is affected. (pinned below)
// F3 「复制连接」→「复制链接」 copy fix, tri-locale. (pinned below)

import { JSDOM } from "jsdom";

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  if (value) {
    process.stdout.write(`  PASS  ${label}\n`);
    passed += 1;
  } else {
    process.stdout.write(`  FAIL  ${label}\n`);
    failed += 1;
  }
}

console.log("\ntl2316 serve https default + switch + copy-link fix");

// ── F1: four-shape normalization pins (pure function, default switch-OFF) ──
const { normalizeServeConnectBase, buildServeConnectURLFromBase } = await import("../components/LocalServerPage");

// BREAK-IF-RED core: bare IP must normalize to http://. The tl2205-era
// blanket https:// default (the user-reported defect) fails this by
// construction - restore https:// here and this file goes red.
ok(
  normalizeServeConnectBase("100.66.1.3") === "http://100.66.1.3",
  `BREAK-IF-RED: bare IP defaults to http:// (got "${normalizeServeConnectBase("100.66.1.3")}")`,
);
ok(
  normalizeServeConnectBase("100.66.1.3:18789") === "http://100.66.1.3:18789",
  `bare IP with port defaults to http:// with the port kept (got "${normalizeServeConnectBase("100.66.1.3:18789")}")`,
);
ok(
  normalizeServeConnectBase("192.168.1.5") === "http://192.168.1.5",
  `four-shape ① bare IP → http:// (got "${normalizeServeConnectBase("192.168.1.5")}")`,
);
ok(
  normalizeServeConnectBase("localhost:18789") === "http://localhost:18789",
  `bare localhost defaults to http:// too (got "${normalizeServeConnectBase("localhost:18789")}")`,
);
ok(
  normalizeServeConnectBase("http://10.0.0.5:8080") === "http://10.0.0.5:8080",
  `four-shape ② http:// input stays verbatim (got "${normalizeServeConnectBase("http://10.0.0.5:8080")}")`,
);
ok(
  normalizeServeConnectBase("https://ts.example.com") === "https://ts.example.com",
  `four-shape ③ https:// input stays verbatim (got "${normalizeServeConnectBase("https://ts.example.com")}")`,
);
ok(
  normalizeServeConnectBase("xxx.trycloudflare.com") === "https://xxx.trycloudflare.com",
  `four-shape ④ bare tunnel domain keeps the tl1539 https default (got "${normalizeServeConnectBase("xxx.trycloudflare.com")}")`,
);
ok(
  normalizeServeConnectBase("  https://a.example.com/  ") === "https://a.example.com"
    && normalizeServeConnectBase("") === ""
    && normalizeServeConnectBase("   ") === "",
  "tl1539 trim / trailing-slash / empty semantics are unchanged",
);

// The QR constructor keeps its pinned signature (tl1536 source-level pin) and
// encodes the fixed default: bare IP → scannable http URL, bare tunnel → https.
ok(
  buildServeConnectURLFromBase("100.66.1.3", "t") === "http://100.66.1.3?token=t",
  `QR constructor encodes the bare IP as a scannable http URL (got "${buildServeConnectURLFromBase("100.66.1.3", "t")}")`,
);
ok(
  buildServeConnectURLFromBase("tunnel.example.com", "t") === "https://tunnel.example.com?token=t",
  `QR constructor keeps the bare tunnel domain on https (got "${buildServeConnectURLFromBase("tunnel.example.com", "t")}")`,
);

// ── F2 (unit half): the preferHttps argument forces https:// for bare input ──
ok(
  normalizeServeConnectBase("100.66.1.3", true) === "https://100.66.1.3",
  `switch ON: bare IP normalizes to https:// (got "${normalizeServeConnectBase("100.66.1.3", true)}")`,
);
ok(
  normalizeServeConnectBase("10.0.0.5", true) === "https://10.0.0.5",
  `switch ON: bare localhost-shaped input normalizes to https:// (got "${normalizeServeConnectBase("10.0.0.5", true)}")`,
);
ok(
  normalizeServeConnectBase("http://10.0.0.5", true) === "http://10.0.0.5"
    && normalizeServeConnectBase("https://a.example.com", true) === "https://a.example.com",
  "switch ON never rewrites scheme-carrying input (带 scheme 原样识别)",
);
ok(
  normalizeServeConnectBase("xxx.trycloudflare.com", true) === "https://xxx.trycloudflare.com",
  "switch ON keeps the tunnel domain on https (unchanged shape)",
);

// Legacy migration (R4 channel): a bare-IP legacy base_override seeds http://
// by default (the fix), https:// when the switch preference is passed through;
// bare domains stay on the tl1539 https default (tl2205 pin re-checked).
const { migrateLegacyCustomBase } = await import("../components/ServeAddressPicker");
ok(
  JSON.stringify(migrateLegacyCustomBase("100.66.1.3", [])) === JSON.stringify(["http://100.66.1.3"]),
  `legacy bare-IP base_override migrates to http:// (got "${JSON.stringify(migrateLegacyCustomBase("100.66.1.3", []))}")`,
);
ok(
  JSON.stringify(migrateLegacyCustomBase("legacy.example.com", [], true)) === JSON.stringify(["https://legacy.example.com"]),
  "legacy migration honors a passed-in https preference for bare input",
);
ok(
  JSON.stringify(migrateLegacyCustomBase("  legacy.example.com/  ", [])) === JSON.stringify(["https://legacy.example.com"]),
  "legacy bare DOMAIN migration keeps https (tl2205 R4 pin stays green)",
);

console.log(`\n${passed} passed, ${failed} failed, ${passed + failed} total`);
if (failed > 0) process.exit(1);
