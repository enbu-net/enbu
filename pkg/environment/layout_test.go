package environment

import (
	"encoding/base64"
	"testing"

	"github.com/enbu-net/enbu/pkg/merge"
)

func kvFileAt(path, text string) map[string]string {
	return map[string]string{FileKey(path): base64.StdEncoding.EncodeToString([]byte(text))}
}

func mergeKV(t *testing.T, base map[string]string, heads ...map[string]string) (Content, []merge.Conflict) {
	t.Helper()
	exploded := make([]map[string]string, len(heads))
	for i, h := range heads {
		exploded[i] = Explode(h)
	}
	merged, conflicts := merge.MergeWith([]map[string]string{Explode(base)}, exploded, nil, MergeFile)
	merged, conflicts = Implode(merged, conflicts, exploded)
	return Content(merged), conflicts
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
	vars, err := merged.Variables(path)
	if err != nil || vars["HOST"] != "b" || vars["PORT"] != "2" || len(merged) != 1 {
		t.Fatalf("merged %v: %v %v", merged, vars, err)
	}
	if doc, _ := merged.Document(path); len(doc.Other()) == 0 {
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
	base[FileKey("notes.txt")] = base64.StdEncoding.EncodeToString([]byte("a\nb\nc\n"))
	ours, theirs := kvFileAt(path, "PORT=2\n"), kvFileAt(path, "PORT=3\n")
	ours[FileKey("notes.txt")] = base64.StdEncoding.EncodeToString([]byte("A\nb\nc\n"))
	theirs[FileKey("notes.txt")] = base64.StdEncoding.EncodeToString([]byte("a\nb\nC\n"))
	merged, conflicts := mergeKV(t, base, ours, theirs)
	if len(conflicts) != 1 || conflicts[0].Key != otherFile(path).varKey("PORT") {
		t.Fatalf("conflicts: %+v", conflicts)
	}
	if p, n := Place(conflicts[0].Key, ".env"); p != path || n != "PORT" {
		t.Fatalf("placed at %s:%s", p, n)
	}
	if DisplayKey(conflicts[0].Key) != path+":PORT" {
		t.Fatalf("display = %q", DisplayKey(conflicts[0].Key))
	}
	notes, _ := base64.StdEncoding.DecodeString(merged[FileKey("notes.txt")])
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
	vars, err := merged.Variables(path)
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
		ours[FileKey("a.txt")] = base64.StdEncoding.EncodeToString([]byte("a\n"))
		theirs[FileKey("b.txt")] = base64.StdEncoding.EncodeToString([]byte("b\n"))
		merged, conflicts := mergeKV(t, base, ours, theirs)
		if v, ok := merged[FileKey(path)]; len(conflicts) != 0 || !ok || v != "" {
			t.Fatalf("%s: merged %v, conflicts %v", path, merged, conflicts)
		}
	}
}
