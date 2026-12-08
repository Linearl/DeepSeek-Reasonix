import type { DictKey } from "./i18n";
import type { ToastOptions } from "./toast";

export interface ExportLogsDeps {
  exportLogs: () => Promise<string>;
  revealPath: (path: string) => Promise<void>;
  showToast: (text: string, level?: "info" | "warn" | "error", options?: ToastOptions) => void;
  t: (key: DictKey, vars?: Record<string, string | number>) => string;
  formatError: (actionKey: DictKey, err: unknown) => string;
}

export interface ExportLogsRunState {
  inFlight: boolean;
}

export interface ExportLogsRunner {
  run: () => Promise<string | null>;
  isRunning: () => boolean;
}

const EXPORT_DONE_TOAST_DURATION_MS = 6000;

/**
 * Triggers background log packaging without navigating away from the current
 * view. Emits a non-blocking "in progress" toast immediately, calls Go
 * ExportLogs() asynchronously, and only invokes RevealPath(zipPath) inside the
 * success branch once packaging has completed.
 */
export async function runExportLogs(
  state: ExportLogsRunState,
  deps: ExportLogsDeps,
): Promise<string | null> {
  if (state.inFlight) {
    deps.showToast(deps.t("exportLogs.inProgress"), "info");
    return null;
  }
  state.inFlight = true;
  deps.showToast(deps.t("exportLogs.inProgress"), "info");
  try {
    const zipPath = (await deps.exportLogs()).trim();
    if (!zipPath) {
      throw new Error("export returned empty path");
    }
    deps.showToast(deps.t("exportLogs.done", { path: zipPath }), "info", {
      durationMs: EXPORT_DONE_TOAST_DURATION_MS,
    });
    try {
      await deps.revealPath(zipPath);
    } catch (revealErr) {
      deps.showToast(deps.formatError("palette.cmd.exportLogs", revealErr), "error");
    }
    return zipPath;
  } catch (err) {
    deps.showToast(deps.formatError("palette.cmd.exportLogs", err), "error");
    return null;
  } finally {
    state.inFlight = false;
  }
}

export function createExportLogsRunner(deps: ExportLogsDeps): ExportLogsRunner {
  const state: ExportLogsRunState = { inFlight: false };
  return {
    isRunning: () => state.inFlight,
    run: () => runExportLogs(state, deps),
  };
}
