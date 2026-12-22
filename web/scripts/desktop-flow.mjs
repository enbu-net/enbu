import assert from "node:assert/strict";
import {
  copyFileSync,
  existsSync,
  mkdirSync,
  mkdtempSync,
  readFileSync,
  readdirSync,
  rmSync,
  unlinkSync,
  writeFileSync,
} from "node:fs";
import { createHash } from "node:crypto";
import { once } from "node:events";
import { resolve } from "node:path";
import { tmpdir } from "node:os";
import { spawn } from "node:child_process";
import { createInterface } from "node:readline";
import { chromium } from "playwright";

// Production entrypoint and real Go RPC, with a test-host transport only.
// Browser paths other than the local app are blocked; no OS picker is asserted.
const cli = process.argv[2];
assert.ok(cli, "pass the test/desktopflow fixture executable");
const dist = resolve(import.meta.dirname, "../dist");
assert.ok(
  existsSync(resolve(dist, "index.html")),
  "build the production Desktop bundle before testing",
);
const en = JSON.parse(readFileSync(new URL("../messages/en.json", import.meta.url), "utf8"));
const root = mkdtempSync(resolve(tmpdir(), "enbu-ordered-dotenv-"));
const exe = process.env.ENBU_A11Y_CHROMIUM || undefined;
const format = (label, vals) =>
  Object.entries(vals).reduce((s, [k, v]) => s.replace("{" + k + "}", v), label);
const snapshots = (dir) => {
  const rev = resolve(dir, "revisions");
  return existsSync(rev)
    ? readdirSync(rev)
        .toSorted()
        .map((p) => [
          p,
          createHash("sha256")
            .update(readFileSync(resolve(rev, p)))
            .digest("hex"),
        ])
    : [];
};
const activeCopies = (repo) =>
  readdirSync(repo).filter((f) => /^\.enbu-dotenv-[a-f0-9]{16}$/.test(f));
const deadline = async (test, what, wait = 6000) => {
  const until = Date.now() + wait;
  do {
    const value = await test();
    if (value) return value;
    await new Promise((done) => setTimeout(done, 50));
  } while (Date.now() < until);
  throw Error("Timed out: " + what);
};
function sidecar(dir, repo) {
  const p = spawn(cli, [dir], {
    cwd: repo,
    env: {
      PATH: "/usr/bin:/bin",
      HOME: dir,
      DBUS_SESSION_BUS_ADDRESS: "unix:path=" + dir + "/no-bus",
    },
  });
  let seq = 0;
  const pending = new Map(),
    calls = [],
    stderr = [];
  p.stderr.on("data", (x) => stderr.push(x));
  createInterface({ input: p.stdout }).on("line", (line) => {
    const msg = JSON.parse(line);
    const done = pending.get(msg.id);
    if (done) {
      pending.delete(msg.id);
      done(msg);
    }
  });
  const exit = once(p, "exit");
  return {
    calls,
    rpc: (method, params = []) => {
      calls.push(method);
      return new Promise((ok, fail) => {
        const id = ++seq;
        const timeout = setTimeout(() => {
          pending.delete(id);
          fail(Error("RPC timeout: " + method));
        }, 6000);
        pending.set(id, (res) => {
          clearTimeout(timeout);
          ok(res);
        });
        p.stdin.write(JSON.stringify({ jsonrpc: "2.0", id, method, params }) + "\n");
      });
    },
    close: async () => {
      p.stdin.end();
      const [code] = await exit;
      assert.equal(code, 0, Buffer.concat(stderr).toString());
    },
  };
}
async function result(proc, method, args) {
  const x = await proc.rpc(method, args);
  assert.equal(x.error, undefined, method + ": " + (x.error?.data?.code ?? ""));
  return x.result;
}
async function mount(browserProfile, app) {
  const ctx = await chromium.launchPersistentContext(browserProfile, {
    executablePath: exe,
    locale: "en-US",
    viewport: { width: 690, height: 550 },
  });
  const page = ctx.pages()[0] ?? (await ctx.newPage());
  page.setDefaultTimeout(5000);
  await ctx.addInitScript(() => localStorage.setItem("PARAGLIDE_LOCALE", "en"));
  await ctx.route("**/*", async (route) => {
    const u = new URL(route.request().url());
    if (u.origin !== "http://127.0.0.1") return route.abort();
    if (u.pathname === "/wails/runtime") {
      const args = route.request().postDataJSON()?.args;
      if (!args?.methodName) return route.fulfill({ json: null });
      const r = await app.rpc(args.methodName.split(".").at(-1), args.args);
      return route.fulfill(
        r.error
          ? {
              status: 500,
              json: {
                kind: "RuntimeError",
                message: "fixture application error",
                cause: r.error.data,
              },
            }
          : { json: r.result ?? null },
      );
    }
    if (u.pathname === "/" || u.pathname.startsWith("/assets/")) {
      return route.fulfill({
        path: resolve(dist, "." + (u.pathname === "/" ? "/index.html" : u.pathname)),
      });
    }
    return route.fulfill({ status: 404, body: "" });
  });
  await page.goto("http://127.0.0.1/");
  await page.getByRole("heading", { name: en.artifact_title, exact: true }).waitFor();
  return [ctx, page];
}

async function run(choice) {
  const home = resolve(root, choice),
    repo = resolve(home, "repo"),
    data = resolve(home, "profile"),
    storage = resolve(home, "store"),
    web = resolve(home, "webview"),
    path = resolve(repo, ".env");
  [repo, data, storage].forEach((x) => mkdirSync(x, { recursive: true }));
  const original = "# original\r\nCOLOR=blue\r\nKEEP=old\r\nREMOVE=gone\r\n";
  const external =
    "# changed layout\r\nCOLOR=green\r\nKEEP=new\r\nREMOVE=gone\r\nDISK_ONLY=external\r\n";
  const predicted =
    external
      .replace("COLOR=green", choice === "draft" ? "COLOR=red" : "COLOR=green")
      .replace("REMOVE=gone\r\n", "") + 'EXTRA="added"\r\n';
  writeFileSync(path, original, { mode: 0o600 });
  let app = sidecar(data, repo),
    ctx,
    page;
  const button = (name) => page.getByRole("button", { name, exact: true });
  const inp = (number) =>
    page.getByRole("textbox", { name: format(en.dotenv_value, { number }), exact: true });
  const idle = () =>
    page
      .locator('[aria-busy="false"]')
      .filter({
        has: page.getByRole("heading", { name: en.artifact_title, exact: true }),
      })
      .waitFor();
  const clickRPC = async (label, method) => {
    const response = page.waitForResponse((r) => {
      if (new URL(r.url()).pathname !== "/wails/runtime" || r.request().method() !== "POST")
        return false;
      return r.request().postDataJSON()?.args?.methodName?.split(".").at(-1) === method;
    });
    await button(label).click();
    assert.equal((await response).ok(), true, "real RPC " + method);
    await idle();
  };

  const visibleCandidateCount = async (n) =>
    deadline(
      async () => {
        const rows = (await result(app, "GetArtifacts", [repo, scope])).files ?? [];
        return rows.length === 1 && rows[0].versions === n && rows[0];
      },
      "one stored artifact with " + n + " visible candidates",
    );
  let scope;
  try {
    await result(app, "initialize");
    assert.deepEqual((await result(app, "GetAuthStatus")).accounts ?? [], []);
    await result(app, "SelectRepository", [repo]);
    await result(app, "InitArtifact", [repo, "local://" + storage]);
    scope = (await result(app, "GetRepoStatus")).artifact;
    assert.ok(scope);
    [ctx, page] = await mount(web, app);
    await page.getByRole("textbox", { name: en.artifact_path, exact: true }).fill(".env");
    await button(en.artifact_add).click();
    await button(en.dotenv_edit).waitFor();
    await clickRPC(en.artifact_push, "PushArtifacts");
    const row = await visibleCandidateCount(1);
    const priorHistory = await result(app, "GetArtifactHistory", [repo, scope, row.id]);
    assert.equal(priorHistory.versions.length, 1);
    const before = snapshots(storage);
    assert.ok(before.length > 0);

    await button(en.dotenv_edit).click();
    const dialog = page.getByRole("dialog");
    await dialog.waitFor();
    assert.equal(await dialog.locator("textarea").count(), 0);
    await button(format(en.dotenv_showValue, { number: 1 })).click();
    assert.equal(await inp(1).inputValue(), "blue");
    await inp(1).fill("red");
    await button(format(en.dotenv_remove, { number: 3 })).click();
    await button(en.dotenv_add).click();
    await page
      .getByRole("textbox", { name: format(en.dotenv_key, { number: 3 }), exact: true })
      .fill("EXTRA");
    await inp(3).fill("added");
    writeFileSync(path, external);
    await button(en.dotenv_save).click();
    await page.getByText(en.error_dotenv_changed, { exact: true }).waitFor();
    assert.equal(await inp(1).inputValue(), "red");
    assert.deepEqual(activeCopies(repo), []);
    assert.equal(readFileSync(path, "utf8"), external);
    assert.deepEqual(snapshots(storage), before);

    await button(en.dotenv_compare).click();
    const update = button(en.dotenv_updateDraft);
    assert.equal(await update.isDisabled(), true);
    for (const [key, side] of [
      ["COLOR", choice],
      ["KEEP", "file"],
      ["REMOVE", "draft"],
      ["EXTRA", "draft"],
      ["DISK_ONLY", "file"],
    ]) {
      const group = dialog.getByRole("group", { name: key, exact: true });
      const option = group.getByRole("radio", {
        name: new RegExp(side === "draft" ? "^Draft: " : "^Current file: "),
      });
      await option.check();
    }
    await update.click();
    await button(en.dotenv_save).waitFor();
    assert.deepEqual(activeCopies(repo), []);
    assert.deepEqual(snapshots(storage), before);
    await button(en.dotenv_save).click();
    await page.getByText(/^Saved \.enbu-dotenv-/).waitFor();
    const names = activeCopies(repo);
    assert.equal(names.length, 1);
    const saved = resolve(repo, names[0]);
    assert.equal(readFileSync(saved, "utf8"), predicted);
    assert.equal(readFileSync(path, "utf8"), external);
    assert.deepEqual(snapshots(storage), before);
    assert.equal(app.calls.filter((x) => x === "PushArtifacts").length, 1);

    await button(en.dotenv_done).click();
    await dialog.waitFor({ state: "hidden" });
    await ctx.close();
    ctx = null;
    await app.close();
    app = sidecar(data, repo);
    await result(app, "initialize");
    assert.deepEqual((await result(app, "GetAuthStatus")).accounts ?? [], []);
    assert.equal((await result(app, "GetRepoStatus")).path, repo);
    [ctx, page] = await mount(web, app);
    await idle();
    await visibleCandidateCount(1);
    assert.deepEqual(snapshots(storage), before);
    assert.equal(readFileSync(saved, "utf8"), predicted);
    await button(en.dotenv_edit).click();
    await button(format(en.dotenv_showValue, { number: 1 })).click();
    assert.equal(await inp(1).inputValue(), "green");
    await button(en.artifact_cancel).click();
    await page.getByRole("dialog").waitFor({ state: "hidden" });
    copyFileSync(saved, path); // explicit external user action, not performed by the renderer.
    await clickRPC(en.artifact_push, "PushArtifacts");
    const history = await deadline(async () => {
      const h = await result(app, "GetArtifactHistory", [repo, scope, row.id]);
      return h.versions.length === 2 && h;
    }, "two durable versions in actual shared store history");
    assert.equal(history.versions[1].commit, priorHistory.versions[0].commit);
    assert.notDeepEqual(snapshots(storage), before);
    assert.equal(readFileSync(path, "utf8"), predicted);

    await button(en.artifact_historyTitle).click();
    const historyDialog = page.getByRole("dialog", { name: en.artifact_historyTitle });
    await historyDialog
      .getByRole("combobox", { name: en.artifact_historySharedFile })
      .selectOption({ label: ".env" });
    await historyDialog.getByRole("button", { name: en.artifact_historyShow }).click();
    const historyList = historyDialog.getByRole("list", { name: en.artifact_historyTitle });
    await historyList.waitFor();
    const rows = historyList.getByRole("listitem");
    assert.equal(await rows.count(), 2);
    assert.ok((await rows.first().textContent()).includes(history.versions[0].commit));
    assert.ok((await rows.last().textContent()).includes(history.versions[1].commit));
    await historyDialog.getByRole("button", { name: en.common_close, exact: true }).click();

    unlinkSync(path); // synthetic clean checkout of the version just published.
    await button(en.artifact_refresh).click();
    await clickRPC(en.artifact_pull, "PullArtifact");
    await deadline(
      () => existsSync(path) && readFileSync(path, "utf8") === predicted,
      "restored exact published bytes",
    );
    await visibleCandidateCount(1);
    console.log(
      choice +
        ": conflict + guarded draft choices, no copy until explicit save, no shared write, restart, explicit publish/history order, and exact restore PASS",
    );
  } finally {
    await ctx?.close();
    await app.close();
  }
}
try {
  for (const choice of ["draft", "file"]) await run(choice);
} finally {
  rmSync(root, { recursive: true, force: true });
}
