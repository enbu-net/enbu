export function textareaValue(value: string): string {
  return value.replace(/\r\n?/g, "\n");
}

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
