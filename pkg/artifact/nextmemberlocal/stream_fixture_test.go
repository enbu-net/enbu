//go:build fixture

package nextmemberlocal

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/internal/nextcandidate"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func mechanicalStreamPack(t *testing.T, kind nextwire.ContentKind, marker byte) ([]byte, nextwire.ObjectID) {
	t.Helper()
	raw, id, err := nextcandidate.SealPack(nextwire.WorkspaceID{1}, nextwire.ScopeID{2}, kind, bytes.Repeat([]byte{3}, 32), bytes.Repeat([]byte{marker}, 1024), 2048, 4096)
	if err != nil {
		t.Fatal(err)
	}
	return raw, id
}
func TestStreamStageRootedMechanicalBoundsAndConflicts(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	b := StreamBudget{MaxPacks: 1, MaxPackBytes: 4096, MaxIntentBytes: 4096, MaxStorageBytes: 16384}
	s, err := OpenStreamStore(dir, b)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	raw, id := mechanicalStreamPack(t, nextwire.Material, 7)
	other, otherID := mechanicalStreamPack(t, nextwire.Material, 8)
	wrong, wrongID := mechanicalStreamPack(t, nextwire.Changes, 9)
	outside := filepath.Join(t.TempDir(), "outside")
	if err = os.WriteFile(outside, []byte("outside"), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, streamPackName(id))
	if err = os.Symlink(outside, path); err == nil {
		if err = s.Run(t.Context(), func(session *StreamSession) error { return session.PutMaterial(t.Context(), id, raw) }); !errors.Is(err, ErrStreamStageBoundary) {
			t.Fatal("symlink accepted", err)
		}
		got, err := os.ReadFile(outside)
		if err != nil || string(got) != "outside" {
			t.Fatal("outside changed")
		}
		if err = os.Remove(path); err != nil {
			t.Fatal(err)
		}
	} else {
		t.Log("OS account did not permit symlink test", err)
	}
	var retained *StreamSession
	err = s.Run(t.Context(), func(session *StreamSession) error {
		retained = session
		ctx := t.Context()
		if e := session.PutMaterial(ctx, wrongID, wrong); !errors.Is(e, ErrStreamStageConflict) {
			t.Fatal("wrong Pack kind", e)
		}
		if e := session.PutMaterial(ctx, otherID, raw); !errors.Is(e, ErrStreamStageConflict) {
			t.Fatal("wrong Pack ID", e)
		}
		if e := session.PutMaterial(ctx, id, raw); e != nil {
			t.Fatal(e)
		}
		if e := session.PutMaterial(ctx, id, raw); e != nil {
			t.Fatal("idempotent", e)
		}
		if e := session.PutMaterial(ctx, otherID, other); !errors.Is(e, ErrStreamStageBudget) {
			t.Fatal("Pack count", e)
		}
		got, e := session.ReadMaterial(ctx, id, len(raw))
		if e != nil || !bytes.Equal(got, raw) {
			t.Fatal("actual readback", e)
		}
		if _, e = session.ReadMaterial(ctx, id, len(raw)-1); e == nil {
			t.Fatal("read bound")
		}
		desc := []nexttrust.CandidateStreamedMaterialDescriptor{{Object: id, WireBytes: uint64(len(raw))}}
		if _, e = session.ReadIntent(ctx); !errors.Is(e, ErrNoStreamIntent) {
			t.Fatal("unexpected intent", e)
		}
		// Raw bytes below are ONLY mechanical fixture, not owner authorization.
		intent := []byte("synthetic mechanical intent bytes")
		if e = session.StageStreamBytesCrashFixture(ctx, intent, desc, nil, nil); e != nil {
			t.Fatal(e)
		}
		if e = session.StageStreamBytesCrashFixture(ctx, intent, desc, nil, nil); e != nil {
			t.Fatal("exact intent retry", e)
		}
		if e = session.StageStreamBytesCrashFixture(ctx, []byte("different"), desc, nil, nil); !errors.Is(e, ErrStreamStageConflict) {
			t.Fatal("different intent overwrote", e)
		}
		if e = session.PutMaterial(ctx, id, raw); !errors.Is(e, ErrStreamStageConflict) {
			t.Fatal("write accepted while pending", e)
		}
		got, e = session.ReadIntent(ctx)
		if e != nil || !bytes.Equal(got, intent) {
			t.Fatal("raw readback", e)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = retained.ReadIntent(t.Context()); !errors.Is(err, ErrStreamStageBoundary) {
		t.Fatal("retained session accepted", err)
	}
	if err = os.WriteFile(path, raw[:len(raw)-1], 0o600); err != nil {
		t.Fatal(err)
	}
	if err = s.Run(t.Context(), func(session *StreamSession) error {
		_, e := session.ReadMaterial(t.Context(), id, len(raw))
		if e == nil {
			t.Fatal("truncated Pack accepted")
		}
		d := []nexttrust.CandidateStreamedMaterialDescriptor{{Object: id, WireBytes: uint64(len(raw))}}
		e = session.StageStreamBytesCrashFixture(t.Context(), []byte("synthetic mechanical intent bytes"), d, nil, nil)
		if e == nil {
			t.Fatal("pending idempotence without exact object")
		}
		if _, e = session.ReadIntent(t.Context()); e != nil {
			t.Fatal("pending deleted", e)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func TestStreamStageMechanicalAtomicConflictAndOrphanBudget(t *testing.T) {
	t.Parallel()
	b := StreamBudget{MaxPacks: 2, MaxPackBytes: 4096, MaxIntentBytes: 4096, MaxStorageBytes: 8192}
	raw, id := mechanicalStreamPack(t, nextwire.Material, 7)
	dir := t.TempDir()
	s, err := OpenStreamStore(dir, b)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	// Simulate noncooperating exact basename creation before rename.
	err = s.Run(t.Context(), func(session *StreamSession) error {
		e := session.PutMaterialCrashFixture(t.Context(), id, raw, func() error { return os.WriteFile(filepath.Join(dir, streamPackName(id)), []byte("other"), 0o600) }, nil)
		if !errors.Is(e, ErrStreamStageConflict) {
			t.Fatal("atomic conflict", e)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(dir, streamPackName(id)))
	if err != nil || string(got) != "other" {
		t.Fatal("overwritten", err)
	}
	// Dedicated temp from interrupted FS operation counts against local
	// budget, but is not removed or interpreted as an intent.
	orphan := filepath.Join(dir, ".enbu-tmp-synthetic-orphan")
	if err = os.WriteFile(orphan, make([]byte, 8192), 0o600); err != nil {
		t.Fatal(err)
	}
	if err = s.Run(t.Context(), func(*StreamSession) error { return nil }); !errors.Is(err, ErrStreamStageBudget) {
		t.Fatal("orphan budget", err)
	}
	if _, err = os.Stat(orphan); err != nil {
		t.Fatal("orphan removed", err)
	}
}

func TestStreamStageMechanicalLockAndRequiredPackReplacement(t *testing.T) {
	t.Parallel()
	b := StreamBudget{MaxPacks: 2, MaxPackBytes: 4096, MaxIntentBytes: 4096, MaxStorageBytes: 16384}
	raw, id := mechanicalStreamPack(t, nextwire.Material, 7)
	dir := t.TempDir()
	s, err := OpenStreamStore(dir, b)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	err = s.Run(t.Context(), func(session *StreamSession) error {
		e := session.PutMaterialCrashFixture(t.Context(), id, raw, func() error {
			if e := os.Rename(filepath.Join(dir, streamLockName), filepath.Join(dir, "old-lock")); e != nil {
				return e
			}
			return os.WriteFile(filepath.Join(dir, streamLockName), nil, 0o600)
		}, nil)
		// Windows may refuse rename of actual open lock; either refusal or
		// detected replacement is safe, never a successfully staged Pack.
		if e == nil {
			t.Fatal("replaced lock accepted")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = os.Stat(filepath.Join(dir, streamPackName(id))); !errors.Is(err, os.ErrNotExist) {
		t.Fatal("unexpected Pack", err)
	}
	for _, after := range []bool{false, true} {
		root := t.TempDir()
		store, e := OpenStreamStore(root, b)
		if e != nil {
			t.Fatal(e)
		}
		e = store.Run(t.Context(), func(session *StreamSession) error {
			if err := session.PutMaterial(t.Context(), id, raw); err != nil {
				t.Fatal(err)
			}
			remove := func() error { return os.Remove(filepath.Join(root, streamPackName(id))) }
			var pre, post func() error
			if after {
				post = remove
			} else {
				pre = remove
			}
			desc := []nexttrust.CandidateStreamedMaterialDescriptor{{Object: id, WireBytes: uint64(len(raw))}}
			intent := []byte("synthetic mechanical boundary")
			if err := session.StageStreamBytesCrashFixture(t.Context(), intent, desc, pre, post); err == nil {
				t.Fatal("required Pack loss accepted")
			}
			got, err := session.ReadIntent(t.Context())
			if after {
				if err != nil || !bytes.Equal(intent, got) {
					t.Fatal("lost already written exact pending", err)
				}
			} else if !errors.Is(err, ErrNoStreamIntent) {
				t.Fatal("intent written before required recheck", err)
			}
			return nil
		})
		_ = store.Close()
		if e != nil {
			t.Fatal(e)
		}
	}
}
