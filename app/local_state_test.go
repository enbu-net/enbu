package app

import (
	"fmt"
	"sync"
	"testing"

	"github.com/enbu-net/enbu/pkg/config"
)

// Updates of the local state from operations running at once, in this process
// as in another, all survive: each runs under the local-state file lock.
func TestConcurrentLocalStateUpdatesAllSurvive(t *testing.T) {
	t.Parallel()
	a := &App{DataDir: t.TempDir()}
	const workspace = "3f2b8c1e-9a4d-4e6b-8c2f-1a5d7e9b0c3d"
	const resource = "secrets/default"
	var wg sync.WaitGroup
	errs := make(chan error, 20)
	for i := range 20 {
		wg.Go(func() {
			errs <- a.updateLocalState(bg, workspace, func(local *config.LocalConfig) error {
				localFiles(local, resource)[fmt.Sprintf("f%02d", i)] = config.FileRecord{Digest: "sha256:x"}
				return nil
			})
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	local, err := a.loadLocalState(workspace)
	if err != nil {
		t.Fatal(err)
	}
	if got := len(localFiles(local, resource)); got != 20 {
		t.Fatalf("%d of 20 updates survived", got)
	}
}
