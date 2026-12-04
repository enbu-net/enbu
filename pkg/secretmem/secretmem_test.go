package secretmem

import (
	"errors"
	"testing"
)

// Do calls f, inside secret mode where the build has it, and only there.
func TestDoRunsInSecretMode(t *testing.T) {
	t.Parallel()
	called := false
	Do(func() {
		called = true
		if inDo() != erasing {
			t.Errorf("inside Do: secret mode = %v, want %v", inDo(), erasing)
		}
	})
	if !called || inDo() {
		t.Fatalf("called = %v, secret mode after Do = %v", called, inDo())
	}
}

// Run passes back what f returned, the value and the error alike.
func TestRunReturnsWhatFReturned(t *testing.T) {
	t.Parallel()
	failure := errors.New("failure")
	got, err := Run(func() ([]byte, error) { return []byte("kept"), failure })
	if string(got) != "kept" || !errors.Is(err, failure) {
		t.Fatalf("Run = %q, %v", got, err)
	}
}

// A panic in f reaches Do's caller, with or without runtime/secret.
func TestDoPassesOnAPanic(t *testing.T) {
	t.Parallel()
	defer func() {
		if r := recover(); r != "boom" {
			t.Fatalf("recovered %v, want boom", r)
		}
		if inDo() {
			t.Fatal("still in secret mode after the panic")
		}
	}()
	Do(func() { panic("boom") })
}
