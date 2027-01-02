import { icon } from "./icons.js";
import { Call, Events } from "/wails/runtime.js";
export { icon };
export const $ = (id) => document.getElementById(id);
export const esc = (value) =>
  String(value ?? "").replace(
    /[&<>"']/g,
    (c) => ({ "&": "&amp;", "<": "&lt;", ">": "&gt;", '"': "&quot;", "'": "&#39;" })[c],
  );
export const roles = {
  owner: "管理者",
  writer: "編集可",
  reader: "閲覧のみ",
  recovery: "復旧端末",
};
export const model = { view: null, page: "files", filter: "", dir: "", issue: "", withheld: [] };
export const canEdit = () =>
  !model.view?.environment.archived && ["owner", "writer"].includes(model.view?.environment.role);
export const owner = () => model.view?.environment.role === "owner";
export const brand = `<div class="brand"><img src="/brand.png" alt="">enbu</div>`;
export function size(raw) {
  let n = BigInt(raw),
    unit = 0;
  const units = ["B", "KiB", "MiB", "GiB", "TiB", "PiB", "EiB"];
  while (n >= 10240n && unit < units.length - 1) {
    n /= 1024n;
    unit++;
  }
  return n >= 1024n && unit < units.length - 1
    ? (Number(n) / 1024).toFixed(1) + " " + units[unit + 1]
    : n.toString() + " " + units[unit];
}
export function button(action, label, ico, style = "plain", value = "", visible = label) {
  return `<button type="button" data-do="${action}" data-id="${esc(value)}" class="${style}" title="${esc(label)}" aria-label="${esc(label)}">${ico ? icon(ico, 18) : ""}${style.includes("square") ? "" : "<span>" + esc(visible) + "</span>"}</button>`;
}
export const field = (key, title, hint = "", type = "text", value = "") =>
  `<label>${esc(title)}<input autocomplete="off" id="${key}" type="${type}" value="${esc(value)}" placeholder="${esc(hint)}" spellcheck="false"></label>`;
// Only for display. The program parses and checks the address again.
export function endpointOf(store) {
  try {
    return new URL(store).searchParams.get("endpoint") || "";
  } catch {
    return "";
  }
}
export const endpointConsent = () =>
  '<div id="endpointConsent" hidden><p class="alert">Amazon 以外の接続先です。管理者に確認した接続先か確かめてください。</p><code id="endpointName"></code>' +
  '<label class="retain"><input type="checkbox" id="systemKeys">キーを入力せず、この端末の AWS 設定をこの接続先に使う</label></div>';
export function showEndpoint(...stores) {
  const names = [...new Set(stores.map(endpointOf).filter(Boolean))];
  const name = names.join(" / ");
  // A changed destination needs a new decision.
  if ($("endpointName").textContent !== name) $("systemKeys").checked = false;
  $("endpointName").textContent = name;
  $("endpointConsent").hidden = !name;
}
export const systemKeys = () => !$("endpointConsent").hidden && $("systemKeys").checked;
export const text = (id) => $(id)?.value.trim() || "";
export const note = (t) => `<p class="note">${esc(t)}</p>`;
export const row = (act, title, ico, tail = "", id = "") =>
  `<button type="button" data-do="${act}" data-id="${esc(id)}" class="row">${icon(ico)}<span>${esc(title)}${tail ? "<small>" + esc(tail) + "</small>" : ""}</span>${icon("right", 16)}</button>`;
export const actions = {};
let timer,
  callback,
  pending = false;
export function notify(msg) {
  clearTimeout(timer);
  $("toast").textContent = msg;
  timer = setTimeout(() => {
    $("toast").textContent = "";
  }, 4100);
}
export function close() {
  $("panel").close();
  $("panel").replaceChildren();
  callback = null;
}
export function panel(title, body, ok = "", submit = null, danger = false) {
  const el = $("panel");
  callback = submit;
  el.innerHTML = `<header><h2 id="title">${esc(title)}</h2>${button("dismiss", "閉じる", "close", "plain square")}</header>
  <div class="body">${body}<div id="error" role="alert"></div></div>
  ${ok ? "<footer>" + button("dismiss", "キャンセル", "", "plain") + button("accept", ok, "", danger ? "danger" : "primary") + "</footer>" : ""}`;
  if (!el.open) el.showModal();
  const input = el.querySelector('input:not([type="hidden"]),textarea');
  if (input) input.focus();
}
export function question(title, content, label, fn, alert = false) {
  panel(title, note(content), label, fn, alert);
}
// Only one native operation may own the session. A user request interrupts
// resumable background work and waits for both calls before taking its turn.
let background,
  interrupted = false;
async function invoke(action, opts) {
  const request = {
    action,
    paged: ["open", "init", "status"].includes(action),
    anchor: model.view?.anchor || "",
    scope: model.view?.environment.id || "",
    ...opts,
  };
  const r = JSON.parse(await Call.ByName("main.Desktop.Execute", JSON.stringify(request)));
  if (r.withheld) model.withheld = model.withheld.concat(r.withheld).slice(-100);
  if (!r.ok)
    throw Object.assign(new Error(r.message), {
      code: r.code,
      id: r.id,
      count: r.count,
      affected: r.affected,
    });
  return r;
}
export function idle() {
  return !pending && !background && !$("panel").open && !$("busy").open;
}
export async function quietly(action, opts) {
  background = invoke(action, opts);
  try {
    return await background;
  } finally {
    background = null;
  }
}
export async function call(action, opts = {}) {
  if (background) {
    await Promise.allSettled([background, Call.ByName("main.Desktop.Cancel")]);
  }
  interrupted = false;
  const timer = setTimeout(() => {
    $("abort").textContent = action === "upload" ? "一時停止する" : "中断する";
    $("activity").textContent =
      action === "upload"
        ? "暗号化して送信中…"
        : action === "download"
          ? "検証して保存中…"
          : "処理中…";
    if (!$("busy").open) $("busy").showModal();
  }, 450);
  try {
    return await invoke(action, opts);
  } catch (error) {
    if (interrupted && error.code === "cancelled" && action !== "upload")
      throw Object.assign(
        new Error(
          ["upload-files", "save-files"].includes(action)
            ? error.message
            : action === "download"
              ? "受信を中断しました。同じ版をもう一度選んで保存してください。"
              : "操作を中断しました。最新の状態を確認してください。",
        ),
        { code: "interrupted" },
      );
    throw error;
  } finally {
    clearTimeout(timer);
    $("busy").close();
  }
}
export async function perform(fn) {
  if (pending) return;
  pending = true;
  if ($("error")) $("error").textContent = "";
  try {
    await fn();
  } catch (error) {
    if (error.code === "cancelled") return;
    const msg = error.code
      ? error.message
      : "操作を完了できませんでした。もう一度やり直してください。";
    if ($("error")) $("error").textContent = msg;
    else notify(msg);
  } finally {
    pending = false;
  }
}
export function searchWhenIdle(fn) {
  if (pending || $("panel").open || $("busy").open) return;
  return perform(fn);
}
export function listen() {
  actions.dismiss = close;
  actions.accept = () => callback?.();
  document.addEventListener("click", (event) => {
    const b = event.target.closest("[data-do]");
    if (b && actions[b.dataset.do]) perform(() => actions[b.dataset.do](b.dataset.id));
  });
  $("panel").addEventListener("cancel", (event) => {
    event.preventDefault();
    if (!pending) close();
  });
  $("busy").addEventListener("cancel", (event) => event.preventDefault());
  $("abort").onclick = () => {
    interrupted = true;
    Call.ByName("main.Desktop.Cancel");
    $("activity").textContent = "中断しています…";
  };
  Events.On("progress", (event) => {
    $("activity").textContent = "読み取り済み　" + size(event.data);
  });
}
