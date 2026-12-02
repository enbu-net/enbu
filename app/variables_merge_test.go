package app

import (
	"encoding/base64"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/merge"
)

func kvFileAt(path, text string) map[string]string {
	return map[string]string{fileKey(path): base64.StdEncoding.EncodeToString([]byte(text))}
}

func mergeKV(t *testing.T, base map[string]string, heads ...map[string]string) (envContent, []merge.Conflict) {
	t.Helper()
	exploded := make([]map[string]string, len(heads))
	for i, h := range heads {
		exploded[i] = explode(h)
	}
	merged, conflicts := merge.MergeWith([]map[string]string{explode(base)}, exploded, nil, mergeFileContents)
	merged, conflicts = implode(merged, conflicts, exploded)
	return envContent(merged), conflicts
}

// Any key-value file merges by variable, whatever its name: neighboring
// variables changed by two people both survive, and the file keeps its
// comments.
func TestEveryKeyValueFileMergesByVariable(t *testing.T) {
	t.Parallel()
	const path = "config/app.env"
	base := kvFileAt(path, "# app\nHOST=a\nPORT=1\n")
	merged, conflicts := mergeKV(t, base, kvFileAt(path, "# app\nHOST=b\nPORT=1\n"), kvFileAt(path, "# app\nHOST=a\nPORT=2\n"))
	if len(conflicts) != 0 {
		t.Fatalf("conflicts: %+v", conflicts)
	}
	vars, err := merged.variables(path)
	if err != nil || vars["HOST"] != "b" || vars["PORT"] != "2" || len(merged) != 1 {
		t.Fatalf("merged %v: %v %v", merged, vars, err)
	}
	if doc, _ := merged.document(path); len(doc.Other()) == 0 {
		t.Fatal("the comment was lost")
	}
}

// One variable of another key-value file changed differently is the
// conflict, by its file and name; a file that is not key-value still merges
// as text.
func TestAVariableOfAnyKeyValueFileIsTheConflict(t *testing.T) {
	t.Parallel()
	const path = "config/app.env"
	base := kvFileAt(path, "PORT=1\n")
	base[fileKey("notes.txt")] = base64.StdEncoding.EncodeToString([]byte("a\nb\nc\n"))
	ours, theirs := kvFileAt(path, "PORT=2\n"), kvFileAt(path, "PORT=3\n")
	ours[fileKey("notes.txt")] = base64.StdEncoding.EncodeToString([]byte("A\nb\nc\n"))
	theirs[fileKey("notes.txt")] = base64.StdEncoding.EncodeToString([]byte("a\nb\nC\n"))
	merged, conflicts := mergeKV(t, base, ours, theirs)
	if len(conflicts) != 1 || conflicts[0].Key != otherFile(path).varKey("PORT") {
		t.Fatalf("conflicts: %+v", conflicts)
	}
	if got := toKeyConflicts(conflicts, ".env"); got[0].Path != path || got[0].Name != "PORT" {
		t.Fatalf("shown as %+v", got)
	}
	if displayKey(conflicts[0].Key) != path+":PORT" {
		t.Fatalf("display = %q", displayKey(conflicts[0].Key))
	}
	notes, _ := base64.StdEncoding.DecodeString(merged[fileKey("notes.txt")])
	if string(notes) != "A\nb\nC\n" {
		t.Fatalf("notes = %q", notes)
	}
}

// A file emptied on one side and changed on the other is not brought back
// by the variables the change kept.
func TestRemovingEveryVariableOfAKeyValueFileMerges(t *testing.T) {
	t.Parallel()
	const path = "app.env"
	base := kvFileAt(path, "A=1\nB=1\n")
	ours := kvFileAt(path, "# none left\n")
	merged, conflicts := mergeKV(t, base, ours, base)
	vars, err := merged.variables(path)
	if len(conflicts) != 0 || err != nil || len(vars) != 0 {
		t.Fatalf("merged %v %v: %v", vars, err, conflicts)
	}
}

// An empty file no head changed stays through a merge.
func TestAnEmptyFileSurvivesAMerge(t *testing.T) {
	t.Parallel()
	for _, path := range []string{"config/empty.env", ".env"} {
		base := kvFileAt(path, "")
		ours, theirs := kvFileAt(path, ""), kvFileAt(path, "")
		ours[fileKey("a.txt")] = base64.StdEncoding.EncodeToString([]byte("a\n"))
		theirs[fileKey("b.txt")] = base64.StdEncoding.EncodeToString([]byte("b\n"))
		merged, conflicts := mergeKV(t, base, ours, theirs)
		if v, ok := merged[fileKey(path)]; len(conflicts) != 0 || !ok || v != "" {
			t.Fatalf("%s: merged %v, conflicts %v", path, merged, conflicts)
		}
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
