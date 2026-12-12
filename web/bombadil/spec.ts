// Bombadil specification of the browser preview (`task gui/bombadil`):
// Bombadil clicks, types, scrolls and navigates at random through the UI
// against the in-memory preview backend, and these properties must hold in
// every state it reaches. https://antithesishq.github.io/bombadil/
import { always, eventually, now } from "@antithesishq/bombadil";
import { extract, type State } from "@antithesishq/bombadil/browser";
import { defaultActions } from "@antithesishq/bombadil/browser/defaults";
import en from "../messages/en.json" with { type: "json" };
import ja from "../messages/ja.json" with { type: "json" };
// The default properties (no uncaught exceptions, unhandled rejections,
// console errors or HTTP error responses).
export * from "@antithesishq/bombadil/browser/defaults/properties";

export const explore = defaultActions;

const locales = [en, ja];

/** The page's visible text, one trimmed line per entry. */
function lines(state: State): string[] {
  return state.document.body.innerText.split("\n").map((line) => line.trim());
}

const internalShown = extract((state) => {
  const text = state.document.body.innerText;
  return locales.some((messages) => text.includes(messages.error_internal));
});

// The preview backend never fails in a way the UI does not know: an
// `internal` error anywhere on screen (the global alert or an inline one) is
// a render crash, an uncaught failure, or an error the UI does not classify.
export const noInternalError = always(() => !internalShown.current);

// What the screens and both editors show while they load.
const loadingTexts = new Set([
  ...locales.map((messages) => messages.common_loading),
  "Starting TOML LSP",
]);
const loading = extract((state) => lines(state).some((line) => loadingTexts.has(line)));

// A loading indicator goes away again: the preview answers every call at once.
export const loadingFinishes = always(
  now(() => loading.current).implies(eventually(() => !loading.current).within(5, "seconds")),
);

const overflow = extract(
  (state) => state.document.documentElement.scrollWidth - state.window.innerWidth,
);

// Nothing the user types widens the page past the window.
export const noHorizontalOverflow = always(() => overflow.current <= 0);

export { confirmsOnlySelectedVersions, noDuplicateOutputs } from "./workspace.ts";
