import {
  model as m,
  $,
  esc,
  icon,
  button,
  brand,
  roles,
  owner,
  canEdit,
  panel,
  note,
  row,
  question,
  size,
  close,
  notify,
  actions,
  listen,
  searchWhenIdle,
  quietly,
  idle,
  call,
} from "./common.js";
import { setupAddress } from "./address.js";
import { extras, combined } from "./extras.js";
import { audience, details, reviewLocal, setupReview } from "./review.js";
import { welcome, setupHome } from "./home.js";
import { members, settings, transfers, setupMore, environmentName } from "./more.js";
import { draft } from "./transfers.js";

const pages = {
  files: ["共有ファイル", "folder"],
  members: ["メンバー", "people"],
  transfers: ["送信状況", "send"],
  settings: ["設定", "settings"],
};
function show(view) {
  close();
  m.view = view;
  m.issue = "";
  m.page = "files";
  m.filter = "";
  m.dir = "";
  render();
}
async function lostAccess(view, invoke) {
  if (m.view !== view) return;
  // Remove the old list, filters, and open dialogs even when looking up
  // another accessible environment fails or is interrupted.
  const empty = {
    store: view.store,
    environment: { id: "" },
    pending: view.pending,
    unfinished: view.unfinished,
    dirty: true,
  };
  show(empty);
  const data = await invoke("status", { scope: "" });
  if (m.view !== empty || (invoke === quietly && !idle())) return;
  show(data.view);
  if (data.view.environment.id) issue("前の環境が開けなくなったため、別の環境に切り替えました。");
}
async function refresh(scope = m.view.environment.id) {
  const view = m.view;
  try {
    const data = await call("status", { scope });
    await preserve(data.view, view, call);
    m.view = data.view;
  } catch (error) {
    if (error.code !== "denied" || !scope || scope !== view.environment.id) throw error;
    return lostAccess(view, call);
  }

  render();
}
async function apply(action, opts, msg) {
  let result;
  try {
    result = await call(action, { confirm: true, ...opts });
  } catch (error) {
    if (!["upload", "select-version", "undo"].includes(action)) throw error;
    close();
    // A native picker ticket cannot be reused. Refresh the pending
    // entry instead of offering a second click with a spent ticket.
    try {
      await refresh();
    } catch {
      throw error;
    }
    const p = m.view.pending.find(
      (entry) => entry.confirmed && entry.scope === m.view.environment.id,
    );
    if (p?.review && error.code === "late") {
      await draft(m.view.pending.indexOf(p), apply);
      return;
    }
    if (!p || error.code !== "cancelled") throw error;
    panel(
      "送信を一時停止しました",
      note(p.name + " は " + size(p.confirmed) + " まで送信済みです。") +
        note(
          "あとで再開する場合は、元のファイルをもう一度選びます。送信を取り消しても、元のファイルは消えません。",
        ) +
        button("dismiss", "あとで再開", "clock", "outline") +
        button("discardPaused", "送信を取り消す", "trash", "mutedDanger"),
    );
    actions.discardPaused = () => apply("cancel-upload", { id: p.id }, "送信を取り消しました。");
    return;
  }
  close();
  if (action === "create") {
    m.page = "files";
    m.filter = "";
  }
  try {
    await refresh(action === "create" ? result.id : m.view.environment.id);
  } catch {
    m.view.dirty = true;
    notify(msg + " 一覧を更新できませんでした。「最新の状態を確認」を押してください。");
    return;
  } finally {
    if (
      (action === "role" && !opts.role) ||
      ["emergency-remove", "disable-recovery", "takeover", "remove-device"].includes(action) ||
      action === "cancel-upload"
    ) {
      scheduleUpdate();
    }
  }
  notify(result.message ? msg + " " + result.message : msg);
}
function nav(page) {
  const [name, i] = pages[page];
  const badge =
    page === "transfers" && m.view.pending.some((p) => p.review || !p.published)
      ? '<b class="dot"></b>'
      : "";
  return `<button data-do="page" data-id="${page}" aria-label="${name}" ${m.page === page ? 'aria-current="page"' : ""}>${icon(i)}<span>${name}</span>${badge}</button>`;
}
function render() {
  const v = m.view,
    env = v.environment;
  if (!env.id) {
    $("app").innerHTML =
      `<section class="wait">${brand}<h1>この端末で開ける環境がありません</h1>${note("申請中の方は承認をお待ちください。以前は開けた場合、管理者にご確認ください。")}${button("refresh", "最新の状態を確認", "refresh", "primary")}${button("leave", "閉じる", "logout")}${alerts(v)}${transfers()}</section>`;
    return;
  }
  $("app").innerHTML = `<div class="workspace">
    <aside>${brand}<button data-do="switch" class="space" title="${esc(v.store)}">
      <span class="spaceLogo">${icon("stack", 19)}</span><span class="spaceText"><b>${esc(environmentName(v))}</b><small>${esc(v.store)}</small></span>${icon("down", 16)}</button>
      <nav>${nav("files")}${nav("members")}${nav("transfers")}</nav>
      <div class="bottom">${nav("settings")}${button("leave", "スペースを閉じる", "logout")}</div>
    </aside>
    <section class="desk">
      <header class="bar"><div class="safe">${icon("shield", 17)}端末間で暗号化</div>
        <div class="right">${button("refresh", "最新の状態を確認", "refresh", "plain square")}<i></i><span class="person">自</span>自分<span class="role">${env.archived ? "利用停止中" : roles[env.role]}</span></div>
      </header>
      <article>
       <div class="heading"><h1>${pages[m.page][0]}${m.page === "files" ? `<span class="count">${v.total || v.files.length}</span>` : ""}</h1>
        ${m.page === "files" && canEdit() ? `<div class="right">${button("choose", "ファイルを共有", "plus", "primary")}${button("bulkMenu", "まとめて共有・保存", "more", "plain square")}</div>` : ""}
        ${m.page === "files" && !canEdit() ? button("multiSave", "まとめて保存", "download", "outline") : ""}
        ${m.page === "members" && owner() && !env.archived ? button("invite", "招待する", "plus", "primary") : ""}
       </div>
       ${alerts(v)}
       ${{ files, members, settings, transfers }[m.page]()}
      </article>
    </section>
  </div>`;
  if ($("query")) {
    $("query").value = m.filter;
    $("query").oninput = (e) => {
      m.filter = e.target.value;
      searchRows();
    };
  }
}
function alerts(v) {
  let msg = "";
  const names = (list) => [...new Set(list.flatMap((x) => x.names || []))].slice(0, 5).join("、");
  const dropped = m.withheld.filter((x) => x.scope === v.environment.id);
  if (dropped.length) {
    msg = `内容を確認できない変更 ${dropped.length} 件を除いて共有内容を確定しました（${names(dropped) || "名前不明"}）。送信した人に「送信状況」の確認を依頼してください。`;
  } else if (v.waiting) {
    msg = `元の版を確認できない変更が ${v.waiting} 件あります（${names(v.withheld || []) || "名前不明"}）。一覧には含めていません。送信した人に確認してください。`;
  } else if (v.invalid) {
    msg = `保存先に、参加者の変更として確認できないデータが ${v.invalid} 件あります。共有内容には含めていません。${owner() ? "保存先に書き込める人を確認してください。" : "管理者にお知らせください。"}`;
  } else if (
    v.environment.id &&
    v.pending.some((p) => p.review || !p.published) &&
    m.page !== "transfers"
  ) {
    msg = "「送信状況」に確認が必要なファイルがあります。";
  }
  return (
    (msg ? `<p class="alert">${esc(msg)}</p>` : "") +
    `<p id="syncIssue" role="status" class="alert" ${m.issue ? "" : "hidden"}>${esc(m.issue)}</p>`
  );
}
function files() {
  const v = m.view;
  if (!v.files.length && !v.total)
    return `<section class="empty">${icon("folder", 48)}<h2>ファイルはまだありません</h2>${note(canEdit() ? "「ファイルを共有」から、写真・資料などを選んでください。" : "メンバーが共有したファイルがここに表示されます。")}</section>`;
  return `<div class="tools"><label class="search">${icon("search", 18)}<input type="search" id="query" aria-label="ファイルを検索" placeholder="ファイル名で検索"></label>
   <select aria-label="並び順" id="sort"><option value="">名前順</option><option value="size" ${m.dir ? "selected" : ""}>大きい順</option></select></div>
   <div class="table"><div class="file headers"><span>ファイル名</span><span>サイズ</span><span>共有者</span><span></span></div><div id="rows">${fileRows()}</div></div>
   <div class="summary">${icon("lock", 15)}${v.members.length} 台の端末がアクセスできます</div>`;
}
function fileIcon(name) {
  if (/\.(png|jp[e]?g|gif|webp|heic|mov|mp4)$/i.test(name)) return "image";
  if (/\.(toml|json|ya?ml|ts|js|go|py)$/i.test(name)) return "code";
  return "files";
}
function author(id) {
  if (id === m.view.device) return "自分";
  const person = m.view.members.find((p) => p.id === id);
  return person?.label || roles[person?.role] || "端末 " + id.slice(0, 8);
}
function fileRows() {
  let rows = m.view.files.map((f, i) => ({ f, i }));
  if (!m.view.catalog)
    rows = rows.filter(({ f }) => f.name.toLowerCase().includes(m.filter.trim().toLowerCase()));
  if (m.dir && !m.view.catalog)
    rows.sort((a, b) => Number(BigInt(b.f.versions[0].size) - BigInt(a.f.versions[0].size)));

  const table =
    rows

      .map(({ f, i }) => {
        const v = f.versions[0],
          multi = f.versions.length > 1,
          kind = fileIcon(f.name);
        const tag = multi
          ? `<em>${f.versions.length} 版</em>`
          : v.deleted
            ? "<em>削除済み</em>"
            : "";
        return `<div class="file"><button class="filename" data-do="details" data-id="${i}" title="${esc(f.name)}">
      <b class="type ${kind}">${icon(kind, 20)}</b><span>${esc(f.name)}</span>${tag}</button>
      <span>${multi || v.deleted ? "—" : size(v.size)}</span>
      <span class="by">${multi ? "複数の変更" : esc(author(v.author))}</span>
      <div class="right">${multi || v.deleted ? "" : button("download", f.name + " を保存", "download", "plain save", i, "保存")}
      ${button("details", f.name + " の詳細", "more", "plain square", i)}</div></div>`;
      })
      .join("") || '<p class="empty">一致するファイルはありません。</p>';
  if (!m.view.catalog) return table;
  const start = m.view.start || 0,
    total = m.view.matches ?? m.view.total;
  return (
    table +
    `<div class="pager">${start ? button("prevRows", "前の100件", "", "plain") : ""}<small>${total ? start + 1 + " – " + (start + rows.length) + " / " + total : "0 件"}</small>${start + rows.length < total ? button("nextRows", "次の100件", "", "plain") : ""}</div>`
  );
}

async function preserve(view, old, invoke) {
  if (
    !view.catalog ||
    view.environment.id !== old.environment.id ||
    !(old.start || m.filter || m.dir)
  )
    return;
  const opts = {
    catalog: view.catalog,
    scope: view.environment.id,
    anchor: view.anchor,
    name: m.filter,
    sortSize: !!m.dir,
  };
  let page = await invoke("browse", opts);
  view.matches = page.count || 0;
  view.start = Math.min(old.start || 0, 100 * Math.floor(Math.max(0, view.matches - 1) / 100));
  if (view.start) page = await invoke("browse", { ...opts, offset: view.start });
  view.files = page.rows || [];
}
let searchTimeout;
function searchRows() {
  clearTimeout(searchTimeout);
  if (!m.view.catalog) {
    $("rows").innerHTML = fileRows();
    return;
  }
  const current = m.view;
  searchTimeout = setTimeout(() => {
    if (current !== m.view || !$("rows") || $("panel").open) return;
    const task = searchWhenIdle(() => loadRows(0));
    if (!task) searchRows();
  }, 180);
}

async function loadRows(offset, paint = true) {
  const view = m.view,
    query = m.filter,
    dir = m.dir;
  const r = await call("browse", { catalog: view.catalog, name: query, offset, sortSize: !!dir });
  if (view !== m.view || query !== m.filter || dir !== m.dir) return;
  view.files = r.rows || [];
  view.start = offset;
  view.matches = r.count || 0;
  if (paint && $("rows")) $("rows").innerHTML = fileRows();
}
actions.nextRows = () => loadRows((m.view.start || 0) + 100);
actions.prevRows = () => loadRows(Math.max(0, m.view.start - 100));
async function choose() {
  const src = await call("choose"),
    v = m.view;
  const existing = v.catalog
    ? (await call("browse", { catalog: v.catalog, name: src.name, exact: true })).rows?.[0]
    : v.files.find((f) => f.name === src.name);
  const target = { id: src.id, name: src.name, expected: existing?.expected || "" };
  const result = await call("compare", { ...target, preview: true, showInputs: true });
  const card =
    `<div class="filecard">${icon(fileIcon(src.name), 26)}<b>${esc(src.name)}</b>${size(src.size)}</div>` +
    (src.localName ? note(`手元の「${src.localName}」を「${src.name}」として共有します。`) : "") +
    note(`「${environmentName(v)}」の${v.members.length}台の端末で開けます。`);
  if (!["new", "current"].includes(result.decision)) {
    reviewLocal(target, result, card, existing);
    return;
  }
  panel(
    existing ? "ファイルを更新しますか" : "共有先を確認",
    card +
      note(
        existing ? "共有中のファイルを選んだ内容に更新します。" : "元のファイルは端末に残ります。",
      ) +
      audience(v),
    existing ? "更新する" : "共有する",
    () => apply("upload", target, "ファイルを共有しました。"),
  );
}
async function download(which) {
  const [id, num = 0] = which.split("/");
  const f = m.view.files[id];
  const r = await call("download", { name: f.name, version: f.versions[num].id });
  notify("ファイルを保存しました。" + (r.message || ""));
}
Object.assign(actions, {
  page: (key) => {
    m.page = key;
    render();
  },
  choose,
  details,
  download,
  version: download,
  refresh: async () => {
    await refresh();
    if (m.issue === newer) issue("");
    notify("最新の状態を確認しました。");
  },
  delete: (id) => {
    const f = m.view.files[id];
    panel(
      "共有から削除しますか",
      f.versions.length > 1
        ? note(
            `「${f.name}」の全 ${f.versions.length} 版が対象です。元に戻せません。必要な版は先に保存してください。`,
          )
        : note(
            `「${f.name}」を削除します。すぐに元に戻せなくなる場合があります。大切なファイルは先に保存してください。`,
          ) +
            "<details><summary>元に戻せる範囲</summary>" +
            note(
              "同じ環境の変更が8回確定するまでです。比較用と合わせて最大1,024件、復元用の記録は計8 MiBまでです。共有相手や権限が変わると消えます。",
            ) +
            "</details>",
      "削除する",
      () =>
        apply(
          "delete",
          { name: f.name, expected: f.expected, resolve: f.versions.length > 1 },
          "共有から削除しました。",
        ),
      true,
    );
  },
  switch: async () => {
    const { environments = [] } = await call("environments");
    panel(
      "環境を切り替える",
      environments
        .map((x) =>
          row(
            "switchTo",
            x.label + (x.archived ? "（利用停止中）" : ""),
            x.id === m.view.environment.id ? "check" : "stack",
            roles[x.role] + "　" + x.id.slice(0, 8),
            x.id,
          ),
        )
        .join("") +
        combined(environments) +
        (owner() ? row("create", "新しい環境を作る", "plus") : ""),
    );
  },
  switchTo: async (id) => {
    show((await call("status", { scope: id })).view);
  },
  leave: () =>
    question(
      "スペースを閉じますか",
      m.view.pending.length
        ? "送信や確認が終わっていません。元のファイルを残し、この端末でもう一度開いてください。"
        : m.view.unfinished || m.issue
          ? "自動更新が途中で止まります。この端末で開き直すと再開します。"
          : "この端末からいつでも開き直せます。",
      "閉じる",
      async () => {
        await call("close");
        close();
        m.view = null;
        clearTimeout(updateTimer);
        m.issue = "";
        welcome();
      },
    ),
});
document.addEventListener("change", (e) => {
  if (e.target.id === "sort") {
    m.dir = e.target.value;
    searchRows();
  }
});
setupReview(apply, author);
setupHome(show);
setupMore(apply);
extras(apply, refresh);
setupAddress();
welcome();
listen();

// Never replace a dialog, a search, or a file list while someone is using it.
let updateTimer;
function scheduleUpdate() {
  clearTimeout(updateTimer);
  updateTimer = setTimeout(sync, 1000);
}
function canRefresh(view) {
  return (
    m.view === view &&
    idle() &&
    !document.activeElement?.matches("input,textarea,select") &&
    !document.querySelector("article details[open]")
  );
}
const newer = "新しい変更があります。入力を終えるか「最新の状態を確認」を押してください。";
function issue(message) {
  m.issue = message;
  const el = $("syncIssue");
  if (el) {
    el.hidden = !message;
    el.textContent = message;
  }
}
function syncError(error) {
  if (error.code === "full")
    return "自動更新には空き容量が必要です。保存先に空きを作ると再開します。";
  if (error.code === "fork") return error.message;
  if (error.code === "denied") return "自動更新できません。保存先のアクセス権を確認してください。";
  return "自動更新できませんでした。接続を確認してください。自動で再試行します。";
}
async function sync() {
  const v = m.view;
  if (!v?.store || !idle()) return;
  // Readers also need to notice approval and loss of access. Check the head
  // first so an unchanged space does not require downloading its entire list.
  let message = "";
  try {
    const result = await quietly("maintain", {
      confirm: true,
      anchor: v.checkedAnchor || v.anchor,
    });
    // During a search, a verified newer listing may be waiting to be
    // displayed. Avoid repeatedly fetching it until another change arrives.
    if (!result.changed && v.checkedAnchor && !canRefresh(v)) return;
    v.dirty ||= result.changed;
  } catch (error) {
    // Cancellation or a cleanup error can follow a successful write.
    v.dirty = true;
    if (error.code !== "cancelled") message = syncError(error);
  }
  if (v !== m.view) return;
  issue(message);
  if (!v.dirty || !idle()) return;
  try {
    const result = await quietly("status", { catalog: v.catalog });
    if (!canRefresh(v)) {
      v.checkedAnchor = result.view.anchor;
      if (!message && m.view === v) issue(newer);
      return;
    }
    const query = m.filter,
      dir = m.dir,
      start = v.start;
    await preserve(result.view, v, quietly);
    if (!canRefresh(v) || query !== m.filter || dir !== m.dir || start !== v.start) return;
    const top = document.querySelector("article")?.scrollTop;
    m.view = result.view;
    render();
    if (top && document.querySelector("article")) document.querySelector("article").scrollTop = top;
  } catch (error) {
    if (m.view !== v || error.code === "cancelled") return;
    if (error.code === "denied" && v.environment.id) {
      try {
        await lostAccess(v, quietly);
      } catch (err) {
        if (err.code !== "cancelled") issue(syncError(err));
      }
      return;
    }
    issue(syncError(error));
  }
}
setInterval(sync, 30000);
