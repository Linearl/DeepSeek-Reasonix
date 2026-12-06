import { useRef, type ReactNode } from "react";
import { RemoteNavigationContext, type RemoteNavigationCommand } from "../../lib/remoteNavigationCommands";
import { app } from "../../lib/bridge";
import { useNavigationIntentFence } from "../../lib/useNavigationIntentFence";

/** Component fixtures supply the context command directly: the production
 *  owner (useDesktopNavigation) retired with the unmounted tree (tl2043). The
 *  stub preserves the asserted contract — navigation intent registered before
 *  the bridge call, intent token resolved against the fence, same arguments,
 *  completed-outcome shape. */
export function RemoteNavigationHarness({ children }: { children: ReactNode }) {
  const sequence = useRef(0);
  const fence = useNavigationIntentFence();
  const openRemoteProject: RemoteNavigationCommand = async (remote, options) => {
    const seq = ++sequence.current;
    fence.registerNavigationIntent(seq);
    try {
      // Fence-before-open: resolve the registered intent token before the
      // bridge call (the ordering the owner guaranteed and tests assert).
      await fence.registeredNavigationIntent(seq);
      const value = await app.OpenRemoteProjectTab(remote.hostId, remote.workspace, options);
      return { status: "completed", value };
    } catch (error) {
      return { status: "failed", error };
    }
  };
  return <RemoteNavigationContext.Provider value={openRemoteProject}>{children}</RemoteNavigationContext.Provider>;
}
