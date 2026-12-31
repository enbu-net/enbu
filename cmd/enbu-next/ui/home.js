import {
  $,
  button,
  brand,
  row,
  icon,
  field,
  text,
  note,
  panel,
  call,
  actions,
  esc,
  close,
  notify,
  endpointConsent,
  showEndpoint,
  systemKeys,
} from "./common.js";

function illustration() {
  return `<div class="art" aria-hidden="true">
    <div class="orbit"></div>
    <div class="cover"><div class="paper"><b></b><i></i><i></i></div><div class="photo">${icon("image", 58)}</div>
    <div class="tab"></div><div class="front">${icon("lock", 35)}</div></div>
    <span class="spark one">✦</span><span class="spark two">✦</span><span class="spark three">✦</span>
  </div>`;
}

export function welcome() {
  $("app").innerHTML = `<section class="welcome">
    <div class="welcome-head">${brand}<span class="tag">開発版</span></div>
    <div class="start"><div class="intro">${illustration()}<h1>ファイルを安全に共有</h1>
      <p>写真も、書類も、大きな動画も。<br>選んだメンバーだけが開けます。</p>
    </div>
    <div class="paths"><h2>はじめましょう</h2>
      ${row("open", "共有スペースを開く", "folder", "この端末で参加済みの方")}
      ${row("join", "招待から参加する", "mail", "招待コードをお持ちの方")}
      ${row("init", "新しく作る", "plus", "チームの共有を始める方")}
    </div></div>
    <div class="safety">${icon("shield", 17)}ファイルはこの端末で暗号化してから送信します。</div>
  </section>`;
}
function auth() {
  return `<section id="auth" hidden>${field("user", "GitHub のユーザー名")}${field("token", "パッケージ用トークン", "", "password")}
  <details><summary>古いデータの自動削除を許可する場合</summary>${field("deleteToken", "削除用トークン", "", "password")}</details>
  ${note("GHCR は試験対応です。管理者の同時操作は避けてください。")}</section>
 <details id="aws" hidden><summary>AWS の認証情報を入力する</summary>${note("この端末に AWS の設定がある場合は空欄で使えます。入力した鍵は保存しません。")}
 ${field("accessID", "アクセスキー ID")}${field("accessSecret", "シークレットアクセスキー", "", "password")}${field("sessionToken", "一時認証用のセッショントークン", "", "password")}${field("region", "リージョン（任意）", "ap-northeast-1")}</details>${endpointConsent()}`;
}
function credentials() {
  return $("auth")?.hidden
    ? {
        user: text("accessID"),
        token: text("accessSecret"),
        sessionToken: text("sessionToken"),
        region: text("region"),
        systemCredentials: systemKeys(),
      }
    : { user: text("user"), token: text("token"), deleteToken: text("deleteToken") };
}
function method(store) {
  $("auth").hidden = !store.startsWith("oci://");
  $("aws").hidden = !store.startsWith("s3://");
  showEndpoint(store);
}
function check(getStore) {
  actions.probe = async () => {
    $("probeResult").textContent = "";
    const result = await call("check-storage", { store: getStore(), ...credentials() });
    $("probeResult").textContent = result.message;
  };
  return (
    button("probe", "保存先への接続を確認", "refresh", "plain") +
    '<p id="probeResult" role="status"></p>'
  );
}
function remember() {
  try {
    return localStorage.getItem("lastStore") || "";
  } catch {
    return "";
  }
}
function optIn() {
  return (
    '<label class="retain"><input type="checkbox" id="keep" ' +
    (remember() ? "checked" : "") +
    ">この端末に保存先だけを記憶する</label>"
  );
}
function storeAddress(address) {
  try {
    if ($("keep").checked) localStorage.setItem("lastStore", address);
    else localStorage.removeItem("lastStore");
  } catch {
    notify("保存先を記憶できませんでした。");
  }
}
function storage(create, show) {
  const title = create ? "共有スペースを作る" : "共有スペースを開く";
  const body =
    field("store", "保存先", "s3://bucket/team", "text", create ? "" : remember()) +
    `<p class="hint">Amazon S3 または oci://ghcr.io/owner/team</p>` +
    `<details><summary>Amazon 以外の S3 互換サービスを使う</summary>${note("保存先の後ろに接続先を付けます。例　s3://bucket/team?endpoint=https://minio.example&path_style=true")}</details>` +
    auth() +
    (create ? "" : check(() => text("store"))) +
    optIn() +
    note(
      create
        ? "この共有スペース専用の新しい保存先を入力してください。"
        : "参加したときと同じ保存先を入力してください。",
    );
  panel(title, body, create ? "作成する" : "開く", async () => {
    const store = text("store");
    if (!store) throw Object.assign(new Error("保存先を入力してください。"), { code: "required" });
    const result = await call(create ? "init" : "open", {
      store,
      confirm: create,
      ...credentials(),
    });
    storeAddress(store);
    show(result.view);
  });
  method(text("store"));
  $("store").oninput = () => {
    method(text("store"));
  };
}
function invitation() {
  panel(
    "招待から参加する",
    `<label>招待コード<textarea id="invite" rows="4" spellcheck="false" placeholder="受け取ったコードを貼り付けてください"></textarea></label>` +
      note("招待元を確認してから進んでください。次にこの端末の参加申請を作ります。"),
    "招待先を確認",
    async () => {
      const invite = text("invite");
      const info = await call("inspect", { invite });
      const why = info.recovery
        ? "復旧端末として全環境に参加する申請です。"
        : "この保存先への参加を申請します。";
      panel(
        "参加申請を作る",
        note(why) +
          `<code>${esc(info.name)}</code>` +
          auth() +
          check(() => info.name) +
          optIn() +
          note("申請ファイルを保存して、管理者に渡してください。"),
        "申請ファイルを保存",
        async () => {
          const result = await call("join", {
            invite,
            store: info.name,
            confirm: true,
            ...credentials(),
          });
          storeAddress(info.name);
          panel(
            "管理者に伝えてください",
            note("照合コードを対面や通話など、申請ファイルとは別の経路で伝えてください。") +
              `<code>${esc(result.comparison)}</code>` +
              note("承認後は「共有スペースを開く」で同じ保存先を指定します。") +
              `<code>${esc(info.name)}</code>`,
            "閉じる",
            close,
          );
        },
      );
      method(info.name);
    },
  );
}
export function setupHome(show) {
  actions.open = () => storage(false, show);
  actions.init = () => storage(true, show);
  actions.join = invitation;
}
