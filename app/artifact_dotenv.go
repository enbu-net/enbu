package app

import (
	"bytes"
	"context"
	"crypto/sha512"
	"encoding/hex"
	"io"
	"os"
	"path/filepath"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/dotenv"
)

// The interactive editor and its sidecar exchange small documents. This
// does not cap the files users can share through Artifact storage.
const dotenvEditorLimit = 64 << 10

type DotenvEntry struct {
	Key   string `json:"key"`
	Value string `json:"value"`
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
			snapshot.Entries = append(snapshot.Entries, DotenvEntry{Key: key, Value: values[key]})
		}
		return nil
	})
	return snapshot, err
}

// SaveArtifactDotenv changes only the local working file. It does not advance
// observed revisions or publish the values, so normal Push still applies.
func (a *App) SaveArtifactDotenv(ctx context.Context, l ArtifactLocation, item, file, revision string, entries []DotenvEntry) (err error) {
	defer normalizeError(&err)
	keys, values, err := editorValues(entries)
	if err != nil {
		return err
	}
	return a.withArtifactDotenv(ctx, l, item, file, func(s *artifactSession, root *os.Root, path string) error {
		return saveDotenvSource(ctx, s, root, path, revision, keys, values)
	})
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
		return nil, err
	}
	native := filepath.FromSlash(path)
	info, err := root.Lstat(native)
	if err != nil || !info.Mode().IsRegular() {
		return nil, dotenvError(dotenv.ErrInvalid)
	}
	f, err := root.Open(native)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	opened, err := f.Stat()
	if err != nil || !os.SameFile(info, opened) {
		return nil, artifact.ErrConflict
	}
	raw, err := io.ReadAll(io.LimitReader(f, dotenvEditorLimit+1))
	if err != nil {
		clear(raw)
		return nil, err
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

func editorValues(entries []DotenvEntry) ([]string, map[string]string, error) {
	if len(entries) > dotenv.MaxEntries {
		return nil, nil, dotenvError(dotenv.ErrInvalid)
	}
	keys := make([]string, 0, len(entries))
	values := make(map[string]string, len(entries))
	size := 0
	for _, entry := range entries {
		if _, exists := values[entry.Key]; exists || !dotenv.ValidName(entry.Key) {
			return nil, nil, dotenvError(dotenv.ErrInvalid)
		}
		size += len(entry.Key) + len(entry.Value)
		if size > dotenvEditorLimit {
			return nil, nil, dotenvTooLarge()
		}
		keys = append(keys, entry.Key)
		values[entry.Key] = entry.Value
	}
	return keys, values, nil
}

func saveDotenvSource(ctx context.Context, s *artifactSession, root *os.Root, path, revision string, keys []string, values map[string]string) error {
	current, err := readDotenvSource(root, path)
	if err != nil {
		return err
	}
	defer clear(current)
	if dotenvRevision(current) != revision {
		return apperr.New(apperr.CodeDotenvChanged, "", nil)
	}
	data, err := dotenv.Apply(current, keys, values)
	if err != nil {
		return dotenvError(err)
	}
	defer clear(data)
	if len(data) > dotenvEditorLimit {
		return dotenvTooLarge()
	}
	if bytes.Equal(current, data) {
		return nil
	}
	lock, err := s.lockState(ctx)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err := ignoreOutput(ctx, root, path); err != nil {
		return err
	}
	return writeCheckedDotenv(root, path, revision, data)
}

// The staging callback checks the original bytes immediately before the
// atomic rename. The caller's pin lock serializes enbu operations, but a
// different editor can still write between this check and the rename; the
// filesystem does not offer a portable compare-and-swap by file content.
func writeCheckedDotenv(root *os.Root, path, revision string, data []byte) error {
	return writeStaged(root, path, func(f *os.File) error {
		_, err := f.Write(data)
		return err
	}, func() error {
		now, err := readDotenvSource(root, path)
		defer clear(now)
		if err != nil || dotenvRevision(now) != revision {
			return apperr.New(apperr.CodeDotenvChanged, "", nil)
		}
		return nil
	})
}

func dotenvError(err error) error {
	if err == nil {
		return nil
	}
	return apperr.Wrap(apperr.CodeDotenvInvalid, "", err, nil)
}

func dotenvTooLarge() error { return apperr.New(apperr.CodeDotenvTooLarge, "", nil) }
