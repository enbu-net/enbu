// Checks the built browser preview (dist-preview, `vp build --mode preview`)
// against WCAG 2.2 A and AA with axe-core in Chromium: every dashboard tab and
// the popovers and dialogs it opens, in the light and the dark theme, in
// English and Japanese, and in a narrow window. Any violation fails the run. Run it with `task gui/a11y`.
//
// ENBU_A11Y_CHROMIUM overrides the Chromium binary (a preinstalled browser).
import { readFileSync } from "node:fs";
import { createRequire } from "node:module";
import { chromium } from "playwright";
import { servePreview } from "./preview-server.mjs";

const require = createRequire(import.meta.url);
const axeSource = readFileSync(require.resolve("axe-core/axe.min.js"), "utf8");

const tags = ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22a", "wcag22aa"];
// Every theme in both languages, and a narrow window (the sidebar collapses).
const runs = ["light", "dark"].flatMap((theme) => [
  { theme, locale: "en", width: 1280 },
  { theme, locale: "ja", width: 1280 },
  { theme, locale: "en", width: 400 },
]);

// One control of each kind that opens a popover or a dialog, in both languages.
const openers = [
  'button[aria-label^="Current environment"]',
  'button[aria-label^="現在の環境"]',
  'button[aria-haspopup="dialog"]',
  'button[aria-label^="Delete: "]',
  'button[aria-label^="削除: "]',
  'button:text-is("Approve")',
  'button:text-is("承認")',
];

const server = await servePreview();
const url = server.url;

const browser = await chromium.launch({
  executablePath: process.env.ENBU_A11Y_CHROMIUM || undefined,
});

/** Runs axe on the page and returns its violations, labelled with where they were found. */
async function audit(page, where) {
  await page.evaluate(axeSource);
  const result = await page.evaluate(
    (runTags) =>
      // eslint-disable-next-line no-undef
      axe.run(document, { runOnly: { type: "tag", values: runTags }, resultTypes: ["violations"] }),
    tags,
  );
  console.log(`${result.violations.length ? "FAIL" : "ok  "} ${where}`);
  return result.violations.map((violation) => Object.assign(violation, { where }));
}

const violations = [];
// Script errors on the page, reported with the violations after every run.
const pageErrors = [];
let audits = 0;

async function checkSecretEditorKeyboard(page) {
  const input = page.locator('input[type="password"][aria-label^="Value:"]').first();
  await input.waitFor();
  const original = await input.inputValue();
  const updated = original + "-keyboard-check";
  await input.fill(updated);
  const save = page.getByRole("button", { name: "Save", exact: true });
  await save.waitFor();
  await input.press("Enter");
  await save.waitFor({ state: "hidden" });
  const label = (await input.getAttribute("aria-label")) ?? "";
  const row = input.locator("../..");
  await row.getByRole("button", { name: "Show value" }).click();
  const editor = page.getByRole("textbox", { name: label, exact: true });
  await editor.press("End");
  await editor.press("Enter");
  if ((await editor.inputValue()) !== updated + "\n") {
    throw new Error("Enter did not insert a newline in the revealed editor");
  }
  await save.waitFor();
  await page.reload();
}

// The runs use separate browser contexts, so they audit side by side.
try {
  await Promise.all(
    runs.map(async ({ theme, locale, width }) => {
      const run = `${theme}/${locale}/${width}px`;
      const context = await browser.newContext({
        colorScheme: theme,
        locale,
        viewport: { width, height: 800 },
        reducedMotion: "reduce",
      });
      await context.addInitScript(
        ([savedTheme, savedLocale]) => {
          localStorage.setItem("enbu-theme", savedTheme);
          localStorage.setItem("PARAGLIDE_LOCALE", savedLocale);
        },
        [theme, locale],
      );
      const page = await context.newPage();
      const errors = [];
      page.on("pageerror", (error) => errors.push(error.message));
      await page.goto(url);
      const tabs = page.getByRole("tab");
      await tabs.first().waitFor();
      if (theme === "light" && locale === "en" && width === 1280) {
        await checkSecretEditorKeyboard(page);
        await tabs.first().waitFor();
      }
      const count = await tabs.count();
      const opened = new Set();
      for (let i = 0; i < count; i++) {
        const tab = tabs.nth(i);
        const name = (await tab.getAttribute("aria-label")) ?? `tab ${i + 1}`;
        await tab.click();
        await page.waitForLoadState("networkidle");
        // Let transitions and the tab's first backend calls settle.
        await page.waitForTimeout(300);
        violations.push(...(await audit(page, `${run}: ${name}`)));
        audits++;
        const messages = require(`../messages/${locale}.json`);
        const showValue = page
          .getByRole("button", { name: messages.dashboard_showValue, exact: true })
          .first();
        if (await showValue.isVisible()) {
          await showValue.click();
          violations.push(...(await audit(page, `${run}: ${name} > revealed editor`)));
          audits++;
          await page
            .getByRole("button", { name: messages.dashboard_hideValue, exact: true })
            .first()
            .click();
        }
        // Popovers and dialogs the tab opens, each checked open and then closed,
        // once per page for a control every tab shares.
        for (const selector of openers) {
          const opener = page.locator(`${selector}:visible:enabled`).first();
          if (!(await opener.count())) continue;
          const label = (
            (await opener.getAttribute("aria-label")) ?? (await opener.innerText())
          ).trim();
          if (opened.has(label)) continue;
          await opener.click();
          // Audit the open popover or dialog, not the page before it renders.
          // Some openers show neither (a menu item that navigates), so a short
          // wait that gives up keeps them from stalling the run.
          await page
            .locator("dialog[open], :popover-open")
            .first()
            .waitFor({ state: "attached", timeout: 5000 })
            .catch(() => {});
          await page.waitForTimeout(300);
          opened.add(label);
          violations.push(...(await audit(page, `${run}: ${name} > ${label}`)));
          audits++;
          await page.keyboard.press("Escape");
          await page.waitForTimeout(200);
        }
      }
      pageErrors.push(...errors.map((message) => `${run}: ${message}`));
      await context.close();
    }),
  );
} finally {
  await browser.close();
  server.close();
}

for (const violation of violations) {
  console.error(`\n[${violation.where}] ${violation.id} (${violation.impact}): ${violation.help}`);
  console.error(`  ${violation.helpUrl}`);
  for (const node of violation.nodes) {
    console.error(`  - ${node.target.join(" ")}`);
    console.error(`    ${node.failureSummary?.replaceAll("\n", "\n    ")}`);
  }
}
for (const error of pageErrors) console.error(`\n[page error] ${error}`);
if (violations.length || pageErrors.length) {
  console.error(
    `\nWCAG check failed: ${violations.length} violation(s) in ${audits} screen(s), ${pageErrors.length} page error(s).`,
  );
  process.exit(1);
}
console.log(`WCAG 2.2 AA: no violations in ${audits} screen(s).`);
