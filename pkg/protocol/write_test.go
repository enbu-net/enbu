package protocol

import (
	"testing"

	"pgregory.net/rapid"
)

func readInput(t *rapid.T) ReadInput {
	return ReadInput{
		OnMissing:  rapid.SampledFrom([]OnMissing{MissingCreate, MissingSkip, MissingFail}).Draw(t, "on missing"),
		Found:      rapid.Bool().Draw(t, "found"),
		Stale:      rapid.Bool().Draw(t, "stale"),
		Conflicted: rapid.Bool().Draw(t, "conflicted"),
		Committed:  rapid.Bool().Draw(t, "committed"),
		Overwrites: rapid.Bool().Draw(t, "overwrites"),
	}
}

func changeInput(t *rapid.T) ChangeInput {
	in := ChangeInput{
		Found:       rapid.Bool().Draw(t, "found"),
		Committed:   rapid.Bool().Draw(t, "committed"),
		Changed:     rapid.Bool().Draw(t, "changed"),
		HeadCurrent: rapid.Bool().Draw(t, "head current"),
		Sync:        rapid.Bool().Draw(t, "sync"),
		MayWrite:    rapid.Bool().Draw(t, "may write"),
	}
	if in.Found {
		in.Heads = rapid.IntRange(1, 5).Draw(t, "heads")
	}
	if !in.Sync {
		in.MayWrite = true // a write that is not a sync needs env.write first
	}
	return in
}

func TestDecideReadProperties(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(t *rapid.T) {
		in := readInput(t)
		got := DecideRead(in)
		switch {
		case !in.Found:
			want := map[OnMissing]ReadStep{MissingCreate: ReadChange, MissingSkip: ReadSkip, MissingFail: ReadMissing}[in.OnMissing]
			if got != want {
				t.Fatalf("missing resource: %v, want %v", got, want)
			}
		case got == ReadChange && (in.Stale || in.Conflicted && !in.Overwrites):
			// Never write over conflicts, unless the change replaces
			// everything, or heads the person did not see.
			t.Fatalf("changed a stale or conflicted read")
		case got == ReadCommitted && !in.Committed:
			t.Fatalf("reported a write nobody published as done")
		case got == ReadConflict && (!in.Conflicted || in.Committed || in.Overwrites):
			t.Fatalf("reported a conflict for %+v", in)
		}
	})
}

func TestDecideChangeProperties(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(t *rapid.T) {
		in := changeInput(t)
		got := DecideChange(in)
		if (in.Changed || in.Committed) && got != ChangePublish {
			t.Fatalf("a change was not published: %v", got)
		}
		// A device that may read but not write never publishes data: readers
		// would set its revision aside.
		if in.Sync && in.Found && !in.MayWrite && !in.Committed && !in.Changed && got == ChangePublish {
			t.Fatal("a reader published a revision")
		}
		// A writer merges several heads, and takes over a head whose author
		// may no longer write it, even with nothing to change.
		if in.Found && in.MayWrite && (in.Heads > 1 || !in.HeadCurrent) && got != ChangePublish {
			t.Fatalf("left heads %d (current %v) as they are: %v", in.Heads, in.HeadCurrent, got)
		}
		if got == ChangeKeysOnly && !in.Found {
			t.Fatal("replaced the key of a resource with no revision")
		}
		if !in.Found && !in.Changed && !in.Committed && got != ChangeNothing {
			t.Fatalf("stored nothing new as %v", got)
		}
	})
}

func TestDecideChange(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		in   ChangeInput
		want ChangeStep
	}{
		{"edit", ChangeInput{Found: true, Changed: true, Heads: 1, HeadCurrent: true, MayWrite: true}, ChangePublish},
		{"nothing changed", ChangeInput{Found: true, Heads: 1, HeadCurrent: true, MayWrite: true}, ChangeKeysOnly},
		{"nothing changed, two heads", ChangeInput{Found: true, Heads: 2, HeadCurrent: true, MayWrite: true}, ChangePublish},
		{"nothing changed, head of a removed writer", ChangeInput{Found: true, Heads: 1, MayWrite: true}, ChangePublish},
		{"reader syncs two heads", ChangeInput{Found: true, Heads: 2, Sync: true}, ChangeKeysOnly},
		{"sync of nothing", ChangeInput{Sync: true, MayWrite: true}, ChangeNothing},
		{"retry after a published attempt", ChangeInput{Found: true, Committed: true, Heads: 2, MayWrite: true}, ChangePublish},
	} {
		if got := DecideChange(tc.in); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}
