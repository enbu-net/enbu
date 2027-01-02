import { checkScreens } from "./a11y.mjs";
// Exercise cancellation through the native bridge, including a second device.
import assert from "node:assert/strict";
import { spawn } from "node:child_process";
import { readFile, mkdir } from "node:fs/promises";
import { resolve, join, extname } from "node:path";
import { createInterface } from "node:readline";
import { createRequire } from "node:module";
const require = createRequire(resolve("web/package.json"));
const { chromium } = require("playwright");
const bin = resolve(".tmp/next/gui-test" + (process.platform === "win32" ? ".exe" : "")),
  out = resolve(".tmp/next/screens");
await mkdir(out, { recursive: true });
const cli = spawn(bin, ["-test.run=^TestReviewBridge$"], { stdio: ["pipe", "pipe", "inherit"] });
const completed = new Promise((r) => cli.once("exit", r));
const lines = createInterface({ input: cli.stdout })[Symbol.asyncIterator]();
async function request(data) {
  cli.stdin.write(data + "\n");
  const line = await lines.next();
  assert.ok(!line.done);
  return line.value;
}
const observe = async () => JSON.parse(await request("@observe"));
let browser;
try {
  browser = await chromium.launch({
    headless: true,
    executablePath: process.env.ENBU_A11Y_CHROMIUM || undefined,
  });
  const context = await browser.newContext({ locale: "ja-JP", viewport: { width: 980, height: 680 } });
  const page = await context.newPage();
  page.setDefaultTimeout(25000);
  const errors = [];
  page.on("pageerror", (e) => errors.push(e.message));
  await page.addInitScript(() => {
    const orig = window.setInterval;
    window.setInterval = (func, ms, ...args) => {
      if (ms === 30000) {
        window.tick = func;
        return 1;
      }
      return orig(func, ms, ...args);
    };
  });
  const responses = [];
  await page.exposeFunction("interrupt", () => {
    cli.stdin.write("@cancel\n");
  });
  await page.exposeFunction("bridge", async (data) => {
    const action = JSON.parse(data).action;
    const raw = await request(data);
    const r = JSON.parse(raw);
    responses.push({
      action,
      ok: r.ok,
      code: r.code,
      message: r.message,
      count: r.view?.files?.length,
    });
    return raw;
  });
  await page.context().route("**/*", async (route) => {
    const { origin, pathname } = new URL(route.request().url());
    if (origin !== "https://enbu.test") return route.abort();
    if (pathname === "/wails/runtime.js")
      return route.fulfill({
        contentType: "text/javascript",
        body: "export const Call={ByName:(name,data)=>name.endsWith('.Cancel')?window.interrupt():window.bridge(data)},Events={On:()=>{}}",
      });
    if (pathname === "/favicon.ico") return route.fulfill({ status: 204 });
    const file =
      pathname === "/brand.png"
        ? resolve("assets/icon.png")
        : resolve("cmd/enbu-next/ui", pathname === "/" ? "index.html" : pathname.slice(1));
    const types = {
      ".js": "text/javascript",
      ".html": "text/html; charset=utf-8",
      ".css": "text/css",
      ".png": "image/png",
    };
    return route.fulfill({ body: await readFile(file), contentType: types[extname(file)] });
  });
  const click = (name) => page.getByRole("button", { name, exact: true }).click();
  const check = await checkScreens(page);
  const shot = async (name) => {
    await page.screenshot({ path: join(out, name + ".png") });
    await check(name);
  };
  const tick = () => page.evaluate(() => window.tick());
  const rows = () => page.locator("#rows .filename").count();
  await page.goto("https://enbu.test/");
  await page.getByRole("button", { name: /^共有スペースを開く/ }).click();
  await page.locator("#store").fill("s3://example/team");
  await click("開く");
  await click("ファイルを共有");
  await request("@stopUpload");
  await click("共有する");
  await page.getByRole("button", { name: "一時停止する" }).waitFor();
  await shot("upload-button");
  await click("一時停止する");
  await page.getByText(/送信状況.*必要なファイル/).waitFor();
  await shot("upload-stopped");
  const paused = await observe();
  assert.equal(paused.files, 0);
  assert.equal(responses.find((r) => r.action === "upload").code, "paused");
  for (let i = 0; i < 3; i++) await tick();
  assert.equal((await observe()).files, 0, "background work published a paused file");
  await click("送信状況");
  await page.getByRole("button", { name: /^会議資料.txt/ }).click();
  await page.getByRole("button", { name: /同じ変更を再送/ }).click();
  await page.getByText("再送しました。", { exact: true }).waitFor();
  assert.equal((await observe()).files, 1, "manual retry failed");
  await shot("upload-after");
  await click("メンバー");
  await click("田中 の権限を変更");
  await page.getByRole("button", { name: /「編集可」に変更/ }).click();
  await request("@stopRole");
  await click("変更する");
  await page.getByRole("button", { name: "中断する" }).waitFor();
  await shot("role-button");
  await click("中断する");
  await page.locator("#busy").waitFor({ state: "hidden" });
  const old = await observe();
  assert.equal(old.role, "reader");
  await page.locator("#error").filter({ hasText: /中断/ }).waitFor();
  await shot("role-stopped");
  await click("キャンセル");
  await click("最新の状態を確認");
  await page.getByText("最新の状態を確認しました。").waitFor();
  assert.equal((await observe()).role, "reader", "interrupted permission was published");
  await tick();
  assert.equal((await observe()).role, "reader");
  await shot("role-after");
  await click("田中 の権限を変更");
  await page.getByRole("button", { name: /「編集可」に変更/ }).click();
  await click("変更する");
  await page.locator("#panel").waitFor({ state: "hidden" });
  assert.equal((await observe()).role, "writer");
  await click("共有ファイル");
  await page.locator("#sort").selectOption("size");
  await page.locator("h1").click();
  const n = responses.length;
  await request("@remote");
  for (let i = 0; i < 30; i++) await tick();
  const before = await rows();
  const got = responses.slice(n).filter((r) => r.action === "status" && r.count === 2).length;
  const actual = await observe();
  assert.ok(got > 0 && before === 2 && actual.files === 2, "new file missing in size sort");
  assert.equal(await page.locator("#sort").inputValue(), "size");
  assert.deepEqual(await page.locator("#rows .filename > span").allTextContents(), [
    "会議資料.txt",
    "追加資料.txt",
  ]);
  await shot("sorted-refreshed");
  await request("@repeated");
  await click("最新の状態を確認");
  await page.getByText("座席表.csv", { exact: true }).waitFor();
  await click("ファイルを共有");
  await page.getByText("変更を別々に残せます").waitFor();
  assert.equal(await page.locator("#panel .preview").count(), 0);
  await page.locator("#panel .compare summary").click();
  const originals = await page.locator("#panel .compare pre").allTextContents();
  assert.deepEqual(originals, ["1\n0\n1\n0\n", "0\n0\n0\n1\n", "1\n0\n0\n0\n"]);
  await page.setViewportSize({ width: 1024, height: 1080 });
  await shot("positional");
  await click("キャンセル");
  await request("@many");
  await click("最新の状態を確認");
  await page.getByText("12 台の端末がアクセスできます").waitFor();
  await click("設定");
  await page.getByText("接続情報", { exact: true }).click();
  const device = await page.locator("article details code").last().textContent();
  assert.equal(device.length, 64);
  await click("共有ファイル");
  await click("ファイルを共有");
  await page.locator(".audience summary").click();
  await page.locator("#findMember").fill(device);
  const full = await page.locator(".audience li:visible").count();
  await shot("full-device-id");
  await page.locator("#findMember").fill(device.slice(0, 16));
  const short = await page.locator(".audience li:visible").count();
  assert.equal(full, 1);
  assert.equal(short, 1);
  assert.equal(await page.locator(".audience li").count(), 12);
  await page.getByText(/検索しても共有先は変わりません/).waitFor();

  await click("キャンセル");
  await click("メンバー");
  await page.locator("#memberFilter").fill(device);
  assert.equal(await page.locator("#memberList [data-device]:visible").count(), 1);
  await click("共有ファイル");
  await click("まとめて共有・保存");
  await page.getByRole("button", { name: /^フォルダーを共有/ }).click();
  await page.locator("#panel").getByText("配布用/資料/手順.txt").waitFor();
  assert.equal(await page.locator("#panel").getByText(".private").count(), 0);
  await shot("folder");
  await click("まとめて共有");
  await page.locator("#rows .filename").filter({ hasText: "配布用/資料/手順.txt" }).click();
  await click("名前を変更");
  await page.locator("#newFile").fill("資料/説明.txt");
  await click("名前を変更");
  await page.getByText("資料/説明.txt", { exact: true }).waitFor();
  // Moving back and forth reuses names left behind by a rename. Each one
  // needs its own confirmation before the deletion can no longer be undone.
  const live = (name) => page.locator("#rows .filename").filter({ hasText: name });
  for (const [from, to] of [
    ["資料/説明.txt", "配布用/資料/手順.txt"],
    ["配布用/資料/手順.txt", "資料/説明.txt"],
  ]) {
    await live(from).click();
    await click("名前を変更");
    await page.locator("#newFile").fill(to);
    await click("名前を変更");
    await page.locator("#panel").getByText("削除済みの名前を使いますか").waitFor();
    await click("この名前を使う");
    await page.locator("#panel").waitFor({ state: "hidden" });
  }
  await click("設定");
  await click("環境名の変更・利用停止");
  await page.locator("#envLabel").fill("チーム資料");
  await page.locator("#archive").check();
  await click("変更を保存");
  await page.locator(".role").filter({ hasText: "利用停止中" }).waitFor();
  await click("共有ファイル");
  assert.equal(await page.locator("[data-do=choose]").count(), 0);
  await page.locator("aside .space").click();
  await click("新しい環境を作る");
  await page.locator("#label").fill("設計");
  await click("作成する");
  await page.locator("aside .space").filter({ hasText: "設計" }).click();
  await page.getByText("複数の環境を一緒に見る").click();
  await page.locator("#scopes input:not(:checked)").check();
  await click("選んだ環境を見る");
  await page.locator("#terms").fill("説明");
  await click("検索");
  await page.locator("#combined input").first().check();
  assert.equal(await page.locator("#combined input").count(), 1);
  await shot("overview");
  await click("選んだファイルを保存");
  await page.locator("#toast").filter({ hasText: "1 件を保存しました" }).waitFor();
  console.log(
    "PASS: member search, folder preview, rename, read-only archive, combined environment list and export",
  );
  // Check recovery guidance at capacity and paused moves with synthetic
  // local states. Environment lookup still goes to the Go session.
  const help = await page.evaluate(async () => {
    const { model, call, close } = await import("/common.js");
    const { settings } = await import("/more.js");
    const { draft } = await import("/transfers.js");
    const original = model.view;
    const { environments } = await call("environments");
    const source = environments.find((e) => e.id !== original.environment.id);
    const pending = [{ confirmed: "0", scope: source.id, moveFrom: "旧名", name: "新名" }];
    try {
      model.view = { ...original, pending, guardians: ["a", "b", "c", "d"] };
      const full = settings();
      const forRole = (role, archived = false) => {
        model.view.environment = { ...source, role, archived };
      };
      const instruction = async () => {
        await draft(0);
        const panel = document.querySelector("#panel");
        const result = { switchTo: panel.querySelector("[data-do=switchTo]")?.dataset.id, text: panel.innerText };
        close();
        return result;
      };
      const other = await instruction();
      forRole("owner", true);
      const archived = await instruction();
      forRole("reader");
      const reader = await instruction();
      forRole("writer");
      const writer = await instruction();
      forRole("recovery");
      return { full, recovery: settings(), other, archived, reader, writer, id: source.id };
    } finally {
      model.view = original;
    }
  });
  assert.match(help.full, /復旧端末は4台まで/);
  assert.doesNotMatch(help.full, /data-do="inviteRecovery"/);
  assert.match(help.recovery, /交代する端末を管理者と確認/);
  assert.equal(help.other.switchTo, help.id);
  assert.match(help.other.text, /切り替え/);
  for (const view of [help.archived, help.reader]) {
    assert.doesNotMatch(view.text, /「名前を変更」を選び/);
    assert.match(view.text, /送信できません/);
  }
  assert.match(help.writer.text, /旧名.*名前を変更.*新名/);
  console.log("PASS: rename resumption uses the original environment and recovery guidance respects capacity");
  assert.deepEqual(errors, []);
  console.log(
    "PASS: pause until explicit retry, cancelled permission, sorted live refresh, ambiguous rows and complete device ID",
  );
} finally {
  cli.stdin.end();
  await browser?.close();
  const code = await completed;
  assert.equal(code, 0);
}
