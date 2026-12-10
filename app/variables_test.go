package app

import (
	"encoding/base64"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/enbu-net/enbu/pkg/merge"
)

func envFile(text string) map[string]string {
	return map[string]string{environment.FileKey(".env"): base64.StdEncoding.EncodeToString([]byte(text))}
}

// Two heads that add one variable in different places merge, line by line,
// into a file naming it twice. The merge still reads as a .env: the variable
// is the conflict, and the file is laid out as a head had it.
func TestHeadsAddingAVariableInDifferentPlacesStayADotenv(t *testing.T) {
	t.Parallel()
	base := environment.Explode(envFile("K1=x\n"))
	heads := []map[string]string{environment.Explode(envFile("K0=a\nK1=x\n")), environment.Explode(envFile("K1=x\nK0=b\n"))}
	merged, conflicts := merge.MergeWith([]map[string]string{base}, heads, nil, environment.MergeFile)
	merged, conflicts = environment.Implode(merged, conflicts, heads)
	vars, err := environment.Content(merged).Variables(".env")
	if err != nil {
		t.Fatalf("the merge is no .env: %v", err)
	}
	if vars["K1"] != "x" {
		t.Fatalf("variables: %v", vars)
	}
	if len(conflicts) != 1 || conflicts[0].Key != "K0" {
		t.Fatalf("conflicts: %+v", conflicts)
	}
}

// Two people writing one variable of another key-value file at once see it
// as the conflict and settle it by its key; different variables both
// survive.
func TestConcurrentVariablesOfAnyKeyValueFile(t *testing.T) {
	t.Parallel()
	const path = "config/app.env"
	alice, bob := sharedWorkspace(t)
	if _, err := alice.SetVariables(bg, Env("default"), path, map[string]string{"HOST": "h", "PORT": "1"}, nil); err != nil {
		t.Fatal(err)
	}
	raceOnPublish(alice, func() {
		if _, err := bob.SetVariables(bg, Env("default"), path, map[string]string{"PORT": "bob"}, nil); err != nil {
			t.Error(err)
		}
	})
	if _, err := alice.SetVariables(bg, Env("default"), path, map[string]string{"HOST": "alice"}, nil); err != nil {
		t.Fatal(err)
	}
	if got, err := bob.ListVariables(bg, "default", path); err != nil || got["HOST"] != "alice" || got["PORT"] != "bob" {
		t.Fatalf("different variables: %v %v", got, err)
	}
	raceOnPublish(bob, func() {
		if _, err := alice.SetVariables(bg, Env("default"), path, map[string]string{"PORT": "alice"}, nil); err != nil {
			t.Error(err)
		}
	})
	if _, err := bob.SetVariables(bg, Env("default"), path, map[string]string{"PORT": "bob2"}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := bob.ListVariables(bg, "default", path); !apperr.Is(err, apperr.CodeEditConflict) {
		t.Fatalf("one variable: %v", err)
	}
	set, err := bob.ListConflicts(bg, "default")
	if err != nil || len(set.Conflicts) != 1 || set.Conflicts[0].Path != path || set.Conflicts[0].Name != "PORT" {
		t.Fatalf("conflicts = %+v %v", set, err)
	}
	if err := bob.ResolveConflicts(bg, "default", set.Heads, []ConflictChoice{{Key: set.Conflicts[0].Key, Value: "settled"}}); err != nil {
		t.Fatal(err)
	}
	if got, err := alice.ListVariables(bg, "default", path); err != nil || got["PORT"] != "settled" || got["HOST"] != "alice" {
		t.Fatalf("after resolving: %v %v", got, err)
	}
}
