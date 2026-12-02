import fc from "fast-check";
import { describe, expect, it } from "vite-plus/test";
import { applyTextareaEdit, draftReducer, startDraft, textareaValue } from "./secret-draft";

/** Text with every newline spelling a stored value can hold. */
const raw = fc.string({ unit: fc.constantFrom("a", "b", "\n", "\r", "\r\n") });
/** What a textarea can show: LF newlines only. */
const shown = fc.string({ unit: fc.constantFrom("a", "b", "\n") });

describe("applyTextareaEdit", () => {
  it("always stores what the textarea shows", () => {
    fc.assert(
      fc.property(raw, shown, fc.nat(), (previous, next, at) => {
        const caret = next.length === 0 ? 0 : at % (next.length + 1);
        expect(textareaValue(applyTextareaEdit(previous, next, caret))).toBe(next);
      }),
    );
  });

  it("keeps CRLF newlines the edit did not touch", () => {
    expect(applyTextareaEdit("a\r\nb", "a\nbc", 4)).toBe("a\r\nbc");
    expect(applyTextareaEdit("a\r\nb", "xa\nb", 1)).toBe("xa\r\nb");
  });

  it("returns the edit itself for a value without CR", () => {
    fc.assert(
      fc.property(shown, shown, (previous, next) => {
        expect(applyTextareaEdit(previous, next, next.length)).toBe(next);
      }),
    );
  });
});

describe("draftReducer", () => {
  const edit = (shownText: string, inputType = "insertText") =>
    ({ type: "edit", shown: shownText, caret: shownText.length, inputType }) as const;

  it("undoes and redoes through the raw values it kept", () => {
    let draft = startDraft("a\r\nb");
    draft = draftReducer(draft, edit("a\nbc"));
    expect(draft.value).toBe("a\r\nbc");
    draft = draftReducer(draft, edit("a\nb", "historyUndo"));
    expect(draft.value).toBe("a\r\nb");
    draft = draftReducer(draft, edit("a\nbc", "historyRedo"));
    expect(draft.value).toBe("a\r\nbc");
  });

  it("starts again from a new saved value", () => {
    const draft = draftReducer(draftReducer(startDraft("x"), edit("xy")), {
      type: "reset",
      saved: "z",
    });
    expect(draft).toEqual(startDraft("z"));
  });

  it("keeps its history within the limit", () => {
    fc.assert(
      fc.property(fc.array(shown, { maxLength: 40 }), (edits) => {
        const draft = edits.reduce(
          (state, text) => draftReducer(state, edit(text)),
          startDraft("\r"),
        );
        expect(draft.history.values.length).toBeLessThanOrEqual(16);
        expect(draft.history.values[draft.history.index]).toBe(draft.value);
      }),
    );
  });
});
