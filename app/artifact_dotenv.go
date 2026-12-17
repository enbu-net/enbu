package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha512"
	"encoding/hex"
	"errors"
	"io"
	"os"
	pathutil "path"
	"path/filepath"
	"strings"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/dotenv"
)

// The interactive editor and its sidecar exchange small documents. This
// does not cap the files users can share through Artifact storage.
const dotenvEditorLimit = 64 << 10

// Allow the decoded form of a UTF-16 file plus original row names. The source
// file limit applies separately after encoding; this just bounds processing.
const dotenvEditorInputLimit = 4 * dotenvEditorLimit

// dotenvProposalPrefix starts the name of each private copy the editor saves.
const dotenvProposalPrefix = ".enbu-dotenv-"

type DotenvEntry struct {
	Key         string `json:"key"`
	Value       string `json:"value"`
	OriginalKey string `json:"originalKey,omitempty"`
}

// DotenvSaveResult describes files already written; Temporary is only set
// when the atomic no-replace link succeeded but staging cleanup did not.
type DotenvSaveResult struct {
	Path      string `json:"path"`
	Temporary string `json:"temporary,omitempty"`
}

type DotenvSnapshot struct {
	Revision string        `json:"revision"`
	Entries  []DotenvEntry `json:"entries"`
}

// TrackDotenvArtifactPath registers an existing, readable dotenv document in
// dotenv mode. The existing opaque path remains unchanged.
func (a *App) TrackDotenvArtifactPath(ctx context.Context, l ArtifactLocation, file string) (err error) {
	defer normalizeError(&err)
	path, err := a.artifactPath(file)
	if err != nil {
		return err
	}
	if err := a.withFolder(func(root *os.Root) error {
		raw, err := readDotenvSource(root, path)
		if err != nil {
			return err
		}
		defer clear(raw)
		_, err = dotenv.ParseDocument(raw)
		return dotenvError(err)
	}); err != nil {
		return err
	}
	_, err = a.ArtifactTrack(ctx, l, path, artifact.Metadata{Mode: artifact.Dotenv, MediaType: "text/plain"})
	return err
}

// ReadArtifactDotenv exposes plaintext only for the chosen local checkout. It
// does not pull, push, or persist editor state.
func (a *App) ReadArtifactDotenv(ctx context.Context, l ArtifactLocation, item, file string) (snapshot DotenvSnapshot, err error) {
	defer normalizeError(&err)
	err = a.withArtifactDotenv(ctx, l, item, file, func(_ *artifactSession, root *os.Root, path string) error {
		raw, err := readDotenvSource(root, path)
		if err != nil {
			return err
		}
		defer clear(raw)
		doc, err := dotenv.ParseDocument(raw)
		if err != nil {
			return dotenvError(err)
		}
		snapshot.Revision = dotenvRevision(raw)
		snapshot.Entries = []DotenvEntry{}
		values := doc.Values()
		for _, key := range doc.Keys() {
			snapshot.Entries = append(snapshot.Entries, DotenvEntry{Key: key, Value: values[key], OriginalKey: key})
		}
		return nil
	})
	return snapshot, err
}

// SaveArtifactDotenv creates a separate private local proposal, never replacing
// the working file. A caller can compare and apply the proposal before pushing.
func (a *App) SaveArtifactDotenv(ctx context.Context, l ArtifactLocation, item, file, revision string, entries []DotenvEntry) (proposal DotenvSaveResult, err error) {
	defer normalizeError(&err)
	edit, err := editorValues(entries)
	if err != nil {
		return DotenvSaveResult{}, err
	}
	err = a.withArtifactDotenv(ctx, l, item, file, func(s *artifactSession, root *os.Root, path string) error {
		var err error
		proposal, err = saveDotenvSource(ctx, s, root, path, revision, edit)
		return err
	})
	return proposal, err
}

func (a *App) withArtifactDotenv(ctx context.Context, l ArtifactLocation, item, file string, operation func(*artifactSession, *os.Root, string) error) error {
	var id artifact.ID
	if err := parseArtifactSelection(item, id[:]); err != nil {
		return err
	}
	if _, err := a.artifactPath(file); err != nil {
		return err
	}
	s, err := a.localArtifactSession(ctx, l)
	if err != nil {
		return err
	}
	defer s.close()
	for i := range s.files {
		f := &s.files[i]
		if f.ID == id && f.Path == file && f.Metadata.Mode == artifact.Dotenv {
			return a.withFolder(func(root *os.Root) error { return operation(s, root, f.Path) })
		}
	}
	return artifact.ErrConflict
}

func readDotenvSource(root *os.Root, path string) ([]byte, error) {
	if err := checkWritablePath(root, path); err != nil {
		if _, ok := errors.AsType[*os.PathError](err); ok {
			return nil, dotenvReadError(err)
		}
		return nil, err
	}
	native := filepath.FromSlash(path)
	info, err := root.Lstat(native)
	if err != nil {
		return nil, dotenvReadError(err)
	}
	if !info.Mode().IsRegular() {
		return nil, dotenvError(dotenv.ErrInvalid)
	}
	f, err := root.Open(native)
	if err != nil {
		return nil, dotenvReadError(err)
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil {
		return nil, dotenvReadError(err)
	}
	if !os.SameFile(info, opened) {
		return nil, artifact.ErrConflict
	}
	raw, err := io.ReadAll(io.LimitReader(f, dotenvEditorLimit+1))
	if err != nil {
		clear(raw)
		return nil, dotenvReadError(err)
	}
	if len(raw) > dotenvEditorLimit {
		clear(raw)
		return nil, dotenvTooLarge()
	}
	return raw, nil
}

func dotenvRevision(raw []byte) string {
	sum := sha512.Sum384(raw)
	return hex.EncodeToString(sum[:])
}

type dotenvEdit struct {
	keys            []string
	values, origins map[string]string
}

func editorValues(entries []DotenvEntry) (dotenvEdit, error) {
	if len(entries) > dotenv.MaxEntries {
		return dotenvEdit{}, dotenvError(dotenv.ErrInvalid)
	}
	edit := dotenvEdit{
		keys: make([]string, 0, len(entries)), values: make(map[string]string, len(entries)),
		origins: make(map[string]string, len(entries)),
	}
	size := 0
	for _, entry := range entries {
		if _, exists := edit.values[entry.Key]; exists || !dotenv.ValidName(entry.Key) {
			return dotenvEdit{}, dotenvError(dotenv.ErrInvalid)
		}
		size += len(entry.Key) + len(entry.Value) + len(entry.OriginalKey)
		if size > dotenvEditorInputLimit {
			return dotenvEdit{}, dotenvTooLarge()
		}
		edit.keys = append(edit.keys, entry.Key)
		edit.values[entry.Key] = entry.Value
		if entry.OriginalKey != "" {
			edit.origins[entry.Key] = entry.OriginalKey
		}
	}
	return edit, nil
}

func saveDotenvSource(ctx context.Context, s *artifactSession, root *os.Root, path, revision string, edit dotenvEdit) (DotenvSaveResult, error) {
	current, err := readDotenvSource(root, path)
	if err != nil {
		return DotenvSaveResult{}, err
	}
	defer clear(current)
	if dotenvRevision(current) != revision {
		return DotenvSaveResult{}, apperr.New(apperr.CodeDotenvChanged, "", nil)
	}
	data, err := dotenv.ApplyWithOrigins(current, edit.keys, edit.values, edit.origins)
	if err != nil {
		return DotenvSaveResult{}, dotenvError(err)
	}
	defer clear(data)
	if len(data) > dotenvEditorLimit {
		return DotenvSaveResult{}, dotenvTooLarge()
	}
	if bytes.Equal(current, data) {
		return DotenvSaveResult{}, nil
	}
	return storeDotenvProposal(ctx, s, root, path, revision, data)
}

func storeDotenvProposal(ctx context.Context, s *artifactSession, root *os.Root, path, revision string, data []byte) (DotenvSaveResult, error) {
	lock, err := s.lockState(ctx)
	if err != nil {
		return DotenvSaveResult{}, err
	}
	defer lock.Close()
	var suffix [8]byte
	_, _ = rand.Read(suffix[:])
	dir := pathutil.Dir(path)
	proposal := pathutil.Join(dir, dotenvProposalPrefix+hex.EncodeToString(suffix[:]))
	// One rule covers every copy, so saving again leaves .gitignore alone.
	if err := ignoreOutput(ctx, root, pathutil.Join(dir, dotenvProposalPrefix+strings.Repeat("?", 2*len(suffix)))); err != nil {
		return DotenvSaveResult{}, err
	}
	cleanup, err := writeDotenvProposal(root, path, proposal, revision, data)
	if err != nil {
		return DotenvSaveResult{}, err
	}
	return DotenvSaveResult{Path: proposal, Temporary: cleanup}, nil
}

// The recheck rejects a known stale base, not a content compare-and-swap.
// Changes after the recheck are safe: installation never targets the source.
func writeDotenvProposal(root *os.Root, source, proposal, revision string, data []byte) (string, error) {
	return writeNewStaged(root, proposal, func(f *os.File) error {
		_, err := f.Write(data)
		return err
	}, func() error {
		now, err := readDotenvSource(root, source)
		defer clear(now)
		if err != nil {
			return err
		}
		if dotenvRevision(now) != revision {
			return apperr.New(apperr.CodeDotenvChanged, "", nil)
		}
		return nil
	})
}

func dotenvReadError(err error) error {
	return apperr.Wrap(apperr.CodeDotenvUnreadable, "", err, nil)
}

func dotenvError(err error) error {
	if err == nil {
		return nil
	}
	return apperr.Wrap(apperr.CodeDotenvInvalid, "", err, nil)
}

func dotenvTooLarge() error { return apperr.New(apperr.CodeDotenvTooLarge, "", nil) }
