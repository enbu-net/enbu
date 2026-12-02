import { always, eventually } from "@antithesishq/bombadil";
import { actions, extract, registerCustomAction } from "@antithesishq/bombadil/browser";
import en from "../messages/en.json" with { type: "json" };
import ja from "../messages/ja.json" with { type: "json" };

const locales = [en, ja];

function panel(document: Document) {
  return document.querySelector<HTMLElement>('[role="tabpanel"]:not([hidden])');
}

function button(root: ParentNode | null, labels: readonly string[]) {
  return [...(root?.querySelectorAll<HTMLButtonElement>("button") ?? [])].find((candidate) =>
    labels.includes(candidate.getAttribute("aria-label") ?? candidate.textContent.trim()),
  );
}

function select(root: HTMLElement | null, labels: readonly string[]) {
  return [...(root?.querySelectorAll<HTMLSelectElement>("select") ?? [])].find((candidate) =>
    [...candidate.labels].some((label) => labels.includes(label.textContent.trim())),
  );
}

function environmentButton(root: HTMLElement | null) {
  return [...(root?.querySelectorAll<HTMLButtonElement>("button[aria-label]") ?? [])].find((item) =>
    locales.some((messages) =>
      item.getAttribute("aria-label")?.startsWith(messages.dashboard_currentEnvironment + ": "),
    ),
  );
}

function currentEnvironment(root: HTMLElement | null) {
  const label = environmentButton(root)?.getAttribute("aria-label") ?? "";
  return label.slice(label.indexOf(": ") + 2);
}

function valueField(root: HTMLElement | null, key: string) {
  return [
    ...(root?.querySelectorAll<HTMLInputElement | HTMLTextAreaElement>(
      "input[aria-label], textarea[aria-label]",
    ) ?? []),
  ].find((field) =>
    locales.some(
      (messages) => field.getAttribute("aria-label") === messages.dashboard_value + ": " + key,
    ),
  );
}

function secretList(root: HTMLElement | null, environment: string) {
  const list = root?.querySelector<HTMLElement>('[data-testid="secret-list"]');
  return list?.dataset.environment === environment ? list : null;
}

const consistentMaskControls = extract(({ document }) =>
  [
    ...(panel(document)?.querySelectorAll<HTMLInputElement | HTMLTextAreaElement>(
      "input[aria-label], textarea[aria-label]",
    ) ?? []),
  ].every((field) => {
    if (
      !locales.some((m) => field.getAttribute("aria-label")?.startsWith(m.dashboard_value + ": "))
    ) {
      return true;
    }
    const masked = field.type === "password";
    const expected = locales.map((m) => (masked ? m.dashboard_showValue : m.dashboard_hideValue));
    const row = field.closest("[data-secret-value-row]") ?? field.parentElement;
    return button(row, expected) !== undefined;
  }),
);

export const secretMaskMatchesControl = always(() => consistentMaskControls.current);

const environmentRowsValid = extract(({ document }) => {
  const activeTab = document.querySelector('[role="tab"][aria-selected="true"]');
  if (!locales.some((m) => activeTab?.textContent.trim() === m.dashboard_environments)) return true;
  const rows = [
    ...(panel(document)?.querySelectorAll<HTMLElement>('[data-testid="environment-row"]') ?? []),
  ];
  const current = rows.filter((row) => row.getAttribute("aria-current") === "true");
  if (rows.length === 0) return true;
  const names = new Set(rows.map((row) => row.dataset.environment?.toLowerCase()));
  const controlsMatchRows = rows.every((row) => {
    const name = row.dataset.environment;
    if (!name) return false;
    const deletion = button(
      row,
      locales.map((m) => m.environments_delete + ": " + name),
    );
    return deletion?.disabled === (row === current[0]);
  });
  return current.length === 1 && controlsMatchRows && names.size === rows.length;
});
export const environmentNamesAndDeletionControlsAreConsistent = always(
  () => environmentRowsValid.current,
);

const historyListsValid = extract(({ document }) => {
  const root = panel(document);
  const from = select(
    root,
    locales.map((m) => m.history_from),
  );
  const to = select(
    root,
    locales.map((m) => m.history_to),
  );
  const rowCount = root?.querySelectorAll('[data-testid="history-revision"]').length ?? 0;
  const restoreLabels = [...(root?.querySelectorAll("button[aria-label]") ?? [])].flatMap(
    (item) => {
      const label = item.getAttribute("aria-label") ?? "";
      const prefix = locales.map((m) => m.history_restore + ": ").find((p) => label.startsWith(p));
      return prefix ? [label.slice(prefix.length)] : [];
    },
  );
  if (rowCount < 2) return !from && !to && restoreLabels.length === 0;
  if (!from || !to) return false;
  const revisions = [...from.options].map((option) => Number(option.value));
  const olderRevisions = [...from.options].slice(1).map((option) => option.textContent.trim());
  return (
    revisions.length === rowCount &&
    to.options.length === rowCount &&
    revisions.every(
      (revision, index) =>
        Number.isInteger(revision) &&
        revision > 0 &&
        Number(to.options[index]?.value) === revision &&
        (index === 0 || (revisions[index - 1] ?? 0) > revision),
    ) &&
    restoreLabels.length === olderRevisions.length &&
    olderRevisions.every((label) => restoreLabels.includes(label))
  );
});
export const historyOrdersRevisionsAndProtectsLatest = always(() => historyListsValid.current);

async function until(window: Window, ready: () => boolean, description: string) {
  for (let attempt = 0; attempt < 80; attempt++) {
    if (ready()) return;
    await new Promise<void>((resolve) => window.setTimeout(resolve, 25));
  }
  throw new Error(description);
}

// Bombadil samples the page between actions. Leave the result where its
// extractors can report it as a named property violation in the trace.
const sourceOnly = "no readable alternate environment";

// Thrown when the page moved on under an action, which then checks nothing.
const abandoned = new Error("the page moved on");

async function observe(
  document: Document,
  property: string,
  run: () => Promise<typeof sourceOnly | void>,
) {
  // Bombadil may go back or follow a link while the action still waits, and
  // a client-side navigation leaves this script running on another screen:
  // what happens there says nothing about the round trip, so it is dropped.
  // Chromium's Navigation API reports every one, going back included.
  let navigations = 0;
  const onNavigate = () => {
    navigations++;
  };
  const navigation: unknown = Reflect.get(document.defaultView ?? {}, "navigation");
  const target = navigation instanceof EventTarget ? navigation : null;
  target?.addEventListener("navigate", onNavigate);
  try {
    const result = await run();
    document.documentElement.setAttribute(property, result ?? "ok");
  } catch (error) {
    if (navigations > 0 || error === abandoned) return;
    // oxlint-disable-next-line enbu/no-raw-error-display -- This test diagnostic is read by Bombadil's trace, never rendered.
    document.documentElement.setAttribute(property, String(error));
  } finally {
    target?.removeEventListener("navigate", onNavigate);
  }
}

function pick(select: HTMLSelectElement, value: string) {
  select.value = value;
  select.dispatchEvent(new Event("change", { bubbles: true }));
}

const secretOutcome = "data-bombadil-secret-round-trip";
const secretCounter = "data-bombadil-secret-counter";
const initialIsolation = "enbu-bombadil-initial-isolation";
const historyOutcome = "data-bombadil-history-restore";
export const initialIsolationDone = extract(
  ({ window }) => window.sessionStorage.getItem(initialIsolation) === "ok",
);
export const initialIsolationCompletes = eventually(() => initialIsolationDone.current).within(
  8,
  "seconds",
);
const secretResult = extract(({ document }) =>
  document.documentElement.getAttribute(secretOutcome),
);
const historyResult = extract(({ document }) =>
  document.documentElement.getAttribute(historyOutcome),
);
export const secretWritesStayInTheirEnvironment = always(
  () =>
    secretResult.current === null ||
    secretResult.current === "ok" ||
    secretResult.current === sourceOnly,
);
export const restoredRevisionMatchesItsSource = always(
  () => historyResult.current === null || historyResult.current === "ok",
);

const secretRoundTrip = registerCustomAction(
  "enbu.secretRoundTrip",
  async (document, window, slot: number, value: string, initial: boolean) => {
    const source = currentEnvironment(panel(document));
    const keyInput = panel(document)?.querySelector<HTMLInputElement>('form input[name="key"]');
    const valueInput = panel(document)?.querySelector<HTMLInputElement>('form input[name="value"]');
    // Bombadil checked that the page was ready when it chose this action, but
    // a switch still under way may have landed since: check again.
    if (
      !source ||
      !keyInput ||
      !valueInput ||
      !secretList(panel(document), source) ||
      panel(document)?.querySelector("[data-loading], [data-conflict-key]") ||
      document.querySelector("dialog[open]")
    )
      return;
    const next = Number(document.documentElement.getAttribute(secretCounter) ?? "0") + 1;
    document.documentElement.setAttribute(secretCounter, String(next));
    const key = `PBT_${next}`;
    const menu = (picker: HTMLButtonElement) =>
      document.getElementById(picker.getAttribute("aria-controls") ?? "");
    const option = (picker: HTMLButtonElement, name: string) => button(menu(picker), [name]);
    // Saving reloads the workspace, and a reload can replace the picker or
    // close it right after a click: look it up again and click once more.
    const openPicker = async () => {
      for (let attempt = 0; ; attempt++) {
        const picker = environmentButton(panel(document));
        if (!picker) throw new Error("environment picker disappeared");
        if (picker.getAttribute("aria-expanded") !== "true") picker.click();
        try {
          await until(
            window,
            () => {
              const current = environmentButton(panel(document));
              return current?.getAttribute("aria-expanded") === "true" && Boolean(menu(current));
            },
            "environment picker did not open",
          );
          return environmentButton(panel(document)) ?? picker;
        } catch (err) {
          if (attempt >= 2) throw err;
        }
      }
    };
    const choose = async (picker: HTMLButtonElement, name: string) => {
      await until(window, () => Boolean(option(picker, name)), "environment option did not appear");
      option(picker, name)?.click();
      await until(
        window,
        () => {
          const root = panel(document);
          return (
            currentEnvironment(root) === name &&
            Boolean(secretList(root, name) ?? root?.querySelector("[data-conflict-key]"))
          );
        },
        "environment switch did not finish",
      );
    };
    const importedField = () => valueField(secretList(panel(document), source), key);
    const checkImported = () => {
      const field = importedField();
      if (field?.type !== "password" || field.value !== value) {
        throw new Error("imported value or masking changed");
      }
    };

    await observe(document, secretOutcome, async () => {
      // Type into the add form as a person does, and submit it.
      // The page's own prototype: the spec runs in another realm, whose
      // HTMLInputElement setter the page's inputs would refuse.
      const prototype: unknown = Object.getPrototypeOf(keyInput);
      const valueProperty =
        typeof prototype === "object" && prototype !== null
          ? Object.getOwnPropertyDescriptor(prototype, "value")
          : undefined;
      for (const [input, text] of [
        [keyInput, key],
        [valueInput, value],
      ] as const) {
        valueProperty?.set?.call(input, text);
        input.dispatchEvent(new Event("input", { bubbles: true }));
      }
      keyInput.form?.requestSubmit();
      // A switch requested before this action may still land and show
      // another environment, or the conflict one holds: nothing to check then.
      const movedOn = () => {
        const root = panel(document);
        return (
          currentEnvironment(root) !== source || Boolean(root?.querySelector("[data-conflict-key]"))
        );
      };
      await until(
        window,
        () => importedField() !== undefined || movedOn(),
        "added secret did not appear",
      );
      if (importedField() === undefined) throw abandoned;
      checkImported();
      let picker = await openPicker();
      await until(
        window,
        () => Boolean(option(picker, source)),
        "environment option did not appear",
      );
      const alternatives = [
        ...(menu(picker)?.querySelectorAll<HTMLButtonElement>("button[aria-label]") ?? []),
      ]
        .map((item) => item.getAttribute("aria-label") ?? "")
        .filter(
          (name) =>
            name !== "" &&
            name !== source &&
            !locales.some((m) => name === m.dashboard_addEnvironment),
        );
      if (alternatives.length === 0) {
        picker.click();
        if (initial) throw new Error("initial isolation needs a readable alternate environment");
        return sourceOnly;
      }
      let checkedIsolation = false;
      for (let index = 0; index < alternatives.length; index++) {
        const other = alternatives[(slot + index) % alternatives.length];
        if (other === undefined) continue;
        await choose(picker, other);
        const destination = secretList(panel(document), other);
        if (destination) {
          if (valueField(destination, key))
            throw new Error("new secret appeared in another environment");
          checkedIsolation = true;
          break;
        }
        // A conflict panel contains no secret rows and cannot prove absence.
        if (index + 1 < alternatives.length) picker = await openPicker();
      }
      await choose(await openPicker(), source);
      checkImported();
      if (!checkedIsolation) {
        if (initial) throw new Error("initial isolation needs a readable alternate environment");
        return sourceOnly;
      }
      if (initial) window.sessionStorage.setItem(initialIsolation, "ok");
      return undefined;
    });
  },
);

// Bound the number of generated rows so longer runs can keep exploring other UI.
const importReady = extract(({ document }) => {
  const root = panel(document);
  return Boolean(
    secretList(root, currentEnvironment(root)) &&
    root?.querySelector('form input[name="key"]') &&
    !root.querySelector("[data-loading], [data-conflict-key]") &&
    !document.querySelector(
      "dialog[open], [data-scope=popover][data-part=content][data-state=open]",
    ) &&
    Number(document.documentElement.getAttribute(secretCounter) ?? "0") < 8,
  );
});

// Run isolation against the fresh preview before exploration can remove environments.
export const initialSecretIsolation = actions(() => {
  if (initialIsolationDone.current) return [];
  return importReady.current ? [secretRoundTrip(1, " 日本語の値 🧪 ", true)] : ["Wait"];
});

export const secretRoundTrips = actions(() =>
  importReady.current
    ? [
        secretRoundTrip(0, "value=with=equals", false),
        secretRoundTrip(1, " 日本語の値 🧪 ", false),
        secretRoundTrip(2, "literal # comment", false),
      ]
    : [],
);

const restoreAndCompare = registerCustomAction(
  "enbu.restoreAndCompare",
  async (document, window, slot: number) => {
    const messages = document.documentElement.lang === "ja" ? ja : en;
    const fromSelect = () => select(panel(document), [messages.history_from]);
    const toSelect = () => select(panel(document), [messages.history_to]);
    const environment = () => select(panel(document), [messages.history_environment])?.value;
    const from = fromSelect();
    if (!from || from.options.length < 2 || document.querySelector("dialog[open]")) return;
    const sourceEnvironment = environment();
    const count = from.options.length;
    const revision = from.options[1 + (slot % (count - 1))];
    if (!revision) return;
    const restore = button(panel(document), [
      messages.history_restore + ": " + revision.textContent.trim(),
    ]);
    if (!sourceEnvironment || !restore || restore.disabled) return;
    await observe(document, historyOutcome, async () => {
      restore.click();
      await until(
        window,
        () => fromSelect()?.options.length === count + 1,
        "restoring did not append one revision",
      );
      if (environment() !== sourceEnvironment)
        throw new Error("restore changed the selected environment");
      const refreshedFrom = fromSelect();
      const refreshedTo = toSelect();
      if (!refreshedFrom || !refreshedTo) throw new Error("revision selectors disappeared");
      pick(refreshedFrom, revision.value);
      pick(refreshedTo, refreshedTo.options[0]?.value ?? "");
      await new Promise<void>((resolve) => window.setTimeout(resolve, 0));
      const compare = button(panel(document), [messages.history_compare]);
      if (!compare) throw new Error("history comparison disappeared");
      compare.click();
      await until(
        window,
        () => Boolean(panel(document)?.innerText.includes(messages.history_noDifferences)),
        "restored revision differs from its selected source",
      );
    });
  },
);

const openHistory = registerCustomAction("enbu.openHistory", async (document) => {
  button(
    document,
    locales.map((m) => m.history_title),
  )?.click();
});

const historyOnAnotherTab = extract(({ document }) => {
  const tabs = [...document.querySelectorAll('[role="tab"]')];
  return (
    !document.querySelector("dialog[open]") &&
    tabs.some(
      (tab) =>
        tab.getAttribute("aria-selected") === "false" &&
        locales.some((m) => tab.textContent.trim() === m.history_title),
    )
  );
});

const historyReady = extract(({ document }) => {
  const root = panel(document);
  const count =
    select(
      root,
      locales.map((m) => m.history_from),
    )?.options.length ?? 0;
  return (
    !document.querySelector("dialog[open]") &&
    !root?.querySelector("[data-loading]") &&
    count > 1 &&
    count < 12
  );
});
export const historyRestores = actions(() => {
  if (historyReady.current) return [restoreAndCompare(0), restoreAndCompare(1)];
  return historyOnAnotherTab.current ? [openHistory()] : [];
});
