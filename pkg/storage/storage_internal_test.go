package storage

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/opencontainers/go-digest"
)

func testObject(kind Kind, scope, head, payload string) Object {
	return Object{Kind: kind, Scope: scope, Rev: digest.SHA384.FromString(head), Head: []byte(head), Payload: []byte(payload)}
}

func TestNameAndPrefix(t *testing.T) {
	t.Parallel()
	scope := StateScope("ws", "secrets/dev")
	rev := digest.SHA384.FromString("x")
	name, err := Name(KindState, scope, rev)
	if err != nil || name != "s-"+scope+"-"+rev.Encoded() {
		t.Fatalf("state name = %q %v", name, err)
	}
	if !regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}$`).MatchString(name) {
		t.Fatalf("state name is not a legal OCI tag: %q", name)
	}
	if name, _ := Name(KindControl, "", rev); name != "c-"+rev.Encoded() {
		t.Fatalf("control name = %q", name)
	}
	if name, _ := Name(KindRequest, RequestScope(0), rev); name != "r-ffffffffffff-"+rev.Encoded() {
		t.Fatalf("request name = %q", name)
	}
	for _, bad := range []struct {
		kind  Kind
		scope string
	}{{KindState, ""}, {KindState, "UPPERCASE00000000000000000000000"}, {KindControl, scope}, {KindRequest, ""}, {KindRequest, scope}, {"other", ""}} {
		if _, err := Name(bad.kind, bad.scope, rev); err == nil {
			t.Fatalf("accepted %v", bad)
		}
	}
	prefix, _ := namePrefix(KindState, scope)
	if got, ok := revFromName(prefix, name2(t, KindState, scope, rev)); !ok || got != rev {
		t.Fatalf("revFromName = %s %v", got, ok)
	}
	for _, tag := range []string{"", prefix, prefix + "short", "s-other-" + rev.Encoded(), prefix + strings.Repeat("g", 64)} {
		if _, ok := revFromName(prefix, tag); ok {
			t.Fatalf("accepted tag %q", tag)
		}
	}
}

func name2(t *testing.T, kind Kind, scope string, rev digest.Digest) string {
	t.Helper()
	n, err := Name(kind, scope, rev)
	if err != nil {
		t.Fatal(err)
	}
	return n
}

func TestStateScopeDependsOnWorkspaceAndResource(t *testing.T) {
	t.Parallel()
	a := StateScope("ws", "secrets/dev")
	if a != StateScope("ws", "secrets/dev") || a == StateScope("ws", "secrets/prod") || a == StateScope("other", "secrets/dev") {
		t.Fatal("scope must be stable and depend on both inputs")
	}
	if StateScope("a", "b\x00c") == StateScope("a\x00b", "c") {
		t.Fatal("scope inputs are ambiguous")
	}
}

func TestValidateObject(t *testing.T) {
	t.Parallel()
	scope := StateScope("ws", "r")
	good := testObject(KindState, scope, "head", "blob")
	if err := ValidateObject(good); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(*Object){
		"wrong digest":      func(o *Object) { o.Rev = digest.SHA384.FromString("other") },
		"empty head":        func(o *Object) { o.Head = nil },
		"oversized head":    func(o *Object) { o.Head = bytes.Repeat([]byte("x"), MaxHeadBytes+1) },
		"oversized payload": func(o *Object) { o.Payload = bytes.Repeat([]byte("x"), MaxPayloadBytes+1) },
		"bad scope":         func(o *Object) { o.Scope = "bad" },
		"unknown kind":      func(o *Object) { o.Kind = "other" },
		"scope on a head":   func(o *Object) { o.Kind = KindControl },
	}
	for name, mutate := range cases {
		o := good
		mutate(&o)
		if err := ValidateObject(o); err == nil {
			t.Fatalf("%s accepted", name)
		}
	}
	// What a state or a control may attach is the protocol's business, not storage's.
	for _, o := range []Object{testObject(KindControl, "", "head", ""), testObject(KindControl, "", "head", "x"), testObject(KindState, scope, "head", "")} {
		if err := ValidateObject(o); err != nil {
			t.Fatalf("%s with a %d-byte payload: %v", o.Kind, len(o.Payload), err)
		}
	}
}

func TestFrameReachesTheHeadAndThePayloadSeparately(t *testing.T) {
	t.Parallel()
	scope := StateScope("ws", "r")
	o := testObject(KindState, scope, "the head", "the payload")
	data := frame(o)
	r := bytes.NewReader(data)
	head, offset, err := readHead(r, int64(len(data)), o.Rev)
	if err != nil || string(head) != "the head" {
		t.Fatalf("head = %q %v", head, err)
	}
	section, err := payloadSection(r, int64(len(data)), offset)
	if err != nil {
		t.Fatal(err)
	}
	got := make([]byte, section.Size())
	if _, err := section.ReadAt(got, 0); err != nil || string(got) != "the payload" {
		t.Fatalf("payload = %q %v", got, err)
	}

	bare := frame(testObject(KindControl, "", "the head", ""))
	_, offset, err = readHead(bytes.NewReader(bare), int64(len(bare)), o.Rev)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := payloadSection(bytes.NewReader(bare), int64(len(bare)), offset); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an object without a payload: %v", err)
	}
}

func TestFrameRejectsMalformedAndTampered(t *testing.T) {
	t.Parallel()
	scope := StateScope("ws", "r")
	o := testObject(KindState, scope, "the head", "payload")
	good := frame(o)
	tampered := append([]byte(nil), good...)
	tampered[2] ^= 1 // inside the head
	for name, data := range map[string][]byte{
		"empty":           nil,
		"length past end": append([]byte{100}, 'x'),
		"short head":      good[:5],
		"tampered head":   tampered,
		// 2^64-1 as a length: it must be refused before it is added to anything.
		"length of 2^64-1":  {0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0x01, 'x'},
		"head over the cap": append(binary.AppendUvarint(nil, MaxHeadBytes+1), 'x'),
		"zero-length head":  {0, 'x'},
	} {
		if _, _, err := readHead(bytes.NewReader(data), int64(len(data)), o.Rev); !errors.Is(err, ErrCorrupt) {
			t.Fatalf("%s: %v", name, err)
		}
	}
	// A payload over the cap is refused from the size alone, without reading it.
	if _, _, err := readHead(bytes.NewReader(good), int64(len(good))+MaxPayloadBytes, o.Rev); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("payload over the cap: %v", err)
	}
}

func TestLocalRejectsCorruptionAndSymlinks(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	st := NewLocal(dir)
	ctx := context.Background()
	o := testObject(KindControl, "", "head-control", "")
	if err := st.Publish(ctx, o); err != nil {
		t.Fatal(err)
	}
	name := name2(t, KindControl, "", o.Rev)
	path := filepath.Join(dir, revisionDir, name)

	if err := os.WriteFile(path, []byte("garbage"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := st.FetchHead(ctx, o.Kind, o.Scope, o.Rev); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("garbage file: %v", err)
	}
	if err := st.Publish(ctx, o); !errors.Is(err, ErrCorrupt) {
		t.Fatalf("publish over a damaged name: %v", err)
	}

	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(dir, "elsewhere")
	if err := os.WriteFile(target, frame(o), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Skip("symlinks are not available:", err)
	}
	if _, err := st.FetchHead(ctx, o.Kind, o.Scope, o.Rev); err == nil || errors.Is(err, ErrNotFound) {
		t.Fatalf("symlink followed: %v", err)
	}
}

func TestLocalDiscoverIgnoresForeignFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	st := NewLocal(dir)
	ctx := context.Background()
	o := testObject(KindRequest, RequestScope(1), "head-request", "")
	if err := st.Publish(ctx, o); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"README", "r-short", "r-" + o.Rev.Encoded(), ".pending-x"} {
		if err := os.WriteFile(filepath.Join(dir, revisionDir, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	refs, err := st.DiscoverRequests(ctx)
	if err != nil || len(refs) != 1 || refs[0] != (RequestRef{Scope: o.Scope, Rev: o.Rev}) {
		t.Fatalf("discover = %v %v", refs, err)
	}
}

func TestScopeFromName(t *testing.T) {
	t.Parallel()
	scope := StateScope("ws", "secrets/dev")
	rev := digest.SHA384.FromString("head")
	name, err := Name(KindState, scope, rev)
	if err != nil {
		t.Fatal(err)
	}
	if got, ok := scopeFromName(name); !ok || got != scope {
		t.Fatalf("scopeFromName(%q) = %q %v", name, got, ok)
	}
	control, _ := Name(KindControl, "", rev)
	for _, bad := range []string{control, "s-" + scope, "s-" + scope + "-abc", "s-" + strings.ToUpper(scope) + "-" + rev.Encoded(), "secrets-dev", ""} {
		if got, ok := scopeFromName(bad); ok {
			t.Fatalf("scopeFromName(%q) = %q, want no scope", bad, got)
		}
	}
	if got := sortedScopes([]string{name, name, control}); len(got) != 1 || got[0] != scope {
		t.Fatalf("sortedScopes = %v", got)
	}
}
