import { isRecord } from "./guards";

/** The sidecar reports whether the selected workspace needs no GitHub login. */
function signedInDraftOwner(status: unknown): string | undefined {
  return isRecord(status) &&
    status.authenticated === true &&
    typeof status.username === "string" &&
    status.username.length > 0
    ? `github:${status.username.toLowerCase()}`
    : undefined;
}

export function dotenvDraftOwner(status: unknown, allowLocal = true): string | undefined {
  return allowLocal && isRecord(status) && status.workspace_configured === true
    ? "local"
    : signedInDraftOwner(status);
}
