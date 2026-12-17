import { dotenvDraftOwner } from "../../web/src/lib/dotenv-draft-owner";
import { isRecord } from "../../web/src/lib/guards";

/** Drafts survive panel disposal, not an extension-host restart. No workspace
 * or webview state, filesystem, logging or sidecar is involved. */
export class DotenvDrafts {
  readonly #drafts = new Map<string, { owner: string; value: string }>();

  observe(status: unknown): string | undefined {
    if (!isRecord(status) || typeof status.authenticated !== "boolean") return undefined;
    const account = dotenvDraftOwner(status, false);
    const owner = dotenvDraftOwner(status);
    // A local workspace can still open when the GitHub keyring is locked.
    // Only a confirmed account or a confirmed logout can retire its drafts.
    if (status.github_auth_unknown === true) return owner === "local" ? owner : undefined;
    if (status.authenticated && !account) return owner === "local" ? owner : undefined;
    for (const [key, draft] of this.#drafts) {
      if (draft.owner !== "local" && draft.owner !== account) this.#drafts.delete(key);
    }
    return owner;
  }

  exchange(owner: string, file: string, value: string | undefined): string | boolean {
    const key = JSON.stringify([owner, file]);
    if (value === undefined) return this.#drafts.get(key)?.value ?? "";
    if (value === "") {
      this.#drafts.delete(key);
      return true;
    }
    if (this.#drafts.size >= 8 && !this.#drafts.has(key)) return false;
    this.#drafts.set(key, { owner, value });
    return true;
  }
}

// A pending read of auth can be replaced by a fresher focus observation.
// Waiters follow the current observation, not the order replies arrive in.
type Observation = Readonly<{ settled: Promise<void>; settle: () => void }>;

/** Read a draft before writing its key. Only a real identity/workspace
 * transition clears the per-file grants; unknown auth suspends them. */
export class DotenvDraftSession {
  readonly #drafts: DotenvDrafts;
  readonly #authenticate: () => Promise<unknown>;
  readonly #opened = new Set<string>();
  #scope = 0;
  #owner: string | undefined;
  #verified: string | undefined;
  #pending: Observation | undefined;

  constructor(drafts: DotenvDrafts, authenticate: () => Promise<unknown>) {
    this.#drafts = drafts;
    this.#authenticate = authenticate;
  }

  invalidate(): void {
    this.#scope++;
    this.#verified = undefined;
    this.#owner = undefined;
    this.#opened.clear();
    this.#pending?.settle();
    this.#pending = undefined;
  }

  observe(status: unknown): void {
    const owner = this.#drafts.observe(status);
    const signedOut =
      isRecord(status) && status.authenticated === false && status.github_auth_unknown !== true;
    if ((owner !== undefined && owner !== this.#owner) || (owner === undefined && signedOut)) {
      this.#opened.clear();
      this.#owner = owner;
    }
    this.#verified = owner;
  }

  beginObservation(): (status: unknown) => void {
    let settle!: () => void;
    const settled = new Promise<void>((resolve) => {
      settle = resolve;
    });
    const pending = { settled, settle };
    this.#pending?.settle();
    this.#pending = pending;
    return (status) => {
      if (this.#pending !== pending) return;
      this.#pending = undefined;
      this.observe(status);
      settle();
    };
  }

  async exchange(owner: string, file: string, value?: string): Promise<string | boolean> {
    if (value !== undefined) {
      return this.#verified === owner && this.#opened.has(file)
        ? this.#drafts.exchange(owner, file, value)
        : false;
    }
    const scope = this.#scope;
    if (!this.#pending) {
      const observed = this.beginObservation();
      void this.#authenticate().then(observed, () => observed(undefined));
    }
    while (this.#pending && scope === this.#scope) {
      // oxlint-disable-next-line eslint/no-await-in-loop -- a replaced observation must be awaited before releasing its draft
      await this.#pending.settled;
    }
    if (scope !== this.#scope || this.#verified !== owner) return false;
    this.#opened.add(file);
    return this.#drafts.exchange(owner, file, undefined);
  }
}
