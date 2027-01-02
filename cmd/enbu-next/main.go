// Command enbu-next provides a JSON CLI and a native desktop frontend for encrypted file sharing.
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"os"
	"strings"
	"syscall"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
)

const cancelled = "cancelled"

var errCancel = errors.New(cancelled)
var errReported = errors.New("reported as JSON")

func explainConnection(err error) string {
	switch {
	case errors.Is(err, errCreated):
		return "共有スペースは作成済みです。内容の表示だけができませんでした。接続情報を確認し、もう一度「作成する」を押すか「共有スペースを開く」から開いてください。"
	case errors.Is(err, store.ErrInUse):
		return "このスペースは、この端末の別の enbu（画面または自動処理）が使用中です。そちらを閉じてから、もう一度開いてください。"
	case errors.Is(err, errEndpoint):
		return "Amazon 以外の接続先です。接続先を確認して専用のキーを入力するか、この端末の AWS 設定を使うことを許可してください。"
	case errors.Is(err, errRole):
		return "変更後の権限を指定してください。共有をやめる場合は解除を明示してください。"
	case errors.Is(err, errAWS):
		return "AWS のアクセスキー ID とシークレットを両方入力してください。"
	case errors.Is(err, errConnection):
		return "保存先を読み取れません。アドレスと認証情報を確認し、管理者に読み取りと一覧取得の権限を依頼してください。"
	default:
		return ""
	}
}

func explain(err error) string {
	if message := explainConnection(err); message != "" {
		return message
	}
	if errors.Is(err, errConfirm) {
		return "確認が必要です。操作内容を見直してください。"
	}
	if errors.Is(err, errScope) {
		return "環境を指定してください。"
	}
	if errors.Is(err, errAuth) {
		return "GitHub のユーザー名と必要な権限のトークンを指定してください。"
	}
	switch {
	case errors.Is(err, next.ErrUncertain):
		return "反映されたか確認できません。再送せず、接続を確認して一覧を更新してください。"
	case errors.Is(err, next.ErrPaused):
		return "送信を一時停止しました。変更はすでに保存先へ届いている可能性があり、下書きを消しても後から共有されることがあります。一覧を確認し、再開するには「送信状況」で対象を選んで「同じ変更を再送」を押してください。"
	case errors.Is(err, next.ErrDraftUnavailable):
		return "下書きの内容を取得できません。接続を確認し、復元できない場合は手元の原本を選び直してください。"
	case errors.Is(err, next.ErrFull), errors.Is(err, syscall.ENOSPC):
		return "保存先の空き容量が不足しています。空きを確保し、「送信状況」から再開してください。元のファイルは残してください。"
	case errors.Is(err, errCancel):
		return "取り消しました。"
	case errors.Is(err, next.ErrReviewRequired):
		return "確認待ちの変更があります。共有をやめる前に、保留する内容を確認してください。"
	case errors.Is(err, next.ErrDenied):
		return "この操作の権限がありません。管理者に共有範囲と端末を確認してください。"
	case errors.Is(err, next.ErrDeletedName):
		return "この名前のファイルは削除済みです。一覧の「削除済み」から開いて「新しく共有する」を選ぶか、別の名前を指定してください。"
	case errors.Is(err, next.ErrConflict):
		return "別の変更がありました。一覧を更新してから、もう一度選んでください。"
	case errors.Is(err, next.ErrAudience):
		return "共有相手が変わったため、送信を止めました。送信済みの部分は残っています。共有相手を確認し、同じ元のファイルを選んで再開してください。"
	case errors.Is(err, next.ErrLate):
		return "共有状態が変わりました。自動では反映していません。申請の作り直し、または送信待ちの確認が必要です。"
	case errors.Is(err, next.ErrPending):
		return "中断した送信があります。元のファイルから再開してください。"
	case errors.Is(err, next.ErrFork):
		return "管理記録が前回の確認内容と一致しません。送信と削除を中止しました。管理者に最新の招待と保存先を確認してください。"
	case errors.Is(err, next.ErrMissing):
		return "対象がありません。まだ共有されていないか、すでに整理済みです。"
	case errors.Is(err, next.ErrInvalid), errors.Is(err, next.ErrIncomplete):
		return "形式か内容を確認できません。対象と接続を確認してください。"
	case errors.Is(err, next.ErrLimit):
		return "一度に扱う件数か管理情報が多すぎます。処理を分けてください。"
	case errors.Is(err, os.ErrExist):
		return "同名のファイルがあります。別の保存名を指定してください。"
	case errors.Is(err, os.ErrPermission):
		return "保存先にアクセスできません。書き込み権限のあるフォルダーを選んでください。"
	case errors.Is(err, context.Canceled):
		return "処理を中断しました。"
	case errors.Is(err, errDevice) && errors.Is(err, next.ErrAbsent):
		return "この端末に参加記録がありません。以前の保存先を確認してください。初めてなら招待から参加します。保存先を変える場合は元のスペースの「設定」を開いてください。"
	case errors.Is(err, errDevice):
		return "この端末の鍵を開けません。OS のキーチェーンまたはハードウェア鍵を確認してください。"
	default:
		return "処理を完了できませんでした。保存先・接続・認証と送信待ちを確認してください。"
	}
}

const usage = `enbu-next — encrypted file sharing
  enbu-next service --store URL      owner maintenance until Ctrl+C (or service --json)
  enbu-next rpc                      JSON Lines on stdin/stdout (one session)
  enbu-next ACTION --json            read one JSON object from stdin
  enbu-next ACTION --store URL [flags]

  init --confirm, open, join --invite CODE --path REQUEST, invite
  status, environments, create --label NAME
  compare --path FILE --anchor HASH --expected TOKEN [--name NAME] [--preview [--show-inputs]]
  upload --path FILE [--name NAME] [--expected TOKEN --confirm] [--review ID | --copy-as NAME [--copy-expected TOKEN] | --resolve]
  download --name NAME --path DEST [--version ID]
  delete --name NAME --expected TOKEN --confirm [--resolve]
  suggest --name NAME --anchor HASH --expected TOKEN [--preview [--show-inputs]]
  merge --name NAME --anchor HASH --expected TOKEN --id PREVIEW_HASH --confirm
  select-version --name NAME --anchor HASH --expected TOKEN --version ID [--copy-as NAME [--copy-expected TOKEN]] --confirm
  undo --name NAME --anchor HASH --expected TOKEN --confirm
  maintain --confirm
  overview --json, upload-files --json, save-files --json
  switch-storage --store OLD --new-store NEW --confirm
  check-storage, discard-download --confirm
  configure-environment --anchor HASH --label NAME [--archived] --confirm
  rename --anchor HASH --name OLD --expected TOKEN --copy-as NEW [--copy-expected TOKEN] --confirm
  remove-device --device ID (--preview | --review ID --confirm)
  approve --path REQUEST --role reader|writer --code CODE --label NAME --confirm
  approve --json    (batch entries use path, code, label, role)
  role --device ID --from ROLE (--role ROLE | --remove) --confirm
  offboard --device ID --from ROLE --anchor HASH --storage-revoked --confirm
  start-rekey --anchor HASH --confirm
  designate, disable-recovery, takeover, emergency-remove
  cut, rekey, prune, retry, restore, forget, cancel-upload, close

URL is s3://bucket/prefix or oci://ghcr.io/owner/package. For another S3 service add
?endpoint=https://HOST[&path_style=true][&region=NAME], and give its keys in JSON or pass
--system-credentials to send this computer's AWS settings there.
Use --scope ID on writes to select an environment. Multi-environment workspaces
require an explicit scope for scoped operations. Mutations needing review require
--confirm. Use JSON stdin for credentials. Only suggest and compare with --preview include file contents in JSON.
`

func run(ctx context.Context, args []string, in io.Reader, out io.Writer) error {
	if len(args) == 0 || args[0] == "--help" || args[0] == "help" {
		_, err := io.WriteString(out, usage)
		return err
	}
	s := &session{ctx: ctx}
	defer closeKeys()
	defer s.close()
	if args[0] == actService {
		return s.runService(args, in, out)
	}
	if args[0] == "rpc" {
		return s.lines(in, out)
	}
	o, err := arguments(args, in)
	r := failure(err)
	if err == nil {
		r = s.call(o)
	}
	if err := json.NewEncoder(out).Encode(r); err != nil {
		return err
	}
	if !r.OK {
		return errReported
	}
	return nil
}

func arguments(args []string, in io.Reader) (*operation, error) {
	if len(args) == 2 && args[1] == "--json" {
		raw, err := io.ReadAll(io.LimitReader(in, requestLimit+1))
		if err != nil {
			return nil, err
		}
		o, err := parseOperation(raw)
		if err != nil || o.Action != "" && o.Action != args[0] {
			return nil, next.ErrInvalid
		}
		o.Action = args[0]
		return o, nil
	}
	o := &operation{Action: args[0]}
	f := flag.NewFlagSet(program, flag.ContinueOnError)
	f.SetOutput(io.Discard)
	for k, v := range map[string]*string{
		"new-store": &o.NewStore, "store": &o.Store, "scope": &o.Scope, "name": &o.Name, "path": &o.Path,
		"device": &o.Device, "role": &o.Role, "from": &o.From, "label": &o.Label,
		"version": &o.Version, "expected": &o.Expected, "invite": &o.Invite,
		"review": &o.Review, "copy-as": &o.CopyAs, "copy-expected": &o.CopyExpected, "code": &o.Code, "id": &o.ID, "anchor": &o.Anchor,
	} {
		f.StringVar(v, k, "", "")
	}
	f.BoolVar(&o.Remove, "remove", false, "")
	f.BoolVar(&o.SystemCredentials, "system-credentials", false, "")
	f.BoolVar(&o.Folder, "folder", false, "")
	f.BoolVar(&o.Archived, "archived", false, "")
	f.BoolVar(&o.Preview, "preview", false, "")
	f.BoolVar(&o.ShowInputs, "show-inputs", false, "")
	f.BoolVar(&o.StorageRevoked, "storage-revoked", false, "")
	f.BoolVar(&o.Confirm, "confirm", false, "")
	f.BoolVar(&o.Resolve, "resolve", false, "")
	f.BoolVar(&o.Recovery, "recovery", false, "")
	if f.Parse(args[1:]) != nil || f.NArg() != 0 {
		return nil, next.ErrInvalid
	}
	return o, nil
}

const requestLimit = 1 << 20

func parseOperation(raw []byte) (*operation, error) {
	if len(raw) > requestLimit || !strings.HasPrefix(strings.TrimSpace(string(raw)), "{") {
		return nil, next.ErrInvalid
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	d.DisallowUnknownFields()
	var o operation
	if d.Decode(&o) != nil || !errors.Is(d.Decode(new(any)), io.EOF) {
		return nil, next.ErrInvalid
	}
	return &o, nil
}
