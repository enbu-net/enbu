package app

import (
	"errors"
	"os"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/clock"
)

func TestPinWriterRequiresCurrentGenerationAndOpenLock(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	first := &artifactSession{root: root, directory: dir, clock: clock.New()}
	stale := &artifactSession{root: root, directory: dir, clock: clock.New()}
	writer, err := first.lockState(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err := writer.writePin(); err != nil {
		_ = writer.Close()
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	if err := writer.writePin(); !errors.Is(err, os.ErrClosed) {
		t.Fatalf("write after close: %v", err)
	}
	if err := stale.savePin(ctx); !errors.Is(err, artifact.ErrConflict) {
		t.Fatalf("stale session: %v", err)
	}
	got, err := stale.readPin(ctx)
	if err != nil || got.Generation != 1 {
		t.Fatalf("generation = %d, err = %v", got.Generation, err)
	}
}
