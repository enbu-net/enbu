package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/enbu-net/enbu/pkg/fsutil"
	"github.com/opencontainers/go-digest"
)

// FilesWritten is what a pull did with an environment's files.
type FilesWritten struct {
	Written []string `json:"written"` // written, or already holding the environment's content
	// Pending are paths this device has not written before. A pull writes a
	// file at a new path only after the person confirmed it, so a member
	// cannot quietly place files on everyone's computer.
	Pending []string `json:"pending"`
	// Blocked are paths where a file enbu did not write is in the way; a pull
	// with replace overwrites them.
	Blocked []string `json:"blocked"`
	Removed []string `json:"removed"` // files an earlier pull wrote that the environment no longer has
	// Warnings are what went wrong without failing the pull, such as a
	// .gitignore it could not update or a file it could not remove.
	Warnings []Warning `json:"warnings"`
}

// PullOptions decide what a pull may write besides the dotenv file.
type PullOptions struct {
	// Replace overwrites the dotenv file even if it holds variables enbu does
	// not store, and files enbu did not write.
	Replace bool
	// Confirm are the new file paths the person agreed to have written.
	Confirm []string
	// ConfirmAll agrees to every new file path.
	ConfirmAll bool
	// ReplaceFiles are paths (FilesWritten.Blocked of an earlier pull) whose
	// files enbu did not write the person agreed to have replaced. Unlike
	// Replace, it leaves the dotenv file's local variables alone.
	ReplaceFiles []string
}

// localFiles returns the files this device wrote for resource, by path.
func localFiles(local *config.LocalConfig, resource string) map[string]config.FileRecord {
	if local.Files == nil {
		local.Files = map[string]map[string]config.FileRecord{}
	}
	if local.Files[resource] == nil {
		local.Files[resource] = map[string]config.FileRecord{}
	}
	return local.Files[resource]
}

func digestStrings(ds []digest.Digest) []string {
	out := make([]string, len(ds))
	for i, d := range ds {
		out[i] = d.String()
	}
	return out
}

// adoptLocalFile records path as written by enbu when the folder already
// holds exactly data there: the person who adds a file from its place needs
// no confirmation to pull it back. It is best effort.
func (a *App) adoptLocalFile(ctx context.Context, workspace, resource, name string, data []byte, base []digest.Digest) {
	_ = a.updateLocalState(ctx, workspace, func(local *config.LocalConfig) error {
		return a.withFolder(func(root *os.Root) error {
			if !regularFile(root, name) {
				return errNoChange
			}
			existing, err := root.ReadFile(filepath.FromSlash(name))
			if err != nil || environment.FileDigest(existing) != environment.FileDigest(data) {
				return errNoChange
			}
			localFiles(local, resource)[name] = config.FileRecord{Digest: environment.FileDigest(data), Base: digestStrings(base)}
			return nil
		})
	})
}

// folder is the workspace's folder, where a pull writes.
func (a *App) folder() string {
	if a.RepositoryDir != "" {
		return a.RepositoryDir
	}
	return "."
}

// confirmations are the paths a person confirmed saving, and those of them
// they confirmed replacing.
func (o PullOptions) confirmations() (confirmed, replace map[string]bool) {
	confirmed, replace = map[string]bool{}, map[string]bool{}
	for _, p := range o.Confirm {
		confirmed[p] = true
	}
	for _, p := range o.ReplaceFiles {
		confirmed[p], replace[p] = true, true
	}
	return confirmed, replace
}

// writeFiles writes files into the workspace's folder. Every write stays
// inside it through os.Root, refuses links and native aliases of protected
// paths (checkWritablePath), and creates a private, non-executable file. A
// path is written only once this device confirmed it, and a file enbu did not
// write is never replaced without opts.Replace. Files an earlier pull wrote
// that are no longer in the environment are removed if nobody changed them
// since. base are the revisions that hold files.
func (a *App) writeFiles(ctx context.Context, workspace, resource string, files map[string][]byte, base []digest.Digest, opts PullOptions) (*FilesWritten, error) {
	out := &FilesWritten{Written: []string{}, Pending: []string{}, Blocked: []string{}, Removed: []string{}, Warnings: []Warning{}}
	lock, err := a.lockLocalState(ctx)
	if err != nil {
		return nil, err
	}
	defer func() { _ = lock.Close() }()
	// Keep every file written so far out of Git, even when a later one fails.
	defer func() {
		if len(out.Written) == 0 {
			return
		}
		if err := a.ensureGitignoreFiles(out.Written); err != nil {
			out.Warnings = append(out.Warnings, gitignoreWarning(err))
		}
	}()
	local, err := a.loadLocalState(workspace)
	if err != nil {
		return nil, err
	}
	record := localFiles(local, resource)
	if len(files) == 0 && len(record) == 0 {
		return out, nil
	}
	root, err := os.OpenRoot(a.folder())
	if err != nil {
		return nil, err
	}
	defer func() { _ = root.Close() }()
	confirmed, replace := opts.confirmations()
	save := func() error { return a.saveLocalState(workspace, local) }
	for _, name := range slices.Sorted(maps.Keys(files)) {
		if err := ctx.Err(); err != nil {
			_ = save()
			return nil, err
		}
		data := files[name]
		prev, known := record[name]
		// A confirmation counts only once its file is written: a new path
		// that something blocked is asked about again, not saved later
		// without a question.
		if !known && !opts.ConfirmAll && !confirmed[name] {
			out.Pending = append(out.Pending, name)
			continue
		}
		written, err := writeFile(root, name, data, prev.Digest, opts.Replace || replace[name])
		if errors.Is(err, errFileInTheWay) {
			out.Blocked = append(out.Blocked, name)
			continue
		}
		if err != nil {
			_ = save()
			return nil, fmt.Errorf("writing %s: %w", name, err)
		}
		if written {
			record[name] = config.FileRecord{Digest: environment.FileDigest(data), Base: digestStrings(base)}
		}
		out.Written = append(out.Written, name)
	}
	removeDropped(root, files, record, out)
	if err := save(); err != nil {
		return nil, err
	}
	return out, nil
}

// removeDropped removes the files enbu wrote that files no longer holds, while
// they still hold what enbu wrote, and forgets them.
func removeDropped(root *os.Root, files map[string][]byte, record map[string]config.FileRecord, out *FilesWritten) {
	for _, name := range slices.Sorted(maps.Keys(record)) {
		if _, still := files[name]; still {
			continue
		}
		removed, err := removeWritten(root, name, record[name].Digest)
		if err != nil {
			// Keep the record, so the next pull tries again.
			out.Warnings = append(out.Warnings, pathWarning(WarningRemove, "remove", name, err))
			continue
		}
		if removed {
			out.Removed = append(out.Removed, name)
		}
		delete(record, name)
	}
}

var errFileInTheWay = errors.New("a file enbu did not write is in the way")

// writeFile writes data at name unless it is there already. prev is the
// digest of what enbu last wrote there: anything else in the way, a folder,
// a link or a file someone changed, is left alone unless replace is set, and
// a link or folder is never replaced.
func writeFile(root *os.Root, name string, data []byte, prev string, replace bool) (bool, error) {
	native := filepath.FromSlash(name)
	if err := checkWritablePath(root, name); err != nil {
		return false, err
	}
	info, err := root.Lstat(native)
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return false, err
	case !info.Mode().IsRegular():
		return false, errFileInTheWay
	default:
		if same, err := checkExisting(root, native, info, data, prev, replace); err != nil || same {
			return same, err
		}
	}
	if dir := path.Dir(name); dir != "." {
		if err := root.MkdirAll(filepath.FromSlash(dir), 0o755); err != nil {
			return false, err
		}
		// MkdirAll follows a link another process put there meanwhile only
		// inside the root; still refuse to write through one.
		if err := checkWritablePath(root, name); err != nil {
			return false, err
		}
	}
	if err := replaceFile(root, name, data); err != nil {
		return false, err
	}
	return true, nil
}

// checkExisting looks at the regular file already at native: it reports
// whether it holds data already (making it private), and refuses to replace a
// file enbu did not write last (prev) unless told to.
func checkExisting(root *os.Root, native string, info fs.FileInfo, data []byte, prev string, replace bool) (bool, error) {
	existing, err := root.ReadFile(native)
	if err != nil {
		return false, err
	}
	sum := environment.FileDigest(existing)
	if sum == environment.FileDigest(data) {
		if info.Mode().Perm() != 0o600 {
			if err := root.Chmod(native, 0o600); err != nil {
				return false, err
			}
		}
		return true, nil
	}
	if sum != prev && !replace {
		return false, errFileInTheWay
	}
	return false, nil
}

// replaceFile writes data to a private temporary file beside name and renames
// it over name.
func replaceFile(root *os.Root, name string, data []byte) error {
	return writeStaged(root, name, func(f *os.File) error { _, err := f.Write(data); return err }, nil)
}

// writeStaged streams to a private sibling and only installs a completely
// verified file. A caller can recheck the local base just before the rename.
func writeStaged(root *os.Root, name string, write func(*os.File) error, check func() error) error {
	native := filepath.FromSlash(name)
	var suffix [8]byte
	_, _ = rand.Read(suffix[:])
	tmp := filepath.FromSlash(path.Join(path.Dir(name), ".enbu-"+hex.EncodeToString(suffix[:])+".tmp"))
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	werr := write(f)
	if werr == nil {
		werr = fsutil.Sync(f)
	}
	if cerr := f.Close(); werr == nil {
		werr = cerr
	}
	if werr == nil {
		// Check the destination once more just before the file appears: a
		// link or protected native alias put in since stays unused.
		werr = checkWritablePath(root, name)
	}
	if werr == nil && check != nil {
		werr = check()
	}
	if werr == nil {
		werr = root.Rename(tmp, native)
	}
	if werr != nil {
		_ = root.Remove(tmp)
		return werr
	}
	return nil
}

// checkNoLinks refuses a path whose folders are symbolic links: os.Root keeps
// a write inside the folder, and this keeps a path a member wrote into the
// environment from reaching through a link elsewhere inside it, such as into
// .git. It checks before the write and again just before the rename, not
// atomically: a local process that swaps a folder for a link in between can
// still redirect the write inside the folder. Such a process can already
// write there, so the guard is against shared paths, not local processes.
func checkNoLinks(root *os.Root, name string) error {
	segments := strings.Split(name, "/")
	for i := 1; i < len(segments); i++ {
		info, err := root.Lstat(filepath.FromSlash(strings.Join(segments[:i], "/")))
		if errors.Is(err, fs.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return errFileInTheWay
		}
	}
	return nil
}

func regularFile(root *os.Root, name string) bool {
	if checkWritablePath(root, name) != nil {
		return false
	}
	info, err := root.Lstat(filepath.FromSlash(name))
	return err == nil && info.Mode().IsRegular()
}

// removeWritten removes the file enbu wrote at name if it still holds what
// enbu wrote (digest want), and reports whether it did. A file that is gone
// or that someone changed is left alone without an error; an error means the
// file is still there and a later pull may try again.
func removeWritten(root *os.Root, name, want string) (bool, error) {
	if want == "" || !regularFile(root, name) {
		return false, nil
	}
	native := filepath.FromSlash(name)
	existing, err := root.ReadFile(native)
	if err != nil {
		return false, err
	}
	if environment.FileDigest(existing) != want {
		return false, nil
	}
	if err := root.Remove(native); err != nil {
		return false, err
	}
	return true, nil
}
