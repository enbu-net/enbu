package app

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func ignoreOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func readIgnoreTestFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	ignoreOK(t, err)
	return string(data)
}

func newGitOutput(t *testing.T) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	dir := t.TempDir()
	ignoreOK(t, exec.CommandContext(t.Context(), "git", "-C", dir, "init", "-q").Run())
	return dir
}

func assertGitIgnored(t *testing.T, dir, name string, ignored bool) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", "-C", dir, "check-ignore", "--quiet", "--", name)
	out, err := cmd.CombinedOutput()
	var exit *exec.ExitError
	if ignored && err == nil || !ignored && errors.As(err, &exit) && exit.ExitCode() == 1 {
		return
	}
	t.Fatalf("git check-ignore %q (want %t): %v %s", name, ignored, err, out)
}

func TestArtifactGitPullAndCheckout(t *testing.T) {
	t.Parallel()
	dir := newGitOutput(t)
	ctx := t.Context()
	a := &App{RepositoryDir: dir, DataDir: t.TempDir(), Identities: &apptest.Identities{}, Storage: storagetest.NewMemory()}
	loc, err := a.ArtifactInit(ctx, "s3://test")
	ignoreOK(t, err)
	var inputs []ArtifactInput
	for i, name := range []string{".env", "source.txt"} {
		meta := artifact.Metadata{Name: name, Mode: artifact.Opaque, MediaType: "application/octet-stream", Tags: []string{}, Annotations: map[string]string{}}
		inputs = append(inputs, ArtifactInput{ID: artifact.ID{byte(i + 1)}, Metadata: meta, Source: strings.NewReader("private")})
	}
	_, err = a.ArtifactApply(ctx, loc, inputs)
	ignoreOK(t, err)
	block := filepath.Join(dir, gitIgnore+".lock")
	ignoreOK(t, os.WriteFile(block, []byte("an editor owns the lock"), 0o600))
	if _, err = a.ArtifactPull(ctx, loc, []string{".env"}); err == nil {
		t.Fatal("pulled while ignore update failed")
	}
	if _, err = os.Lstat(filepath.Join(dir, ".env")); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("plaintext appeared", err)
	}
	ignoreOK(t, os.Remove(block))
	_, err = a.ArtifactPull(ctx, loc, []string{".env"})
	ignoreOK(t, err)
	const dest = "config/!file [ab].pem"
	sub := filepath.Join(dir, "config")
	ignoreOK(t, os.Mkdir(sub, 0o700))
	original := "\uFEFF# existing\r\n/!file \\[ab].pem\r\n!*"
	ignore := filepath.Join(sub, gitIgnore)
	ignoreOK(t, os.WriteFile(ignore, []byte(original), 0o600))
	ignoreOK(t, a.ArtifactCheckout(ctx, loc, inputs[1].ID, dest))
	saved := readIgnoreTestFile(t, ignore)
	if !strings.HasPrefix(saved, original+"\r\n") || strings.Contains(strings.ReplaceAll(saved, "\r\n", ""), "\n") {
		t.Fatalf("lost existing rules or line endings: %q", saved)
	}
	info, err := os.Stat(ignore)
	ignoreOK(t, err)
	if runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Fatal(info.Mode())
	}
	for _, name := range []string{".env", dest} {
		if readIgnoreTestFile(t, filepath.Join(dir, name)) != "private" {
			t.Fatal(name)
		}
		assertGitIgnored(t, dir, name, true)
	}
	assertGitIgnored(t, dir, ".env.example", false)
	assertGitIgnored(t, dir, "unrelated.tmp", false)
	assertGitIgnored(t, dir, "sub/.env", false)
	assertGitIgnored(t, dir, "config/!file a.pem", false)
	assertGitIgnored(t, dir, "config/.enbu-01ab23456789cdfe.tmp", true)
	assertGitIgnored(t, dir, "source.txt", false)
	ignoreOK(t, a.ArtifactCheckout(ctx, loc, inputs[1].ID, dest))
	if saved != readIgnoreTestFile(t, ignore) {
		t.Fatal("repeated checkout changed ignore file")
	}
}

func TestIgnoreWithoutGit(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	ignoreOK(t, err)
	defer root.Close()
	ignoreOK(t, ignoreOutput(t.Context(), root, ".env"))
	if _, err := root.Stat(gitIgnore); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("wrote .gitignore: %v", err)
	}
}

func TestIgnoreInvalidDestination(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"directory", "symbolic link", "binary", "locked"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			dir := newGitOutput(t)
			other := filepath.Join(dir, "notes")
			ignoreOK(t, os.WriteFile(other, []byte("unrelated"), 0o600))
			ignore := filepath.Join(dir, gitIgnore)
			switch kind {
			case "directory":
				ignoreOK(t, os.Mkdir(ignore, 0o700))
			case "symbolic link":
				if err := os.Symlink(other, ignore); err != nil {
					t.Skip(err)
				}
			case "binary":
				ignoreOK(t, os.WriteFile(ignore, []byte("one\x00two"), 0o600))
			case "locked":
				ignoreOK(t, os.WriteFile(ignore+".lock", []byte("held"), 0o600))
			}
			root, err := os.OpenRoot(dir)
			ignoreOK(t, err)
			defer root.Close()
			if err := ignoreOutput(t.Context(), root, "secret"); err == nil {
				t.Fatal("unsafe ignore update accepted")
			}
			if readIgnoreTestFile(t, other) != "unrelated" {
				t.Fatal("changed unrelated file")
			}
			if kind == "locked" && readIgnoreTestFile(t, ignore+".lock") != "held" {
				t.Fatal("changed lock")
			}
		})
	}
}

func TestIgnoreRulesConcurrentEdit(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	ignoreOK(t, err)
	defer root.Close()
	ignoreOK(t, root.WriteFile(gitIgnore, []byte("local edit"), 0o600))
	if err := replaceIgnore(root, "old", "new", 0o600); !errors.Is(err, errFileInTheWay) {
		t.Fatal(err)
	}
	if readIgnoreTestFile(t, filepath.Join(dir, gitIgnore)) != "local edit" {
		t.Fatal("overwrote local edits")
	}
	if _, err := root.Stat(gitIgnore + ".lock"); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("left lock", err)
	}
}

func TestIgnoreLeavesUnrelatedHardLinkAlone(t *testing.T) {
	t.Parallel()
	dir := newGitOutput(t)
	other := filepath.Join(dir, "notes")
	ignoreOK(t, os.WriteFile(other, []byte("# preserve\n"), 0o600))
	if err := os.Link(other, filepath.Join(dir, gitIgnore)); err != nil {
		t.Skip(err)
	}
	root, err := os.OpenRoot(dir)
	ignoreOK(t, err)
	defer root.Close()
	ignoreOK(t, ignoreOutput(t.Context(), root, "#credential"))
	if readIgnoreTestFile(t, other) != "# preserve\n" {
		t.Fatal("changed another file through a hard link")
	}
	assertGitIgnored(t, dir, "#credential", true)
}
