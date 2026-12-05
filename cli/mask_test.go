package cli

import (
	"bytes"
	"os"
	"testing"

	"github.com/enbu-net/enbu/pkg/runenv"
)

func TestOutputFor(t *testing.T) {
	t.Parallel()
	values := runenv.MaskedValues(map[string]string{"K": "s3cr3t-token"})
	var buf bytes.Buffer
	if _, ok := outputFor(&buf, values, false).(*runenv.Masker); !ok {
		t.Fatal("a buffer is not a terminal and must be masked")
	}
	if outputFor(&buf, values, true) != &buf {
		t.Fatal("--no-masking must pass the writer through")
	}
	if outputFor(&buf, nil, false) != &buf {
		t.Fatal("nothing to mask must pass the writer through")
	}
	f, err := os.CreateTemp(t.TempDir(), "out")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, ok := outputFor(f, values, false).(*runenv.Masker); !ok {
		t.Fatal("a file is not a terminal and must be masked")
	}
}

func TestSameWriter(t *testing.T) {
	t.Parallel()
	var a, b bytes.Buffer
	if !sameWriter(&a, &a) || sameWriter(&a, &b) {
		t.Fatal("pointer comparison")
	}
	if sameWriter(sliceWriter{}, sliceWriter{}) {
		t.Fatal("values of a type that cannot be compared are never the same")
	}
}

// sliceWriter is a writer whose type cannot be compared with ==.
type sliceWriter []byte

func (sliceWriter) Write(p []byte) (int, error) { return len(p), nil }
