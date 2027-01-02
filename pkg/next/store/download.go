package store

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"

	"github.com/enbu-net/enbu/pkg/fsutil"

	"github.com/enbu-net/enbu/pkg/next"
)

const cacheDirectory = "download"
const downloadMarker = "download/stream"

// The journal lock serializes selection, clear and cache writes.
func (d *Disk) BeginDownload(id next.ID) error {
	if st, err := d.root.Lstat(cacheDirectory); err == nil && !st.IsDir() {
		return next.ErrInvalid
	}
	if b, err := d.Read(downloadMarker); err == nil && bytes.Equal(b, id[:]) {
		return nil
	}
	if err := d.ClearDownload(); err != nil {
		return err
	}
	if err := d.root.Mkdir(cacheDirectory, 0o700); err != nil {
		return err
	}
	return d.cacheWrite("stream", id[:])
}
func downloadKey(k string) string {
	sum := sha256.Sum256([]byte(k))
	return hex.EncodeToString(sum[:])
}
func (d *Disk) ReadDownload(k string) ([]byte, error) {
	return d.Read(cacheDirectory + "/" + downloadKey(k))
}
func (d *Disk) SaveDownload(k string, data []byte) error { return d.cacheWrite(downloadKey(k), data) }
func (d *Disk) cacheWrite(name string, data []byte) error {
	root, err := d.root.OpenRoot(cacheDirectory)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	return fsutil.WriteFileAtomicRootWith(root, name, data, 0o600, fsutil.AtomicOptions{})
}
func (d *Disk) ClearDownload() error {
	err := d.root.RemoveAll(cacheDirectory)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
