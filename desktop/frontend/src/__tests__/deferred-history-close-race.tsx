import { act } from "react";
import { getTranscriptStore } from "../lib/transcriptStore";
import type { HistorySlice } from "../lib/types";

type DeferredHistory = {
  resolve: (identity: Pick<HistorySlice, "revision" | "digest">) => void;
};

type HistoryReads = Readonly<{ latest: number; older: number }>;

type OlderHistoryState = {
  items: Array<{ kind: string; text?: string }>;
  historyOlderLoading: boolean;
  historyOlderError?: string;
};

export async function verifyStaleHistoryFingerprint({
  olderPage,
  loadOlderHistory,
  reads,
  waitFor,
  flushPromises,
  equal,
  getState,
}: {
  olderPage: DeferredHistory;
  loadOlderHistory: () => Promise<boolean> | undefined;
  reads: HistoryReads;
  waitFor: (label: string, predicate: () => boolean) => Promise<void>;
  flushPromises: () => Promise<void>;
  equal: (actual: unknown, expected: unknown, label: string) => void;
  getState: () => OlderHistoryState | undefined;
}) {
  let olderLoad: Promise<boolean> | undefined;
  await act(async () => {
    olderLoad = loadOlderHistory();
    await flushPromises();
  });
  await waitFor("tab-l older page request", () => reads.latest === 1 && reads.older === 1);
  olderPage.resolve({ revision: 1, digest: "digest-l-v1" });
  await act(async () => {
    equal(await olderLoad, false, "two stale responses cannot complete an older load");
    await flushPromises();
  });
  equal(reads.older, 2, "the same transcript gets exactly one automatic re-ask");
  equal(reads.latest, 1, "the re-ask does not reload the latest page");
  const state = getState();
  equal(state?.items.some((item) => item.kind === "user" && item.text === "stale older L") ?? false, false, "stale older page is discarded after session fingerprint changes");
  equal(state?.items.some((item) => item.kind === "user" && item.text === "stale older L (re-ask)"), false, "the stale re-ask is also discarded");
  equal(state?.items.some((item) => item.kind === "user" && item.text === "newest L"), true, "rejecting stale pages preserves the latest row");
  equal(state?.historyOlderLoading, false, "stale older page releases its loading state");
  // 任务 523: the rejection copy is user-understandable now; the explicit
  // retry state itself is unchanged (a stale fingerprint still never
  // auto-retries past the one same-transcript re-ask).
  equal(state?.historyOlderError, "会话内容已变化，请重试", "stale older page enters the explicit retry state instead of silently auto-retrying");
}

export async function verifyDeferredHistoryCloseRace({
  olderPage,
  loadOlderHistory,
  closeTab,
  reads,
  getState,
  waitFor,
  flushPromises,
  equal,
  sessionPath,
}: {
  olderPage: DeferredHistory;
  loadOlderHistory: () => Promise<boolean> | undefined;
  closeTab: () => Promise<boolean>;
  reads: HistoryReads;
  getState: () => OlderHistoryState | undefined;
  waitFor: (label: string, predicate: () => boolean) => Promise<void>;
  flushPromises: () => Promise<void>;
  equal: (actual: unknown, expected: unknown, label: string) => void;
  sessionPath: string;
}) {
  let closingOlderLoad: Promise<boolean> | undefined;
  const beforeRetry = reads.older;
  await act(async () => {
    closingOlderLoad = loadOlderHistory();
    await flushPromises();
  });
  await waitFor("tab-l closing older page request", () =>
    reads.latest === 1 && reads.older === beforeRetry + 1 && getState()?.historyOlderLoading === true
  );
  equal(getState()?.historyOlderError, undefined, "the explicit retry clears the previous error while pending");

  const transcriptStore = getTranscriptStore();
  equal(transcriptStore.isResident("tab-l", sessionPath), true, "L is resident while the explicit retry is pending");
  const originalSetPinned = transcriptStore.setPinned.bind(transcriptStore);
  let releasedTabStateCommits = 0;
  transcriptStore.setPinned = (tabId: string, pinned: boolean) => {
    if (tabId === "tab-l") releasedTabStateCommits += 1;
    originalSetPinned(tabId, pinned);
  };
  let tabClosed = false;
  await act(async () => {
    tabClosed = await closeTab();
    await flushPromises();
  });
  equal(tabClosed, true, "tab-l closes while its older page is deferred");
  equal(transcriptStore.isResident("tab-l", sessionPath), false, "closing L evicts it before the late page arrives");

  olderPage.resolve({ revision: 2, digest: "digest-l-v2" });
  await act(async () => {
    equal(await closingOlderLoad, false, "the late page cannot complete a closed tab's load");
    await flushPromises();
  });
  transcriptStore.setPinned = originalSetPinned;
  equal(reads.older, 3, "only the explicit retry starts a third older read");
  equal(reads.latest, 1, "closing L never reloads its latest page");
  equal(releasedTabStateCommits, 0, "late older-page completion cannot recreate the released tab state");
  equal(transcriptStore.isResident("tab-l", sessionPath), false, "late older-page completion cannot restore the evicted transcript");
}
