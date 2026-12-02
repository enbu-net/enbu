package app

import (
	"reflect"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/opencontainers/go-digest"
)

// crissCross publishes two revisions x and y on the current head, then two
// heads that each name both as parents, so the heads have two merge bases.
func crissCross(t *testing.T, a *App, x, y, left, right map[string]string) {
	t.Helper()
	s, err := a.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	resource := s.resource("default")
	read, err := s.readResource(bg, resource, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	var bases []digest.Digest
	for _, secrets := range []map[string]string{x, y} {
		st, err := s.writeState(bg, resource, asEnvContent(secrets), read.parents())
		if err != nil {
			t.Fatal(err)
		}
		bases = append(bases, st.Digest)
	}
	for _, secrets := range []map[string]string{left, right} {
		if _, err := s.writeState(bg, resource, asEnvContent(secrets), bases); err != nil {
			t.Fatal(err)
		}
	}
}

// Each head merged the same two earlier heads and then changed one key. Only
// one head changed each key, so the merge is clean.
func TestCrissCrossMergesChangesOfOneHeadCleanly(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	crissCross(t, alice,
		map[string]string{"KEY": "v1", "A": "x"},
		map[string]string{"KEY": "v1", "B": "y"},
		map[string]string{"KEY": "v1", "A": "left", "B": "y"},
		map[string]string{"KEY": "v1", "A": "x", "B": "right"},
	)
	want := map[string]string{"KEY": "v1", "A": "left", "B": "right"}
	if got := listOK(t, alice); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

// The bases are merged by variable too. One base removed the only variable,
// which leaves no .env, while the other added one: as files that is a removal
// against a change, a conflict, but variable by variable it merges. One head
// then set K0 again while the other kept the merge, so K0 is set.
// Found by TestLinearizableSessions/devices-2/seed-1000.
func TestCrissCrossMergesBasesByVariable(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	if err := alice.AddSecret(bg, Env("default"), "K0", "a"); err != nil {
		t.Fatal(err)
	}
	crissCross(t, alice,
		map[string]string{},
		map[string]string{"K0": "a", "K1": "b"},
		map[string]string{"K0": "new", "K1": "b"},
		map[string]string{"K1": "b"},
	)
	want := map[string]string{"K0": "new", "K1": "b"}
	if got := listOK(t, alice); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

// Bases that conflict among themselves cannot be merged into one. Each key then
// has to agree against every base, which keeps both values of a key the heads
// left different.
func TestCrissCrossWithConflictingBasesKeepsBothValues(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	crissCross(t, alice,
		map[string]string{"KEY": "x"},
		map[string]string{"KEY": "y"},
		map[string]string{"KEY": "x"},
		map[string]string{"KEY": "y"},
	)
	if _, err := alice.ListSecrets(bg, "default"); !apperr.Is(err, apperr.CodeSecretConflict) {
		t.Fatalf("conflicting bases merged silently: %v", err)
	}
	set, err := alice.ListConflicts(bg, "default")
	if err != nil || len(set.Conflicts) != 1 || set.Conflicts[0].Key != "KEY" || len(set.Conflicts[0].Candidates) != 2 {
		t.Fatalf("unexpected conflicts %+v %v", set, err)
	}
}

// A base sealed with a key this device does not hold makes no virtual base,
// and the caller falls back to agreement against every head.
func TestVirtualBaseNeedsEveryBaseReadable(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	s, err := alice.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	resource := s.resource("default")
	read, err := s.readResource(bg, resource, nil, false)
	if err != nil {
		t.Fatal(err)
	}
	payload := sealFor(t, alice.Storage, alice, s.workspace, resource, s.head.Digest, encodeSecrets(asEnvContent(map[string]string{"KEY": "old"})), mustKeyPair(t).PublicKey)
	old := publishRevision(t, alice.Storage, alice, s.workspace, resource, s.head.Digest, payload, read.parents()...)
	refs := append(read.parents(), old)
	sv, err := s.loadResource(bg, resource)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok, err := s.virtualBase(bg, sv, refs); ok || err != nil {
		t.Fatalf("virtual base from undecryptable revisions: ok=%v err=%v", ok, err)
	}
}
