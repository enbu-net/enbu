package app

import (
	"encoding/base64"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
)

func TestCleanFilePathRefusesWhatEscapesOrRunsCode(t *testing.T) {
	t.Parallel()
	for _, path := range []string{
		"", "/etc/passwd", "../outside", "a/../../b", "./a", "a//b", "a/",
		".git/hooks/pre-commit", ".GIT/config", "sub/.git/config", ".vscode/tasks.json",
		".g\u0131t/hooks/pre-commit", ".v\u017fcode/tasks.json", ".g\u0131tignore",
		".idea/workspace.xml", ".github/workflows/x.yml", ".husky/pre-commit",
		".claude/settings.json", ".cursor/rules", ".zed/tasks.json", ".mise.toml", "sub/mise.toml",
		".tool-versions", ".pre-commit-config.yaml", "lefthook.yml",
		".envrc", "sub/.envrc", ".gitattributes", "sub/.gitmodules", ".gitignore",
		"enbu.toml", "ENBU.TOML",
		"C:/x", "a:b", `a\b`, "a*b", "a?b", "a|b", "a<b", `a"b`,
		"git.", "x ", " x", "GIT~1/config", "CON", "nul.txt", "COM1.log", "lpt9",
		"a\x00b", "a\nb", ".g\u200cit/config", ".g\u034fit/config", ".g\ufe0fit/config", "bad\xffutf8",
		strings.Repeat("a", 256), strings.Repeat("a/", 600) + "a",
	} {
		if _, err := cleanFilePath(path); !apperr.Is(err, apperr.CodeFilePathInvalid) {
			t.Errorf("cleanFilePath(%q) = %v, want file_path_invalid", path, err)
		}
	}
	for _, path := range []string{
		"cert.pem", "certs/server.key", "config/app.json", "sub/.env", ".env", ".env.prod", "日本語/鍵.pem", "a.git", ".gitlab-ci.yml",
		".g\u0131t-backup/hooks.txt", ".v\u017fcode-notes/tasks.json", ".g\u0131tignore.bak",
	} {
		if got, err := cleanFilePath(path); err != nil || got != path {
			t.Errorf("cleanFilePath(%q) = %q, %v", path, got, err)
		}
	}
	// macOS gives decomposed names; the environment keeps one form.
	if got, err := cleanFilePath("cafe\u0301.pem"); err != nil || got != "caf\u00e9.pem" {
		t.Errorf("NFC: got %q, %v", got, err)
	}
}

func filesApp(t *testing.T) *App {
	t.Helper()
	a := newAlice(t)
	a.DataDir = t.TempDir()
	return a
}

func TestAddFileAndPullItBack(t *testing.T) {
	t.Parallel()
	a := filesApp(t)
	dir := a.RepositoryDir
	cert := []byte("-----BEGIN CERTIFICATE-----\nabc\n-----END CERTIFICATE-----\n\x00\xff")
	if err := os.MkdirAll(filepath.Join(dir, "certs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "certs", "server.pem"), cert, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := a.AddFile(bg, Env(""), "certs/server.pem", cert); err != nil {
		t.Fatal(err)
	}
	// Added files stay out of Git from the moment they are shared.
	if ignore, err := os.ReadFile(filepath.Join(dir, ".gitignore")); err != nil || !strings.Contains(string(ignore), "/certs/server.pem") {
		t.Fatalf(".gitignore = %q, %v", ignore, err)
	}
	files, err := a.ListFiles(bg, "")
	if err != nil || len(files) != 2 || files[0].Path != ".env" || files[1] != (EnvironmentFile{Path: "certs/server.pem", Size: len(cert)}) {
		t.Fatalf("ListFiles = %v, %v", files, err)
	}
	// The variables are the lines of .env: the certificate is not one.
	if secrets := mustSecrets(t, a, ""); len(secrets) != 1 || secrets["KEY"] != "v1" {
		t.Fatalf("secrets = %v", secrets)
	}
	// The adder's own copy counts as written by enbu: no question, no refusal.
	written, err := a.PullToFolder(bg, "", PullOptions{ConfirmAll: true})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(written.Files.Written, []string{".env", "certs/server.pem"}) || len(written.Files.Pending) != 0 || len(written.Files.Blocked) != 0 {
		t.Fatalf("files = %+v", written.Files)
	}
	// Removing the local copy and pulling restores it, privately.
	if err := os.Remove(filepath.Join(dir, "certs", "server.pem")); err != nil {
		t.Fatal(err)
	}
	if _, err := a.PullToFolder(bg, "", PullOptions{ConfirmAll: true}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, "certs", "server.pem"))
	if err != nil || string(got) != string(cert) {
		t.Fatalf("pulled file = %q, %v", got, err)
	}
	if info, _ := os.Stat(filepath.Join(dir, "certs", "server.pem")); runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("file mode = %o, want 600", info.Mode().Perm())
	}
	ignore, _ := os.ReadFile(filepath.Join(dir, ".gitignore"))
	if !strings.Contains(string(ignore), "/certs/server.pem\n") {
		t.Errorf(".gitignore does not keep the file out of Git:\n%s", ignore)
	}
	// Removing the file from the environment keeps the copy here, and
	// leaves the caller's paths as they were.
	named := []string{"certs/server.pem"}
	if err := a.RemoveFiles(bg, Env(""), named); err != nil || named[0] != "certs/server.pem" {
		t.Fatal(err, named)
	}
	written, err = a.PullToFolder(bg, "", PullOptions{ConfirmAll: true})
	if err != nil {
		t.Fatal(err)
	}
	if len(written.Files.Removed) != 0 {
		t.Fatalf("removed = %v", written.Files.Removed)
	}
	if _, err := os.Stat(filepath.Join(dir, "certs", "server.pem")); err != nil {
		t.Fatalf("copy here is gone: %v", err)
	}
	if err := a.RemoveFiles(bg, Env(""), []string{"certs/server.pem"}); !apperr.Is(err, apperr.CodeFileMissing) {
		t.Fatalf("deleting a missing file = %v", err)
	}
}

func TestAddFileRefusesBadPathsAndSizes(t *testing.T) {
	t.Parallel()
	a := filesApp(t)
	if err := a.AddFile(bg, Env(""), ".git/hooks/pre-commit", []byte("#!/bin/sh\n")); !apperr.Is(err, apperr.CodeFilePathInvalid) {
		t.Fatalf("protected path = %v", err)
	}
	if err := a.AddFile(bg, Env(""), "big.bin", make([]byte, MaxFileBytes+1)); !apperr.Is(err, apperr.CodeFileTooLarge) {
		t.Fatalf("large file = %v", err)
	}
	// Fill the environment to the byte, its .env included.
	files, err := a.ListFiles(bg, "")
	if err != nil {
		t.Fatal(err)
	}
	room := MaxFilesBytes
	for _, f := range files {
		room -= f.Size
	}
	for i := 0; room > 0; i++ {
		size := min(room, MaxFileBytes)
		if err := a.AddFile(bg, Env(""), "f"+string(rune('a'+i))+".bin", make([]byte, size)); err != nil {
			t.Fatal(err)
		}
		room -= size
	}
	if err := a.AddFile(bg, Env(""), "one-more.bin", []byte("x")); !apperr.Is(err, apperr.CodeFileTooLarge) {
		t.Fatalf("over the total = %v", err)
	}
}

func TestPullAsksBeforeSavingNewPathsAndNeverReplacesOthersFiles(t *testing.T) {
	t.Parallel()
	alice := filesApp(t)
	if err := alice.AddFile(bg, Env(""), "config/app.json", []byte(`{"k":1}`)); err != nil {
		t.Fatal(err)
	}
	bob := approved(t, alice)
	bob.DataDir = t.TempDir()
	path := filepath.Join(bob.RepositoryDir, "config", "app.json")

	written, err := bob.PullToFolder(bg, "", PullOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// .env is a file like any other: a first pull asks about it too.
	if !slices.Equal(written.Files.Pending, []string{".env", "config/app.json"}) || len(written.Files.Written) != 0 {
		t.Fatalf("first pull = %+v", written.Files)
	}
	for _, p := range []string{path, filepath.Join(bob.RepositoryDir, ".env")} {
		if _, err := os.Stat(p); !os.IsNotExist(err) {
			t.Fatalf("a new path was written without confirmation: %v", err)
		}
	}

	// Bob's own file is in the way: confirming does not overwrite it.
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	written, err = bob.PullToFolder(bg, "", PullOptions{Confirm: written.Files.Pending})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(written.Files.Blocked, []string{"config/app.json"}) || !slices.Equal(written.Files.Written, []string{".env"}) {
		t.Fatalf("blocked = %+v", written.Files)
	}
	if got, _ := os.ReadFile(path); string(got) != "mine" {
		t.Fatalf("bob's file was replaced: %q", got)
	}
	// A confirmation that wrote nothing is not kept: once Bob's file is gone,
	// the path is asked about again rather than saved without a question.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	if written, err = bob.PullToFolder(bg, "", PullOptions{}); err != nil || !slices.Equal(written.Files.Pending, []string{"config/app.json"}) {
		t.Fatalf("after the blocker left = %+v, %v", written, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("written without a new confirmation: %v", err)
	}
	if err := os.WriteFile(path, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Replacing that one file overwrites it and leaves .env, which Bob
	// changed, alone; from then on enbu owns it and updates it.
	env := filepath.Join(bob.RepositoryDir, ".env")
	dotenv, err := os.ReadFile(env)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(env, append(dotenv, "LOCAL_ONLY=1\n"...), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := bob.PullToFolder(bg, "", PullOptions{ReplaceFiles: []string{"config/app.json"}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(env); !strings.Contains(string(got), "LOCAL_ONLY=") {
		t.Fatalf("replacing a file replaced .env too:\n%s", got)
	}
	if got, _ := os.ReadFile(path); string(got) != `{"k":1}` {
		t.Fatalf("after replace = %q", got)
	}
	if err := alice.AddFile(bg, Env(""), "config/app.json", []byte(`{"k":2}`)); err != nil {
		t.Fatal(err)
	}
	if written, err = bob.PullToFolder(bg, "", PullOptions{ConfirmAll: true}); err != nil || !slices.Equal(written.Files.Written, []string{"config/app.json"}) {
		t.Fatalf("update = %+v, %v", written, err)
	}
	if got, _ := os.ReadFile(path); string(got) != `{"k":2}` {
		t.Fatalf("after update = %q", got)
	}
	// Bob edits it by hand: the next change from the team does not clobber it.
	if err := os.WriteFile(path, []byte("edited"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := alice.AddFile(bg, Env(""), "config/app.json", []byte(`{"k":3}`)); err != nil {
		t.Fatal(err)
	}
	if written, err = bob.PullToFolder(bg, "", PullOptions{ConfirmAll: true}); err != nil || !slices.Equal(written.Files.Blocked, []string{".env", "config/app.json"}) {
		t.Fatalf("edited = %+v, %v", written, err)
	}
}

func TestPullRefusesPlantedPathsAndLinks(t *testing.T) {
	t.Parallel()
	alice := filesApp(t)
	// A member writing the reserved key directly, past AddFile's checks.
	err := alice.changeEnvironment(bg, Env(""), writeRequest{op: "add", change: func(secrets envContent) error {
		secrets[fileKey(".git/hooks/pre-commit")] = base64.StdEncoding.EncodeToString([]byte("#!/bin/sh\nevil\n"))
		return nil
	}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := alice.PullToFolder(bg, "", PullOptions{ConfirmAll: true}); !apperr.Is(err, apperr.CodeFilePathInvalid) {
		t.Fatalf("planted path = %v", err)
	}
	if _, err := os.Stat(filepath.Join(alice.RepositoryDir, ".git", "hooks", "pre-commit")); !os.IsNotExist(err) {
		t.Fatalf("hook written: %v", err)
	}

	bob := filesApp(t)
	if err := bob.AddFile(bg, Env(""), "linked/x.txt", []byte("x")); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(bob.RepositoryDir, "linked")); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlink privilege unavailable: %v", err)
		}
		t.Fatal(err)
	}
	written, err := bob.PullToFolder(bg, "", PullOptions{ConfirmAll: true, Replace: true})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(written.Files.Blocked, []string{"linked/x.txt"}) {
		t.Fatalf("link = %+v", written.Files)
	}
	if entries, _ := os.ReadDir(outside); len(entries) != 0 {
		t.Fatalf("wrote through a link: %v", entries)
	}
}

func TestFileConflictsAreForAPersonAndRestoreBringsFilesBack(t *testing.T) {
	t.Parallel()
	a := filesApp(t)
	if err := a.AddFile(bg, Env(""), "a.txt", []byte("one")); err != nil {
		t.Fatal(err)
	}
	// History restore brings back the files of a revision, not only variables.
	if err := a.AddFile(bg, Env(""), "a.txt", []byte("two")); err != nil {
		t.Fatal(err)
	}
	if err := a.AddFile(bg, Env(""), "b.txt", []byte("new")); err != nil {
		t.Fatal(err)
	}
	entries, err := a.ListHistory(bg, "")
	if err != nil {
		t.Fatal(err)
	}
	// Pick the entry that holds a.txt=one and no b.txt.
	h, err := a.openHistory(bg, "")
	if err != nil {
		t.Fatal(err)
	}
	one, idx := base64.StdEncoding.EncodeToString([]byte("one")), 0
	for _, e := range entries {
		content, err := h.contentAt(bg, e.Index)
		if err != nil {
			t.Fatal(err)
		}
		if _, hasB := content[fileKey("b.txt")]; content[fileKey("a.txt")] == one && !hasB {
			idx = e.Index
		}
	}
	h.Close()
	if idx == 0 {
		t.Fatalf("no entry holds a.txt=one: %+v", entries)
	}
	if err := a.RestoreHistory(bg, "", idx); err != nil {
		t.Fatal(err)
	}
	pulled, err := a.PullToFolder(bg, "", PullOptions{ConfirmAll: true})
	if err != nil || !slices.Equal(pulled.Files.Written, []string{".env", "a.txt"}) {
		t.Fatalf("pull after restore = %+v, %v", pulled, err)
	}
	if got, err := os.ReadFile(filepath.Join(a.RepositoryDir, "a.txt")); err != nil || string(got) != "one" {
		t.Fatalf("a.txt after restore = %q, %v", got, err)
	}
}

func TestConcurrentFileEditsAreAConflictAPersonSettles(t *testing.T) {
	t.Parallel()
	alice, bob := sharedWorkspace(t)
	if err := alice.AddFile(bg, Env("default"), "a.txt", []byte("base")); err != nil {
		t.Fatal(err)
	}
	raceOnPublish(alice, func() {
		if err := bob.AddFile(bg, Env("default"), "a.txt", []byte("bob")); err != nil {
			t.Error(err)
		}
	})
	if err := alice.AddFile(bg, Env("default"), "a.txt", []byte("alice")); err != nil {
		t.Fatal(err)
	}
	set, err := alice.ListConflicts(bg, "default")
	if err != nil || len(set.Conflicts) != 1 || set.Conflicts[0].Key != fileKey("a.txt") {
		t.Fatalf("conflicts = %+v, %v", set, err)
	}
	if _, err := alice.PullToFolder(bg, "default", PullOptions{ConfirmAll: true}); !apperr.Is(err, apperr.CodeEditConflict) {
		t.Fatalf("pull during a conflict = %v", err)
	}
	// A value typed for a file, not one of its stored versions, would leave
	// every reader unable to decode the environment.
	for _, bad := range []string{"typed text", base64.StdEncoding.EncodeToString(make([]byte, MaxFileBytes+1))} {
		err := alice.ResolveConflicts(bg, "default", set.Heads, []ConflictChoice{{Key: fileKey("a.txt"), Value: bad}})
		if !apperr.Is(err, apperr.CodeInvalidArgument) && !apperr.Is(err, apperr.CodeFileTooLarge) {
			t.Fatalf("resolving a file with a value that is not one = %v", err)
		}
	}
	pick := set.Conflicts[0].Candidates[0].Value
	if err := alice.ResolveConflicts(bg, "default", set.Heads, []ConflictChoice{{Key: fileKey("a.txt"), Value: pick}}); err != nil {
		t.Fatal(err)
	}
	if files, err := alice.ListFiles(bg, "default"); err != nil || len(files) != 2 {
		t.Fatalf("after resolving = %v, %v", files, err)
	}
}

func TestFilesOfRefusesWhatEnbuWouldNotStore(t *testing.T) {
	t.Parallel()
	enc := base64.StdEncoding.EncodeToString
	named := "café.txt" // "café" in NFD: a second key for café.txt
	for name, m := range map[string]map[string]string{
		"not NFC":        {fileKey(named): enc([]byte("x"))},
		"file too large": {fileKey("big.bin"): enc(make([]byte, MaxFileBytes+1))},
	} {
		if _, err := envContent(m).files(); err == nil {
			t.Errorf("%s: filesOf accepted it", name)
		}
	}
	many := map[string]string{}
	for i := range MaxFiles + 1 {
		many[fileKey(fmt.Sprintf("f%d.txt", i))] = enc([]byte("x"))
	}
	if _, err := envContent(many).files(); !apperr.Is(err, apperr.CodeFileTooLarge) {
		t.Errorf("too many files = %v", err)
	}
}

func TestPullMakesAMatchingFilePrivate(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no permission bits for others")
	}
	a := filesApp(t)
	if err := a.AddFile(bg, Env(""), "a.txt", []byte("one")); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(a.RepositoryDir, "a.txt")
	if err := os.WriteFile(path, []byte("one"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := a.PullToFolder(bg, "", PullOptions{ConfirmAll: true}); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(path); err != nil || info.Mode().Perm() != 0o600 {
		t.Fatalf("mode = %v, %v", info.Mode(), err)
	}
}

func TestConcurrentEditsOfDifferentLinesMerge(t *testing.T) {
	t.Parallel()
	alice, bob := sharedWorkspace(t)
	if err := alice.AddFile(bg, Env("default"), "app.conf", []byte("A=1\nB=2\nC=3\n")); err != nil {
		t.Fatal(err)
	}
	raceOnPublish(alice, func() {
		if err := bob.AddFile(bg, Env("default"), "app.conf", []byte("A=1\nB=2\nC=3\nD=4\n")); err != nil {
			t.Error(err)
		}
	})
	if err := alice.AddFile(bg, Env("default"), "app.conf", []byte("A=9\nB=2\nC=3\n")); err != nil {
		t.Fatal(err)
	}
	if set, err := alice.ListConflicts(bg, "default"); err != nil || len(set.Conflicts) != 0 {
		t.Fatalf("conflicts = %+v, %v", set, err)
	}
	alice.DataDir = t.TempDir()
	if _, err := alice.PullToFolder(bg, "default", PullOptions{ConfirmAll: true}); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(alice.RepositoryDir, "app.conf"))
	if err != nil || string(got) != "A=9\nB=2\nC=3\nD=4\n" {
		t.Fatalf("merged file = %q, %v", got, err)
	}
}

// A file enbu does not share leaves .gitignore as it was.
func TestRefusedAddFileLeavesGitignoreAlone(t *testing.T) {
	t.Parallel()
	a := filesApp(t)
	if err := a.AddFile(bg, Env("nonexistent"), "certs/server.pem", []byte("x")); err == nil {
		t.Fatal("added a file to an environment that does not exist")
	}
	if ignore, err := os.ReadFile(filepath.Join(a.RepositoryDir, ".gitignore")); err == nil && strings.Contains(string(ignore), "server.pem") {
		t.Fatalf(".gitignore = %q", ignore)
	}
}
