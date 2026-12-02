package app

import (
	"encoding/base64"
	"testing"

	"github.com/enbu-net/enbu/pkg/merge"
)

func envFile(text string) map[string]string {
	return map[string]string{fileKey(".env"): base64.StdEncoding.EncodeToString([]byte(text))}
}

// Two heads that add one variable in different places merge, line by line,
// into a file naming it twice. The merge still reads as a .env: the variable
// is the conflict, and the file is laid out as a head had it.
func TestHeadsAddingAVariableInDifferentPlacesStayADotenv(t *testing.T) {
	t.Parallel()
	base := explode(envFile("K1=x\n"))
	heads := []map[string]string{explode(envFile("K0=a\nK1=x\n")), explode(envFile("K1=x\nK0=b\n"))}
	merged, conflicts := merge.MergeWith([]map[string]string{base}, heads, nil, mergeFileContents)
	merged, conflicts = implode(merged, conflicts, heads)
	vars, err := envContent(merged).variables(".env")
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
