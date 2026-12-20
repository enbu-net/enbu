// Checks the built browser preview (dist-preview, `vp build --mode preview`)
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
      globalThis.axe.run(document, {
        runOnly: { type: "tag", values: runTags },
        resultTypes: ["violations"],
      }),
    tags,
  );
  console.log(`${result.violations.length ? "FAIL" : "ok  "} ${where}`);
  return result.violations.map((violation) => Object.assign(violation, { where }));
}

const violations = [];
// Script errors on the page, reported with the violations after every run.
const pageErrors = [];
let audits = 0;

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
      await context.addInitScript((savedLocale) => {
        localStorage.setItem("PARAGLIDE_LOCALE", savedLocale);
      }, locale);
      const page = await context.newPage();
      const errors = [];
      page.on("pageerror", (error) => errors.push(error.message));
      await page.goto(url);
      const messages = require(`../messages/${locale}.json`);
      const button = (name) => page.getByRole("button", { name, exact: true }).first();
      const inspect = async (name) => {
        violations.push(...(await audit(page, `${run}: ${name}`)));
        audits++;
      };
      await page.getByRole("heading", { name: messages.artifact_title }).waitFor();
      await button(messages.artifact_stopSharing).waitFor();
      const dark = await page.locator("html.dark").isVisible();
      if (dark !== (theme === "dark")) {
        errors.push("Preview did not apply the requested system theme");
      }
      await inspect("files");
      await page.getByText(messages.artifact_membership, { exact: true }).click();
      await inspect("membership");
      await button(messages.artifact_stopSharing).click();
      await page.locator("dialog[open]").waitFor();
      await inspect("stop sharing");
      await page.keyboard.press("Escape");
      await page.locator("dialog[open]").waitFor({ state: "detached" });
      const choice = page.locator('input[type="radio"]').first();
      await choice.locator("xpath=ancestor::details/summary").click();
      await choice.check();
      await inspect("versions");
      await button(messages.artifact_reviewVersion).click();
      await page.locator("dialog[open]").waitFor();
      await inspect("confirm version");
      await page.keyboard.press("Escape");
      await page.locator("dialog[open]").waitFor({ state: "detached" });
      const file = page.getByRole("textbox", { name: messages.artifact_path, exact: true });
      await file.fill("keyboard-test.txt");
      await file.press("Enter");
      await page.getByText("keyboard-test.txt", { exact: true }).waitFor();
      await inspect("track file");
      // The Windows setup program's screen, before and after installing.
      await page.goto(`${url}setup`);
      await page.getByRole("heading", { name: messages.setup_installTitle }).waitFor();
      await inspect("setup");
      await button(messages.setup_install).click();
      await page.getByRole("heading", { name: messages.setup_doneTitle }).waitFor();
      await inspect("setup done");
      // A reduced-motion theme change must apply foreground and background together.
      const transitioning = await page.evaluate(() => {
        document.documentElement.classList.toggle("dark");
        return document.getAnimations().some((animation) => animation instanceof CSSTransition);
      });
      if (transitioning) errors.push("Theme transition with reduced motion enabled");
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
