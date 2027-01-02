import { checkScreens, finishChecks } from "./a11y.mjs";
// Exercise the bundled UI against a real Go session. Only the webview
// transport and the two native pickers are substituted. No HTTP server.
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { mkdtemp, readFile, rm, writeFile, mkdir } from "node:fs/promises";
import { tmpdir } from "node:os";
import { resolve, join, extname } from "node:path";
import { createInterface } from "node:readline";
import { createRequire } from "node:module";
const require = createRequire(new URL("../../web/package.json", import.meta.url));
const { chromium } = require("playwright");
const bin = resolve(".tmp/next/gui-test" + (process.platform === "win32" ? ".exe" : ""));
const dir = await mkdtemp(join(tmpdir(), "enbu-screen-"));
const out = resolve(".tmp/next/screens");
await mkdir(out, { recursive: true });
const src = join(dir, "手順書.bin"),
  dest = join(dir, "保存.bin");
const payload = Buffer.from([255, 0, 10, 13, 128, 3]);
await writeFile(src, payload);
const cli = spawn(bin, ["-test.run=^TestGUIBridge$"], {
  cwd: dir,
  stdio: ["pipe", "pipe", "inherit"],
});
const completed = new Promise((resolve) => cli.once("exit", (code) => resolve(code)));
const lines = createInterface({ input: cli.stdout })[Symbol.asyncIterator]();
const errors = [];
let browser;
try {
  browser = await chromium.launch({
    executablePath: process.env.ENBU_A11Y_CHROMIUM || undefined,
    headless: true,
  });
  const context = await browser.newContext({
    locale: "ja-JP",
    viewport: { width: 1100, height: 754 },
  });
  const page = await context.newPage();
  page.setDefaultTimeout(12000);
  page.on("pageerror", (e) => errors.push(e.message));
  page.on("console", (m) => {
    if (m.type() === "error") errors.push(m.text());
  });
  // Trigger the real periodic callback deterministically. Hold one request
  // open and fail the next one before allowing Go to finish the update.
  await page.addInitScript(() => {
    const original = window.setInterval;
    window.setInterval = (fn, ms, ...args) => {
      if (ms !== 30000) return original(fn, ms, ...args);
      window.tick = fn;
      return 1;
    };
  });
  const calls = [];
  let interrupt;
  let paused = false;
  let quota = false;
  let incomplete = false;
  let largeInbox = false;
  let latest;
  await page.exposeFunction("interrupt", () => interrupt?.());
  await page.exposeFunction("bridge", async (data) => {
    const op = JSON.parse(data);
    calls.push(op);
    if (op.action === "role" && largeInbox) {
      largeInbox = false;
      return JSON.stringify({ ok: false, code: "review_required", count: 12, id: "01".repeat(32) });
    }
    if (op.action === "role" && incomplete) {
      incomplete = false;
      return JSON.stringify({ ok: false, code: "incomplete" });
    }
    if (op.action === "maintain" && paused) {
      await new Promise((resolve) => {
        interrupt = resolve;
      });
      interrupt = undefined;
      paused = false;
      return JSON.stringify({ ok: false, code: "cancelled" });
    }
    if (op.action === "maintain" && quota) {
      quota = false;
      return JSON.stringify({ ok: false, code: "full" });
    }
    cli.stdin.write(data + "\n");
    const line = await lines.next();
    assert.ok(!line.done);
    latest = JSON.parse(line.value).view || latest;
    return line.value;
  });
  await page.context().route("**/*", async (route) => {
    const { origin, pathname } = new URL(route.request().url());
    if (origin !== "https://enbu.test") return route.abort();
    if (pathname === "/wails/runtime.js")
      return route.fulfill({
        contentType: "text/javascript",
        body: "export const Call={ByName:(name,data)=>name.endsWith('.Cancel')?window.interrupt():window.bridge(data)}, Events={On:()=>{}}",
      });
    let path = pathname === "/" ? "index.html" : pathname.slice(1);
    if (path === "brand.png") path = "../../../assets/icon.png";
    if (path === "favicon.ico") return route.fulfill({ status: 204 });
    const file = resolve("cmd/enbu-next/ui", path);
    const types = {
      ".html": "text/html; charset=utf-8",
      ".js": "text/javascript",
      ".css": "text/css",
      ".png": "image/png",
    };
    return route.fulfill({ body: await readFile(file), contentType: types[extname(file)] });
  });
  await page.goto("https://enbu.test/");
  const check = await checkScreens(page);
  const click = (name) => page.getByRole("button", { name, exact: true }).click();
  const snapshot = async (name) => {
    await page.locator("#toast:empty").waitFor({ state: "attached" });
    await page.screenshot({ path: join(out, name + ".png"), fullPage: true });
    await check(name);
  };
  await page.getByRole("heading", { name: "はじめましょう" }).waitFor();
  assert.doesNotMatch(await page.locator("body").innerText(), /お試し|サンプルを開く|設定ファイルを組み合わせる/);
  await snapshot("welcome");
  const openSpace = page.getByRole("button", { name: /^共有スペースを開く/ });
  assert.equal(await page.locator(".paths button").count(), 3);
  await openSpace.click();
  await page.locator("#store").fill("s3://example/team?endpoint=https://minio.example");
  await page.getByText("https://minio.example", { exact: true }).waitFor();
  await page.locator("#systemKeys").check();
  await page.locator("#store").fill("s3://example/team");
  assert.equal(await page.locator("#endpointConsent").isVisible(), false);
  await click("開く");
  await page.getByText("議事録.txt", { exact: true }).waitFor();
  await snapshot("files");
  await click("打ち合わせ.txt の詳細");
  await snapshot("conflict");
  await page.getByRole("button", { name: /変更をまとめてみる/ }).click();
  assert.equal(await page.locator(".preview").textContent(), "集合　10時\n場所　東口の時計台\n");
  await snapshot("merge");
  await click("この内容で共有");
  await page.getByText("変更をまとめました。").waitFor();
  await click("ファイルを共有");
  await page.getByText("共有先を確認", { exact: true }).waitFor();
  const recipients = await page.locator(".audience li").allTextContents();
  assert.equal(recipients.length, 2);
  assert.ok(recipients.some((item) => item.includes("田中") && item.includes("閲覧のみ")));
  await snapshot("audience");
  await click("共有する");
  await page.getByText("手順書.bin", { exact: true }).waitFor();
  await click("送信状況");
  await page.getByRole("button", { name: /^手順書.bin/ }).click();
  await page.getByRole("button", { name: /^下書きを保存/ }).waitFor();
  assert.equal(await page.locator("#panel input").count(), 0);
  await click("閉じる");
  await click("共有ファイル");
  await click("手順書.bin を保存");
  await page.getByText("ファイルを保存しました。").waitFor();
  assert.deepEqual(await readFile(dest), payload);
  await click("ファイルを共有");
  await click("キャンセル");
  await page.locator("#query").fill("手順");
  assert.equal(await page.locator("#rows .file").count(), 1);
  await page.locator("#query").fill("");
  await click("手順書.bin の詳細");
  await click("共有から削除");
  await click("削除する");
  await page.getByText("削除済み", { exact: true }).waitFor();
  await click("手順書.bin の詳細");
  await page.getByRole("button", { name: /削除を元に戻す/ }).click();
  await click("元に戻す");
  await page.getByText("削除を元に戻しました。").waitFor();
  await page.getByRole("button", { name: "手順書.bin を保存", exact: true }).waitFor();
  await rm(src);
  const local = join(dir, "議事録.txt");
  await writeFile(local, "開始　10時\n会場　本社\n");
  await click("ファイルを共有");
  await page.getByText("保存したあとに変更がありました").waitFor();
  assert.equal(await page.locator(".preview").textContent(), "開始　10時\n会場　大阪支社\n");
  await snapshot("offline");
  await page.locator(".compare summary").click();
  assert.deepEqual(await page.locator(".compare pre").allTextContents(), [
    "開始　10時\n会場　本社\n",
    "開始　9時\n会場　大阪支社\n",
    "開始　9時\n会場　本社\n",
  ]);
  await page.locator(".compare summary").click();
  await page.setViewportSize({ width: 640, height: 480 });
  assert.ok(
    await page
      .locator("#panel footer")
      .evaluate((el) => el.getBoundingClientRect().bottom <= innerHeight),
  );
  await page.setViewportSize({ width: 1100, height: 754 });
  await click("この内容で共有");
  await page.getByText("変更をまとめました。").waitFor();
  assert.equal(await readFile(local, "utf8"), "開始　10時\n会場　本社\n");
  await writeFile(local, "開始　11時\n会場　本社\n");
  await click("ファイルを共有");
  assert.equal(await page.locator(".preview").textContent(), "開始　11時\n会場　大阪支社\n");
  await click("別名で共有");
  await page.locator("#copy").fill("発表用.txt");
  await click("別名で共有");
  await page.getByText("発表用.txt", { exact: true }).waitFor();
  await page.setViewportSize({ width: 640, height: 560 });
  await snapshot("compact");
  await click("設定");
  const jargon =
    /データの管理|設定ファイルを組み合わせる|変更を確定|鍵の更新|再暗号化|通信量|計画的|未確定|断片/;
  assert.doesNotMatch(await page.locator("article").textContent(), jargon);
  await snapshot("settings");
  await click("メンバー");
  await page.getByRole("button", { name: /^参加申請を承認/ }).click();
  await page.locator("#label").fill("Aさん");
  await page.locator("#code").fill("Code-1");
  await click("もう1台追加");
  await page.locator("#label2").fill("Bさん");
  await page.locator("#role2").selectOption("writer");
  await page.locator("#code2").fill("Code-1");
  await click("承認内容を確認");
  await page.getByText(/照合コードが重複/).waitFor();
  await page.locator("#code2").fill("Code-2");
  await click("承認内容を確認");
  await page.getByText("2台の参加を承認しますか？").waitFor();
  assert.deepEqual(await page.locator("#panel .role").allTextContents(), ["閲覧のみ", "編集可"]);
  await click("キャンセル");
  assert.ok(!calls.some((o) => o.action === "approve"));
  await click("田中 の権限を変更");
  assert.doesNotMatch(await page.locator("#panel").textContent(), jargon);
  await click("共有をやめる");
  await page.getByRole("heading", { name: "「田中」との共有をやめますか？" }).waitFor();
  const message = await page.locator("#panel").textContent();
  assert.match(message, /保存したファイルは消えません/);
  assert.ok(message.includes(latest.environment.label));
  assert.doesNotMatch(message, jargon);
  assert.equal(await page.locator("#panel details, #panel input").count(), 0);
  await snapshot("remove");
  await click("キャンセル");
  assert.ok(!calls.some((o) => o.action === "role"));
  await click("田中 の権限を変更");
  await click("共有をやめる");
  largeInbox = true;
  await click("共有をやめる");
  await page.getByText(/確認待ちの変更 12 件/).waitFor();
  await click("キャンセル");
  assert.ok(!calls.some((o) => o.action === "emergency-remove"));
  await click("田中 の権限を変更");
  await click("共有をやめる");
  incomplete = true;
  await click("共有をやめる");
  await page.getByText("共有をやめられませんでした").waitFor();
  assert.ok(!calls.some((o) => o.action === "emergency-remove"));
  await click("もう一度確認する");
  paused = true;
  await click("共有をやめる");
  await page.getByText("共有をやめました。").waitFor();
  assert.equal(await page.getByText("田中").count(), 0);
  assert.equal(latest.protection.due, 0);
  assert.ok(latest.protection.active > 0);
  assert.ok(
    !calls.some((o) => ["offboard", "start-rekey", "rekey", "cut", "prune"].includes(o.action)),
  );
  assert.ok(await page.evaluate(() => typeof window.tick === "function"));
  for (let i = 0; i < 100 && !interrupt; i++) await new Promise((r) => setTimeout(r, 50));
  assert.ok(interrupt, "stop sharing did not start automatic maintenance");
  // Wait past the normal busy dialog threshold, then navigate while still busy.
  await new Promise((r) => setTimeout(r, 550));
  assert.equal(await page.locator("dialog[open]").count(), 0);
  await click("設定");
  await page.getByRole("heading", { name: "設定" }).waitFor();
  await click("最新の状態を確認");
  await page.getByText("最新の状態を確認しました。").waitFor();
  assert.equal(paused, false);
  quota = true;
  await page.evaluate(() => window.tick());
  await page.getByText(/自動更新には空き容量が必要/).waitFor();
  await snapshot("quota");
  await page.evaluate(() => window.tick());
  assert.equal(latest.protection.active, 0);
  assert.equal(latest.protection.deferred, 0);
  assert.equal(await page.locator("#syncIssue").isVisible(), false);
  await page.getByRole("button", { name: /環境を切り替える/ }).click();
  await click("新しい環境を作る");
  await page.locator("#label").fill("開発");
  await click("作成する");
  await page.getByText("ファイルはまだありません").waitFor();
  await click("スペースを閉じる");
  await page.locator("#panel footer").getByText("閉じる", { exact: true }).click();
  await openSpace.waitFor();
  assert.deepEqual(errors, []);
  console.log(
    "PASS: native UI assets, Go session, binary round trip, cancellation, filtering, environments, sibling preview & accept, recipient list, undo, stop sharing, background updates, foreground priority, quota recovery, offline review, keep both, draft names",
  );
} finally {
  cli.stdin.end();
  await browser?.close();
  const code = await completed;
  await rm(dir, { recursive: true, force: true });
  assert.equal(code, 0);
}

await import("./review-gui.mjs");
await finishChecks();
