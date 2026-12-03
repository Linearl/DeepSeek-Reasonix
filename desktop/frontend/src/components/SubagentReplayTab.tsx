// tl1953 r2: 子代理回放独立 tab 的内容面——布局组合层。
//
// 职责边界（派单书硬约束）：
//   - SubagentReplaySurface（tl1664 只读回放面）只组合不改造：既有 props
//     原样传入，本件只在其上新增了可选 refreshSignal；
//   - 输入框 = 独立组件 SubagentMailComposer（任务616/tl1927 同款：
//     persist-first 邮箱写入 + steered/resumed_background/queued/parked/
//     disabled 回执），在此组合进 tab 布局，不写进 Surface 内部；
//   - 通道复用 App.SendSubagentMessage（tl1927 运行中 steer + tl1950 已结束
//     唤醒续跑同一桥），经 onSendMessage 注入——组件不感知通道实现；
//   - 实时进度经 App 侧 lib/subagentReplayLive.ts 薄适配解析后以 liveProgress
//     注入，组件不直读 subagentLiveProgress。
//
// 运行中与已结束都渲染输入框（tl1953 口径：子代理也是对话，输入有利无害；
// 已结束 = tl1950 的唤醒续跑，回执走 resumed_background）。

import { useCallback, useState } from "react";
import { SubagentReplaySurface, type SubagentReplayTarget } from "./SubagentReplaySurface";
import { SubagentMailComposer } from "./SubagentMailComposer";
import type { HistoryMessage, SubagentSendReceiptView } from "../lib/types";
import type { SubagentProgress } from "../lib/useController";
import "./SubagentReplayTab.css";

export function SubagentReplayTab({
  target,
  liveProgress,
  onReadSubagent,
  onSendMessage,
  onClose,
}: {
  target: SubagentReplayTarget;
  /** 薄适配（lib/subagentReplayLive）解析出的实时进度；undefined = 无实时流。 */
  liveProgress?: SubagentProgress;
  onReadSubagent?: (sessionPath: string, ref: string) => Promise<HistoryMessage[]>;
  onSendMessage?: (sessionPath: string, ref: string, summary: string, text: string) => Promise<SubagentSendReceiptView>;
  onClose: () => void;
}) {
  // 发送成功 → bump refreshSignal 让 Surface 立即重拉转录（新注入的用户消息
  // 即时上屏，不等下一次轮询/单读）；disabled 回执（消息开关关）不重拉。
  const [refreshSignal, setRefreshSignal] = useState(0);
  const handleSent = useCallback((receipt: SubagentSendReceiptView) => {
    if (receipt.disposition !== "disabled") setRefreshSignal((n) => n + 1);
  }, []);
  const canSend = Boolean(onSendMessage && target.sessionPath && target.ref);
  return (
    <div className="subagent-replay-tab" data-subagent-replay-tab="true">
      <div className="subagent-replay-tab__transcript">
        <SubagentReplaySurface
          target={target}
          liveProgress={liveProgress}
          onReadSubagent={onReadSubagent}
          onClose={onClose}
          refreshSignal={refreshSignal}
        />
      </div>
      {canSend ? (
        <div className="subagent-replay-tab__composer" data-subagent-replay-composer="true">
          <SubagentMailComposer
            key={`${target.sessionPath}@${target.ref}`}
            sessionPath={target.sessionPath}
            targetRef={target.ref}
            onSendMessage={onSendMessage}
            onSent={handleSent}
          />
        </div>
      ) : null}
    </div>
  );
}
