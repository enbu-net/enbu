import { $, esc, field, icon, note, panel, perform, roles, text } from "./common.js";

const choose = "申請ファイルを選んで承認";
const key = (name, i) => (i ? name + (i + 1) : name);

function entry(item, i, multiple) {
  const title = i + 1 + "台目";
  const header = multiple
    ? `<div class="choice"><span>${title}</span><button type="button" class="plain" id="omit${i}" aria-label="${title}を外す">外す</button></div>`
    : "";
  return (
    `<div role="group" aria-label="${title}">${header}` +
    field(key("label", i), "端末名", "例　佐藤さんのパソコン", "text", item.label) +
    `<label>権限<select id="${key("role", i)}"><option value="reader">閲覧のみ</option><option value="writer"${item.role === "writer" ? " selected" : ""}>編集可</option></select></label>` +
    field(key("code", i), "本人に電話や対面で確認した照合コード", "", "text", item.code) +
    "</div>"
  );
}

function collect(n) {
  return Array.from({ length: n }, (_, i) => ({
    label: text(key("label", i)),
    role: text(key("role", i)),
    code: text(key("code", i)),
  }));
}

function valid(batch) {
  const codes = new Set();
  for (const [i, item] of batch.entries()) {
    const code = item.code.toLowerCase();
    if (!item.label || !code || codes.has(code)) {
      const which = batch.length > 1 ? i + 1 + "台目の" : "";
      $("error").textContent =
        which +
        (!item.label
          ? "端末名を入力してください。"
          : !code
            ? "照合コードを入力してください。"
            : "照合コードが重複しています。本人に確認してください。");
      $(key(!item.label ? "label" : "code", i)).focus();
      return false;
    }
    codes.add(code);
  }
  return true;
}

async function send(apply, batch) {
  const many = batch.length > 1;
  try {
    await apply(
      "approve",
      many ? { batch } : batch[0],
      many ? batch.length + "台の参加を承認しました。" : "端末を承認しました。",
    );
  } catch (error) {
    const help = {
      denied: "端末名、照合コードと申請ファイルの組み合わせを確認してください。",
      invalid: "この環境への申請ファイルを選び直してください。",
      conflict: "同じ端末や参加済みの端末が含まれていないか確認してください。",
    }[error.code];
    if (!help || !$("error")) throw error;
    $("error").textContent = "承認できませんでした。" + help;
  }
}

function review(apply, environment, batch) {
  const list = batch
    .map(
      ({ label, role, code }) =>
        `<div class="choice"><span>${esc(label)}<small>${esc(code)}</small></span><span class="role">${esc(roles[role])}</span></div>`,
    )
    .join("");
  panel(
    batch.length + "台の参加を承認しますか？",
    note(`「${environment}」での権限を確認してください。`) +
      `<div class="table">${list}</div><button type="button" id="editApprovals" class="plain">入力内容を修正</button>` +
      note(
        "申請ファイルを1つずつ選びます。順番は自由です。すべての照合コードが一致すると、まとめて承認します。",
      ),
    choose,
    () => send(apply, batch),
  );
  $("editApprovals").onclick = () => perform(() => approval(apply, environment, batch));
  $("panel").scrollTop = 0;
}

export function approval(apply, environment, entries = [{}]) {
  const n = entries.length;
  panel(
    "参加申請を承認",
    note(`「${environment}」への参加を承認します。`) +
      entries.map((item, i) => entry(item, i, n > 1)).join("") +
      `<button class="plain" type="button" id="addApproval">${icon("plus", 16)}もう1台追加</button>` +
      (n === 1
        ? note("次に申請ファイルを選びます。コードが一致すると、選んだ端末が参加できます。")
        : ""),
    n === 1 ? choose : "承認内容を確認",
    () => {
      const batch = collect(n);
      if (!valid(batch)) return;
      return n === 1 ? send(apply, batch) : review(apply, environment, batch);
    },
  );
  $("addApproval").onclick = () =>
    perform(() => {
      approval(apply, environment, [...collect(n), {}]);
      $(key("label", n)).focus();
    });
  if (n > 1)
    entries.forEach((_, i) => {
      $("omit" + i).onclick = () =>
        perform(() =>
          approval(
            apply,
            environment,
            collect(n).filter((_, index) => index !== i),
          ),
        );
    });
}
