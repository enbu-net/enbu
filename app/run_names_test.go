package app

import (
	"maps"
	"slices"
	"testing"
)

// Names a person lets run pass stay let per environment, whatever their case.
func TestRunNamesAccumulate(t *testing.T) {
	t.Parallel()
	alice := filesApp(t)
	if err := alice.AddFile(bg, Env(""), ".env", []byte("API_KEY=a\n")); err != nil {
		t.Fatal(err)
	}
	pulled, err := alice.PullEnvironment(bg, "")
	if err != nil {
		t.Fatal(err)
	}
	names, err := alice.RunNames(bg, pulled, nil)
	if err != nil || len(names) != 0 {
		t.Fatalf("names = %v, %v", names, err)
	}
	if _, err := alice.RunNames(bg, pulled, []string{"api_key", "DB_URL"}); err != nil {
		t.Fatal(err)
	}
	names, err = alice.RunNames(bg, pulled, []string{"API_KEY"})
	if err != nil {
		t.Fatal(err)
	}
	if got := slices.Sorted(maps.Keys(names)); !slices.Equal(got, []string{"API_KEY", "DB_URL"}) {
		t.Fatalf("names = %v", got)
	}
	// A workspace founded again under the same ID lets nothing yet.
	refounded := *pulled
	refounded.genesis = "sha256:another"
	if names, err := alice.RunNames(bg, &refounded, nil); err != nil || len(names) != 0 {
		t.Fatalf("after a new trust root: names = %v, %v", names, err)
	}
}
