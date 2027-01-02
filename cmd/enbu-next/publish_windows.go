package main

import (
	"crypto/rand"
	"encoding/binary"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"

	"golang.org/x/sys/windows"
)

const nativeWord = strconv.IntSize / 8

// Use a handle relative to the chosen directory. Deny other opens and arm
// deletion before writing any plaintext. Only a verified, flushed file may
// outlive the handle; never enable replacement of the destination.
func publishVerified(root *os.Root, to string, write func(io.Writer) error) error {
	if !filepath.IsLocal(to) || filepath.Base(to) != to {
		return os.ErrInvalid
	}
	d, err := root.Open(".")
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()
	dir := windows.Handle(d.Fd())
	name := ".enbu-" + rand.Text()
	h, err := exclusiveOutput(dir, name)
	if err != nil {
		return err
	}
	f := os.NewFile(uintptr(h), name)
	defer func() { _ = f.Close() }()
	if err := disposition(h, 1); err != nil {
		_ = f.Close()
		_ = root.Remove(name)
		return err
	}
	if err := writeAndSync(f, write); err != nil {
		return err
	}
	if err := disposition(h, 0); err != nil {
		return err
	}
	if err := renameVerified(h, dir, to); err != nil {
		if disposition(h, 1) != nil {
			_ = f.Close()
			_ = root.Remove(name)
		}
		return err
	}
	return f.Close()
}

func exclusiveOutput(dir windows.Handle, name string) (windows.Handle, error) {
	n, err := windows.NewNTUnicodeString(name)
	if err != nil {
		return 0, err
	}
	attrs := &windows.OBJECT_ATTRIBUTES{
		// OBJECT_ATTRIBUTES has six pointer-aligned fields on Windows.
		Length:        6 * nativeWord,
		RootDirectory: dir,
		ObjectName:    n,
		Attributes:    windows.OBJ_CASE_INSENSITIVE,
	}
	var h windows.Handle
	err = windows.NtCreateFile(&h, windows.FILE_GENERIC_WRITE|windows.DELETE, attrs,
		&windows.IO_STATUS_BLOCK{}, nil, windows.FILE_ATTRIBUTE_NORMAL, 0, windows.FILE_CREATE,
		windows.FILE_NON_DIRECTORY_FILE|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
	return h, systemError(err)
}

func disposition(h windows.Handle, remove byte) error {
	return systemError(windows.NtSetInformationFile(h, &windows.IO_STATUS_BLOCK{}, &remove, 1, windows.FileDispositionInformation))
}

func renameVerified(h, dir windows.Handle, to string) error {
	name, err := windows.NewNTUnicodeString(to)
	if err != nil {
		return err
	}
	// FILE_RENAME_INFORMATION starts with a zero ReplaceIfExists flag, a
	// native-aligned HANDLE, the byte length and UTF-16 filename (no NUL).
	const offset = 2*nativeWord + 4
	data := make([]byte, offset+int(name.Length))
	var handle [8]byte
	binary.LittleEndian.PutUint64(handle[:], uint64(dir))
	copy(data[nativeWord:2*nativeWord], handle[:nativeWord])
	binary.LittleEndian.PutUint32(data[2*nativeWord:], uint32(name.Length))
	for i, ch := range name.Slice() {
		binary.LittleEndian.PutUint16(data[offset+2*i:], ch)
	}
	return systemError(windows.NtSetInformationFile(h, &windows.IO_STATUS_BLOCK{}, &data[0], offset+uint32(name.Length), windows.FileRenameInformation))
}

func systemError(err error) error {
	if status, ok := errors.AsType[windows.NTStatus](err); ok {
		return status.Errno()
	}
	return err
}
