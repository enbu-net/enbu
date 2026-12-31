import {
  model as m,
  $,
  actions,
  call,
  panel,
  note,
  notify,
  field,
  text,
  esc,
  button,
  row,
  question,
  close,
} from "./common.js";
import { audience, reuse, reusing } from "./review.js";

function selected(box) {
  return [...document.querySelectorAll("#" + box + " input:checked")].map((x) => x.value);
}
export function combined(envs) {
  if (envs.length < 2) return "";
  actions.overview = async () => {
    const scopes = selected("scopes");
    if (scopes.length < 2) {
      $("error").textContent = "環境を2つ以上選んでください。";
      return;
    }
    await list(scopes);
  };
  return (
    '<details><summary>複数の環境を一緒に見る</summary><div id="scopes">' +
    envs
      .map(
        (e) =>
          `<label class="retain"><input type="checkbox" value="${esc(e.id)}" ${e.id === m.view.environment.id ? "checked" : ""}>${esc(e.label)}（${esc(e.id.slice(0, 8))}）</label>`,
      )
      .join("") +
    "</div>" +
    button("overview", "選んだ環境を見る", "stack", "outline") +
    "</details>"
  );
}

function pages(offset, more) {
  return (
    '<div class="pager">' +
    (offset ? button("backPage", "前の100件", "") : "") +
    (more ? button("forwardPage", "次の100件", "") : "") +
    "</div>"
  );
}
async function list(scopes, offset = 0, name = "") {
  const r = await call("overview", { scopes, name, offset });
  const choices = [];
  const body = (r.rows || [])
    .map((f) => {
      const source = f.label + "（" + f.scope.slice(0, 8) + "）";
      const switcher = button("switchTo", source + " を開く", "stack", "plain", f.scope, source);
      if (f.versions.length !== 1 || f.versions[0].deleted)
        return '<div class="choice">' + esc(f.name) + "　各環境で詳細を確認" + switcher + "</div>";
      const i = choices.push({ name: f.name, version: f.versions[0].id, scope: f.scope }) - 1;
      return `<div class="choice"><label class="retain"><input type="checkbox" value="${i}">${esc(f.name)}</label>${switcher}</div>`;
    })
    .join("");
  actions.findAcross = () => list(scopes, 0, text("terms"));
  actions.backPage = () => list(scopes, offset - 100, name);
  actions.forwardPage = () => list(scopes, offset + 100, name);
  panel(
    "まとめて見る・保存",
    field("terms", "ファイル名で絞り込む", "", "search", name) +
      button("findAcross", "検索", "search", "outline") +
      note(
        `${r.count || 0} 件。保存はこのページで選んだファイルのみです。新しいフォルダーに環境 ID ごとに分けます。`,
      ) +
      '<div id="combined">' +
      body +
      "</div>" +
      pages(offset, r.more),
    "選んだファイルを保存",
    async () => {
      const selections = selected("combined").map((i) => choices[i]);
      if (!selections.length) {
        $("error").textContent = "保存するファイルを選んでください。";
        return;
      }
      const result = await call("save-files", { selections, confirm: true });
      close();
      notify(`「${result.name}」に ${result.count} 件を保存しました。`);
    },
  );
}

// Files with an unusable name never stop the others from being shared.
function blocked(r) {
  if (!r.blocked) return "";
  const shown = r.rejected || [];
  return `<details open><summary>共有できない項目（${r.blocked} 件）</summary><ul>${shown
    .map((x) => `<li>${esc(x.name)}<small>　${esc(x.reason)}</small></li>`)
    .join("")}</ul>${r.blocked > shown.length ? note(`ほか ${r.blocked - shown.length} 件`) : ""}</details>`;
}

async function preview(folder, refresh, id = "", offset = 0) {
  const r = await call("upload-files", { folder, id, preview: true, offset });
  const target = m.view.environment;
  const destination = m.view.multiple
    ? target.label + "（" + target.id.slice(0, 8) + "）"
    : target.label;
  actions.backPage = () => preview(folder, refresh, r.id, offset - 100);
  actions.forwardPage = () => preview(folder, refresh, r.id, offset + 100);
  panel(
    "共有するファイルを確認",
    note(
      `「${destination}」の全員に、一覧の ${r.count || 0} 件を順に送ります。すでに共有中の名前は飛ばします。中断しても送信済みのファイルは残ります。`,
    ) +
      (folder ? note(`ドットで始まる項目とリンクは除外しました（${r.skipped || 0} 件）。`) : "") +
      blocked(r) +
      (r.recreates
        ? note(
            `「削除済み」の名前（全ページで ${r.recreates} 件）は新しく共有します。削除したファイルは「元に戻す」で復元できなくなります。`,
          )
        : "") +
      audience(m.view, false) +
      "<ul>" +
      (r.names || [])
        .map((n) => `<li>${esc(n)}${r.recreated?.includes(n) ? " <em>削除済み</em>" : ""}</li>`)
        .join("") +
      "</ul>" +
      pages(offset, r.more),
    r.count ? "まとめて共有" : "",
    async () => {
      close();
      let result;
      try {
        result = await call("upload-files", { id: r.id, confirm: true });
      } catch (e) {
        m.view.dirty = true;
        panel(
          "送信結果を確認してください",
          note(e.message) +
            note(
              "一覧と「送信状況」を確認してください。未送信分は、もう一度同じファイルやフォルダーを選んで送れます。",
            ),
        );
        return;
      }
      let msg = `${result.count || 0} 件を送信し、${result.skipped || 0} 件を飛ばしました。`;
      if (result.blocked) msg += `共有できない項目が ${result.blocked} 件あります。`;
      try {
        await refresh();
      } catch {
        m.view.dirty = true;
        msg += "一覧を更新してください。";
      }
      notify(msg);
    },
  );
}
export function extras(apply, refresh) {
  actions.bulkMenu = () =>
    panel(
      "まとめて操作",
      row("many", "複数のファイルを共有", "files") +
        row("folder", "フォルダーを共有", "folder", "下の階層も含めます。") +
        row("multiSave", "まとめて保存", "download"),
    );
  actions.multiSave = () => list([m.view.environment.id]);
  actions.many = () => preview(false, refresh);
  actions.folder = () => preview(true, refresh);
  actions.manageSpace = () => {
    const e = m.view.environment;
    panel(
      "環境名の変更・利用停止",
      field("envLabel", "環境名", "", "text", e.label) +
        `<label class="retain"><input type="checkbox" id="archive" ${e.archived ? "checked" : ""}>この環境の利用を停止する</label>` +
        note(
          "停止中も現在のメンバーは閲覧と保存ができます。共有、編集、削除、新規参加が止まります。チェックを外すと再開できます。",
        ),
      "変更を保存",
      () =>
        apply(
          "configure-environment",
          { label: text("envLabel"), archived: $("archive").checked },
          "環境の設定を変更しました。",
        ),
    );
  };
  actions.renameFile = (id) => {
    const f = m.view.files[id];
    panel(
      "名前を変更",
      field("newFile", "新しい名前", "", "text", f.name) +
        note(
          "フォルダーに移動するには「資料/見積書.pdf」のように入力します。内容を再送するため、大きなファイルでは時間がかかります。手元の原本は変わりません。",
        ) +
        note(reuse),
      "名前を変更",
      () => {
        const copyAs = text("newFile");
        return reusing(copyAs, (copyExpected) =>
          apply(
            "rename",
            { name: f.name, expected: f.expected, copyAs, copyExpected },
            "名前を変更しました。",
          ),
        );
      },
    );
  };
  actions.clearDownload = () =>
    question(
      "受信途中のデータを消しますか",
      "保存済みのファイルは残ります。次の受信は最初からになります。",
      "消す",
      () => apply("discard-download", {}, "受信途中のデータを消しました。"),
      true,
    );
}
