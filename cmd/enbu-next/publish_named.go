//go:build !windows

package main

import (
	"crypto/rand"
	"io"
	"os"

	"filippo.io/age"
)

// Where an inode cannot be published anonymously, keep the download
// encrypted with a one-use identity known only to this process. Unlink the
// spool before the first write when supported. A failed verification never
// creates the named plaintext file.
func publishNamed(root *os.Root, to string, write func(io.Writer) error) error {
	spool, err := temporaryOutput(root)
	if err != nil {
		return err
	}
	defer spool.close()
	spool.detach()
	reader, err := encryptedSpool(spool.file, write)
	if err != nil {
		return err
	}
	return publishCopy(root, to, reader)
}

func encryptedSpool(f *os.File, write func(io.Writer) error) (io.Reader, error) {
	key, err := age.GenerateHybridIdentity()
	if err != nil {
		return nil, err
	}
	w, err := age.Encrypt(f, key.Recipient())
	if err != nil {
		return nil, err
	}
	if err := write(w); err != nil {
		return nil, err
	}
	if err := w.Close(); err != nil {
		return nil, err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, err
	}
	return age.Decrypt(f, key)
}

// The original callback has verified the entire file. Only this final local
// copy needs a plaintext name. On a forced exit during this phase the private
// temporary copy can remain, but an incomplete file never gets the final name.
func publishCopy(root *os.Root, to string, src io.Reader) error {
	out, err := temporaryOutput(root)
	if err != nil {
		return err
	}
	defer out.close()
	n, err := io.Copy(out.file, src)
	if err != nil {
		return err
	}
	if err := out.file.Sync(); err != nil {
		return err
	}
	if info, ok := out.ownsName(); !ok || info.Size() != n {
		return os.ErrInvalid
	}
	return publishFile(root, out.name, to)
}

type tempOutput struct {
	root *os.Root
	file *os.File
	name string
}

func temporaryOutput(root *os.Root) (*tempOutput, error) {
	name := ".enbu-" + rand.Text()
	f, err := root.OpenFile(name, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	return &tempOutput{root: root, file: f, name: name}, nil
}

// Compare the still-open file with the directory entry itself, never the
// target of a substituted symlink. Never sweep files by prefix.
func (o *tempOutput) ownsName() (os.FileInfo, bool) {
	info, err := o.file.Stat()
	if err != nil {
		return nil, false
	}
	current, err := o.root.Lstat(o.name)
	return info, err == nil && os.SameFile(info, current)
}

func (o *tempOutput) detach() {
	if o.name == "" {
		return
	}
	if _, ok := o.ownsName(); ok && o.root.Remove(o.name) == nil {
		o.name = ""
	}
}

func (o *tempOutput) close() {
	o.detach()
	_ = o.file.Close()
}
