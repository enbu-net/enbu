import {
  model as m,
  $,
  esc,
  roles,
  canEdit,
  panel,
  note,
  row,
  button,
  size as sizeLabel,
  field,
  text,
  actions,
  call,
  question,
} from "./common.js";

let apply, author;
export const reuse =
  "削除済みの名前も使えます。その場合、削除したファイルは「元に戻す」で復元できなくなります。";
const observed = (f) => ({ name: f.name, expected: f.expected });

export function audience(view, expanded = true) {
  const people = view.members
    .map((p) => {
      const label = p.id === view.device ? "自分" : p.label || "名前未設定";
      return `<li data-device="${esc(p.id)}"><span>${esc(label)}<small>${p.id.slice(0, 16)}</small></span><span class="role">${roles[p.role]}</span></li>`;
    })
    .join("");
  return `<details class="audience" ${expanded && view.members.length <= 4 ? "open" : ""}><summary>開ける端末を確認（${view.members.length} 台）</summary>
 ${view.members.length > 8 ? field("findMember", "端末を検索", "名前・端末 ID・権限") + note("検索しても共有先は変わりません。一覧の全員に共有します。") : ""}
 <ul>${people}</ul></details>`;
}

function variant(v, i, id, multi) {
  const code = id + "/" + i;
  const title = multi ? "変更 " + (i + 1) + "　" : "";
  const label = v.deleted ? "削除" : sizeLabel(v.size);
  const summary = `<div class="choice"><span>${title}${esc(author(v.author))}<small>${label}　${v.id.slice(0, 8)}</small></span>${v.deleted ? "" : button("version", "保存", "download", "outline", code)}</div>`;
  if (!multi || !canEdit() || v.deleted) return summary;
  return `<div class="variant">${summary}<div>${button("keep", "この内容を残す", "check", "outline", code)}${button("duplicate", "別名で共有", "plus", "plain", code)}</div></div>`;
}

export function details(id) {
  const f = m.view.files[id],
    multi = f.versions.length > 1;
  const info = f.versions.map((v, i) => variant(v, i, id, multi)).join("");
  const choices = multi
    ? note("同じファイルに複数の変更が届きました。まだどの変更も消していません。") +
      (canEdit() && f.related
        ? row("suggest", "変更をまとめてみる", "stack", "内容を確認してから反映できます。", id)
        : "")
    : "";
  let extra = "";
  if (canEdit() && f.restorable)
    extra = row("undo", "削除を元に戻す", "refresh", "直前の内容を同じ名前で戻します。", id);
  if (canEdit() && f.versions.every((v) => v.deleted))
    extra += row("recreate", "新しく共有する", "plus", "手元のファイルをこの名前で共有します。", id);
  if (canEdit() && !multi && !f.versions[0].deleted)
    extra += button("renameFile", "名前を変更", "files", "plain", id);
  if (canEdit() && f.versions.some((v) => !v.deleted)) {
    extra += button(
      "delete",
      multi ? "すべての版を削除" : "共有から削除",
      "trash",
      "mutedDanger",
      id,
    );
  }
  panel(f.name, choices + info + extra);
}

function compareInputs(result, labels) {
  if (!result?.inputs || ![2, 3].includes(result.inputs.length)) return;
  const el = document.createElement("details");
  el.className = "compare";
  const summary = document.createElement("summary");
  summary.textContent = "2つの内容を見比べる";
  el.append(summary);
  result.inputs.forEach((value, i) => {
    const label = document.createElement("strong"),
      pre = document.createElement("pre");
    label.textContent = labels[i] || "元の内容";
    pre.dir = "auto";
    pre.textContent = value;
    el.append(label, pre);
  });
  const body = $("panel").querySelector(".body");
  const target = body.querySelector(".preview");
  if (target) target.after(el);
  else body.querySelector(".note:last-of-type").after(el);
}

async function suggest(id) {
  const f = m.view.files[id];
  let result;
  try {
    result = await call("suggest", { ...observed(f), preview: true, showInputs: true });
    if (result.decision === "separate") throw Object.assign(new Error(), { code: "conflict" });
  } catch (error) {
    if (error.code !== "conflict" && error.code !== "budget") throw error;
    panel(
      "変更をまとめられませんでした",
      note(
        "変更した箇所をはっきり区別できないか、文章として比較できません。両方残すには、片方を先に「別名で共有」してください。",
      ) + row("details", "残す内容を選ぶ", "files", f.name, id),
    );
    compareInputs(result, ["変更 1", "変更 2"]);
    return;
  }
  const contents =
    note(f.name + " の2件の変更をまとめました。内容が正しいか確認してください。") +
    '<pre class="preview" dir="auto"></pre>' +
    note("反映すると、元の2つの版はこの内容に置き換わります。") +
    audience(m.view);
  panel("まとめた内容を確認", contents, "この内容で共有", () =>
    apply("merge", { ...observed(f), id: result.id }, "変更をまとめました。"),
  );
  $("panel").querySelector(".preview").textContent = result.text || "";
  compareInputs(result, ["変更 1", "変更 2"]);
}

function keep(index, copy) {
  const [i, j] = index.split("/"),
    f = m.view.files[i],
    v = f.versions[j];
  const select = (copyAs, copyExpected = "") =>
    apply(
      "select-version",
      { ...observed(f), version: v.id, copyAs, copyExpected },
      copy ? "別名で共有しました。元の変更も残っています。" : "選んだ内容を残しました。",
    );
  if (copy) {
    panel(
      "別名で共有",
      field("copy", "新しい名前", "", "text", "コピー - " + f.name) +
        note("元の変更はすべて残ります。同じ共有先にもう1つファイルを作ります。") +
        note(reuse) +
        audience(m.view),
      "別名で共有",
      () => {
        const name = text("copy");
        if (!name) {
          $("error").textContent = "新しい名前を入力してください。";
          return;
        }
        return reusing(name, (token) => select(name, token));
      },
    );
    return;
  }
  panel(
    "この内容だけを残しますか",
    note(
      `「${f.name}」の変更 ${Number(j) + 1}（${author(v.author)}・${v.id.slice(0, 8)}）を残します。ほかの変更が必要なら先に別名で保存してください。`,
    ) + audience(m.view),
    "この内容を残す",
    () => select(""),
    true,
  );
}

// Search every page, not only the rows on screen, for a destination name.
// Sharing under a deleted name ends its undo, so ask first and send the
// exact deletion the person was shown.
export async function reusing(typed, send) {
  const view = m.view,
    name = typed.normalize("NFC");
  const f = view.catalog
    ? (await call("browse", { catalog: view.catalog, name, exact: true })).rows?.[0]
    : view.files.find((x) => x.name === name);
  if (!f || f.versions.some((v) => !v.deleted)) return send("");
  question(
    "削除済みの名前を使いますか",
    `「${f.name}」は削除済みです。この名前を使うと、削除したファイルは「元に戻す」で復元できなくなります。`,
    "この名前を使う",
    () => send(f.expected),
    true,
  );
}

// Share a picked file under a deleted name, whatever its local name is.
async function recreate(id) {
  const f = m.view.files[id];
  const src = await call("choose");
  const target =
    src.name === f.name
      ? { id: src.id, name: src.name, expected: f.expected, resolve: true }
      : { id: src.id, name: src.name, copyAs: f.name, copyExpected: f.expected };
  panel(
    "この名前で新しく共有しますか",
    note(`手元の「${src.localName || src.name}」（${sizeLabel(src.size)}）を「${f.name}」として共有します。`) +
      note(f.restorable ? lost : again) +
      audience(m.view),
    "新しく共有する",
    () => apply("upload", target, "新しく共有しました。"),
  );
}
const again = "今の共有先に新しいファイルとして届きます。";
const lost =
  again + "削除したファイルは「元に戻す」で復元できなくなります。必要なら先に元に戻してください。";

export function reviewLocal(target, result, card, existing) {
  const people = audience(m.view, result.decision !== "merge");
  const copy = () =>
    panel(
      "両方を残す",
      card +
        note("今の共有内容は変えずに、手元のファイルを別の名前で共有します。") +
        field("copy", "新しい名前", "", "text", "コピー - " + target.name) +
        note(reuse) +
        people,
      "別名で共有",
      () => {
        const name = text("copy");
        if (!name || name === target.name) {
          $("error").textContent = "違う名前を入力してください。";
          return;
        }
        return reusing(name, (copyExpected) =>
          apply("upload", { ...target, copyAs: name, copyExpected }, "別名で共有しました。"),
        );
      },
    );
  actions.copyLocal = copy;
  if (result.decision === "merge") {
    panel(
      "保存したあとに変更がありました",
      card +
        note("両方の変更をまとめました。内容を確認してください。") +
        '<pre class="preview" dir="auto"></pre>' +
        note("手元のファイルは変わりません。") +
        button("copyLocal", "別名で共有", "plus", "outline") +
        people,
      "この内容で共有",
      () => apply("upload", { ...target, review: result.id }, "変更をまとめました。"),
    );
    $("panel").querySelector(".preview").textContent = result.text || "";
    compareInputs(result, ["手元のファイル", "現在の共有内容"]);
    return;
  }
  if (result.decision === "unchanged") {
    panel(
      "新たに共有する変更はありません",
      note("共有内容に追加する変更はありません。共有中の最新版は一覧から保存できます。"),
    );
    return;
  }
  if (result.decision === "recreate") {
    panel(
      "この名前でもう一度共有しますか",
      card +
        note("以前のファイルは共有されていません。" + (existing?.restorable ? lost : again)) +
        button("copyLocal", "別名で共有", "plus", "outline") +
        people,
      "新しく共有する",
      () => apply("upload", { ...target, resolve: true }, "新しく共有しました。"),
    );
    return;
  }
  if (result.decision === "unknown") {
    actions.replaceLocal = () =>
      panel(
        "共有中の内容を置き換えますか",
        card +
          note(
            "ほかの人の変更が失われる可能性があります。必要なら、先に共有中のファイルを保存してください。",
          ) +
          people,
        "置き換える",
        () => apply("upload", { ...target, resolve: true }, "ファイルを更新しました。"),
        true,
      );
    panel(
      "同じ名前のファイルがあります",
      card +
        note("どの版を編集したか確認できません。別名で共有すると両方を残せます。") +
        button("replaceLocal", "共有中の内容を置き換える…", "more", "plain"),
      "両方を残す",
      copy,
    );
    return;
  }
  panel(
    "変更を別々に残せます",
    card +
      note(
        "保存したあとの変更を安全にまとめられません。今の共有内容を変えずに、手元のファイルを別名で共有できます。",
      ),
    "両方を残す",
    copy,
  );
  compareInputs(result, ["手元のファイル", "現在の共有内容"]);
}

export function setupReview(commit, who) {
  apply = commit;
  author = who;
  Object.assign(actions, {
    suggest,
    recreate,
    keep: (i) => keep(i, false),
    duplicate: (i) => keep(i, true),
    undo: (i) => {
      const f = m.view.files[i];
      panel(
        "削除を元に戻しますか",
        note(`「${f.name}」を元の場所に戻します。`) + audience(m.view),
        "元に戻す",
        () => apply("undo", observed(f), "削除を元に戻しました。"),
      );
    },
  });
  document.addEventListener("input", (e) => {
    if (e.target.id !== "findMember") return;
    const q = text("findMember").toLowerCase();
    document.querySelectorAll(".audience li").forEach((li) => {
      li.hidden = !li.textContent.toLowerCase().includes(q) && !li.dataset.device.toLowerCase().includes(q);
    });
  });
}
