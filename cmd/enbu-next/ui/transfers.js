import {
  model as m,
  actions,
  call,
  canEdit,
  close,
  icon,
  note,
  notify,
  panel,
  question,
  row,
  size,
} from "./common.js";

function title(p) {
  if (p.name) return p.name;
  if (p.unreadable) return "読み込めない下書き";
  const names = p.names || [];
  if (!names.length) return `削除の記録（${p.deletions} 件）`;
  const extra = names.length - 1 + (p.deletions || 0);
  return names[0] + (extra ? ` ほか ${extra} 件` : "");
}
function state(p) {
  if (p.unreadable) return "送信記録を確認できません";
  if (p.confirmed && p.review)
    return size(p.confirmed) + " まで送信済み。共有先を確認して再開してください。";
  if (p.review) return "送信先が変わった可能性があります。内容を確認してください。";
  if (p.confirmed) return size(p.confirmed) + " まで送信済み";
  if (p.paused) return "送信を保留中";
  return p.published ? "送信済み・確認待ち" : "送信待ち";
}
function environment(p) {
  const v = m.view;
  if (p.scope !== v.environment.id) return `別の環境（${p.scope.slice(0, 8)}）`;
  return v.multiple ? `${v.environment.label}（${p.scope.slice(0, 8)}）` : "";
}

export function transfers() {
  const entries = m.view.pending;
  if (!entries.length)
    return `<section class="empty">${icon("check", 34)}<h2>送信待ちはありません</h2></section>`;
  const rows = entries.map((p, i) =>
    row("draft", title(p), "send", [environment(p), state(p)].filter(Boolean).join("　"), i),
  );
  return `<div class="table">${rows.join("")}</div>`;
}

function resumeHere(p, env) {
  if (env.archived)
    return note("利用停止中の環境には送信できません。管理者に再開を依頼してください。");
  if (!canEdit()) return note("この環境では送信できません。編集の権限を管理者に確認してください。");
  const check = p.review
    ? note("共有先の状態が変わりました。再開するときに、開ける端末をもう一度確認してください。")
    : "";
  if (p.moveFrom)
    return (
      check +
      note(
        `「${p.moveFrom}」の詳細から「名前を変更」を選び、新しい名前に「${p.name}」を指定して再開できます。`,
      )
    );
  return (
    check +
    note(
      "「ファイルを共有」から元のファイルをもう一度選んでください。送信済みの部分を確認して再開します。",
    )
  );
}

async function resume(p) {
  let instruction;
  if (p.scope === m.view.environment.id) {
    instruction = resumeHere(p, m.view.environment);
  } else {
    try {
      const { environments = [] } = await call("environments");
      const env = environments.find((e) => e.id === p.scope);
      instruction = env
        ? note("元の環境に切り替えてから、「送信状況」でこのファイルを開いてください。") +
          row("switchTo", `「${env.label}」に切り替える`, "stack", env.id.slice(0, 8), env.id)
        : note("元の環境を開けません。管理者に共有先を確認してください。");
    } catch (error) {
      if (error.code === "cancelled") throw error;
      instruction = note(error.message);
    }
  }
  panel(
    p.name,
    instruction +
      note(
        "再開できないときは、元のファイルが手元にあることを確認してから、送信を取り消してやり直してください。",
      ) +
      row("abandon", "送信を取り消す", "trash", "元のファイルは消えません。"),
  );
}

export async function draft(index, apply) {
  const p = m.view.pending[index];
  actions.abandon = () =>
    question(
      p.confirmed ? "送信を取り消しますか？" : "送信記録を消しますか？",
      p.confirmed
        ? "元のファイルが手元にあることを確認してください。"
        : "この端末の下書きと送信記録を消します。共有済みの内容は変わりません。元には戻せません。",
      p.confirmed ? "送信を取り消す" : "記録を消す",
      () =>
        apply(
          p.confirmed ? "cancel-upload" : "forget",
          { id: p.id },
          p.confirmed ? "送信を取り消しました。" : "送信記録を消しました。",
        ),
      true,
    );
  if (p.confirmed) return resume(p);
  const names = p.names || [];
  const saves = names
    .map((name, i) =>
      row(
        "restore",
        p.remote ? "下書きを保存（保存先から取得）" : "下書きを保存",
        "download",
        name,
        i,
      ),
    )
    .join("");
  const info = p.review && names.length ? "共有先とファイルの内容を確認してください。" : state(p);
  panel(
    title(p),
    note(info) +
      (p.remote
        ? note(
            "この端末には送信記録だけが残っています。保存先にファイルの中身が残っていれば取り出せます。取り出せない場合は元のファイルを使ってください。",
          )
        : "") +
      (p.deletions
        ? note(`削除 ${p.deletions} 件の記録には、保存できるファイルはありません。`)
        : "") +
      (!p.review && !p.unreadable && !p.published
        ? row("retry", "同じ変更を再送", "refresh")
        : "") +
      saves +
      row("abandon", names.length ? "下書きと記録を消す" : "送信記録を消す", "trash"),
  );
  actions.retry = () => apply("retry", { id: p.id }, "再送しました。");
  actions.restore = async (i) => {
    await call("restore", { id: p.id, name: names[i] });
    close();
    notify("下書きを保存しました。");
  };
}
