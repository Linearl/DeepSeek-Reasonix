import { createContext, lazy, Suspense, useCallback, useContext, useLayoutEffect, useState, type ReactNode } from "react";
import type { TaskCardReceipt } from "../lib/heartbeatReceipt";
import { SurfaceBoundary } from "./ManagementSurface";

const Card = lazy(() => import("../custom/features/heartbeat/HeartbeatReceiptCard"));
const Dialog = lazy(() => import("../custom/features/heartbeat/HeartbeatTaskDialog"));
const OpenTask = createContext<((receipt: TaskCardReceipt) => void) | undefined>(undefined);

// The editor belongs to the conversation, outside the virtualized row. A
// different surface or card unmounts its request owner before new data paints.
export function HeartbeatReceiptScope({ session, children }: { session?: string; children: ReactNode }) {
  const [selected, select] = useState<{ session: string; receipt: TaskCardReceipt }>();
  const open = useCallback((receipt: TaskCardReceipt) => {
    if (session) select({ session, receipt });
  }, [session]);
  useLayoutEffect(() => { select(undefined); }, [session]);
  return <OpenTask.Provider value={session ? open : undefined}>
    {children}
    {selected && selected.session === session && (
      <SurfaceBoundary key={JSON.stringify([selected.receipt.callId, selected.receipt.taskId, selected.receipt.createdAt])} fallback={null}>
        <Suspense fallback={null}>
          <Dialog receipt={selected.receipt} onClose={() => select(undefined)} />
        </Suspense>
      </SurfaceBoundary>
    )}
  </OpenTask.Provider>;
}

export function HeartbeatReceiptRow({ receipt }: { receipt: TaskCardReceipt }) {
  const open = useContext(OpenTask);
  return <SurfaceBoundary fallback={null}>
    <Suspense fallback={null}><Card receipt={receipt} onOpen={open} /></Suspense>
  </SurfaceBoundary>;
}
