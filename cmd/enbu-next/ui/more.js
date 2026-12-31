import {
  model as m,
  $,
  esc,
  icon,
  button,
  roles,
  owner,
  panel,
  note,
  row,
  question,
  actions,
  call,
  field,
  text,
  size,
} from "./common.js";

import { changeAccess, removeEverywhere, recoveryChange, holdNotice } from "./access.js";
import { approval } from "./approval.js";
import { draft } from "./transfers.js";
export { transfers } from "./transfers.js";

export function environmentName(view = m.view) {
  const env = view.environment;
  return view.multiple ? `${env.label}（${env.id.slice(0, 8)}）` : env.label;
}

export function members() {
  const v = m.view;
  const list = v.members
    .map((p, i) => {
      const me = v.device === p.id,
        label = me ? "自分" : p.label || roles[p.role];
      const editable = owner() && ["writer", "reader"].includes(p.role);
      return `<div class="choice" data-device="${esc(p.id)}"><b class="person">${esc(Array.from(label)[0])}</b><span>${esc(label)}<small>${p.id.slice(0, 16)}</small></span>
      <span class="role">${roles[p.role]}</span>${editable ? button("editRole", label + " の権限を変更", "more", "plain square", i) : ""}</div>`;
    })
    .join("");
  return (
    protection(v) +
    (owner() && !v.environment.archived
      ? row("approve", "参加申請を承認", "mail", "照合コードと申請ファイルが必要です。")
      : "") +
    (v.members.length > 8
      ? field("memberFilter", "メンバーを検索", "名前・端末 ID・権限", "search")
      : "") +
    `<div id="memberList" class="table">${list}</div><p id="noMember" role="status" hidden>一致する端末はありません。</p>`
  );
}

document.addEventListener("input", (e) => {
  if (e.target.id !== "memberFilter") return;
  const query = text("memberFilter").toLowerCase();
  let found = false;
  for (const el of $("memberList").querySelectorAll("[data-device]")) {
    el.hidden =
      !el.dataset.device.toLowerCase().includes(query) &&
      !el.textContent.toLowerCase().includes(query);
    if (!el.hidden) found = true;
  }
  $("noMember").hidden = found;
});

// Old keys can still open a file until its body has been encrypted again.
function protection(v) {
  const p = v.protection;
  if (!p?.active && !p?.deferred) return "";
  const lines = [];
  if (p.active)
    lines.push(
      `以前の鍵で保護されたファイルを更新しています。残り ${p.active} 件（${size(p.activeBytes)}）。` +
        (owner() ? "このスペースを開いている間に進みます。" : "管理者の端末で進みます。"),
    );
  if (p.deferred)
    lines.push(
      `更新待ちのファイルが ${p.deferred} 件（${size(p.deferredBytes)}）あります。` +
        (p.due ? `${new Date(p.due * 1000).toLocaleDateString("ja-JP")} 以降に始めます。` : ""),
    );
  return `<p id="protection" role="status" class="note">${esc(lines.join(" "))}</p>`;
}

export function settings() {
  const v = m.view;
  const recovery = owner()
    ? `<details><summary>復旧端末${v.guardians?.length ? "（" + v.guardians.length + " 台）" : "（未設定）"}</summary>\n   ${v.guardians?.length ? "" : note("今の管理端末を失うと、管理を引き継げません。別の場所に保管する端末を指定してください。")}
   ${note("それぞれの端末がすべての環境を読め、単独で管理を引き継げます。紛失に備え、保管場所を分けてください。")}
   ${
     atCapacity(v)
       ? note(capacityHelp)
       : row("inviteRecovery", "復旧端末を招待", "key") +
         row("designate", "申請を承認して復旧端末を指定", "shield")
   }
   ${(v.guardians || []).map((id, i) => row("disable", "復旧端末の指定を解除", "trash", id.slice(0, 16), i)).join("")}
  </details>`
    : "";
  const takeover =
    v.environment.role === "recovery" ? row("takeover", "全環境の管理を引き継ぐ", "key") : "";
  return `${protection(v)}<div class="table">${row("switch", "環境を切り替える", "stack", environmentName(v))}
    ${owner() ? row("manageSpace", "環境名の変更・利用停止", "settings") : ""}
    ${row("storage", "保存先の設定", "folder")}
    <details><summary>受信を再開するには</summary>${note("同じ版をもう一度保存してください。大きなファイルは受信済みの部分を再利用します。別の大きなファイルを受信すると途中の記録は入れ替わります。")}${row("clearDownload", "受信途中のデータを消す", "trash")}</details>
    ${recovery}${takeover}
    ${migration(v)}
   <details><summary>接続情報</summary><code>${esc(v.store)}</code>${note("端末 ID")}<code>${v.device}</code></details></div>`;
}
function designate(apply) {
  panel(
    "復旧端末を指定",
    note(
      "今後追加する環境も含め、全環境の閲覧と管理の引き継ぎを許可します。既存の復旧端末は残ります。最大4台までです。",
    ) +
      field("code", "本人に電話や対面で確認した照合コード") +
      note("次に申請ファイルを選びます。コードが一致すると、選んだ端末が参加できます。"),
    "申請ファイルを選んで承認",
    () => apply("designate", { code: text("code") }, "復旧端末を指定しました。"),
    true,
  );
}
async function invite(recovery) {
  const result = await call("invite", { recovery });
  panel(
    recovery ? "復旧端末の招待" : "メンバーを招待",
    (recovery
      ? note("復旧端末は全環境を開けます。")
      : note(`「${environmentName()}」に招待します。`)) +
      note(
        "本人に招待コードを渡してください。申請ファイルを受け取ったら、照合コードは対面や通話など別の経路で確認します。",
      ) +
      `<label>招待コード<textarea id="copy" rows="5" readonly>${esc(result.invite)}</textarea></label>`,
    "コードを選択",
    () => {
      $("copy").select();
    },
  );
}
function permissions(index, apply) {
  const p = m.view.members[index];
  const { anchor, environment } = m.view;
  const scope = environmentName();
  const to = p.role === "writer" ? "reader" : "writer";
  const label = p.label || "名前未設定";
  const target = { device: p.id, from: p.role, anchor, scope: environment.id };
  const name =
    p.label && !m.view.members.some((x) => x.id !== p.id && x.label === label)
      ? label
      : `${label}（端末 ID ${p.id.slice(0, 16)}）`;
  const rights =
    to === "writer"
      ? "共有ファイルを追加・変更・削除できるようになります。"
      : "ファイルを開いたり保存したりできますが、変更や削除はできなくなります。";
  panel(
    name,
    note(`「${scope}」での権限は「${roles[p.role]}」です。`) +
      (environment.archived && to === "writer"
        ? ""
        : row("setRole", `「${roles[to]}」に変更`, "settings")) +
      row("remove", "共有をやめる", "logout") +
      (m.view.multiple ? row("removeAll", "この端末をすべての環境から外す", "logout") : ""),
  );
  actions.removeAll = () => removeEverywhere(apply, p.id, name);
  actions.setRole = () =>
    question(
      `「${roles[to]}」に変更しますか？`,
      `「${scope}」で「${name}」の権限を変更します。${rights}`,
      "変更する",
      () =>
        changeAccess(
          apply,
          "role",
          { ...target, role: to },
          `「${scope}」で「${name}」を「${roles[to]}」に変更します。`,
          "権限を変更しました。",
        ),
    );
  actions.remove = () => {
    panel(
      `「${name}」との共有をやめますか？`,
      `<div class="target">${icon("stack", 17)}対象の環境 <b>${esc(scope)}</b></div>` +
        note(
          "相手の端末には新しいファイルや変更が届かなくなります。すでに保存したファイルは消えません。",
        ),
      "共有をやめる",
      async () => {
        try {
          await apply("role", { ...target, remove: true }, "共有をやめました。");
        } catch (error) {
          if (!$("panel").open) throw error;
          if (error.code === "review_required" && error.id) {
            confirmHeldChanges(target, name, scope, error, apply);
            return;
          }
          if (error.code !== "incomplete") throw error;
          // Never discard unconfirmed edits as an automatic fallback.
          panel(
            "共有をやめられませんでした",
            note("届いた変更の一部を読み込めません。接続を確認してからやり直してください。") +
              row("retryStop", "もう一度確認する", "refresh") +
              row("urgentStop", "端末の紛失などで急ぐ場合", "shield"),
          );
        }
      },
      true,
    );
  };
  actions.retryStop = actions.remove;
  actions.urgentStop = () =>
    question(
      "最新の変更を保留して共有をやめますか？",
      `「${scope}」で「${name}」との共有をやめます。全員の確認待ちの変更が共有から外れます。${holdNotice}`,
      "保留して共有をやめる",
      () =>
        apply("emergency-remove", target, "共有をやめました。送信待ちの変更を確認してください。"),
      true,
    );
}
function confirmHeldChanges(target, name, scope, { id, count }, apply) {
  const waiting = count ? "確認待ちの変更 " + count + " 件" : "確認待ちの変更";
  question(
    "全員の確認待ちの変更を保留しますか？",
    `「${scope}」で「${name}」との共有をやめます。この環境の${waiting}はすべて共有から外れます。${holdNotice}`,
    "保留して共有をやめる",
    () =>
      apply(
        "emergency-remove",
        { ...target, id },
        "共有をやめました。送信待ちの変更を確認してください。",
      ),
    true,
  );
}

export function setupMore(apply) {
  Object.assign(actions, {
    invite: () => invite(false),
    inviteRecovery: () => invite(true),
    approve: () => approval(apply, environmentName()),
    designate: () => designate(apply),
    editRole: (i) => permissions(i, apply),
    draft: (i) => draft(i, apply),
    create: () =>
      panel(
        "新しい環境",
        field("label", "環境名", "例　デザインチーム") +
          note("新しい環境では、参加する端末を個別に指定できます。"),
        "作成する",
        () => apply("create", { label: text("label") }, "環境を作成しました。"),
      ),
    disable: (i) => recoveryChange(apply, i),
    takeover: () => recoveryChange(apply),
  });
}

const capacityHelp =
  "復旧端末は4台までです。新しい端末を追加するには、ほかの復旧端末が使えることを確認してから、使わなくなった1台の指定を解除してください。";
const atCapacity = (v) => v.guardians?.length >= 4;

function migration(v) {
  const full = atCapacity(v);
  const recovery = v.environment.role === "recovery";
  const backup = note(
    "今のパソコンで「送信状況」を確認し、必要な下書きと手元だけにあるファイルを保存してください。",
  );
  let steps;
  if (owner()) {
    steps =
      (full ? note(capacityHelp) : "") +
      note(
        "新しいパソコンを復旧端末に指定します。すでにメンバーの場合は、先に全環境でその端末との共有をやめてください。",
      ) +
      note(
        "新しいパソコンの「設定」で管理を引き継ぎます。今のパソコンとほかの復旧端末は全環境から外れるので、必要な復旧端末を指定し直してください。",
      ) +
      (full ? "" : row("inviteRecovery", "新しいパソコンを招待", "key"));
  } else if (recovery) {
    steps =
      note(
        "復旧を担当し続ける場合は、管理者に新しいパソコンを復旧端末に指定してもらってください。通常のメンバーとして使う場合は、必要な環境ごとに招待を受けてください。",
      ) +
      (full ? note("すでに4台指定されています。交代する端末を管理者と確認してください。") : "") +
      note("移行後は、今のパソコンの復旧端末指定を管理者に解除してもらってください。");
  } else {
    steps = note(
      "新しいパソコンで、必要な環境ごとに招待を受けて参加します。ファイルを開けたら、今のパソコンとの共有を各環境でやめるよう管理者に依頼してください。",
    );
  }
  return `<details><summary>パソコンを買い替える</summary>${backup}${steps}
    ${owner() ? "" : note("現在の端末 ID　" + v.device.slice(0, 16))}
  </details>`;
}
