import { useEffect, useRef, useState, type ChangeEvent } from "react";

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
  const edit = next.slice(start, nextEnd);
  // A lone CR and a following LF would combine into one visible newline.
  if (before.endsWith("\r") && (edit + after).startsWith("\n")) {
    return before + "\r" + edit + after;
  }
  return before + edit + after;
}

/**
 * The draft of a secret's value while it is edited. The textarea shows LF
 * newlines only, so the draft keeps the original bytes itself, including a
 * short undo history of its own for the native undo and redo. A new saved
 * value starts the draft again.
 */
export function useSecretDraft(saved: string) {
  const [value, setValue] = useState(saved);
  const history = useRef({ values: [saved], index: 0 });

  useEffect(() => {
    setValue(saved);
    history.current = { values: [saved], index: 0 };
  }, [saved]);

  function editTextarea(event: ChangeEvent<HTMLTextAreaElement>) {
    const { value: shown, selectionStart } = event.target;
    const { inputType } = event.nativeEvent as InputEvent;
    const step = inputType === "historyUndo" ? -1 : inputType === "historyRedo" ? 1 : 0;
    const past = history.current;
    if (step !== 0) {
      // The native undo stack restores the visible text, which has already
      // lost the original CR and CRLF bytes.
      for (let i = past.index + step; i >= 0 && i < past.values.length; i += step) {
        if (textareaValue(past.values[i]) === shown) {
          past.index = i;
          setValue(past.values[i]);
          return;
        }
      }
      if (textareaValue(saved) === shown) {
        setValue(saved);
        history.current = { values: [saved], index: 0 };
        return;
      }
      // The browser may retain more undo steps than the raw-value history.
      // Keep the current draft if a mixed-newline snapshot cannot be restored.
      if (value.includes("\r") || past.values.length > 1) return;
    }
    const updated = applyTextareaEdit(value, shown, step === 0 ? selectionStart : shown.length);
    if (updated === value) return;
    if (value.includes("\r") || past.values.length > 1) {
      const values = [...past.values.slice(0, past.index + 1), updated].slice(-16);
      history.current = { values, index: values.length - 1 };
    }
    setValue(updated);
  }

  return {
    value,
    setValue,
    editTextarea,
    /** Starts the undo history at the current draft, when the field changes kind. */
    restartHistory: () => {
      history.current = { values: [value], index: 0 };
    },
  };
}
