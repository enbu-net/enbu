import { dotenvDraftOwner } from "../../web/src/lib/dotenv-draft-owner";

/** Drafts survive panel disposal, not an extension-host restart. No workspace
 * or webview state, filesystem, logging or sidecar is involved. */
export class DotenvDrafts {
  readonly #drafts = new Map<string, { owner: string; value: string }>();

  observe(status: unknown): string | undefined {
    const owner = dotenvDraftOwner(status, false);
    for (const [key, draft] of this.#drafts) {
      if (draft.owner !== "local" && draft.owner !== owner) this.#drafts.delete(key);
    }
    return dotenvDraftOwner(status);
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

/** A panel must confirm its owner before the first read or any write. Reads
 * confirm current auth; writes reuse the panel's confirmation so keystrokes
 * never re-read the keyring. An observed transition drops the grant. */
export class DotenvDraftSession {
  readonly #drafts: DotenvDrafts;
  readonly #authenticate: () => Promise<unknown>;
  #confirmed: string | undefined;
  #epoch = 0;

  constructor(drafts: DotenvDrafts, authenticate: () => Promise<unknown>) {
    this.#drafts = drafts;
    this.#authenticate = authenticate;
  }

  invalidate(): void {
    this.#confirmed = undefined;
    this.#epoch++;
  }

  observe(status: unknown): void {
    if (this.#drafts.observe(status) !== this.#confirmed) this.invalidate();
  }

  async exchange(owner: string, file: string, value?: string): Promise<string | boolean> {
    if (value === undefined) {
      const epoch = this.#epoch;
      const status = await this.#authenticate().catch(() => undefined);
      if (this.#epoch !== epoch) return "";
      this.#confirmed = this.#drafts.observe(status);
    }
    if (this.#confirmed !== owner) return value === undefined ? "" : false;
    return this.#drafts.exchange(owner, file, value);
  }
}
