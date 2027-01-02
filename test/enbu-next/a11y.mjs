// Run axe on a separate copy so its contrast measurements do not modify
// the application or depend on relaxing the application's script policy.
import assert from "node:assert/strict";
import { createRequire } from "node:module";
import { writeFile } from "node:fs/promises";
const require = createRequire(new URL("../../web/package.json", import.meta.url));
const expected = [
  "welcome", "files", "conflict", "merge", "audience", "offline", "compact", "settings",
  "remove", "quota", "upload-button", "upload-stopped", "upload-after", "role-button",
  "role-stopped", "role-after", "sorted-refreshed", "positional", "full-device-id", "folder", "overview",
];
const completed = new Set();
const failures = [];
const report = ".tmp/next/screens.json";
await writeFile(report, "[]\n");

export async function checkScreens(page) {
  const audit = await page.context().newPage();
  let captured;
  await audit.route("https://enbu.test/snapshot.html", (route) =>
    route.fulfill({ body: captured, contentType: "text/html; charset=utf-8" }),
  );
  return async (name) => {
    assert.equal(completed.has(name), false, "duplicate screen " + name);
    assert.ok(
      await page.evaluate(() => document.documentElement.scrollWidth <= window.innerWidth),
      name + " overflow",
    );
    captured = await page.evaluate(() => {
      const doc = document.documentElement.cloneNode(true);
      doc.querySelectorAll("meta[http-equiv],script").forEach((el) => el.remove());
      return "<!doctype html>" + doc.outerHTML;
    });
    await audit.setViewportSize(page.viewportSize());
    await audit.goto("https://enbu.test/snapshot.html");
    await audit.addScriptTag({ path: require.resolve("axe-core/axe.min.js") });
    const found = await audit.evaluate(async () => {
      const result = await window.axe.run({
        runOnly: { type: "tag", values: ["wcag2a", "wcag2aa", "wcag21a", "wcag21aa"] },
      });
      return result.violations.map((v) => [v.id, v.nodes.map((n) => n.target)]);
    });
    if (found.length) failures.push({ name, found });
    completed.add(name);
  };
}

export async function finishChecks() {
  assert.deepEqual(failures, []);
  assert.deepEqual([...completed].sort(), [...expected].sort());
  await writeFile(report, JSON.stringify([...completed], null, 2) + "\n");
  console.log("PASS: " + completed.size + " accessibility checks", [...completed].join(", "));
}
