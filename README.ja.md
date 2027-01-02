# 💃 enbu

[次期版の GUI と CLI の使い方](cmd/enbu-next/README.md)　専用の保存先を使う開発版です。

`.env` や証明書などのファイルを端末で暗号化し、OCI レジストリや S3 を介してチームで共有します。各端末は署名鍵と age の復号鍵を持ち、管理者が端末ごとに参加を承認します。CLI、デスクトップアプリ、[VS Code 拡張機能](vscode/README.md) から同じワークスペースを操作できます。

**v1 のまま保存形式が変わりました。** 旧形式の読み込みと自動移行には対応していません。新しい保存先と、旧設定のない作業フォルダーを用意してください。新しいワークスペースでファイルを確認できるまで、以前のクライアントとデータを保管してください。

## インストール

```bash
go install github.com/enbu-net/enbu@latest
```

[Releases](https://github.com/enbu-net/enbu/releases) では CLI、デスクトップアプリ、VS Code 拡張機能を配布しています。Windows では `enbu-desktop_vX.Y.Z_windows_amd64.exe`（Arm 版は `_arm64`）を実行して［インストール］を押すだけで、管理者権限なしにいまのユーザーへインストールされ、そのまま開きます。スタートメニューに追加され、［設定］>［アプリ］からアンインストールできます。更新は自動では入りません。アプリの［設定］>［情報］で更新を確認してインストールし、enbu を再起動してください。[配布物の検証方法](docs/reproducible-builds.md)も参照してください。リリース前の変更を試す場合は、このリポジトリで `task cli/build` を実行します。

**Windows デスクトップの ZIP 版から切り替える場合:** アプリ内更新では切り替えられません。ZIP 版のアプリを終了してから、[公式 Releases](https://github.com/enbu-net/enbu/releases)から PC に合うデスクトップ用 EXE（x64 または Arm64）をダウンロードし、一度だけインストールしてください。以降の更新は［設定］>［情報］から行えます。CLI と VS Code 拡張にはこの手順は不要です。

## ワークスペースを作る

### デスクトップアプリ（CLI・Git 不要）

1. ［フォルダを開く…］で、ワークスペースを作るフォルダーを選びます。既存のワークスペースに参加する場合は、チームから共有された `enbu.artifact.json` があるフォルダーを開きます。
2. 必要に応じて［GitHub認証］を選び、ログインします。［ストレージ］に GitHub Container Registry（GHCR）の保存先候補が表示されます。
3. 新しいワークスペース専用のパッケージ名か確認し、［ワークスペースを作成］を押します。［ストレージ］は作成前に編集できます。GitHub のリモートがなく、フォルダー名に半角英数字が含まれない場合は、別々のフォルダーでも `oci://ghcr.io/OWNER/workspace-enbu` が候補になることがあります。その場合は `accounting-enbu`、`sales-enbu` のように別々のパッケージ名に変更してください。

### CLI

GHCR を使う場合は、プロジェクトのルートで次のコマンドを実行します。`OWNER` と `REPO` は実際の所有者名とリポジトリ名に置き換えてください。

```bash
enbu auth login
enbu init oci://ghcr.io/OWNER/REPO-enbu
```

通常のログインで要求するのは `write:packages` のみです。[GHCR の履歴を削除](docs/storage.md#retention)するときは、同じ GitHub アカウントで別途許可します。アップデートしても発行済みの権限や外部指定の `GITHUB_TOKEN` は変わりません。

ほかのレジストリや S3 の指定方法は[ストレージ設定](docs/storage.md)を参照してください。

### チームに共有する（デスクトップ・CLI 共通）

チームに保存先のアクセス権を付与し、生成された `enbu.artifact.json` をレビュー済みの Git コミットなど信頼できる経路で共有します。平文のファイルや認証情報は Git に含めないでください。

Git の作業ツリーでは、`pull` と `checkout` が保存先フォルダーの `.gitignore` に除外ルールを追加します。既に Git が追跡しているファイルや `git add -f` には効きません。共有前に `git status` で確認してください。

## ファイルを共有する

```bash
enbu add .env --merge-mode dotenv
enbu add tls/cert.pem --merge-mode opaque
enbu status
enbu push
```

`add` はこの端末で追跡を始めます。`push` で追跡中の変更をまとめて送信します。同時編集を変数ごとに統合する場合は `dotenv`、行ごとなら `text`、ファイル全体を一つの単位として扱うなら `opaque` を指定します。`enbu rm PATH` は端末のファイルを残して共有を終了します。

```bash
enbu pull
enbu run -- my-command
```

`pull` は変更を検証し、新しい保存先を端末で確認してから書き込みます。`run` は検証済みの `.env` を読み、許可した変数をコマンドに渡します。別のファイルには `--file PATH` を指定します。許可は端末とファイルごとに記録されます。`PATH`、`NODE_OPTIONS`、Git や Lua の起動設定、`ENBU_*`、`GITHUB_TOKEN` などは、過去に許可していても毎回 `--allow NAME` が必要です。共有ファイルの値が対象で、シェルから継承する変数は消しません。

### Desktop / VS Code で .env を編集

既存の .env を「.env としてキー単位でマージする」で追跡し、「.env の変数を編集」を選びます。値は表示するまで隠れています。64 KiB までのファイルで変数を追加・編集・削除できます。「別ファイルとして保存」は、元のファイルの隣に Git が無視する非公開の新しいファイルを作り、作業ファイルも「変更を送信」で送る内容も変えません。コピーを比べて自分で反映し、平文の値を含むので使い終えたら削除してください。

編集中に作業ファイルが変わった場合は、まず「別ファイルとして保存」を選んでください。競合が見つかった場合、コピーは作られず、編集内容は下書きに残ります。「最新のファイルと比較」で差分ごとに残す内容をダウンロードし、「下書きを更新」を押してください。この操作ではファイルに書き込みません。更新した下書きのコピーが必要なら、もう一度「別ファイルとして保存」を選んでください。

リモートにしかないファイルは先に「この端末に保存」してください。不透明ファイルとして追跡済みのファイルのモードは自動変換しません。

コピーの保存にはハードリンクが必要です。exFAT・FAT32 では、編集前にワークスペースを対応ドライブに移してください。既存のファイルを上書きする代替動作はありません。デスクトップで GitHub の再サインインが必要になったら、同じウィンドウで同じアカウントに戻り、ファイルを開き直してください。下書きはホーム画面のメモリ内に最大 8 件だけ保持し、画面を離れるか終了すると消えます。

デスクトップと VS Code の下書きはメモリだけに保持します。GitHub を使うワークスペースでは、VS Code がサインアウトやアカウントの切り替えを検知すると下書きを破棄します。GitHub を使わない場合は、その影響を受けません。

## 端末を追加する

新しい端末で、共有された `enbu.artifact.json` のあるプロジェクトを開きます。

```bash
enbu member request > request.json
enbu identity show --json
```

`request.json` を管理者に送ります。新規申請の有効期限は発行から24時間です。申請者の CLI には比較コードと期限が標準エラー出力に表示され、管理者は `enbu member inspect-request request.json` または GUI の「参加申請を確認」で同じ内容を見られます。比較コードは補助です。管理者は申請者と別の信頼できる経路で端末 ID の全文を必ず照合し、確認した ID を `DEVICE` に指定します。

```bash
enbu member approve request.json DEVICE
```

承認後、新しい端末で `enbu pull` を実行すると現在のファイルを取得できます。過去の履歴は `enbu member grant-history DEVICE KEYS` で別途許可します。`enbu member remove DEVICE` で以後の変更へのアクセスを取り消せます。取得済みのデータは端末に残ります。

## 競合を解決する

`enbu status` でファイル ID と各候補のコミット ID を調べ、`enbu export ID COMMIT` で候補の内容を確認します。平文が標準出力に出るので、共有ログへの出力に注意してください。

`enbu history list ID` で、閲覧できる現行候補・過去の版・削除履歴を一覧表示できます。ファイルの内容は表示しません。新しい版は置き換えた版より前に表示されます。信頼できる編集日時は記録していないため、並行した編集の順序は時刻ではなくコミット ID で決まります。`export` が `history` の版は `enbu export ID COMMIT --history`、`current` の版は `--history` なしで出力します。削除の記録そのものは出力できません。履歴の整理で消えた版や閲覧権限がない版は一覧に含まれず、出力時にはデータの取得と検証をやり直します。

候補が A と B の場合、次のどちらか一方を実行します。確認したすべての候補を `--base` に指定します。

```bash
# 手元で編集したファイルを採用
enbu resolve ID PATH --base A --base B

# 候補 A を採用（削除も選択可能）
enbu resolve ID --take A --base A --base B
```

送信が中断したら `enbu retry OUTBOX` で再試行します。メンバー変更で鍵の世代が変わった場合は、`enbu recover COMMIT --preview` で影響を確認し、`enbu recover COMMIT` で変更を再適用します。

## 鍵の保管

`enbu doctor` で端末の鍵の保管先を診断できます。Linux と Windows では TPM 2.0、macOS では Secure Enclave を優先します。対応ハードウェアがない場合は OS の鍵保管機能を使います。ハードウェアを必須にするには `ENBU_IDENTITY_BACKEND=hardware` を設定します。

WSL では Windows 側にも同じバージョンの enbu をインストールしてください。鍵と GitHub の認証情報は Windows 側に保管し、作業ファイルとコマンドは WSL 側で扱います。

詳しくは[鍵の保管方式](docs/identity.md)、[プロトコル](spec/artifact.md)、[信頼の前提](docs/threat-model.md)、[テスト手順](docs/testing.md)を参照してください。
