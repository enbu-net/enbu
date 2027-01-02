//go:build !windows

package main

import (
	"bytes"
	"errors"
	"io"
	"os"
	"strings"
	"testing"
)

func TestInterruptedFallbackLeavesNoPlaintext(t *testing.T) {
	t.Parallel()
	testInterrupt(t, func(write func(io.Writer) error) error {
		root, err := os.OpenRoot(".")
		must(t, err)
		defer func() { _ = root.Close() }()
		return publishNamed(root, "finished.bin", write)
	})
}

func TestNamedSaveFallback(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	must(t, err)
	defer func() { _ = root.Close() }()
	data := bytes.Repeat([]byte{0, 0xff, 3, 4, 5, 6, 7}, 512*1024)
	write := func(w io.Writer) error {
		_, err := w.Write(data)
		must(t, err)
		entries, err := os.ReadDir(dir)
		must(t, err)
		if len(entries) != 0 {
			t.Fatal("temporary file still linked during verification")
		}
		return nil
	}
	if err := publishNamed(root, "result", func(w io.Writer) error {
		must(t, write(w))
		return io.ErrUnexpectedEOF
	}); !errors.Is(err, io.ErrUnexpectedEOF) {
		t.Fatal("unverified output accepted", err)
	}
	must(t, publishNamed(root, "result", write))
	if err := publishNamed(root, "result", func(w io.Writer) error {
		_, err := io.WriteString(w, "replacement")
		return err
	}); !errors.Is(err, os.ErrExist) {
		t.Fatal("late overwrite", err)
	}
	got, err := root.ReadFile("result")
	must(t, err)
	entries, err := os.ReadDir(dir)
	must(t, err)
	st, err := root.Stat("result")
	must(t, err)
	if len(entries) != 1 || !bytes.Equal(got, data) || st.Mode().Perm()&0o077 != 0 {
		t.Fatal("incorrect fallback destination, mode or cleanup")
	}
}

func TestSpoolIsEncryptedAndTruncationBlocksPublication(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	root, err := os.OpenRoot(dir)
	must(t, err)
	defer func() { _ = root.Close() }()
	spool, err := temporaryOutput(root)
	must(t, err)
	defer spool.close()
	text := strings.Repeat("verified contents\n", 8192)
	src, err := encryptedSpool(spool.file, func(w io.Writer) error {
		_, err := io.WriteString(w, text)
		return err
	})
	must(t, err)
	stored, err := root.ReadFile(spool.name)
	must(t, err)
	if bytes.Contains(stored, []byte("verified contents")) {
		t.Fatal("plaintext in spool")
	}
	must(t, spool.file.Truncate(int64(len(stored))-1))
	if err := publishCopy(root, "result", src); err == nil {
		t.Fatal("accepted a truncated spool")
	}
	entries, err := os.ReadDir(dir)
	must(t, err)
	if len(entries) != 1 || entries[0].Name() != spool.name {
		t.Fatal("plaintext retained on failed local copy")
	}
}

func TestSaveDoesNotRemoveSubstitutedFile(t *testing.T) {
	t.Parallel()
	root, err := os.OpenRoot(t.TempDir())
	must(t, err)
	defer func() { _ = root.Close() }()
	out, err := temporaryOutput(root)
	must(t, err)
	name := out.name
	must(t, root.Remove(name))
	must(t, root.WriteFile(name, []byte("unrelated"), 0o600))
	if _, ok := out.ownsName(); ok {
		t.Fatal("claimed another file")
	}
	out.close()
	data, err := root.ReadFile(name)
	must(t, err)
	if string(data) != "unrelated" {
		t.Fatal("substituted file changed")
	}
}
