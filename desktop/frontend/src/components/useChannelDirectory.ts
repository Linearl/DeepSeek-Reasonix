import { useCallback, useEffect, useRef, useState } from "react";
import type { CollabChannelMessageView, CollabChannelView } from "../lib/bridge";
import { collabDirectoryLabel } from "../lib/collabContactNames";
import type { ChannelChatBindings } from "./ChannelChatPanel";
import type { CollabSessionDirectoryRow } from "./CollabInboxPanel";
import { collabGroupRetryDelaysMs } from "./CollabGroupPanel";

// 两个群聊入口共用。轮询会重建消息和成员数组，只有联系人集合变化才重新启动退避。
export function useChannelDirectory(
  bindings: Pick<ChannelChatBindings, "ListAddressableSessions">,
  channelRef: string | null,
  channel: CollabChannelView | null,
  messages: CollabChannelMessageView[] | undefined,
  detailOpen: boolean,
) {
  const [directory, setDirectory] = useState<CollabSessionDirectoryRow[] | null>(null);
  const [directoryFailed, setDirectoryFailed] = useState(false);
  const [labels, setLabels] = useState(new Map<string, string>());
  const required = useRef<string[]>([]);
  const refresh = useRef<() => void>(() => {});
  const contacts = new Set([
    ...(channel?.memberDetails?.map((member) => member.contact) ?? channel?.members ?? []),
    ...(messages?.map((message) => message.sender) ?? []),
  ]);
  contacts.delete("human:local");
  const contactKey = JSON.stringify([...contacts].sort());

  useEffect(() => {
    let disposed = false;
    let loading = false;
    let refreshPending = false;
    let timer: ReturnType<typeof setTimeout> | undefined;
    let attempt = 0;
    async function load() {
      if (loading || disposed) return;
      loading = true;
      let complete = false;
      try {
        const rows = await bindings.ListAddressableSessions();
        if (disposed) return;
        setDirectoryFailed(false);
        // 空快照可能来自启动阶段，不能让已有名字闪回 ID。
        if (Array.isArray(rows) && rows.length) {
          setDirectory(rows);
          const next = new Map(rows.map((row) => [
            row.contactId, collabDirectoryLabel(row.contactId, row.title, row.purpose),
          ] as const));
          const missing = required.current.filter((id) => !next.has(id));
          // 漏行时只保留当前群的旧名，不能把旧记录补进可邀请名单。
          setLabels((previous) => {
            if (!missing.length) return next;
            const merged = new Map(next);
            for (const id of missing) {
              const old = previous.get(id);
              if (old) merged.set(id, old);
            }
            return merged;
          });
          complete = !missing.length;
        } else {
          setDirectory((previous) => previous ?? []);
        }
      } catch {
        if (disposed) return;
        setDirectoryFailed(true);
      } finally {
        loading = false;
      }
      if (disposed) return;
      // A partial snapshot already has a bounded retry. A complete snapshot
      // needs one more read only when a refresh arrived while it was in flight.
      const refreshAfterRead = refreshPending;
      refreshPending = false;
      if (complete) {
        if (refreshAfterRead) void load();
        return;
      }
      const delay = collabGroupRetryDelaysMs[attempt++];
      if (delay !== undefined) timer = setTimeout(load, delay);
    }
    refresh.current = () => {
      clearTimeout(timer);
      attempt = 0;
      if (loading) refreshPending = true;
      else void load();
    };
    const onFocus = () => {
      if (document.visibilityState !== "hidden") refresh.current();
    };
    window.addEventListener("focus", onFocus);
    document.addEventListener("visibilitychange", onFocus);
    return () => {
      disposed = true;
      clearTimeout(timer);
      window.removeEventListener("focus", onFocus);
      document.removeEventListener("visibilitychange", onFocus);
    };
  }, [bindings]);

  useEffect(() => {
    required.current = JSON.parse(contactKey);
    refresh.current();
  }, [bindings, channelRef, contactKey]);
  useEffect(() => {
    if (detailOpen) refresh.current();
  }, [detailOpen]);

  const directoryTitle = useCallback((id: string) => labels.get(id) ?? collabDirectoryLabel(id), [labels]);
  return { directory, directoryTitle, directoryFailed, ensureDirectory: () => refresh.current() };
}
