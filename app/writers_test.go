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
	control := digest.SHA384.FromString("control")
	may := writerAnswer{device: "device-a", resource: "secrets/x"}
	mayNot := writerAnswer{device: "device-b", resource: "secrets/x"}
	newWriterMemory().store(dir, control, map[writerAnswer]bool{may: true, mayNot: false})
	process := newWriterMemory() // a new process
	if got, ok := process.lookup(dir, control, may); !ok || !got {
		t.Fatalf("allowed answer: %v %v", got, ok)
	}
	if got, ok := process.lookup(dir, control, mayNot); !ok || got {
		t.Fatalf("refused answer: %v %v", got, ok)
	}
	if _, ok := process.lookup(dir, control, writerAnswer{device: "device-a", resource: "secrets/y"}); ok {
		t.Fatal("answered for another environment")
	}
	if err := os.WriteFile(filepath.Join(dir, control.Encoded()), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, ok := newWriterMemory().lookup(dir, control, may); ok {
		t.Fatal("answered from a damaged file")
	}
	var none *writerMemory // an App without Memory reads the file every time
	if _, ok := none.lookup(dir, control, may); ok {
		t.Fatal("answered from a damaged file without memory")
	}
}

// Without Memory, storing answers keeps those the file already holds.
func TestWriteAnswersWithoutMemoryMerge(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	control := digest.SHA384.FromString("control")
	may := writerAnswer{device: "device-a", resource: "secrets/x"}
	mayNot := writerAnswer{device: "device-b", resource: "secrets/x"}
	var none *writerMemory
	none.store(dir, control, map[writerAnswer]bool{may: true})
	none.store(dir, control, map[writerAnswer]bool{mayNot: false})
	got := readWriters(dir, control)
	if len(got) != 2 || !got[may] || got[mayNot] {
		t.Fatalf("answers = %v", got)
	}
}
