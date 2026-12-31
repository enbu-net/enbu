//go:build scale

package next_test

import (
	"fmt"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
)

func enrollThousand(t *testing.T, f *team) *device {
	t.Helper()
	batch := make([]next.Admission, 999)
	var last *device
	for i := range batch {
		last = f.newDevice()
		req, err := last.Request(f.ctx, f.s)
		ok(t, err)
		batch[i] = next.Admission{Request: req, Device: last.Device(), Role: next.Reader}
	}
	ok(t, f.admin.AdmitMany(f.ctx, f.s, batch))
	f.prune(256)
	return last
}

func TestThousandDevices(t *testing.T) {
	t.Parallel()
	f := setup(t)
	last := enrollThousand(t, f)
	_, size := f.repo.Size()
	_, err := f.admin.Share(f.ctx, f.s, write("HELLO=world", ""))
	ok(t, err)
	ok(t, f.admin.Cut(f.ctx, f.s))
	f.prune(256)
	st := f.status(last)
	if len(st.Members) != 1000 || string(f.read(last, secretFile)) != "HELLO=world" {
		t.Fatal("catch-up after admission")
	}
	count, end := f.repo.Size()
	t.Logf("1000 devices, bytes after enrollment %d, one edit/cut/prune %d (%d objects), growth %d", size, end, count, end-size)
	if end-size > 32<<10 {
		t.Fatal("membership rewritten by ordinary cut")
	}
	ok(t, f.admin.SetRole(f.ctx, f.s, last.Device(), next.Reader, ""))
	_, err = last.Sync(f.ctx, f.s)
	want(t, err, next.ErrDenied)
}

func TestTenYearsDaily(t *testing.T) {
	t.Parallel()
	f := setup(t)
	tenYears(t, f, nil)
}

func TestThousandTenYears(t *testing.T) {
	t.Parallel()
	f := setup(t)
	reader := enrollThousand(t, f)
	_ = f.status(reader)
	tenYears(t, f, reader)
}

func tenYears(t *testing.T, f *team, reader *device) {
	t.Helper()
	_, initial := f.repo.Size()
	var token string
	const last = 3653
	for day := 1; day <= last; day++ {
		_, err := f.admin.Share(f.ctx, f.s, write(fmt.Sprintf("DAY=%d", day), token))
		ok(t, err)
		ok(t, f.admin.Cut(f.ctx, f.s))
		f.prune(128)
		st := f.status(f.admin)
		token = st.Files[0].Token
		if len(st.Files) != 1 || len(f.admin.Pending()) > 0 {
			t.Fatal("live state grew")
		}
		if day == 10 || day == 365 || day == last {
			roots, err := f.repo.List(f.ctx, "r-")
			ok(t, err)
			count, total := f.repo.Size()
			_, local := f.admin.local.Size()
			t.Logf("day %d, total bytes %d, administrative objects %d, other objects %d, local bytes %d", day, total, len(roots), count-len(roots), local)
			if len(roots) > 1+int(f.admin.Info().Number)/64+int(f.admin.Info().Number)%64 || count-len(roots) > 2 || local > initial+(128<<10) || total > initial+(1<<20) {
				t.Fatal("history leak")
			}
		}
	}
	if reader != nil {
		f.restart(reader)
		if len(f.status(reader).Members) != 1000 || string(f.read(reader, secretFile)) != "DAY=3653" {
			t.Fatal("failed long offline catch-up")
		}
		_, end := f.repo.Size()
		t.Logf("1000 devices, 3653 daily changes, initial %d, final %d, growth %d bytes", initial, end, end-initial)
	}
	fresh, err := next.OpenAt(t.Context(), f.repo, store.NewMemory(), f.admin.keys, f.admin.Pin())
	ok(t, err)
	current, err := fresh.Read(t.Context(), f.s, secretFile, next.ID{})
	ok(t, err)
	if string(current) != "DAY=3653" {
		t.Fatal("failed to read on a new device")
	}
}
