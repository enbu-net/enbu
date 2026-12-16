/**
 * Every editor owns one lease on the same native close flag. Serialize host
 * transitions: an earlier release must never arrive after a later acquisition.
 * The last subscriber may leave before an acquire answers (e.g. sign-out).
 */
export function createCloseGroup(apply: (open: boolean) => Promise<void>) {
  let count = 0;
  let tail = Promise.resolve();
  return function createGate() {
    let watchers = 0;
    let held = false;
    let requested = false;
    function set(open: boolean) {
      requested = open;
      const operation = tail.then(async () => {
        if (held === open) return;
        if (open && count === 0) await apply(true);
        if (!open && count === 1) {
          try {
            await apply(false);
          } catch (error) {
            // A mounted editor can retry. Never strand a departed owner.
            if (watchers !== 0) throw error;
          }
        }
        count += open ? 1 : -1;
        held = open;
        return;
      });
      tail = operation.catch(() => {});
      return operation;
    }
    return {
      getSnapshot: () => 0,
      subscribe: () => {
        watchers++;
        return () => {
          watchers--;
          if (watchers === 0 && (requested || held)) void set(false);
        };
      },
      set,
    };
  };
}
