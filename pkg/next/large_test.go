//go:build scale

package next_test

import (
	"context"
	"crypto/sha256"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
)

type partsOnDisk struct {
	*store.Memory
	dir string
}

func (d *partsOnDisk) Create(ctx context.Context, key string, raw []byte) error {
	if !strings.HasPrefix(key, "b-") {
		return d.Memory.Create(ctx, key, raw)
	}
	return os.WriteFile(filepath.Join(d.dir, key), raw, 0o600)
}
func (d *partsOnDisk) Get(ctx context.Context, key string) ([]byte, error) {
	if !strings.HasPrefix(key, "b-") {
		return d.Memory.Get(ctx, key)
	}
	b, err := os.ReadFile(filepath.Join(d.dir, key))
	if os.IsNotExist(err) {
		return nil, next.ErrAbsent
	}
	return b, err
}

type binaryReader struct{ count byte }

func (r *binaryReader) Read(p []byte) (int, error) {
	for i := range p {
		p[i] = byte(i) + r.count
	}
	r.count++
	return len(p), nil
}

func TestFiveGiB(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	const size = int64(5<<30) + 17
	r := &partsOnDisk{Memory: store.NewMemory(), dir: t.TempDir()}
	local := store.NewMemory()
	c, err := next.Init(ctx, r, local, keys(t))
	ok(t, err)
	scope := c.Info().Scopes[0]
	sum := sha256.New()
	src := io.TeeReader(io.LimitReader(&binaryReader{}, size), sum)
	_, err = c.Upload(ctx, scope, next.Edit{Name: "large.bin"}, src)
	ok(t, err)
	actual := sha256.New()
	ok(t, c.Download(ctx, scope, "large.bin", next.ID{}, actual))
	if string(actual.Sum(nil)) != string(sum.Sum(nil)) {
		t.Fatal("stream digest mismatch")
	}
	st, err := c.Sync(ctx, scope)
	ok(t, err)
	if st.Files[0].Versions[0].Size != uint64(size) {
		t.Fatal("length mismatch")
	}
	_, journal := local.Size()
	if journal > 128<<10 {
		t.Fatal("journal grew with content")
	}
	t.Logf("verified %d bytes, journal %d bytes", size, journal)
}
