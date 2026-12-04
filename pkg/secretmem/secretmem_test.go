package secretmem

import "testing"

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
