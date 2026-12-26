//go:build fixture

package nextmemberlocal

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func stageMechanicalWitness(t *testing.T, s *StreamSession, pack []byte, id nextwire.ObjectID, wire []byte) []nexttrust.CandidateStreamedMaterialDescriptor {
	t.Helper()
	desc := []nexttrust.CandidateStreamedMaterialDescriptor{{Object: id, WireBytes: uint64(len(pack))}}
	if e := s.PutMaterial(t.Context(), id, pack); e != nil {
		t.Fatal(e)
	}
	if e := s.StageStreamBytesCrashFixture(t.Context(), wire, desc, nil, nil); e != nil {
		t.Fatal(e)
	}
	return desc
}
func TestStreamCompletionMarkerMechanicalBoundaries(t *testing.T) {
	t.Parallel()
	b := StreamBudget{MaxPacks: 2, MaxPackBytes: 4096, MaxIntentBytes: 4096, MaxStorageBytes: 16384}
	pack, id := mechanicalStreamPack(t, nextwire.Material, 7)
	wire := []byte("mechanical synthetic pending, not authority proof")
	for _, mode := range []string{"target", "source", "lock", "missing", "post-error"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			store, e := OpenStreamStore(dir, b)
			if e != nil {
				t.Fatal(e)
			}
			defer func() { _ = store.Close() }()
			e = store.Run(t.Context(), func(s *StreamSession) error {
				descs := stageMechanicalWitness(t, s, pack, id, wire)
				original, e := os.Stat(filepath.Join(dir, streamIntentName))
				if e != nil {
					t.Fatal(e)
				}
				var before, after func() error
				switch mode {
				case "target":
					before = func() error { return os.WriteFile(filepath.Join(dir, streamCleanupName), []byte("other"), 0o600) }
				case "source":
					before = func() error {
						if e := os.Rename(filepath.Join(dir, streamIntentName), filepath.Join(dir, "other-pending")); e != nil {
							return e
						}
						return os.WriteFile(filepath.Join(dir, streamIntentName), wire, 0o600)
					}
				case "lock":
					before = func() error {
						if e := os.Rename(filepath.Join(dir, streamLockName), filepath.Join(dir, "old-lock")); e != nil {
							return e
						}
						return os.WriteFile(filepath.Join(dir, streamLockName), nil, 0o600)
					}
				case "missing":
					before = func() error { return os.Remove(filepath.Join(dir, streamPackName(id))) }
				default:
					after = func() error { return errors.New("synthetic after rename") }
				}
				got := s.MarkStreamCompletionCrashFixture(t.Context(), wire, descs, before, after)
				if got == nil {
					t.Fatal("injected boundary accepted")
				}
				if mode == "post-error" {
					marker, e := os.Stat(filepath.Join(dir, streamCleanupName))
					if e != nil || !os.SameFile(original, marker) {
						t.Fatal("same-file marker", e)
					}
					if _, e = os.Stat(filepath.Join(dir, streamIntentName)); !errors.Is(e, os.ErrNotExist) {
						t.Fatal("old pending still exists", e)
					}
					if _, e = s.ReadIntent(t.Context()); !errors.Is(e, ErrStreamCleanupWitness) {
						t.Fatal("marker not blocking", e)
					}
					raw, e := s.ReadCleanupWitness(t.Context())
					if e != nil || !bytes.Equal(raw, wire) {
						t.Fatal("exact marker", e)
					}
					if e = s.PutMaterial(t.Context(), id, pack); !errors.Is(e, ErrStreamCleanupWitness) {
						t.Fatal("marker allowed Pack", e)
					}
					if e = s.StageStreamBytesCrashFixture(t.Context(), wire, descs, nil, nil); !errors.Is(e, ErrStreamCleanupWitness) {
						t.Fatal("marker allowed pending", e)
					}
					if e = s.MarkStreamCompletionCrashFixture(t.Context(), wire, descs, nil, nil); e != nil {
						t.Fatal("exact marker retry", e)
					}
					if e = s.MarkStreamCompletionCrashFixture(t.Context(), []byte("other"), descs, nil, nil); !errors.Is(e, ErrStreamStageConflict) {
						t.Fatal("alternate marker accepted", e)
					}
				} else {
					pending, e := os.ReadFile(filepath.Join(dir, streamIntentName))
					if e != nil || !bytes.Equal(pending, wire) {
						t.Fatal("pending lost", e)
					}
					if mode == "target" {
						actual, e := os.ReadFile(filepath.Join(dir, streamCleanupName))
						if e != nil || string(actual) != "other" {
							t.Fatal("marker overwritten", e)
						}
					} else if _, e = os.Stat(filepath.Join(dir, streamCleanupName)); !errors.Is(e, os.ErrNotExist) {
						t.Fatal("unexpected marker", e)
					}
				}
				p, e := os.ReadFile(filepath.Join(dir, streamPackName(id)))
				if mode == "missing" {
					if !errors.Is(e, os.ErrNotExist) {
						t.Fatal("fixture missing Pack", e)
					}
				} else if e != nil || !bytes.Equal(p, pack) {
					t.Fatal("Pack changed", e)
				}
				return nil
			})
			if e != nil {
				t.Fatal(e)
			}
			if mode == "target" {
				if e = store.Run(t.Context(), func(*StreamSession) error { return nil }); !errors.Is(e, ErrStreamStageConflict) {
					t.Fatal("mixed marker/pending accepted", e)
				}
			}
		})
	}
}

func TestStreamCompletionMarkerBudgetAndSymlink(t *testing.T) {
	t.Parallel()
	b := StreamBudget{MaxPacks: 2, MaxPackBytes: 4096, MaxIntentBytes: 1024, MaxStorageBytes: 2048}
	t.Run("oversize", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		if e := os.WriteFile(filepath.Join(dir, streamCleanupName), make([]byte, b.MaxIntentBytes+1), 0o600); e != nil {
			t.Fatal(e)
		}
		store, e := OpenStreamStore(dir, b)
		if e != nil {
			t.Fatal(e)
		}
		defer func() { _ = store.Close() }()
		if e = store.Run(t.Context(), func(*StreamSession) error { return nil }); !errors.Is(e, ErrStreamStageBudget) {
			t.Fatal("oversize marker accepted", e)
		}
	})
	t.Run("symlink", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		outside := filepath.Join(t.TempDir(), "outside")
		if e := os.WriteFile(outside, []byte("outside"), 0o600); e != nil {
			t.Fatal(e)
		}
		if e := os.Symlink(outside, filepath.Join(dir, streamCleanupName)); e != nil {
			t.Log("OS account did not permit symlink fixture", e)
			return
		}
		store, e := OpenStreamStore(dir, b)
		if e != nil {
			t.Fatal(e)
		}
		defer func() { _ = store.Close() }()
		if e = store.Run(t.Context(), func(*StreamSession) error { return nil }); !errors.Is(e, ErrStreamStageBoundary) {
			t.Fatal("symlink marker accepted", e)
		}
		raw, e := os.ReadFile(outside)
		if e != nil || string(raw) != "outside" {
			t.Fatal("outside changed", e)
		}
	})
}

func TestStreamMarkerBlocksInFlightStageAndPack(t *testing.T) {
	t.Parallel()
	b := StreamBudget{MaxPacks: 2, MaxPackBytes: 4096, MaxIntentBytes: 4096, MaxStorageBytes: 16384}
	pack, id := mechanicalStreamPack(t, nextwire.Material, 7)
	for _, stage := range []bool{false, true} {
		dir := t.TempDir()
		store, e := OpenStreamStore(dir, b)
		if e != nil {
			t.Fatal(e)
		}
		e = store.Run(t.Context(), func(s *StreamSession) error {
			createMarker := func() error {
				return os.WriteFile(filepath.Join(dir, streamCleanupName), []byte("unexpected marker"), 0o600)
			}
			var err error
			if stage {
				if e := s.PutMaterial(t.Context(), id, pack); e != nil {
					t.Fatal(e)
				}
				desc := []nexttrust.CandidateStreamedMaterialDescriptor{{Object: id, WireBytes: uint64(len(pack))}}
				err = s.StageStreamBytesCrashFixture(t.Context(), []byte("candidate"), desc, createMarker, nil)
			} else {
				err = s.PutMaterialCrashFixture(t.Context(), id, pack, createMarker, nil)
			}
			if !errors.Is(err, ErrStreamCleanupWitness) {
				t.Fatal("marker failed to block in-flight rename", err)
			}
			if _, e := os.Stat(filepath.Join(dir, streamIntentName)); !errors.Is(e, os.ErrNotExist) {
				t.Fatal("mixed intent created", e)
			}
			raw, e := os.ReadFile(filepath.Join(dir, streamCleanupName))
			if e != nil || string(raw) != "unexpected marker" {
				t.Fatal("marker overwritten", e)
			}
			if stage {
				actual, e := os.ReadFile(filepath.Join(dir, streamPackName(id)))
				if e != nil || !bytes.Equal(actual, pack) {
					t.Fatal("existing Pack changed", e)
				}
			} else if _, e = os.Stat(filepath.Join(dir, streamPackName(id))); !errors.Is(e, os.ErrNotExist) {
				t.Fatal("new Pack created", e)
			}
			return nil
		})
		_ = store.Close()
		if e != nil {
			t.Fatal(e)
		}
	}
}

func TestStreamCompletionMarkerAggregateBudget(t *testing.T) {
	t.Parallel()
	b := StreamBudget{MaxPacks: 2, MaxPackBytes: 4096, MaxIntentBytes: 1024, MaxStorageBytes: 2048}
	pack, id := mechanicalStreamPack(t, nextwire.Material, 7)
	dir := t.TempDir()
	if e := os.WriteFile(filepath.Join(dir, streamPackName(id)), pack, 0o600); e != nil {
		t.Fatal(e)
	}
	if e := os.WriteFile(filepath.Join(dir, streamCleanupName), make([]byte, b.MaxIntentBytes), 0o600); e != nil {
		t.Fatal(e)
	}
	store, e := OpenStreamStore(dir, b)
	if e != nil {
		t.Fatal(e)
	}
	defer func() { _ = store.Close() }()
	if e = store.Run(t.Context(), func(*StreamSession) error { return nil }); !errors.Is(e, ErrStreamStageBudget) {
		t.Fatal("aggregate marker budget not counted", e)
	}
}

func TestStreamCompletionMarkerRootedDirectoryMove(t *testing.T) {
	t.Parallel()
	b := StreamBudget{MaxPacks: 2, MaxPackBytes: 4096, MaxIntentBytes: 4096, MaxStorageBytes: 16384}
	pack, id := mechanicalStreamPack(t, nextwire.Material, 7)
	wire := []byte("exact synthetic pending")
	parent := t.TempDir()
	dir, moved := filepath.Join(parent, "root"), filepath.Join(parent, "moved")
	if e := os.Mkdir(dir, 0o700); e != nil {
		t.Fatal(e)
	}
	store, e := OpenStreamStore(dir, b)
	if e != nil {
		t.Fatal(e)
	}
	defer func() { _ = store.Close() }()
	var movedRoot bool
	e = store.Run(t.Context(), func(s *StreamSession) error {
		desc := stageMechanicalWitness(t, s, pack, id, wire)
		markErr := s.MarkStreamCompletionCrashFixture(t.Context(), wire, desc, func() error {
			if err := os.Rename(dir, moved); err != nil {
				return err
			}
			movedRoot = true
			if err := os.Mkdir(dir, 0o700); err != nil {
				return err
			}
			return os.WriteFile(filepath.Join(dir, streamCleanupName), []byte("replacement"), 0o600)
		}, nil)
		if !movedRoot {
			if markErr == nil {
				t.Fatal("unexpected marker success without root move")
			}
			actual, e := s.ReadIntent(t.Context())
			if e != nil || !bytes.Equal(actual, wire) {
				t.Fatal("platform move refusal lost pending", e)
			}
			t.Log("OS refused moving open directory", markErr)
			return nil
		}
		if markErr != nil {
			t.Fatal("rooted marker failed after path move", markErr)
		}
		raw, e := s.ReadCleanupWitness(t.Context())
		if e != nil || !bytes.Equal(raw, wire) {
			t.Fatal("rooted marker moved wrong bytes", e)
		}
		actual, e := os.ReadFile(filepath.Join(dir, streamCleanupName))
		if e != nil || string(actual) != "replacement" {
			t.Fatal("replacement directory touched", e)
		}
		actual, e = os.ReadFile(filepath.Join(moved, streamPackName(id)))
		if e != nil || !bytes.Equal(actual, pack) {
			t.Fatal("original rooted Pack changed", e)
		}
		return nil
	})
	if e != nil {
		t.Fatal(e)
	}
}
