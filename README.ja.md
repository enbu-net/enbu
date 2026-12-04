# 💃 enbu

IdentityとStorageを選べる、E2E暗号化の `.env` 管理ツール  

## なぜ

開発にはAPIキーやDBのパスワードといった機密情報が欠かせないが以下のような問題点がある  

- Slack/Discord/メールはE2EE非対応
    - 「1」「I」「l」のような紛らわしい文字や斜体表示による見間違いがエラーの温床にも
    - 変更のたびに全員へ連絡が必要で負荷が高い
    - 暗号化するにしても
        - 暗号化ファイルを送っても、パスワードや復号鍵の受け渡し経路が安全でない
- 専用品を使えば解決では？
    - 外部サービス利用時のコスト・運用負荷が課題
        - AWS/Google Cloud/1Password等の導入には契約やアカウント管理が必要
        - 運用面・金銭面の両方で組織の大きな負担に
- じゃあGitに含めたらいいじゃん！
    - Git履歴に機密情報の暗号文が永続的に残存
    - 将来的なアルゴリズム脆弱化により、後から解読される危険性

## 特徴

- **Storageを選べる** OCIレジストリ（GHCR含む）またはS3互換オブジェクトストレージ
- **E2E暗号化** 復号できるのは各メンバーのローカル秘密鍵のみ  
- **使いやすいCLI** セットアップを済ませれば、ファイルを編集して `enbu push` と `enbu pull` するだけ  

今後の予定は [ROADMAP.md](ROADMAP.md) を参照してください。

## インストール

```bash
go install github.com/enbu-net/enbu@latest
```

または [Releases](https://github.com/enbu-net/enbu/releases) からバイナリをダウンロード  
Linux向けには、シェル補完も入るパッケージがあります。デスクトップアプリの`.deb`と`.rpm`は、アプリメニューへの追加と`enbu://`リンクの登録も行います。

```bash
sudo apt install ./enbu_vX.Y.Z_linux_amd64.deb          # Debian、Ubuntu
sudo dnf install ./enbu_vX.Y.Z_linux_amd64.rpm          # Fedora、RHEL
sudo apk add --allow-untrusted ./enbu_vX.Y.Z_linux_amd64.apk  # Alpine
sudo pacman -U ./enbu_vX.Y.Z_linux_amd64.pkg.tar.zst    # Arch
sudo apt install ./enbu-desktop_vX.Y.Z_linux_amd64.deb  # デスクトップアプリ（GTK 4、WebKitGTK 6.0）
```

ダウンロードしたものはインストール前に検証してください。リリースのすべてのアセットはリリース workflow が署名と attestation を付けており、すべてのアセットはタグからビット単位で同じものを再ビルドできます（`.dmg` は中身の一致）。詳しくは [docs/reproducible-builds.md](docs/reproducible-builds.md) を参照してください。

```bash
gh attestation verify enbu_vX.Y.Z_linux_amd64.tar.gz --repo enbu-net/enbu \
  --signer-workflow enbu-net/enbu/.github/workflows/release-build.yaml
```

## クイックスタート

### 1. Storage を選ぶ

`origin` が GitHub のリポジトリでは、ログインして `init` するだけです。ワークスペースは
リポジトリの隣の GHCR（`oci://ghcr.io/OWNER/REPO-enbu`）に置かれます:

```bash
enbu auth login
enbu init
```

GHCR のパッケージは作成者だけが見られる private で作られます。メンバーが参加できるように、
GitHub でパッケージの設定を開き、リポジトリを接続して「Inherit access from repository」を
有効にしてください（`init` も案内を表示します）。まだ権限のない GitHub アカウントのメンバーには、
単に「アクセスが拒否されました」と出すのではなく、どのパッケージの権限を管理者に頼めばよいかを表示します。

仕事用と個人用のように GitHub アカウントが複数あるときは、それぞれでサインインします。
`enbu auth login` はアカウントを追加してそれを使い、`enbu auth switch LOGIN` で別のアカウントに戻し、
`enbu auth status` で一覧を、`enbu auth logout --user LOGIN` で 1 つだけサインアウトします。
保存済みアカウントは OS ユーザーで共有し、どのアカウントを使うかは enbu のデータディレクトリごとに覚えるので、
別の `XDG_DATA_HOME` では別のアカウントを選べます。`GITHUB_TOKEN` があればどのアカウントよりも優先します。

サインインで GitHub に求める権限は `write:packages`（GHCR への取得と送信）と `delete:packages`（`enbu history compact` や `--purge` で古いリビジョンを消す）だけで、リポジトリには一切触れません。`GITHUB_TOKEN` にも同じスコープが必要です。古い enbu でサインインしたアカウントは広いスコープを持っているので、`enbu auth login` でサインインし直してトークンを置き換えてください。

`enbu auth login` は GitHub Device Flow を使います。表示されたコードを github.com/login/device で入力するので、SSH 越しでも使えます。
それ以外は `--storage` で指定します。`ghcr.io` は常に enbu の GitHub ログインを、
その他の OCI レジストリは Docker の認証設定を使います:

```bash
enbu init --storage oci://registry.example.com/team/secrets
```

S3 の場合はバケットを先に作り、AWS SDK の既定の認証情報チェーンを使います:

```bash
enbu init --storage "s3://your-bucket/team/workspace?region=ap-northeast-1"
```

S3 互換サービスでは URL に `&endpoint=https://s3.example.com&path_style=true` も付けます。
詳しくは [Storage の設定とテスト](docs/storage.md) を参照してください。

### 2. 各メンバーのワークスペースを初期化

`init` は端末ごとに1度実行します。以下が行われます:

- ハードウェアIdentityの作成・再利用（利用不可ならOS keyring）
- 暗号化鍵とは別の署名鍵の作成（ML-DSA-87 と、利用可能ならハードウェアP-256、なければOS keyringのEd25519 の組み合わせ。両方の署名が通ったときだけ有効）
- 最初の端末はWorkspace Controlを作成して管理者になり、信頼の起点となるdigestを `enbu.toml` の `control_genesis` に保存（genesisの公開後に止まったら、もう一度実行すると自分の署名鍵が署名したgenesisを見つけて続けます）
- workspace UUID と storage の設定を `enbu.toml` に保存し、`.gitignore` を更新

メンバーを加えるには、管理者が `enbu member invite`（デスクトップアプリではメンバー画面の「招待する」）で招待コードを出し、チャットで送ります。メンバーは好きなフォルダで `enbu join CODE` を実行するか、デスクトップアプリにコードを貼り付けます。するとそのフォルダに `enbu.toml` ができ（上の階層のフォルダにすでに `enbu.toml` があれば、そちらを使います）、GHCR のワークスペースなら GitHub へのサインインもその場で進み、フィンガープリントが表示されるので、それを管理者に送り返します。管理者はそのフィンガープリントと一致することを確かめて `enbu member approve` で承認します。`enbu join` は承認されるまで待つので、そのあと `enbu pull` を実行します。git は不要です。`enbu.toml` をコミットして共有することもでき、その場合メンバーはコードなしで `enbu join` を実行します。
UUID がローカルの Identity と環境の切り替え状態をワークスペースに結び付けるので、フォルダを移動したり storage URL を変えたりしても別の Identity にはなりません。

### 3. ファイルを共有する

環境はファイルの集まりです。`.env` も、証明書・鍵・設定ファイルなどチームに必要なほかのファイルも
同じように扱います（1 つ 64 KiB まで、合計 1 MiB まで）。

```bash
enbu add .env certs/server.pem   # これらのファイルの共有を始める
# ...いつもどおり .env や証明書を編集...
enbu status                      # 手元と環境で変わったファイルを表示
enbu diff                        # それぞれが変えた変数を表示 (値は出さない)
enbu push                        # 変えたファイルを送る（先に一覧を表示して確認）
enbu rm certs/server.pem         # 共有をやめる。手元のファイルは残る
```

ファイルは環境ごとに別々です（`enbu add --env prod .env.prod`）。環境自身の `.env` は、
`default` なら `.env`、ほかの環境なら `.env.NAME` です。

前回の pull のあとで誰かが同じファイルを変えていたら、`push` は両方の変更をマージします。
`KEY=VALUE` 形式のファイルは名前に関係なく変数ごと、ほかのテキストファイルは行ごとです。マージできない変更は何も送らずにファイル名を示します。
`enbu diff` でそれぞれが変えた変数 (または行数) を値を出さずに確認できます。
`enbu push --force` は食い違う部分だけ自分の版にし、相手だけが変えた変数は残します。環境の版を取るなら `enbu pull --replace` です。

### 4. 取得する

```bash
enbu pull            # 環境のファイルをこのフォルダに保存
enbu pull --env dev  # 別の環境
```

pull はファイルをフォルダ内のそれぞれの場所に、自分だけが読める権限で保存し、`.gitignore` に足します。
そのパソコンで初めて見る保存先は、保存する前に確認します（`enbu pull --yes` で確認を省略）。
チームの誰かが勝手にファイルを置けないようにするためです。`.git` や `.vscode` などのエディタ設定、
`.envrc` のようにツールがコマンドを実行する場所には書かず、手元で変えたファイルや enbu が書いていないファイルは
`--replace` なしでは置き換えません。先に自分の変更を push してください。環境から無くなったファイルは、
手元で変えていなければ消します。

`enbu pull --stdout` は何も保存せず、環境の `.env` を表示します。
同時に push された 2 つの変更が同じ変数を別々に変えていたときは、`enbu resolve` で選びます。

秘密をディスクに書かずに使うには、コマンドを enbu 経由で起動します:

```bash
enbu run -- npm start            # 秘密が npm の環境変数になる
enbu run -e prod -- ./migrate    # 別の環境
enbu run --preserve-env -- make  # シェルで既に設定済みの変数を優先
```

コマンドの終了コードはそのまま返します。
出力先が端末でないとき（CIやログファイルなど）は、6文字以上の秘密の値を`<concealed by enbu>`に置き換えます。`--no-masking`で無効にできます。置き換えるのは保存された値そのもの（複数行の値は各行も）だけで、コマンドがbase64やURLエンコードなどで変換した値はそのまま出力されます。

`enbu run` は、このコンピュータで渡してよいと答えた変数だけをコマンドに渡します。端末では、まだ渡したことのない変数名を一覧にして一度だけ確認し、環境ごとに答えを覚えます。端末がないときはそれらを渡さずに名前を表示し、`--allow 名前` で渡せます。あとからチームメイトが変数を足しても、名前を見ないうちにあなたのコマンドへ入り込むことはありません。

`PATH`、`LD_PRELOAD`、`DYLD_*`、`NODE_OPTIONS`、`PYTHONPATH`、`BASH_ENV`、`GIT_SSH_COMMAND`、`HOME`、`HTTPS_PROXY` など、どのプログラムが動くか・最初に何を読み込むか・どこへつなぐかを変える変数は渡しません。環境を変更できる人が、これらを使ってあなたのコンピュータでコードを実行できてしまうためです。外した変数は `enbu run` が表示します。必要なものは毎回 `--allow 名前` で1つずつ許可してください（一度許した名前は、あとから値を変えられてしまうため覚えません）。この一覧は安全策であってサンドボックスではありません。これらの値を自分のシェルに入れても実行するコマンドだけを実行してください。

### 5. メンバーの追加

Storageへ書き込めるだけではメンバーになれません。
管理者が `enbu member invite` で招待コードを作ってチャットで送り、新しいメンバーは任意のフォルダで `enbu join コード` を実行します。
承認依頼が置かれ、端末のフィンガープリント（例: `a1b2-c3d4-e5f6-0718-293a-4b5c-6d7e-8f90`）が表示されます。
このフィンガープリントを、チャットや対面など別の経路で管理者へ伝えます。
管理者は一覧から依頼を選んで承認します。

```bash
enbu member approve     # 依頼を選び、フィンガープリントを照合して確定
enbu member requests    # 承認待ちの端末一覧
enbu member list        # メンバー一覧
enbu member remove      # メンバーを削除し、その端末を除いて再暗号化
```

承認すると全環境が再暗号化されるため、新メンバーはすぐに `enbu pull` できます。
スクリプトでは `--device <フィンガープリントまたはdevice id>`（確認を省くなら `--yes`）を指定します。
デスクトップアプリのメンバー画面にも同じ承認リストがあります。

メンバーを削除しても、その端末がすでに読み取ったシークレットは取り消せません。ローテーションしてください。

## 環境

`enbu switch` で環境を管理します:

```bash
enbu switch -c dev          # dev を作成して切り替え
enbu switch -c prod         # prod を作成して切り替え
enbu switch dev             # dev に切り替え
enbu switch -               # 前の環境に戻る
enbu switch -l              # 環境一覧
enbu switch -d staging      # 環境を削除（保存済みの revision は残る）
enbu switch -d staging --purge         # 環境と保存済みの revision を削除（管理者）
enbu switch --purge-incarnation ID     # --purge なしで消した環境の revision を回収（管理者）
enbu switch -m old new      # 環境をリネーム（シークレットと履歴も引き継ぐ）
```

切り替えは個人の設定で、切り替えた環境は端末に保存されます。切り替えるまでは `default`（なければ最初の環境）が使われます。

環境の名前は `enbu.toml` ではなく、ストレージにある各環境の暗号化データの中に入っています。作成・リネーム・削除に Git のコミットは要らず、ほかのメンバーには次のコマンドで反映されます。ストレージから見えるのはランダムな ID だけです。`enbu pull` は `default` を `.env` に、ほかの環境を `.env.名前` に書き出します。

`enbu.toml` にはワークスペースの場所だけが書かれます:

```toml
version = "v1alpha3"
workspace_id = "11111111-1111-4111-8111-111111111111"
control_genesis = "sha256:…"   # 最初の init が書く。編集しない
storage = "oci://ghcr.io/your-org/your-repo-enbu"
```

`add`、`push`、`rm`、`status`、`run`、`pull` で `-e`/`--env` を指定すると現在の環境を一時的に上書きします。recipient は全環境で共有されます。`-e` を省略すると `switch` で設定した環境が使われます。

### 同時編集と履歴

2人が同時に push しても、どちらの変更も残ります。同じ変数やファイルの同じ行を別々に変えた場合は、誰かが選ぶまで読み取りが止まります。enbu が勝手に選ぶことはありません:

```bash
enbu resolve                               # 競合した版と ID を表示
enbu resolve --seen ID API_KEY=sk-new      # 値を指定（--pick KEY=N、--delete KEY も可）
enbu resolve --seen ID --pick file:certs/server.pem=2   # ファイルは版を 1 つ選ぶ
```

デスクトップアプリのシークレット画面でも同じように選べます。

revision は自動では消えません。古いものは管理者が消します（削除できる Storage の場合）:

```bash
enbu history list               # シークレットを変えた revision（古い順）
enbu history diff 3 5           # 2つの revision 間で追加・削除・変更されたキー
enbu history restore 3          # revision 3 の内容を新しい revision として公開
enbu history compact --keep 50  # 管理者: 最新50件より古い revision を削除
```

## Identityの保管

新規IdentityはLinux／WindowsでTPM 2.0、macOSでSecure Enclaveを優先します。
ハードウェアのP-256秘密鍵は端末から取り出しません。
age Tagged Recipientを使い、X25519 recipientと同じファイルへ暗号化できます。

新規Identityは耐量子ハイブリッド鍵です。今保存した暗号文を将来の量子計算機でも解読できないようにするためです。
OS keyringではML-KEM-768 + X25519（`age1pq1…`）、ハードウェアではML-KEM-768 + P-256（`age1tagpq1…`）を使います。
TPMはまだML-KEMを実行できないため、P-256はTPM内に置き、ML-KEMのseedはTPMで封印します（macOSではSecure Enclave鍵へ暗号化して保存）。
Identityはすべてハイブリッド鍵で、古典鍵だけのIdentityには対応しません。古いenbuで作った端末は新しいIdentityを作り、管理者が承認します。

| OS | ハードウェア | 新規作成時のfallback |
|----|--------------|---------------------|
| Linux | TPM 2.0（`/dev/tpmrm0`） | Secret Service（GNOME Keyring / KWallet） |
| Windows | TBS経由のTPM 2.0 | Credential Manager |
| macOS（Apple silicon） | Secure Enclave | Keychain |
| WSL | Windows の enbu.exe 経由で Windows の TPM（[WSL](#wsl)） | Windows の Credential Manager |

`auto`ではハードウェアが使えないとき（ない、または必要なコマンドに対応していないTPM）にfallbackします。fallbackさせないときは`ENBU_IDENTITY_BACKEND=hardware`を設定します。権限がなくて開けないハードウェアをソフトウェア鍵で置き換えることはしません。Linuxの多くのディストリビューションでは`/dev/tpmrm0`を`tss`グループしか開けません。グループ外のユーザーにはソフトウェア鍵を作らずエラーを返すので、権限の設定ミスで保護が弱くなることはありません。`sudo usermod -aG tss $USER`のあと再ログインするとTPMを使えます。それでもOS keyringを使うときは`ENBU_IDENTITY_BACKEND=keyring`を設定します。

TPMがないLinuxでは、ロックが解除されたSecret Serviceが必要です。enbuは使う前に毎回D-Busで状態を確かめ、ロック解除のプロンプトを待ちません。ロックされたkeyring（プロンプトが出せないSSHなど）はすぐに`keyring_locked`で失敗し、keyringがない端末は`identity_unavailable`で失敗します。ファイルへのfallbackはありません。どれに当たるかは`enbu doctor`で確認できます。

```bash
enbu doctor                   # 認証不要・永続鍵を作らず検査
enbu identity show            # 端末名、フィンガープリント、鍵の保管場所を表示 (recipient は --json)
export ENBU_IDENTITY_BACKEND=auto  # 既定。hardware利用不可ならkeyring
# hardware: ハードウェア必須 / keyring: OS keyringのソフトウェア鍵
```


`enbu doctor`は設定、GHCR利用時の保存済みトークンの有効性、ストレージの読み取り、
Controlの署名と信頼ピン、端末のメンバー登録、全環境の保持中の履歴・暗号文の整合性も検査します。
現在の秘密値の復号と競合も確認し、秘密名や値は出力せず、信頼ピンやチェックポイントも更新しません。
保持中の全暗号文を取得するため、履歴が長い場合は転送量が増えます。書き込み権限は検査しません。
ワークスペース外では設定以降の検査をスキップします。
`--json`では`healthy`と、項目ごとの`checks`（`ok` / `fail` / `warn` / `skip`）を返します。
診断が完了すれば検査失敗時も終了コードは0です。判定には`healthy`と`checks`を使ってください。

fallbackは鍵作成前の利用可否検査だけで決めます。
作成開始後の失敗や保存済みIdentityのロード失敗では、別の鍵を作りません。
`init`は登録失敗後の再実行でも、保存済みの暗号化鍵と署名鍵を使い続けます。
TPMでは元の端末でのみロード可能な子鍵blobを、Secure Enclaveでは同じMacでのみ使えるSecure Enclaveが包んだ鍵を保存します。
Secure Enclave鍵は端末のロック解除中に利用でき、毎回のTouch IDは要求しません。
macOSではSecure Enclave鍵をKeychainに保存しません。data-protection Keychainには単体の実行ファイルが持てないprovisioning profileが必要なため、包んだ鍵をmetadataに保存し、署名のないビルドでも動くようにしています。
`doctor`は何も保存せずに、鍵の作成と復元ができるかを検査します。
以前のバージョンで作ったSecure Enclave Identity（Keychainの参照）はロードしません。作り直してください。

version 1 metadataはenbuのローカルデータディレクトリの`identities/`へ保存します。
`XDG_DATA_HOME`設定時は`$XDG_DATA_HOME/enbu/identities/`、未設定時はOSごとのアプリデータディレクトリです。
旧Identityの移行・読込は行いません。平文Identity backendは廃止しました。
トークンの保存先と移行方法は [GitHub 認証情報](#github-認証情報) を参照してください。

データディレクトリごとに別のデバイスになります。デスクトップアプリはデータディレクトリごとに1つ起動します。別の`XDG_DATA_HOME`で起動すると、そのディレクトリのIdentityで2つ目のウィンドウが開くので、1台のPCで2人のワークスペースを試せます。

Identity E2Eは固定したテスト専用vTPM SDKとローカルOCI HTTP fixtureを使い、3 OSで実行します。
ロック解除済みOS keyringがある環境で`task identity/test/e2e`を実行できます。
通常のCLIにはsoftware TPM transportを組み込みません。
実TPM／Secure Enclaveの実機テストは`ENBU_TEST_NATIVE_IDENTITY=1 go test -v ./pkg/identity`で実行します。
実機検証はGitHub-hosted runnerの必須E2E matrixとは別です。
TPM鍵の生成方法と、それを確かめるテストは[docs/identity.md](docs/identity.md)にまとめています。
Linux／Windowsの実TPMでは、`ENBU_TEST_NATIVE_IDENTITY=1 go test -v -count=1 -timeout=5m -tags=identitye2e -run '^TestNativeTPMCLI$' ./test/identitye2e`でCLI全体を検証できます。
通常ビルドのCLI、一時リポジトリ、ホストの実TPM、ローカルHTTP fixtureを使い、init/add/pull/edit/push/historyとCLIプロセス間のIdentity再ロードを確認します。

### GitHub 認証情報

| 環境 | 既定の保存先 | フォールバック |
| --- | --- | --- |
| Linux | `/dev/tpmrm0` 経由の TPM 2.0 | Secret Service |
| Windows | TBS 経由の TPM 2.0 | Credential Manager |
| macOS | Keychain | |
| WSL | Windows 側の TPM 2.0 | Windows 側の Credential Manager |
| ヘッドレス / CI | 利用可能な TPM 2.0 | 永続保存先がなければ `GITHUB_TOKEN` を供給 |

`ENBU_AUTH_BACKEND` の既定値は `auto` です。
TPM がない場合や必要な機能に対応していない場合に OS keyring を選びます。
TPM の権限不足や保存済み TPM データの読み込み失敗時はエラーになります。
`hardware` は TPM を必須にし、`keyring` は OS keyring を明示的に選びます。
`ENBU_IDENTITY_BACKEND` は Workspace Identity を独立して制御します。
`GITHUB_TOKEN` は保存済みアカウントより優先し、呼び出し元の環境変数から利用します。

Linux サーバーでは TPM 2.0 を有効にし、実行ユーザーが `/dev/tpmrm0` を開けることを確認してください。
`tss` グループでアクセスを管理している環境では、`sudo usermod -aG tss "$USER"` を実行して再ログインします。
`enbu auth login` に表示されたコードは別の端末のブラウザでも入力できます。
TPM に保存した GitHub 認証情報は GUI、D-Bus、Secret Service がない環境でも利用できます。

`enbu doctor` は Identity と GitHub 認証情報の保存先を個別に表示します。
旧エントリの有無を調べていない状態は `legacy_unchecked` と表示します。

TPM の初期化・交換や保存ファイルの紛失後は、元の TPM とファイルの復元を試してください。
復元できない場合は `enbu auth reset --yes` で選択中の保存先にある GitHub アカウントをリセットし、再ログインします。
TPM の保存先をリセットした後も、OS keyring に旧エントリが残る場合があります。
TPM を撤去して OS keyring に切り替える場合は、`ENBU_AUTH_BACKEND=keyring enbu auth reset --yes` を実行してから再ログインします。
保存形式は [GitHub 認証ストアの構成](docs/identity.md#github-credential-store) を参照してください。

### WSL

WSL（1 / 2）の中では、enbu は Linux に鍵を置きません。コマンドごとに Windows の enbu.exe を 1 つ起動し（`enbu.exe identity bridge --stdio`）、鍵の作成、ファイル鍵の復号、署名、GitHub トークンの保管だけを任せます。秘密鍵と TPM は Windows の中に残るので、WSL でも Windows と同じ保護になり、Windows とすべてのディストリビューションが 1 台の端末として 1 回のサインインで済みます。ストレージ、git、`.env`、`enbu run` は WSL の中で動き、ファイルパスは渡しません。

Windows と WSL には同じ版の enbu を入れてください。
WSL から見える PATH 上の `enbu.exe` または `ENBU_WINDOWS_EXE` を使います。
interop が無効か exe が見つからない場合は `identity_unavailable` になります。
Device Flow は WSL で進め、ブラウザの起動と認証情報の保存、移行、リセットは Windows 側で実行します。
`enbu doctor` は Windows 側の enbu.exe と各保存先の状態を表示します。
VS Code 拡張も WSL のウィンドウから利用できます。

`ENBU_AUTH_BACKEND` と `ENBU_IDENTITY_BACKEND` は Windows 側で設定します。
WSL 側から上書きする場合は `WSLENV` に変数名を含めます。
WSL の呼び出し元に `GITHUB_TOKEN` があれば、認証はそのトークンを使います。
ディストリビューションの中のどの Linux ユーザーも、ほかの Windows のプログラムと同じく、同じ Windows ユーザーとして enbu.exe を起動できます。

## JSON出力

VS Code拡張などのプロセスからenbuを実行する場合は、任意のコマンドへ `--json` を指定します。
コマンドは標準出力へJSONを一つだけ出力します。

```json
{"ok":true,"data":{"action":"add","environment":"dev","key":"API_KEY"},"warnings":[]}
{"ok":false,"error":{"message":"secret \"API_KEY\" already exists"}}
```

成功時の終了コードは0です。
失敗時も標準出力へJSONを出力し、終了コード1で終了します。
分類できないエラーは汎用メッセージだけを出します。`ENBU_DEBUG=1` を付けると原因を stderr に表示します。
`enbu pull --json` は `enbu pull` と同じくファイルを保存し、書いたファイル・残したファイル・確認待ちのファイルを返します（新しいパスは `--yes` で保存します）。値は出力しません。
復号した `.env` を出力するのは `enbu pull --stdout` だけです。
`enbu auth login --json` は Device Flow のコードを stderr に表示し、stdout には JSON の結果だけを出します。

## 仕組み

```
Storage (OCI registry / S3 prefix)
├── c-{digest}                          ← 署名付きメンバー一覧（それぞれが親を指す）
├── r-{digest}                          ← 参加依頼（権限は持たない）
└── s-{scope}-{digest}                  ← 1環境の revision（署名付き State と暗号文）
```

Storageは信頼しません。名前は場所を示すヒントにすぎず、権限は署名にあります。

- **上書きしません。** 更新はすべて自分のdigestを名前にした新しいrevisionです。同時に保存した2人のrevisionは並んで残り、どちらの更新も失われません。次に読む人がGitのようにmergeします。別のシークレットは合流し、2通りに変更されたシークレットは `enbu resolve` で選ぶまで止まります。
- **署名付きControl** 信頼する端末、署名鍵、age recipientの一覧です。新しいControlは親の管理者が署名し、`enbu.toml` のgenesis digestから検証します。2人の管理者が同時にメンバーを変更するとControlが分岐し、両方の変更の管理者がenbuを使うまで全部が止まります。そのとき3-way mergeで合流します。両方の承認と昇格は残り、削除と降格は優先され、相手側で削除・降格された管理者の同時の変更は捨てられます。削除された管理者も古いControlから分岐を作れるので、両側が捨てられるときは、合流する端末が先に受け入れていた側を残します。管理者が2人だけで互いを削除すると誰も合流できず、すべてのコマンドが `control_unjoinable` で止まり、管理者がワークスペースを作り直すことになります。管理者は3人以上にしてください。デスクトップアプリは管理者がそれより少ない間、管理者に知らせます。
- **署名付きState** 暗号文のdigestと親revisionを、書き込んだ端末に結び付けます。読む側は作者と署名を確認してから復号し、メンバーでない者が置いたものは脇に置きます。
- **ローカルcheckpoint** この端末が受け入れたControlとStateのheadを覚え、Storageが黙って隠せないようにします。一覧の反映遅れは再試行で、データの損失とは扱いません。
- **信頼の根の固定** 各端末はワークスペースで最初に検証した `control_genesis` と、チェックアウトごとの `enbu.toml` が最初に指したワークスペースを、ローカルの `trust.json` 1つに覚えます。あとから `enbu.toml` が別のものを指すと、すべてのコマンドが `trust_root_changed` で止まります。管理者がワークスペースを作り直したことを別経路で確認してから `enbu init --accept-new-genesis` を実行してください。新しいフォルダへの新規cloneは、最初の `enbu.toml` を信頼します。
- recipientは検証済みControlだけから作られます。署名鍵は暗号化鍵とは別で、Storageへは保存されません。

対象外: Storageによるサービス拒否、checkpointのない新規端末に最新revisionを隠すこと、悪意ある管理者、盗まれた管理者の署名鍵。Storageに書き込める削除済みメンバーは、知っていたControlを名乗ってrevisionを置けます。読み取りと履歴はそれを除外しますが、まだ削除を見ていない端末は受け入れます。

1. `enbu add PATH` - ファイルの共有を始める。環境を検証済みメンバーの公開鍵で暗号化し、署名付きrevisionとして公開  
2. `enbu push` - 手元で変えたファイルを、前回の pull 以降のほかの人の変更と 3-way マージして新しいrevisionとして公開。手元に変更がなくても、マージ待ちのheadが複数あるときや古いメンバー一覧で暗号化されているときは公開  
3. `enbu rm PATH` - ファイルの共有をやめ、新しいrevisionとして公開  
4. `enbu pull` - 現在のrevisionをmergeし、検証してから復号してファイルを保存  
5. `enbu member approve` / `enbu member remove` - メンバー一覧を変え、すべての環境をそのメンバーで再暗号化。途中で止まったら同じコマンドをもう一度実行すると続きから完了  
6. `enbu resolve` - 同時に変更された同じ変数やファイルから版を選ぶ  

### 認証・初期化フロー

```mermaid
sequenceDiagram
    participant User as ユーザー
    participant CLI as enbu CLI
    participant GitHub as GitHub OAuth
    participant GHCR as GHCR

    User->>CLI: enbu auth login
    CLI->>GitHub: device codeを要求
    GitHub-->>CLI: ユーザーコード
    CLI-->>User: コードを表示し github.com/login/device を開く
    User->>GitHub: コードを入力して承認
    CLI->>GitHub: tokenをポーリング
    GitHub-->>CLI: Access Token
    CLI->>CLI: tokenをOSキーチェーンへ保存
    CLI-->>User: ✓ Authenticated

    User->>CLI: enbu init
    CLI->>CLI: リポジトリのIdentityと署名鍵を作成・読込
    CLI->>GHCR: 最初の端末だけgenesis Controlを作成
    Note over GHCR: genesis digestは enbu.toml に保存
    GHCR-->>CLI: 完了
    CLI-->>User: ✓ Initialized
```

### push フロー

```mermaid
sequenceDiagram
    participant User as ユーザー
    participant CLI as enbu CLI
    participant GHCR as GHCR

    User->>CLI: enbu push
    CLI->>GHCR: Control DAG を取得し署名の連鎖を検証
    GHCR-->>CLI: 検証済みメンバー
    CLI->>GHCR: 現在のrevisionを取得
    CLI->>CLI: 変えたファイルを環境のものとマージ
    CLI->>CLI: メンバーの recipient 向けに age で暗号化
    CLI->>CLI: 署名鍵でStateに署名
    CLI->>GHCR: 現在のrevisionの隣に新しいrevisionを公開
    GHCR-->>CLI: 完了
    CLI-->>User: ✓ Files sent
```

### メンバー追加フロー

```mermaid
sequenceDiagram
    participant New as 新メンバー
    participant Admin as 管理者
    participant CLI as enbu CLI
    participant GHCR as GHCR

    New->>CLI: enbu init (共有された enbu.toml)
    CLI->>GHCR: genesis digestからControlを検証
    CLI->>GHCR: 参加依頼 r-{digest} を公開（権限なし）
    CLI-->>New: 承認待ち、フィンガープリント a1b2-c3d4-...

    New-->>Admin: フィンガープリントを別経路で伝える
    Admin->>CLI: enbu member approve
    CLI->>GHCR: 依頼一覧を取得しフィンガープリントを表示
    Admin->>CLI: 一致を確認して確定
    CLI->>GHCR: 管理者署名のControlを追記
    CLI->>GHCR: 全環境を再暗号化・再署名

    New->>CLI: enbu pull
    CLI->>GHCR: ControlとStateを検証
    CLI->>CLI: 自分の秘密鍵で復号
    CLI-->>New: .env に書き出し
```
