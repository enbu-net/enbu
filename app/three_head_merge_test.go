package app

import (
	"reflect"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/opencontainers/go-digest"
)

// threeHeads publishes x on the current head, then left and middle on x and
// right on the current head, leaving three heads whose common base is the
// revision before x.
func threeHeads(t *testing.T, a *App, x, left, middle, right map[string]string) {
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
	root := read.parents()
	mid, err := s.writeState(bg, resource, x, root)
	if err != nil {
		t.Fatal(err)
	}
	for _, w := range []struct {
		secrets map[string]string
		parents []digest.Digest
	}{{left, []digest.Digest{mid.Digest}}, {middle, []digest.Digest{mid.Digest}}, {right, root}} {
		if _, err := s.writeState(bg, resource, w.secrets, w.parents); err != nil {
			t.Fatal(err)
		}
	}
}

// One head changed a key that another head only carried forward from their
// shared parent. Against the common base of all three heads both would look
// like changes; merged a head at a time, only the change counts.
func TestThreeHeadsTakeAChangeOverAValueCarriedForward(t *testing.T) {
	alice := newAlice(t)
	threeHeads(t, alice,
		map[string]string{"KEY": "a"},
		map[string]string{"KEY": "b"},
		map[string]string{"KEY": "a", "L": "1"},
		map[string]string{"KEY": "v1", "M": "1"},
	)
	want := map[string]string{"KEY": "b", "L": "1", "M": "1"}
	if got := listOK(t, alice); !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v want %v", got, want)
	}
}

// Two heads that changed a key differently still conflict, and the conflict
// lists every head's value.
func TestThreeHeadsKeepARealConflict(t *testing.T) {
	alice := newAlice(t)
	threeHeads(t, alice,
		map[string]string{"KEY": "a"},
		map[string]string{"KEY": "b"},
		map[string]string{"KEY": "a"},
		map[string]string{"KEY": "c"},
	)
	if _, err := alice.ListSecrets(bg, "default"); !apperr.Is(err, apperr.CodeSecretConflict) {
		t.Fatalf("conflicting heads merged silently: %v", err)
	}
	set, err := alice.ListConflicts(bg, "default")
	if err != nil || len(set.Conflicts) != 1 || set.Conflicts[0].Key != "KEY" || len(set.Conflicts[0].Candidates) != 3 {
		t.Fatalf("unexpected conflicts %+v %v", set, err)
	}
}
