package app

import (
	"context"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/fsutil"
	"github.com/fxamacker/cbor/v2"
)

// Only an edit submitted from this working copy may acknowledge its files.
// Recovering someone else's Commit never changes this device's baseline.
type checkoutIntent struct {
	Checkout string
	Entries  map[artifact.ID]fileIntent
}

type fileIntent struct {
	Before []artifact.Version
	Digest string
}

const intentName = "working-copy"

func (s *artifactSession) saveIntent(dir string, inputs []ArtifactInput) error {
	entries := map[artifact.ID]fileIntent{}
	for i := range inputs {
		in := &inputs[i]
		if in.root != nil || in.Source == nil && in.selected == nil {
			entries[in.ID] = fileIntent{Before: in.Observed, Digest: in.expected}
		}
	}
	if len(entries) == 0 {
		return nil
	}
	raw, err := cbor.Marshal(checkoutIntent{Checkout: s.checkout, Entries: entries})
	if err != nil {
		return err
	}
	defer clear(raw)
	sealed, err := age.EncryptForPublicKeys(raw, []string{s.device.Identity.Recipient().String()})
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(filepath.Join(dir, intentName), sealed, 0600)
}

func readIntent(dir string) ([]byte, error) {
	f, err := os.Open(filepath.Join(dir, intentName))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, 2<<20))
}

func (s *artifactSession) inheritIntent(from, to string) error {
	raw, err := readIntent(from)
	if err != nil || raw == nil {
		return err
	}
	return fsutil.WriteFileAtomic(filepath.Join(to, intentName), raw, 0600)
}

func (s *artifactSession) recordFiles(ctx context.Context, id artifact.Digest, token string) error {
	sealed, err := readIntent(s.spool(token))
	if err != nil || sealed == nil {
		return err
	}
	data, err := age.Decrypt(sealed, s.device.Identity)
	if err != nil {
		return err
	}
	defer clear(data)
	var intent checkoutIntent
	if err := cbor.Unmarshal(data, &intent); err != nil {
		return err
	}
	files := s.copies[intent.Checkout]
	removed := map[artifact.ID]bool{}
	for i := range files {
		f := &files[i]
		entry, ok := intent.Entries[f.ID]
		if !ok || !slices.Equal(f.input().Observed, entry.Before) {
			continue
		}
		v := artifact.Version{Artifact: f.ID, Commit: id}
		if entry.Digest == "" {
			removed[f.ID] = s.ConfirmedDeletion(v)
			continue
		}
		meta, identity, ok := s.Confirmed(v)
		if !ok || entry.Digest != hex.EncodeToString(identity.Digest[:]) || !meta.Equal(&f.Metadata) {
			continue
		}
		f.Digest = entry.Digest
		f.Base = []artifact.Digest{id}
		if err := s.keepBase(ctx, f); err != nil {
			return err
		}
	}
	files = slices.DeleteFunc(files, func(f ArtifactFile) bool { return removed[f.ID] })
	return s.saveFiles(intent.Checkout, files)
}

// A different device may have imported an edit that this one already
// installed. Rebind only a unique import with identical content and metadata.
func (s *artifactSession) rebindFiles(ctx context.Context) error {
	changed := false
	for i := range s.files {
		f := &s.files[i]
		if len(f.Base) != 1 || s.AcceptedCommit(f.Base[0]) {
			continue
		}
		id, ok := s.ImportedCommit(f.Base[0])
		if !ok {
			continue
		}
		meta, identity, ok := s.Confirmed(artifact.Version{Artifact: f.ID, Commit: id})
		if !ok || f.Digest != hex.EncodeToString(identity.Digest[:]) || !meta.Equal(&f.Metadata) {
			continue
		}
		f.Base = []artifact.Digest{id}
		if err := s.keepBase(ctx, f); err != nil {
			return err
		}
		changed = true
	}
	if changed {
		return s.sealFiles()
	}
	return nil
}
