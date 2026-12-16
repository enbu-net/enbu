/**
 * The host's close gate as held by one mounted Edit button, read with
 * useSyncExternalStore. set acquires or releases it. When the last subscriber
 * leaves, such as when a sign-in change replaces the screen without Cancel, a
 * held gate is released, also when an acquire answers only after that.
 */
export function createCloseGate(apply: (open: boolean) => Promise<void>) {
  let watchers = 0;
  let held = false;
  function release() {
    if (!held) return;
    held = false;
    void apply(false).catch(() => {});
  }
  return {
    getSnapshot: () => 0,
    subscribe: () => {
      watchers++;
      return () => {
        watchers--;
        if (watchers === 0) release();
      };
    },
    set: async (open: boolean) => {
      await apply(open);
      held = open;
      if (watchers === 0) release();
    },
  };
}
