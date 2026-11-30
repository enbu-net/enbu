package app

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
)

func TestCleanFilePathRefusesWhatEscapesOrRunsCode(t *testing.T) {
	for _, path := range []string{
		"", "/etc/passwd", "../outside", "a/../../b", "./a", "a//b", "a/",
		".git/hooks/pre-commit", ".GIT/config", "sub/.git/config", ".vscode/tasks.json",
		".idea/workspace.xml", ".github/workflows/x.yml", ".husky/pre-commit",
		".envrc", "sub/.envrc", ".gitattributes", "sub/.gitmodules", ".gitignore",
		"enbu.toml", ".env", ".env.prod", ".ENV",
		"C:/x", "a:b", `a\b`, "a*b", "a?b", "a|b", "a<b", `a"b`,
		"git.", "x ", " x", "GIT~1/config", "CON", "nul.txt", "COM1.log", "lpt9",
		"a\x00b", "a\nb", ".g\u200cit/config", "bad\xffutf8",
		strings.Repeat("a", 256), strings.Repeat("a/", 600) + "a",
	} {
		if _, err := cleanFilePath(path); !apperr.Is(err, apperr.CodeFilePathInvalid) {
			t.Errorf("cleanFilePath(%q) = %v, want file_path_invalid", path, err)
		}
	}
	for _, path := range []string{"cert.pem", "certs/server.key", "config/app.json", "sub/.env", "日本語/鍵.pem", "a.git", ".gitlab-ci.yml"} {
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
	a.Runtime = &Runtime{LocalStateDir: t.TempDir()}
	return a
}

func TestAddFileAndPullItBack(t *testing.T) {
	a := filesApp(t)
	dir := a.RepositoryDir
	cert := []byte("-----BEGIN CERTIFICATE-----\nabc\n-----END CERTIFICATE-----\n\x00\xff")
	if err := os.MkdirAll(filepath.Join(dir, "certs"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "certs", "server.pem"), cert, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := a.AddFile(bg, "", "certs/server.pem", cert); err != nil {
		t.Fatal(err)
	}
	files, err := a.ListFiles(bg, "")
	if err != nil || len(files) != 1 || files[0] != (EnvironmentFile{Path: "certs/server.pem", Size: len(cert)}) {
		t.Fatalf("ListFiles = %v, %v", files, err)
	}
	// Variables stay variables: the file is not one.
	if secrets := mustSecrets(t, a, ""); len(secrets) != 1 || secrets["KEY"] != "v1" {
		t.Fatalf("secrets = %v", secrets)
	}
	// The adder's own copy counts as written by enbu: no question, no refusal.
	written, err := a.PullSecretsToFileWith(bg, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(written.Files.Written, []string{"certs/server.pem"}) || len(written.Files.Pending) != 0 || len(written.Files.Blocked) != 0 {
		t.Fatalf("files = %+v", written.Files)
	}
	// Removing the local copy and pulling restores it, privately.
	if err := os.Remove(filepath.Join(dir, "certs", "server.pem")); err != nil {
		t.Fatal(err)
	}
	if _, err := a.PullSecretsToFileWith(bg, "", false); err != nil {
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
	// Deleting the file from the environment removes the copy a pull wrote.
	if err := a.DeleteFile(bg, "", "certs/server.pem"); err != nil {
		t.Fatal(err)
	}
	written, err = a.PullSecretsToFileWith(bg, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(written.Files.Removed, []string{"certs/server.pem"}) {
		t.Fatalf("removed = %v", written.Files.Removed)
	}
	if _, err := os.Stat(filepath.Join(dir, "certs", "server.pem")); !os.IsNotExist(err) {
		t.Fatalf("file still there: %v", err)
	}
	if err := a.DeleteFile(bg, "", "certs/server.pem"); !apperr.Is(err, apperr.CodeFileMissing) {
		t.Fatalf("deleting a missing file = %v", err)
	}
}

func TestAddFileRefusesBadPathsAndSizes(t *testing.T) {
	a := filesApp(t)
	if err := a.AddFile(bg, "", ".git/hooks/pre-commit", []byte("#!/bin/sh\n")); !apperr.Is(err, apperr.CodeFilePathInvalid) {
		t.Fatalf("protected path = %v", err)
	}
	if err := a.AddFile(bg, "", "big.bin", make([]byte, MaxFileBytes+1)); !apperr.Is(err, apperr.CodeFileTooLarge) {
		t.Fatalf("large file = %v", err)
	}
	for i := 0; i < MaxFilesBytes/MaxFileBytes; i++ {
		if err := a.AddFile(bg, "", "f"+string(rune('a'+i))+".bin", make([]byte, MaxFileBytes)); err != nil {
			t.Fatal(err)
		}
	}
	if err := a.AddFile(bg, "", "one-more.bin", []byte("x")); !apperr.Is(err, apperr.CodeFileTooLarge) {
		t.Fatalf("over the total = %v", err)
	}
}

func TestPullAsksBeforeSavingNewPathsAndNeverReplacesOthersFiles(t *testing.T) {
	alice := filesApp(t)
	if err := alice.AddFile(bg, "", "config/app.json", []byte(`{"k":1}`)); err != nil {
		t.Fatal(err)
	}
	bob := approved(t, alice)
	bob.Runtime = &Runtime{LocalStateDir: t.TempDir()}
	path := filepath.Join(bob.RepositoryDir, "config", "app.json")

	written, err := bob.PullSecretsToFileWith(bg, "", false)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(written.Files.Pending, []string{"config/app.json"}) || len(written.Files.Written) != 0 {
		t.Fatalf("first pull = %+v", written.Files)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("a new path was written without confirmation: %v", err)
	}
	// .env is written regardless.
	if _, err := os.Stat(filepath.Join(bob.RepositoryDir, ".env")); err != nil {
		t.Fatal(err)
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
	if !slices.Equal(written.Files.Blocked, []string{"config/app.json"}) {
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
	if written, err = bob.PullSecretsToFileWith(bg, "", false); err != nil || !slices.Equal(written.Files.Pending, []string{"config/app.json"}) {
		t.Fatalf("after the blocker left = %+v, %v", written, err)
	}
	if _, err := os.Stat(path); !os.IsNotExist(err) {
		t.Fatalf("written without a new confirmation: %v", err)
	}
	if err := os.WriteFile(path, []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Replacing that one file overwrites it and leaves .env's local
	// variables alone; from then on enbu owns it and updates it.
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
		t.Fatalf("replacing a file dropped local variables:\n%s", got)
	}
	if got, _ := os.ReadFile(path); string(got) != `{"k":1}` {
		t.Fatalf("after replace = %q", got)
	}
	if err := alice.AddFile(bg, "", "config/app.json", []byte(`{"k":2}`)); err != nil {
		t.Fatal(err)
	}
	if written, err = bob.PullSecretsToFileWith(bg, "", false); err != nil || !slices.Equal(written.Files.Written, []string{"config/app.json"}) {
		t.Fatalf("update = %+v, %v", written, err)
	}
	if got, _ := os.ReadFile(path); string(got) != `{"k":2}` {
		t.Fatalf("after update = %q", got)
	}
	// Bob edits it by hand: the next change from the team does not clobber it.
	if err := os.WriteFile(path, []byte("edited"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := alice.AddFile(bg, "", "config/app.json", []byte(`{"k":3}`)); err != nil {
		t.Fatal(err)
	}
	if written, err = bob.PullSecretsToFileWith(bg, "", false); err != nil || !slices.Equal(written.Files.Blocked, []string{"config/app.json"}) {
		t.Fatalf("edited = %+v, %v", written, err)
	}
}

func TestPullRefusesPlantedPathsAndLinks(t *testing.T) {
	alice := filesApp(t)
	// A member writing the reserved key directly, past AddFile's checks.
	err := alice.changeSecret(bg, "", "add", func(secrets map[string]string) error {
		secrets[fileKey(".git/hooks/pre-commit")] = base64.StdEncoding.EncodeToString([]byte("#!/bin/sh\nevil\n"))
		return nil
	})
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
	if err := bob.AddFile(bg, "", "linked/x.txt", []byte("x")); err != nil {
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
	a := filesApp(t)
	if err := a.AddFile(bg, "", "a.txt", []byte("one")); err != nil {
		t.Fatal(err)
	}
	// History restore brings back the files of a revision, not only variables.
	if err := a.AddFile(bg, "", "a.txt", []byte("two")); err != nil {
		t.Fatal(err)
	}
	if err := a.AddFile(bg, "", "b.txt", []byte("new")); err != nil {
		t.Fatal(err)
	}
	entries, err := a.ListHistory(bg, "")
	if err != nil {
		t.Fatal(err)
	}
	// entries are newest first: 1 b.txt, 2 a.txt=two, 3 a.txt=one.
	if err := a.RestoreHistory(bg, "", 3); err != nil {
		t.Fatalf("restore (%d entries): %v", len(entries), err)
	}
	files, err := a.ListFiles(bg, "")
	if err != nil || len(files) != 1 || files[0].Path != "a.txt" || files[0].Size != 3 {
		t.Fatalf("after restore = %v, %v", files, err)
	}
}

func TestConcurrentFileEditsAreAConflictAPersonSettles(t *testing.T) {
	alice, bob := sharedWorkspace(t)
	if err := alice.AddFile(bg, "default", "a.txt", []byte("base")); err != nil {
		t.Fatal(err)
	}
	raceOnPublish(alice, func() {
		if err := bob.AddFile(bg, "default", "a.txt", []byte("bob")); err != nil {
			t.Error(err)
		}
	})
	if err := alice.AddFile(bg, "default", "a.txt", []byte("alice")); err != nil {
		t.Fatal(err)
	}
	set, err := alice.ListConflicts(bg, "default")
	if err != nil || len(set.Conflicts) != 1 || set.Conflicts[0].Key != fileKey("a.txt") {
		t.Fatalf("conflicts = %+v, %v", set, err)
	}
	if _, err := alice.PullToFolder(bg, "default", PullOptions{ConfirmAll: true}); !apperr.Is(err, apperr.CodeSecretConflict) {
		t.Fatalf("pull during a conflict = %v", err)
	}
	pick := set.Conflicts[0].Candidates[0].Value
	if err := alice.ResolveSecrets(bg, "default", set.Heads, []SecretChoice{{Key: fileKey("a.txt"), Value: pick}}); err != nil {
		t.Fatal(err)
	}
	if files, err := alice.ListFiles(bg, "default"); err != nil || len(files) != 1 {
		t.Fatalf("after resolving = %v, %v", files, err)
	}
}
