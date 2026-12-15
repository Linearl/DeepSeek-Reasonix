import type { RemoteConnectionStatus } from "./types";

export type RemoteConnectionErrorKind =
  | "connection_failed"
  | "auth_failed"
  | "host_key_rejected"
  | "host_key_mismatch"
  | "degraded";

export type RemoteConnectionErrorSummaryKey = `remote.error.summary.${RemoteConnectionErrorKind}`;

export function remoteConnectionErrorKind(status?: RemoteConnectionStatus): RemoteConnectionErrorKind {
  if (status?.state === "degraded") return "degraded";
  return status?.errorDetails?.code ?? "connection_failed";
}

export function remoteConnectionErrorSummaryKey(status?: RemoteConnectionStatus): RemoteConnectionErrorSummaryKey {
  return `remote.error.summary.${remoteConnectionErrorKind(status)}`;
}

export function isRemoteHostKeyMismatch(status?: RemoteConnectionStatus): boolean {
  return remoteConnectionErrorKind(status) === "host_key_mismatch";
}

export function isRemoteTerminalFailure(status?: RemoteConnectionStatus): boolean {
  return status?.state === "stopped" && Boolean(status.error);
}

export function isRemoteDegradedWarning(status?: RemoteConnectionStatus): boolean {
  return status?.state === "degraded" && Boolean(status.error);
}

/**
 * tl2188r6: marks a directory the SERVER refuses to list at the SFTP layer
 * (the sftp-server process died on first touch of that path; transport and
 * every other directory are fine — NAS 取证 20261215). The backend reports
 * it as remote.ErrDirListingUnavailable; a file-op error reaches the
 * frontend only as its message, so the stable sentinel text is the match
 * key.
 *
 * Cross-language contract: this string mirrors
 * remote.ErrDirListingUnavailable in internal/remote/client.go — change both
 * together (the tl2188r6 frontend pin constructs its mock error from the
 * same text).
 */
export const REMOTE_DIR_UNAVAILABLE_MARK = "directory listing unavailable on this server";

/** True when err is the tl2188r6 "server refused this directory" verdict. */
export function isRemoteDirUnavailable(err: unknown): boolean {
  return String(err ?? "").includes(REMOTE_DIR_UNAVAILABLE_MARK);
}
