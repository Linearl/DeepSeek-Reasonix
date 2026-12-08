import type { ServerView } from "./types";

export type FailureKind = "auth" | "missing-command" | "command-unavailable" | "network" | "other";

export function failureKind(server: ServerView): FailureKind {
  if (server.authStatus === "required") return "auth";
  const err = (server.error || "").toLowerCase();
  if (err.includes("command is required")) return "missing-command";
  if (
    err.includes("command not found") ||
    err.includes("executable file not found") ||
    err.includes("no such file") ||
    err.includes("enoent")
  ) {
    return "command-unavailable";
  }
  if (
    err.includes("401") ||
    err.includes("403") ||
    err.includes("unauthorized") ||
    err.includes("forbidden") ||
    err.includes("timeout") ||
    err.includes("network") ||
    err.includes("econnrefused") ||
    err.includes("econnreset") ||
    err.includes("enetunreach") ||
    err.includes("etimedout") ||
    err.includes("eai_again") ||
    err.includes("enotfound")
  ) {
    return "network";
  }
  return "other";
}
