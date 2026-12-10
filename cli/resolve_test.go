package cli

import (
	"bytes"
	"encoding/base64"
	"slices"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/spf13/cobra"
)

func conflictsFixture() []app.KeyConflict {
	return []app.KeyConflict{
		{Key: "A", Candidates: []app.ConflictCandidate{{Value: "one"}, {Value: "two"}}},
		{Key: "B", Candidates: []app.ConflictCandidate{{Deleted: true}, {Value: "kept"}}},
	}
}

func TestParseChoices(t *testing.T) {
	t.Parallel()
	got, err := parseChoices(conflictsFixture(), []string{"A=typed=value"}, []string{"B=1"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got, []app.ConflictChoice{{Key: "A", Value: "typed=value"}, {Key: "B", Delete: true}}) {
		t.Fatalf("choices = %+v", got)
	}
	got, err = parseChoices(conflictsFixture(), nil, []string{"A=2"}, []string{"B"})
	if err != nil || !slices.Equal(got, []app.ConflictChoice{{Key: "A", Value: "two"}, {Key: "B", Delete: true}}) {
		t.Fatalf("choices = %+v %v", got, err)
	}
}

func TestParseChoicesRejectsWhatItCannotMean(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ values, picks, deletes []string }{
		"not a conflict":     {values: []string{"C=x"}},
		"missing equals":     {values: []string{"A"}},
		"pick out of range":  {picks: []string{"A=3"}},
		"pick zero":          {picks: []string{"A=0"}},
		"pick not a number":  {picks: []string{"A=x"}},
		"delete not on list": {deletes: []string{"C"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			_, err := parseChoices(conflictsFixture(), tc.values, tc.picks, tc.deletes)
			if !apperr.Is(err, apperr.CodeInvalidArgument) {
				t.Fatalf("error = %v", err)
			}
		})
	}
}

func TestResolveListsNothingWhenThereAreNoConflicts(t *testing.T) {
	t.Parallel()
	a, _ := newSeededApp(t, map[string]string{"KEY": "value"})
	cmd := NewWithApp("test", a)
	var out strings.Builder
	cmd.SetOut(&out)
	cmd.SetArgs([]string{"resolve"})
	if err := cmd.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "No conflicts") {
		t.Fatalf("output = %q", out.String())
	}
}

func TestResolveNeedsTheIDOfTheListing(t *testing.T) {
	t.Parallel()
	a, _ := newSeededApp(t, map[string]string{"KEY": "value"})
	cmd := NewWithApp("test", a)
	cmd.SetArgs([]string{"resolve", "KEY=other"})
	// No conflict and no matching id: nothing may be decided blind.
	if err := cmd.Execute(); !apperr.Is(err, apperr.CodeConflict) {
		t.Fatalf("error = %v", err)
	}
}

func TestResolveShowsAndPicksFileVersions(t *testing.T) {
	t.Parallel()
	conflicts := []app.KeyConflict{{Key: environment.FilePrefix + "a.txt", Path: "a.txt", Candidates: []app.ConflictCandidate{
		{Value: base64.StdEncoding.EncodeToString([]byte("one\ntwo\n"))},
		{Value: base64.StdEncoding.EncodeToString([]byte{0, 1, 2})},
	}}}
	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)
	if err := printConflicts(cmd, &app.ConflictSet{ID: "id", Conflicts: conflicts}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "file:a.txt was changed") || !strings.Contains(out.String(), "      one\n      two") || !strings.Contains(out.String(), "(3 bytes)") {
		t.Fatalf("listing:\n%s", out.String())
	}
	choices, err := parseChoices(conflicts, nil, []string{"file:a.txt=1"}, nil)
	if err != nil || len(choices) != 1 || choices[0].Key != environment.FilePrefix+"a.txt" || choices[0].Value != conflicts[0].Candidates[0].Value {
		t.Fatalf("pick = %+v, %v", choices, err)
	}
	if _, err := parseChoices(conflicts, []string{"file:a.txt=raw"}, nil, nil); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("a raw value for a file = %v", err)
	}
}

func TestResolveNamesVariablesOfAnyKeyValueFile(t *testing.T) {
	t.Parallel()
	conflicts := []app.KeyConflict{
		{Key: "API", Path: ".env", Name: "API", Candidates: []app.ConflictCandidate{{Value: "a"}, {Value: "b"}}},
		{Key: "enbu:var:config/app.env:PORT", Path: "config/app.env", Name: "PORT", Candidates: []app.ConflictCandidate{{Value: "1"}, {Deleted: true}}},
	}
	var out bytes.Buffer
	cmd := &cobra.Command{}
	cmd.SetOut(&out)
	if err := printConflicts(cmd, &app.ConflictSet{ID: "id", Conflicts: conflicts}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), "API was changed") || !strings.Contains(out.String(), "config/app.env:PORT was changed") || !strings.Contains(out.String(), "  1) 1\n") {
		t.Fatalf("listing:\n%s", out.String())
	}
	choices, err := parseChoices(conflicts, []string{"API=c", "config/app.env:PORT=8080"}, nil, nil)
	if err != nil || len(choices) != 2 || choices[1].Key != conflicts[1].Key || choices[1].Value != "8080" {
		t.Fatalf("choices = %+v, %v", choices, err)
	}
}
