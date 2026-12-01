import { useReducer, type ChangeEvent } from "react";
import { draftReducer, startDraft } from "./secret-draft";

/** The draft of a secret's value while it is edited; a new saved value starts it again. */
export function useSecretDraft(saved: string) {
  const [draft, dispatch] = useReducer(draftReducer, saved, startDraft);
  if (draft.saved !== saved) dispatch({ type: "reset", saved });
  return {
    value: draft.value,
    setValue: (value: string) => dispatch({ type: "set", value }),
    editTextarea: (event: ChangeEvent<HTMLTextAreaElement>) =>
      dispatch({
        type: "edit",
        shown: event.target.value,
        caret: event.target.selectionStart,
        inputType: event.nativeEvent instanceof InputEvent ? event.nativeEvent.inputType : "",
      }),
    /** Starts the undo history at the current draft, when the field changes kind. */
    restartHistory: () => dispatch({ type: "restartHistory" }),
  };
}
