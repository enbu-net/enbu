import { model as m, $, esc, roles, panel, note, call, question } from "./common.js";

function scopes(rows, showWaiting) {
  return rows
    .map((item) => {
      if (showWaiting && !item.changes) return "";
      const detail = showWaiting ? "確認待ち " + item.changes + " 件" : roles[item.role];
      return `<div class="choice"><span>${esc(item.label)}<small>${esc(item.id.slice(0, 8))}</small></span><span class="role">${esc(detail)}</span></div>`;
    })
    .join("");
}

export const holdNotice =
  "下書きに本文が残らないことがあります。送信した人が手元に原本を残しているか、先に確認してください。";

// Use the same action and device for approval. A stale review never
// falls back to either a fresh attempt or an unreviewed hold.
export async function changeAccess(apply, action, target, caption, message) {
  try {
    await apply(action, target, message);
  } catch (error) {
    if (
      error.code !== "review_required" ||
      !error.id ||
      !error.affected?.length ||
      !$("panel").open
    )
      throw error;
    panel(
      "確認待ちの変更を保留しますか？",
      note(caption) +
        note("次の環境では、全員の確認待ちの変更 " + error.count + " 件が共有から外れます。") +
        scopes(error.affected, true) +
        note(holdNotice) +
        note("保留しない場合は、キャンセルして通信や送信状況を確認してください。"),
      "保留して続ける",
      () =>
        apply(
          action,
          { ...target, review: error.id },
          message + " 保留した変更を確認してください。",
        ),
      true,
    );
  }
}

export async function removeEverywhere(apply, device, name) {
  const target = { device, scope: "", anchor: "" };
  const plan = await call("remove-device", { ...target, preview: true });
  const caption = "「" + name + "」の端末（" + device.slice(0, 16) + "）を次の全環境から外します。";
  panel(
    "すべての環境で共有をやめますか？",
    note(caption) +
      scopes(plan.affected, false) +
      note(
        "同じ人の別の端末は残ります。すでに保存したファイルは消えません。保存先のアクセス権も別途解除してください。",
      ),
    "すべての環境から外す",
    () =>
      changeAccess(
        apply,
        "remove-device",
        { ...target, review: plan.id },
        caption,
        "この端末との共有をすべての環境でやめました。",
      ),
    true,
  );
}

export function recoveryChange(apply, index) {
  const takeover = index === undefined;
  const device = takeover ? m.view.owner : m.view.guardians[index];
  const id = device.slice(0, 16);
  const caption = takeover
    ? "現在の管理端末（" +
      id +
      "）とほかの復旧端末が全環境から外れます。引き継ぎ後は復旧端末を指定し直してください。"
    : "復旧端末（" +
      id +
      "）を全環境から外します。" +
      (m.view.guardians.length === 1
        ? "最後の復旧端末です。管理端末も失うと復旧できなくなります。"
        : "ほかの復旧端末の指定は残ります。");
  question(
    takeover ? "管理を引き継ぎますか？" : "復旧端末の指定を解除しますか？",
    caption,
    takeover ? "引き継ぐ" : "指定を解除する",
    () =>
      changeAccess(
        apply,
        takeover ? "takeover" : "disable-recovery",
        { device },
        caption,
        takeover ? "管理を引き継ぎました。" : "復旧端末の指定を解除しました。",
      ),
    true,
  );
}
