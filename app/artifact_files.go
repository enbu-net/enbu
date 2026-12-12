package app

import (
	"context"
	"crypto/rand"
	"crypto/sha512"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/environment"
)

// ArtifactFile is a device-local mapping. An empty base denotes a tracked
// file that has not been published yet. The pin stores the mapping encrypted.
type ArtifactFile struct {
	ID       artifact.ID       `json:"id"`
	Path     string            `json:"path"`
	Base     []artifact.Digest `json:"base"`
	Digest   string            `json:"digest"`
	Metadata artifact.Metadata `json:"metadata"`
	State    string            `json:"state,omitempty"`
}

// Checkouts share the accepted repository and outbox, but never the paths
// or observations used to publish local changes. Keep all mappings in one
// encrypted pin so a retry can acknowledge the originating checkout.
func (s *artifactSession) loadFiles(folder string) error {
	dir, err := filepath.Abs(folder)
	if err != nil {
		return err
	}
	id := sha512.Sum384([]byte(dir))
	s.checkout = hex.EncodeToString(id[:])
	s.copies = make(map[string][]ArtifactFile)
	if len(s.pin.Files) == 0 {
		return nil
	}
	raw, err := age.Decrypt(s.pin.Files, s.device.Identity)
	if err != nil {
		return err
	}
	defer clear(raw)
	if err := json.Unmarshal(raw, &s.copies); err != nil || s.copies == nil {
		return artifact.ErrInvalid
	}
	s.files = s.copies[s.checkout]
	for i := range s.files {
		path, err := environment.CleanPath(s.files[i].Path)
		if err != nil || path != s.files[i].Path {
			return artifact.ErrInvalid
		}
	}
	return nil
}

func (s *artifactSession) sealFiles() error {
	return s.saveFiles(s.checkout, s.files)
}

func (s *artifactSession) saveFiles(checkout string, files []ArtifactFile) error {
	if len(files) == 0 {
		delete(s.copies, checkout)
	} else {
		s.copies[checkout] = files
	}
	s.files = s.copies[s.checkout]
	raw, err := json.Marshal(s.copies)
	if err != nil {
		return err
	}
	defer clear(raw)
	sealed, err := age.EncryptForPublicKeys(raw, []string{s.device.Identity.Recipient().String()})
	if err != nil {
		return err
	}
	s.pin.Files = sealed
	return nil
}

func (a *App) artifactPath(path string) (string, error) {
	if filepath.IsAbs(path) {
		base, err := filepath.Abs(a.folder())
		if err != nil {
			return "", err
		}
		path, err = filepath.Rel(base, path)
		if err != nil {
			return "", err
		}
	}
	return environment.CleanPath(filepath.ToSlash(path))
}

// ArtifactTrack registers a file without opening the network or freezing its
// contents. A later push snapshots every changed file in one publication.
func (a *App) ArtifactTrack(ctx context.Context, where ArtifactLocation, path string, meta artifact.Metadata) (result ArtifactFile, err error) {
	defer normalizeError(&err)
	name, err := a.artifactPath(path)
	if err != nil {
		return ArtifactFile{}, err
	}
	s, err := a.localArtifactSession(ctx, where)
	if err != nil {
		return ArtifactFile{}, err
	}
	defer s.close()
	for i := range s.files {
		if strings.EqualFold(s.files[i].Path, name) {
			return ArtifactFile{}, artifact.ErrConflict
		}
	}
	if err := a.withFolder(func(root *os.Root) error {
		if !regularFile(root, name) {
			return artifact.ErrInvalid
		}
		return checkWritablePath(root, name)
	}); err != nil {
		return ArtifactFile{}, err
	}
	if meta.Name == "" {
		meta.Name = name
	}
	if meta.Mode == "" {
		meta.Mode = artifact.Opaque
	}
	if meta.MediaType == "" {
		meta.MediaType = "application/octet-stream"
	}
	if meta.Tags == nil {
		meta.Tags = []string{}
	}
	if meta.Annotations == nil {
		meta.Annotations = map[string]string{}
	}
	var id artifact.ID
	rand.Read(id[:])
	result = ArtifactFile{ID: id, Path: name, Metadata: meta}
	s.files = append(s.files, result)
	if err := s.sealFiles(); err != nil {
		return ArtifactFile{}, err
	}
	return result, s.savePin(ctx)
}

func artifactFileDigest(root *os.Root, name string) (string, error) {
	if err := checkWritablePath(root, name); err != nil {
		return "", err
	}
	if !regularFile(root, name) {
		return "", os.ErrNotExist
	}
	f, err := root.Open(filepath.FromSlash(name))
	if err != nil {
		return "", err
	}
	defer f.Close()
	hash := sha512.New384()
	if _, err := io.Copy(hash, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)), nil
}

func (a *App) describeFiles(s *artifactSession) error {
	if len(s.files) == 0 {
		return nil
	}
	return a.withFolder(func(root *os.Root) error {
		for i := range s.files {
			f := &s.files[i]
			digest, err := artifactFileDigest(root, f.Path)
			switch {
			case err != nil:
				f.State = "unavailable"
			case len(f.Base) == 0:
				f.State = "added"
			case f.Digest != digest:
				f.State = "changed"
			default:
				f.State = "unchanged"
			}
		}
		return nil
	})
}
