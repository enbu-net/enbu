/** How a value shows in a textarea, which knows only LF newlines. */
export function textareaValue(value: string): string {
  return value.replace(/\r\n?/g, "\n");
}

/**
 * Applies a textarea edit to the stored value, keeping its CR and CRLF
 * newlines where the edit did not touch them.
 */
export function applyTextareaEdit(previous: string, next: string, caret: number): string {
  if (!previous.includes("\r")) return next;
  // Textarea offsets refer to LF regardless of the stored newline style.
  const original = previous.match(/\r\n|[^]/g) ?? [];
  const normalized = textareaValue(previous);
  if (next === normalized) return previous;

  // Native edits leave the caret immediately before the unchanged suffix.
  // Anchor there when possible so adjacent LF and CRLF spellings stay distinct.
  const suffix = next.slice(caret);
  const anchored = suffix.length > 0 && normalized.endsWith(suffix);
  let end = anchored ? normalized.length - suffix.length : normalized.length;
  let nextEnd = anchored ? caret : next.length;
  let start = 0;
  while (start < Math.min(end, nextEnd) && normalized[start] === next[start]) start++;
  if (!anchored) {
    while (end > start && nextEnd > start && normalized[end - 1] === next[nextEnd - 1]) {
      end--;
      nextEnd--;
    }
  }

  const before = original.slice(0, start).join("");
  const after = original.slice(end).join("");
  const inserted = next.slice(start, nextEnd);
  // A lone CR and a following LF would combine into one visible newline.
  if (before.endsWith("\r") && (inserted + after).startsWith("\n")) {
    return before + "\r" + inserted + after;
  }
  return before + inserted + after;
}

/** A raw-value undo history: the textarea's own one has lost CR and CRLF bytes. */
type DraftHistory = { values: string[]; index: number };

/** The draft of a secret's value: its bytes, the saved value it started from, and its history. */
export type Draft = { saved: string; value: string; history: DraftHistory };

export type DraftEvent =
  | { type: "reset"; saved: string }
  | { type: "set"; value: string }
  | { type: "restartHistory" }
  /** A textarea edit: what it shows now, the caret, and the native input type. */
  | { type: "edit"; shown: string; caret: number; inputType: string };

/** How many raw values the undo history keeps. */
const historyLimit = 16;

export function startDraft(saved: string): Draft {
  return { saved, value: saved, history: { values: [saved], index: 0 } };
}

function undoStep(inputType: string): number {
  if (inputType === "historyUndo") return -1;
  return inputType === "historyRedo" ? 1 : 0;
}

/** The value the native undo or redo shows, found in the raw history, or null. */
function restore(draft: Draft, shown: string, step: number): Draft | null {
  const { values, index } = draft.history;
  for (let i = index + step; i >= 0 && i < values.length; i += step) {
    const value = values[i];
    if (value !== undefined && textareaValue(value) === shown) {
      return { ...draft, value, history: { values, index: i } };
    }
  }
  if (textareaValue(draft.saved) === shown) return startDraft(draft.saved);
  return null;
}

function edit(draft: Draft, shown: string, caret: number, inputType: string): Draft {
  const step = undoStep(inputType);
  const tracked = draft.value.includes("\r") || draft.history.values.length > 1;
  if (step !== 0) {
    const restored = restore(draft, shown, step);
    if (restored) return restored;
    // The browser may retain more undo steps than the raw-value history.
    // Keep the current draft if a mixed-newline snapshot cannot be restored.
    if (tracked) return draft;
  }
  const value = applyTextareaEdit(draft.value, shown, step === 0 ? caret : shown.length);
  if (value === draft.value) return draft;
  if (!tracked) return { ...draft, value };
  const { values, index } = draft.history;
  const kept = [...values.slice(0, index + 1), value].slice(-historyLimit);
  return { ...draft, value, history: { values: kept, index: kept.length - 1 } };
}

/**
 * The draft's state. The textarea shows LF newlines only, so the draft keeps
 * the original bytes itself, with a short undo history of its own for the
 * native undo and redo.
 */
export function draftReducer(draft: Draft, event: DraftEvent): Draft {
  switch (event.type) {
    case "reset":
      return startDraft(event.saved);
    case "set":
      return { ...draft, value: event.value };
    case "restartHistory":
      return { ...draft, history: { values: [draft.value], index: 0 } };
    case "edit":
      return edit(draft, event.shown, event.caret, event.inputType);
  }
}
