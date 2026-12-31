import {
  $,
  actions,
  call,
  close,
  endpointConsent,
  esc,
  field,
  model as m,
  note,
  panel,
  showEndpoint,
  systemKeys,
  text,
} from "./common.js";
import { welcome } from "./home.js";

function credentials(oci) {
  return oci
    ? field("user", "GitHub のユーザー名") + field("token", "パッケージ用トークン", "", "password")
    : "<details><summary>AWS の接続情報を指定する</summary>" +
        note("空欄なら端末の設定を使います。ここで入力した情報は保存しません。") +
        field("user", "アクセスキー ID") +
        field("token", "シークレットアクセスキー", "", "password") +
        field("sessionToken", "セッショントークン（任意）", "", "password") +
        field("region", "リージョン（任意）") +
        "</details>" +
        endpointConsent();
}

function saveAddress(store, newStore) {
  try {
    if (localStorage.getItem("lastStore") === store) localStorage.setItem("lastStore", newStore);
  } catch {
    return note("保存先を記憶できませんでした。次回は新しい保存先を入力してください。");
  }
  return "";
}

async function change(store) {
  const newStore = text("newStore");
  if (!newStore || newStore === store || !$("stopped").checked)
    throw Object.assign(
      new Error("新しい保存先を入力し、全員が更新を止めたことを確認してください。"),
      { code: "required" },
    );
  let result;
  try {
    result = await call("switch-storage", {
      store,
      newStore,
      confirm: true,
      user: text("user"),
      token: text("token"),
      sessionToken: text("sessionToken"),
      region: text("region"),
      systemCredentials: !store.startsWith("oci://") && systemKeys(),
    });
  } catch (error) {
    if (error.code === "pending")
      error.message = "全員の送信と管理者の同期を完了し、保存先をコピーし直してください。";
    if (error.code === "conflict")
      error.message =
        "内容が一致しないか、この端末で既に使っている保存先です。コピー先を確認してください。";
    throw error;
  }
  close();
  m.view = null;
  m.issue = "";
  m.withheld = [];
  welcome();
  panel(
    "保存先を変更しました",
    note(result.message) +
      "<code>" +
      esc(newStore) +
      "</code>" +
      saveAddress(store, newStore) +
      note("全員が切り替えるまで、ファイルの更新はお待ちください。"),
  );
}

export function setupAddress() {
  actions.storage = () => {
    const store = m.view.store,
      oci = store.startsWith("oci://");
    panel(
      "この端末の保存先を変更",
      note("現在の保存先") +
        "<code>" +
        esc(store) +
        "</code>" +
        note(
          "管理者が同じサービス内にコピーした保存先を指定してください。この操作ではファイルを移動しません。",
        ) +
        field("newStore", "新しい保存先", oci ? "oci://ghcr.io/owner/team" : "s3://bucket/team") +
        note(
          "両方の保存先を読める接続情報が必要です。全データを照合するため、時間や通信料がかかります。",
        ) +
        credentials(oci) +
        '<label class="retain"><input type="checkbox" id="stopped">全端末と自動処理で更新を止め、コピーを完了しました</label>',
      "照合して切り替える",
      () => change(store),
    );
    if (!oci) {
      showEndpoint(store);
      $("newStore").oninput = () => showEndpoint(store, text("newStore"));
    }
  };
}
