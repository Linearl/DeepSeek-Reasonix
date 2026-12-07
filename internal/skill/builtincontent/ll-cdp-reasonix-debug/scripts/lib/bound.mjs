// lib/bound.mjs — 有界等待基设：一切 await 必须有界，禁止傻等（工具卡死教训 tl2056 同源）
export const T0 = Date.now();

// stderr 同步日志：进程挂起时最后一行 = 卡点（stdout 有缓冲会骗人）
export function log(msg) {
  process.stderr.write(`[t+${Date.now() - T0}ms] ${msg}\n`);
}

// 单步限时：超时抛 bounded-timeout <label> <ms>，由调用方决定是否继续
export function withTimeout(p, ms, label) {
  return Promise.race([
    p,
    new Promise((_, rej) => setTimeout(() => rej(new Error(`bounded-timeout ${label} ${ms}ms`)), ms)),
  ]);
}

// 全局硬顶：到点强制 exit 124（参数 --timeout <秒>，默认 30s）
export function armGlobalTimeout(ms) {
  setTimeout(() => {
    log(`HARD ${ms / 1000}s global timeout — exit 124`);
    process.exit(124);
  }, ms);
}
