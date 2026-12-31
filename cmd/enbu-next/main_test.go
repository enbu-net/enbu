package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
)

func must(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

func TestNoPartialOrOverwrite(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	dst := filepath.Join(dir, "result")
	err := privateFile(dst, func(w io.Writer) error {
		_, err := w.Write([]byte("private"))
		must(t, err)
		return next.ErrInvalid
	})
	if !errors.Is(err, next.ErrInvalid) {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	must(t, err)
	if len(entries) != 0 {
		t.Fatal("failed verification left plaintext")
	}
	err = privateFile(dst, func(w io.Writer) error {
		_, err := w.Write([]byte("changed"))
		must(t, err)
		return os.WriteFile(dst, []byte("untouched"), 0o600)
	})
	if !errors.Is(err, os.ErrExist) {
		t.Fatal("late local edit replaced", err)
	}
	got, err := os.ReadFile(dst)
	must(t, err)
	if string(got) != "untouched" {
		t.Fatal("destination overwritten")
	}
}

func TestSourceChange(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "changing")
	must(t, os.WriteFile(path, []byte("123"), 0o600))
	f, err := openSource(path)
	must(t, err)
	defer func() { _ = f.file.Close() }()
	must(t, os.WriteFile(path, []byte("12"), 0o600))
	if _, err = io.Copy(io.Discard, f); !errors.Is(err, next.ErrConflict) {
		t.Fatal("concurrent truncation", err)
	}
}

func TestInviteIsPinnedAndCanonical(t *testing.T) {
	t.Parallel()
	i := invite{Store: "s3://example/team", Pin: next.Pin{Genesis: next.ID{3}, Head: next.ID{4}}, Scope: next.Scope{4}}
	code, err := encodeInvite(i)
	must(t, err)
	decoded, err := parseInvite(code)
	must(t, err)
	if decoded != i {
		t.Fatal("invite decoded differently")
	}
	for _, value := range []string{"s3://user@example/team", "s3://example/team/", "s3://example/a//b", "s3://example/./b", "https://example/team", "oci://other/team", "s3://example/%61", "s3://example/team?x", "s3://example/../team"} {
		i.Store = value
		code, err = encodeInvite(i)
		must(t, err)
		if _, err = parseInvite(code); err == nil {
			t.Fatal(value)
		}
	}
}

func TestRemovedActionsRejected(t *testing.T) {
	t.Parallel()
	for _, action := range []string{"compose", "try", "demo"} {
		var out bytes.Buffer
		err := run(t.Context(), []string{action, "--confirm"}, strings.NewReader(""), &out)
		if !errors.Is(err, errReported) {
			t.Fatal("unexpected command", action, err)
		}
		var result response
		must(t, json.Unmarshal(out.Bytes(), &result))
		if result.OK || result.Code != "invalid" {
			t.Fatal(action, result.Code)
		}
	}
	var out bytes.Buffer
	must(t, run(t.Context(), []string{"rpc"}, strings.NewReader(
		"{\"action\":\"try\"}\n{\"action\":\"compose\",\"layers\":[]}\n{\"action\":\"demo\"}\n{\"action\":\"close\"}\n"), &out))
	decoder := json.NewDecoder(&out)
	for i := range 4 {
		var result response
		must(t, decoder.Decode(&result))
		if result.OK != (i == 3) || i < 3 && result.Code != "invalid" {
			t.Fatal("unexpected RPC response", i, result.Code)
		}
	}
	if _, err := parseOperation([]byte(`{"action":"status","layers":[]}`)); err == nil {
		t.Fatal("obsolete fields accepted")
	}
}
