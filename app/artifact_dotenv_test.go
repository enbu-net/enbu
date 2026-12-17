package app

import (
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

const fixtureDotenv = "COLOR=blue\n"

func newDotenvApp(t *testing.T) (*App, ArtifactLocation) {
	t.Helper()
	a := &App{RepositoryDir: t.TempDir(), DataDir: t.TempDir(), Identities: &apptest.Identities{}, Storage: storagetest.NewMemory()}
	l, err := a.ArtifactInit(t.Context(), "s3://dotenv-fixture")
	dotenvOK(t, err)
	return a, l
}

func dotenvOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func writeDotenvFixture(t *testing.T, a *App, name, content string) string {
	t.Helper()
	path := filepath.Join(a.RepositoryDir, name)
	dotenvOK(t, os.WriteFile(path, []byte(content), 0o600))
	return path
}

func TestDotenvTrackAndReadRejectUnsuitableWorkingFiles(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		body string
		code apperr.Code
	}{
		{"too large", "A=" + strings.Repeat("a", dotenvEditorLimit), apperr.CodeDotenvTooLarge},
		{"duplicate key", "A=blue\nA=red\n", apperr.CodeDotenvInvalid},
		{"invalid key", "1KEY=blue\n", apperr.CodeDotenvInvalid},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			a, l := newDotenvApp(t)
			if err := a.TrackDotenvArtifactPath(t.Context(), l, ".env"); !apperr.Is(err, apperr.CodeDotenvUnreadable) || !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("missing path: %v", err)
			}
			writeDotenvFixture(t, a, "rejected.env", c.body)
			if err := a.TrackDotenvArtifactPath(t.Context(), l, "rejected.env"); !apperr.Is(err, c.code) {
				t.Fatalf("track: %v", err)
			}
			writeDotenvFixture(t, a, ".env", fixtureDotenv)
			f, err := a.ArtifactTrack(t.Context(), l, ".env", artifact.Metadata{Mode: artifact.Dotenv})
			dotenvOK(t, err)
			writeDotenvFixture(t, a, ".env", c.body)
			if _, err := a.ReadArtifactDotenv(t.Context(), l, hex.EncodeToString(f.ID[:]), ".env"); !apperr.Is(err, c.code) {
				t.Fatalf("read: %v", err)
			}
		})
	}
}

func TestDotenvTrackRefusesDirectoryAndSymlink(t *testing.T) {
	t.Parallel()
	a, l := newDotenvApp(t)
	dotenvOK(t, os.Mkdir(filepath.Join(a.RepositoryDir, "directory"), 0o700))
	if err := a.TrackDotenvArtifactPath(t.Context(), l, "directory"); !apperr.Is(err, apperr.CodeDotenvInvalid) {
		t.Fatalf("directory: %v", err)
	}
	original := writeDotenvFixture(t, a, ".env", fixtureDotenv)
	if err := os.Symlink(".env", filepath.Join(a.RepositoryDir, "linked.env")); err != nil {
		t.Skipf("symlink unavailable: %v", err)
	}
	if err := a.TrackDotenvArtifactPath(t.Context(), l, "linked.env"); !apperr.Is(err, apperr.CodeDotenvInvalid) {
		t.Fatalf("symlink: %v", err)
	}
	raw, err := os.ReadFile(original)
	dotenvOK(t, err)
	if string(raw) != fixtureDotenv {
		t.Fatal("original changed")
	}
}

func TestDotenvEditorBindsModeAndMappingAndRefusesInvalidDrafts(t *testing.T) {
	t.Parallel()
	a, l := newDotenvApp(t)
	ctx := t.Context()
	file := writeDotenvFixture(t, a, ".env", fixtureDotenv)
	writeDotenvFixture(t, a, "opaque.env", fixtureDotenv)
	openFile, err := a.ArtifactTrack(ctx, l, ".env", artifact.Metadata{Mode: artifact.Dotenv})
	dotenvOK(t, err)
	opaque, err := a.ArtifactTrack(ctx, l, "opaque.env", artifact.Metadata{})
	dotenvOK(t, err)
	id := hex.EncodeToString(openFile.ID[:])
	snapshot, err := a.ReadArtifactDotenv(ctx, l, id, ".env")
	dotenvOK(t, err)
	for _, mapping := range [][2]string{{id, "opaque.env"}, {hex.EncodeToString(opaque.ID[:]), "opaque.env"}} {
		if _, err := a.ReadArtifactDotenv(ctx, l, mapping[0], mapping[1]); !apperr.Is(err, apperr.CodeConflict) {
			t.Fatalf("wrong mapping read: %v", err)
		}
		if _, err := a.SaveArtifactDotenv(ctx, l, mapping[0], mapping[1], snapshot.Revision, nil); !apperr.Is(err, apperr.CodeConflict) {
			t.Fatalf("wrong mapping save: %v", err)
		}
	}
	for _, invalid := range [][]DotenvEntry{
		{{Key: "1KEY", Value: "fixture"}},
		{{Key: "DUP", Value: "blue"}, {Key: "DUP", Value: "red"}},
	} {
		if _, err := a.SaveArtifactDotenv(ctx, l, id, ".env", snapshot.Revision, invalid); !apperr.Is(err, apperr.CodeDotenvInvalid) {
			t.Fatalf("invalid edit: %v", err)
		}
	}
	raw, err := os.ReadFile(file)
	dotenvOK(t, err)
	if string(raw) != fixtureDotenv {
		t.Fatal("rejected draft changed the working file")
	}
}

func TestDotenvStagedInstallDoesNotReplaceNewRevision(t *testing.T) {
	t.Parallel()
	root, err := os.OpenRoot(t.TempDir())
	dotenvOK(t, err)
	defer root.Close()
	const name = ".env"
	const later = "COLOR=yellow\n"
	dotenvOK(t, root.WriteFile(name, []byte(later), 0o600))
	if _, err := writeDotenvProposal(root, name, ".enbu-dotenv-fixture", dotenvRevision([]byte(fixtureDotenv)), []byte("COLOR=red\n")); !apperr.Is(err, apperr.CodeDotenvChanged) {
		t.Fatalf("staged update did not check revision: %v", err)
	}
	raw, err := root.ReadFile(name)
	dotenvOK(t, err)
	entries, err := fs.ReadDir(root.FS(), ".")
	dotenvOK(t, err)
	if string(raw) != later || len(entries) != 1 {
		t.Fatal("refused install changed the working file or left a staging file")
	}
}

func TestDotenvProposalUsesOriginalEncodedLimit(t *testing.T) {
	t.Parallel()
	a, l := newDotenvApp(t)
	path := filepath.Join(a.RepositoryDir, ".env")
	body := []byte{0xff, 0xfe}
	for _, unit := range utf16.Encode([]rune("TEXT=\"" + strings.Repeat("あ", 23_000) + "\"\r\n" + fixtureDotenv)) {
		body = binary.LittleEndian.AppendUint16(body, unit)
	}
	dotenvOK(t, os.WriteFile(path, body, 0o600))
	ctx := t.Context()
	f, err := a.ArtifactTrack(ctx, l, ".env", artifact.Metadata{Mode: artifact.Dotenv})
	dotenvOK(t, err)
	id := hex.EncodeToString(f.ID[:])
	doc, err := a.ReadArtifactDotenv(ctx, l, id, ".env")
	dotenvOK(t, err)
	doc.Entries[1].Value = "red"
	proposal, err := a.SaveArtifactDotenv(ctx, l, id, ".env", doc.Revision, doc.Entries)
	dotenvOK(t, err)
	data, err := os.ReadFile(filepath.Join(a.RepositoryDir, proposal.Path))
	dotenvOK(t, err)
	if len(data) >= dotenvEditorLimit || data[0] != 0xff || data[1] != 0xfe {
		t.Fatal("proposal lost its UTF-16 encoding or ignored the encoded size")
	}
	doc.Entries[1].Value = strings.Repeat("あ", 20_000)
	if _, err := a.SaveArtifactDotenv(ctx, l, id, ".env", doc.Revision, doc.Entries); !apperr.Is(err, apperr.CodeDotenvTooLarge) {
		t.Fatalf("oversized encoded proposal accepted: %v", err)
	}
}

func TestDotenvProposalDoesNotReplaceAnyExistingFile(t *testing.T) {
	t.Parallel()
	root, err := os.OpenRoot(t.TempDir())
	dotenvOK(t, err)
	defer root.Close()
	const proposed = ".enbu-dotenv-fixture"
	dotenvOK(t, root.WriteFile(".env", []byte(fixtureDotenv), 0o600))
	dotenvOK(t, root.WriteFile(proposed, []byte("existing output"), 0o600))
	edit := func(name string) error {
		_, err := writeDotenvProposal(root, ".env", name, dotenvRevision([]byte(fixtureDotenv)), []byte("COLOR=red\n"))
		return err
	}
	if err := edit(proposed); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("expected no-replace collision: %v", err)
	}
	dotenvOK(t, edit(proposed+"-other"))
	for path, want := range map[string]string{".env": fixtureDotenv, proposed: "existing output", proposed + "-other": "COLOR=red\n"} {
		got, err := root.ReadFile(path)
		dotenvOK(t, err)
		if string(got) != want {
			t.Fatalf("wrong content preserved at %s", path)
		}
	}
}

func TestDotenvProposalsShareOneIgnoreRule(t *testing.T) {
	t.Parallel()
	dir := newGitOutput(t)
	ctx := t.Context()
	a := &App{RepositoryDir: dir, DataDir: t.TempDir(), Identities: &apptest.Identities{}, Storage: storagetest.NewMemory()}
	l, err := a.ArtifactInit(ctx, "s3://dotenv-fixture")
	dotenvOK(t, err)
	writeDotenvFixture(t, a, ".env", fixtureDotenv)
	f, err := a.ArtifactTrack(ctx, l, ".env", artifact.Metadata{Mode: artifact.Dotenv})
	dotenvOK(t, err)
	id := hex.EncodeToString(f.ID[:])
	doc, err := a.ReadArtifactDotenv(ctx, l, id, ".env")
	dotenvOK(t, err)
	var after []string
	for _, value := range []string{"red", "green"} {
		doc.Entries[0].Value = value
		proposal, err := a.SaveArtifactDotenv(ctx, l, id, ".env", doc.Revision, doc.Entries)
		dotenvOK(t, err)
		assertGitIgnored(t, dir, proposal.Path, true)
		after = append(after, readIgnoreTestFile(t, filepath.Join(dir, ".gitignore")))
	}
	if after[0] != after[1] {
		t.Fatalf("a second copy changed .gitignore again: %q then %q", after[0], after[1])
	}
}

func TestDotenvPublishedCopySurvivesCleanupFailure(t *testing.T) {
	t.Parallel()
	root, err := os.OpenRoot(t.TempDir())
	dotenvOK(t, err)
	defer root.Close()
	const src, dst = ".enbu-1234567890abcdef.tmp", ".enbu-dotenv-1234567890abcdef"
	dotenvOK(t, root.WriteFile(src, []byte(fixtureDotenv), 0o600))
	calls := 0
	busy := func(name string) error {
		calls++
		if name != src {
			t.Fatal("cleanup targeted the published copy")
		}
		return fs.ErrPermission
	}
	leftover, err := publishNew(root, src, dst, busy)
	dotenvOK(t, err)
	if leftover != src {
		t.Fatalf("cleanup warning should identify the staged name, got %q", leftover)
	}
	if _, err := publishNew(root, src, dst, busy); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("link failure not reported: %v", err)
	}
	got, err := root.ReadFile(dst)
	dotenvOK(t, err)
	if string(got) != fixtureDotenv || calls != 1 {
		t.Fatal("expected a readable published copy and one cleanup attempt")
	}
}

func TestDotenvInstallReadFailureKeepsCause(t *testing.T) {
	t.Parallel()
	root, err := os.OpenRoot(t.TempDir())
	dotenvOK(t, err)
	defer root.Close()
	const candidate = "fixture-candidate"
	_, err = writeDotenvProposal(root, ".env", candidate, dotenvRevision([]byte(fixtureDotenv)), []byte(fixtureDotenv))
	if !apperr.Is(err, apperr.CodeDotenvUnreadable) || !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("read should report its cause rather than a revision conflict: %v", err)
	}
	if _, err := root.Stat(candidate); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("read failure published a copy: %v", err)
	}
}
