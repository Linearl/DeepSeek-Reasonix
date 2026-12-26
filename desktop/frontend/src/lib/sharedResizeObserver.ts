// tl2510: orca 同款共享 ResizeObserver（参照 tmp/orca
// src/renderer/src/lib/dom/shared-resize-observer.ts 全文移植）——侧栏标题
// 按需 tooltip（TruncatedTreeLabel）的实测截断判定底座。树内数百行标题若各自
// new ResizeObserver 会放大观察器驻留，这里单例按元素分发起回调；最后一个
// 观察者退订即整体 disconnect，空闲期零驻留。无 ResizeObserver 环境（jsdom
// 测试/老内核）由调用方退化到 window resize 监听（orca 同款策略）。

const callbacksByElement = new Map<Element, Set<() => void>>();
let sharedObserver: ResizeObserver | null = null;

function getSharedResizeObserver(): ResizeObserver | null {
  if (typeof ResizeObserver === "undefined") {
    return null;
  }
  if (!sharedObserver) {
    sharedObserver = new ResizeObserver((entries) => {
      const invoked = new Set<() => void>();
      for (const entry of entries) {
        const callbacks = callbacksByElement.get(entry.target);
        if (!callbacks) {
          continue;
        }
        for (const callback of callbacks) {
          if (!invoked.has(callback)) {
            invoked.add(callback);
            callback();
          }
        }
      }
    });
  }
  return sharedObserver;
}

/** Shares a single ResizeObserver across mounted elements and disconnects it when idle. */
export function observeElementResize(element: Element, callback: () => void): () => void {
  const observer = getSharedResizeObserver();
  if (!observer) {
    return () => {};
  }
  let callbacks = callbacksByElement.get(element);
  if (!callbacks) {
    callbacks = new Set();
    callbacksByElement.set(element, callbacks);
    observer.observe(element);
  }
  callbacks.add(callback);
  let disposed = false;
  return () => {
    if (disposed) {
      return;
    }
    disposed = true;
    const current = callbacksByElement.get(element);
    if (!current) {
      return;
    }
    current.delete(callback);
    if (current.size === 0) {
      callbacksByElement.delete(element);
      sharedObserver?.unobserve(element);
      if (callbacksByElement.size === 0) {
        sharedObserver?.disconnect();
        sharedObserver = null;
      }
    }
  };
}
