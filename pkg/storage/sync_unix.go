//go:build unix

package storage

import (
	"os"

	"github.com/enbu-net/enbu/pkg/fsutil"
)

func syncDirectory(r *os.Root) error {
	f, err := r.Open(".")
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	return fsutil.Sync(f)
}
