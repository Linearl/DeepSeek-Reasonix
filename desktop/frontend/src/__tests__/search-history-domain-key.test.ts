// Run: node scripts/tsx-test.mjs src/__tests__/search-history-domain-key.test.ts
//
// tl2142 破坏即红——检索历史分域 key：
//   ① 任务面板域（search:history:tasklist）写入不进共用域（search:history），
//     反向同理——旧实现（无 storageKey 参数、写死单键）上①的断言必红；
//   ② 缺省键向后兼容：不带 key 的调用族行为与 tl1282 完全一致（项目栏/设置
//     存量形态迁移回归零变化）；
//   ③ 单删/清空/LRU 上限/脏数据回退都按域隔离生效。

import {
  SEARCH_HISTORY_LIMIT,
  SEARCH_HISTORY_STORAGE_KEY,
  SEARCH_HISTORY_TASKLIST_STORAGE_KEY,
  clearSearchHistory,
  readSearchHistory,
  recordSearchTerm,
  removeSearchTerm,
  writeSearchHistory,
} from "../lib/searchHistory";

let passed = 0;
let failed = 0;
function ok(value: boolean, label: string) {
  process.stdout.write(`  ${value ? "PASS" : "FAIL"}  ${label}\n`);
  if (value) passed += 1;
  else {
    failed += 1;
    process.exitCode = 1;
  }
}
function eq(actual: unknown, expected: unknown, label: string) {
  const same = actual === expected || JSON.stringify(actual) === JSON.stringify(expected);
  if (same) ok(true, label);
  else ok(false, `${label}: expected ${JSON.stringify(expected)}, got ${JSON.stringify(actual)}`);
}

type StorageStub = { getItem: (k: string) => string | null; setItem: (k: string, v: string) => void; removeItem?: (k: string) => void };
type GlobalWithStub = Omit<typeof globalThis, "localStorage"> & { localStorage?: StorageStub | undefined };
function withStorage<T>(store: Record<string, string>, fn: () => T): T {
  const stub: StorageStub = {
    getItem: (k) => (k in store ? store[k] : null),
    setItem: (k, v) => { store[k] = v; },
  };
  (globalThis as GlobalWithStub).localStorage = stub;
  try { return fn(); } finally { delete (globalThis as GlobalWithStub).localStorage; }
}

console.log("\ntl2142 domain keys: names and separation");

eq(SEARCH_HISTORY_STORAGE_KEY, "search:history", "the shared/default key stays search:history (legacy)");
eq(SEARCH_HISTORY_TASKLIST_STORAGE_KEY, "search:history:tasklist", "the tasklist domain key is search:history:tasklist");
ok(SEARCH_HISTORY_STORAGE_KEY !== (SEARCH_HISTORY_TASKLIST_STORAGE_KEY as string), "the two domain keys differ (no accidental convergence; as string keeps the runtime guard alive across future refactors — TS2367 literal narrowing flags the current-form comparison)");

console.log("\ntl2142 ① tasklist-domain writes never leak into the shared domain (breaks-red on the old single-key impl)");

withStorage({}, () => {
  recordSearchTerm("2115", SEARCH_HISTORY_TASKLIST_STORAGE_KEY);
  recordSearchTerm("tl2142 搜索", SEARCH_HISTORY_TASKLIST_STORAGE_KEY);
  eq(readSearchHistory(SEARCH_HISTORY_TASKLIST_STORAGE_KEY), ["tl2142 搜索", "2115"],
    "tasklist domain holds its own recorded terms (dedupe-to-top order)");
  eq(readSearchHistory(SEARCH_HISTORY_STORAGE_KEY), [],
    "BREAKS-RED: tasklist-domain writes leave the shared domain empty");
});
withStorage({}, () => {
  recordSearchTerm("项目甲"); // 缺省键 = 项目栏/设置共用域
  recordSearchTerm("mcp");
  eq(readSearchHistory(), ["mcp", "项目甲"], "shared-domain writes land in the default key");
  eq(readSearchHistory(SEARCH_HISTORY_TASKLIST_STORAGE_KEY), [],
    "shared-domain writes leave the tasklist domain empty");
});

console.log("\ntl2142 ② no-key call family behaves exactly as tl1282 (migration regression = zero change)");

withStorage({ [SEARCH_HISTORY_STORAGE_KEY]: JSON.stringify(["memory", "mcp"]) }, () => {
  eq(readSearchHistory(), ["memory", "mcp"], "read() without a key still reads search:history");
  recordSearchTerm("sandbox");
  eq(readSearchHistory(), ["sandbox", "memory", "mcp"], "record() without a key still promotes into search:history");
});
withStorage({}, () => {
  writeSearchHistory(["keep"]);
  eq(readSearchHistory(), ["keep"], "write() without a key still writes search:history");
  eq(removeSearchTerm("keep"), [], "remove() without a key still edits search:history");
  eq(clearSearchHistory(), [], "clear() without a key still clears search:history");
});

console.log("\ntl2142 ③ remove/clear/LRU cap/corrupt fallback are scoped per domain");

withStorage({}, () => {
  const eleven = ["t1", "t2", "t3", "t4", "t5", "t6", "t7", "t8", "t9", "t10"];
  for (const term of eleven) recordSearchTerm(term, SEARCH_HISTORY_TASKLIST_STORAGE_KEY);
  recordSearchTerm("t11", SEARCH_HISTORY_TASKLIST_STORAGE_KEY);
  eq(readSearchHistory(SEARCH_HISTORY_TASKLIST_STORAGE_KEY).length, SEARCH_HISTORY_LIMIT,
    "tasklist domain caps at the same LRU limit of 10");
  eq(readSearchHistory(SEARCH_HISTORY_TASKLIST_STORAGE_KEY)[0], "t11",
    "tasklist domain evicts the oldest tail (t10 gone, t11 leads)");
  eq(readSearchHistory(SEARCH_HISTORY_STORAGE_KEY), [], "shared domain still empty while tasklist domain filled");
  eq(removeSearchTerm("t5", SEARCH_HISTORY_TASKLIST_STORAGE_KEY).includes("t5"), false,
    "single delete in tasklist domain removes that term");
  eq(readSearchHistory(SEARCH_HISTORY_STORAGE_KEY), [], "tasklist remove does not touch the shared domain");
  clearSearchHistory(SEARCH_HISTORY_TASKLIST_STORAGE_KEY);
  eq(readSearchHistory(SEARCH_HISTORY_TASKLIST_STORAGE_KEY), [], "clear in tasklist domain empties only that domain");
});
withStorage(
  {
    [SEARCH_HISTORY_STORAGE_KEY]: JSON.stringify(["项目甲"]),
    [SEARCH_HISTORY_TASKLIST_STORAGE_KEY]: "not-json",
  },
  () => {
    eq(readSearchHistory(SEARCH_HISTORY_TASKLIST_STORAGE_KEY), [],
      "corrupt payload in the tasklist domain degrades to empty (no throw)");
    eq(readSearchHistory(SEARCH_HISTORY_STORAGE_KEY), ["项目甲"],
      "corrupt tasklist payload does not affect the shared domain");
  },
);
withStorage(
  {
    [SEARCH_HISTORY_STORAGE_KEY]: "not-json",
    [SEARCH_HISTORY_TASKLIST_STORAGE_KEY]: JSON.stringify(["1860"]),
  },
  () => {
    eq(readSearchHistory(SEARCH_HISTORY_TASKLIST_STORAGE_KEY), ["1860"],
      "corrupt shared payload does not affect the tasklist domain");
  },
);

process.stdout.write(`\ntl2142 search-history-domain-key: ${passed} passed, ${failed} failed\n`);
if (failed > 0) process.exitCode = 1;
