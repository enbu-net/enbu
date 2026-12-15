/** Drafts survive panel disposal, not an extension-host restart. No workspace
 * or webview state, filesystem, logging or sidecar is involved. */
export class DotenvDrafts {
  readonly #drafts = new Map<string, string>();

  exchange(key: string, value: string | undefined): string | boolean {
    if (value === undefined) return this.#drafts.get(key) ?? "";
    if (value === "") {
      this.#drafts.delete(key);
      return true;
    }
    if (this.#drafts.size >= 8 && !this.#drafts.has(key)) return false;
    this.#drafts.set(key, value);
    return true;
  }
}
