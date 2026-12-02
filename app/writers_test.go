package app

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/opencontainers/go-digest"
)

// A write answer outlives the process on disk, and a damaged file only
// means evaluating again.
func TestWriteAnswersPersist(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	control := digest.FromString("control")
	may := writerAnswer{device: "device-a", resource: "secrets/x"}
	mayNot := writerAnswer{device: "device-b", resource: "secrets/x"}
	storeWriter(dir, control, may, true)
	storeWriter(dir, control, mayNot, false)
	ClearCaches()
	if got, ok := lookupWriter(dir, control, may); !ok || !got {
		t.Fatalf("allowed answer: %v %v", got, ok)
	}
	if got, ok := lookupWriter(dir, control, mayNot); !ok || got {
		t.Fatalf("refused answer: %v %v", got, ok)
	}
	if _, ok := lookupWriter(dir, control, writerAnswer{device: "device-a", resource: "secrets/y"}); ok {
		t.Fatal("answered for another environment")
	}
	if err := os.WriteFile(filepath.Join(dir, control.Encoded()), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	ClearCaches()
	if _, ok := lookupWriter(dir, control, may); ok {
		t.Fatal("answered from a damaged file")
	}
}
