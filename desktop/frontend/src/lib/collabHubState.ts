// Lightweight open/view/signal state store for CollabHubPanel and its subpanels
// so App.tsx can lazy-load the 270 KiB CollabHubPanel + ChannelChatPanel +
// CollabInboxPanel + CollabGroupPanel suite on demand without pulling it into
// the initial JS bundle (tl2116).

import { useEffect, useState } from "react";
import { app } from "./bridge";
import { onCollabMailChanged as onCollabMailChangedRuntime } from "./inboxEvents";
import { reportFrontendLog } from "./frontendLog";

export type CollabHubView = "mail" | "chat" | "notifications";

const VIEW_STORE_KEY = "collabHub.view";

export function readStoredCollabHubView(): CollabHubView {
  try {
    const stored = window.localStorage.getItem(VIEW_STORE_KEY);
    return stored === "chat" || stored === "notifications" ? stored : "mail";
  } catch {
    return "mail";
  }
}

export function writeStoredCollabHubView(view: CollabHubView): void {
  try {
    window.localStorage.setItem(VIEW_STORE_KEY, view);
  } catch {
    // Private mode / storage failure only skips persisting the last view.
  }
}

// --- CollabHubPanel open state ---
let hubOpen = false;
const hubOpenListeners = new Set<(open: boolean, view: CollabHubView) => void>();

export function isCollabHubOpen(): boolean {
  return hubOpen;
}

export function setCollabHubOpen(next: boolean, view?: CollabHubView): void {
  if (view) writeStoredCollabHubView(view);
  hubOpen = next;
  const current = readStoredCollabHubView();
  for (const listener of hubOpenListeners) listener(next, current);
}

export function onCollabHubOpenChange(cb: (open: boolean, view: CollabHubView) => void): () => void {
  hubOpenListeners.add(cb);
  return () => hubOpenListeners.delete(cb);
}

// --- CollabChatView session jump signal ---
const sessionJumpListeners = new Set<(contactId: string) => void>();

export function onCollabChatOpenSession(cb: (contactId: string) => void): () => void {
  sessionJumpListeners.add(cb);
  return () => sessionJumpListeners.delete(cb);
}

export function openSessionFromCollabHub(contactId: string): void {
  for (const listener of sessionJumpListeners) listener(contactId);
}

// --- CollabGroupPanel open signal ---
let groupOpen = false;
const groupOpenListeners = new Set<(open: boolean) => void>();
let groupOpenForward: ((next: boolean) => void) | null = (next) =>
  setCollabHubOpen(next, next ? "chat" : undefined);

export function forwardCollabGroupOpen(fn: ((next: boolean) => void) | null): void {
  groupOpenForward = fn;
}

export function syncCollabGroupOpen(next: boolean): void {
  if (groupOpen === next) return;
  groupOpen = next;
  for (const listener of groupOpenListeners) listener(next);
}

export function isCollabGroupOpen(): boolean {
  return groupOpen;
}

export function setCollabGroupOpen(next: boolean): void {
  if (groupOpen === next) {
    groupOpenForward?.(next);
    return;
  }
  groupOpen = next;
  for (const listener of groupOpenListeners) listener(next);
  groupOpenForward?.(next);
}

export function onCollabGroupOpenChange(cb: (open: boolean) => void): () => void {
  groupOpenListeners.add(cb);
  return () => groupOpenListeners.delete(cb);
}

// --- CollabInboxPanel open & unread count signal ---
let inboxOpen = false;
const inboxOpenListeners = new Set<(open: boolean) => void>();
let inboxOpenForward: ((next: boolean) => void) | null = (next) =>
  setCollabHubOpen(next, next ? "mail" : undefined);

export function forwardCollabInboxOpen(fn: ((next: boolean) => void) | null): void {
  inboxOpenForward = fn;
}

export function syncCollabInboxOpen(next: boolean): void {
  if (inboxOpen === next) return;
  inboxOpen = next;
  for (const listener of inboxOpenListeners) listener(next);
}

export function isCollabInboxOpen(): boolean {
  return inboxOpen;
}

export function setCollabInboxOpen(next: boolean): void {
  if (inboxOpen === next) {
    inboxOpenForward?.(next);
    return;
  }
  inboxOpen = next;
  for (const listener of inboxOpenListeners) listener(next);
  inboxOpenForward?.(next);
}

export function onCollabInboxOpenChange(cb: (open: boolean) => void): () => void {
  inboxOpenListeners.add(cb);
  return () => inboxOpenListeners.delete(cb);
}

const mailChangedListeners = new Set<() => void>();

export function notifyCollabMailChanged(): void {
  for (const listener of mailChangedListeners) listener();
}

export function onCollabMailChanged(cb: () => void): () => void {
  mailChangedListeners.add(cb);
  return () => mailChangedListeners.delete(cb);
}

export function useCollabInboxUnreadCount(bindings?: { CountUnreadCollabMail: () => Promise<number> }): number {
  const b = bindings ?? app;
  const [count, setCount] = useState(0);
  useEffect(() => {
    let alive = true;
    const refresh = () => {
      b.CountUnreadCollabMail()
        .then((n) => { if (alive) setCount(n); })
        .catch((err) => {
          reportFrontendLog("collab-inbox", "unread count failed", String(err), "warn");
        });
    };
    refresh();
    const offOpen = onCollabInboxOpenChange(refresh);
    const offChanged = onCollabMailChanged(refresh);
    const offArrived = onCollabMailChangedRuntime(refresh);
    return () => { alive = false; offOpen(); offChanged(); offArrived(); };
  }, [b]);
  return count;
}
