package protocol

import (
	"testing"

	"pgregory.net/rapid"
)

func fileFacts(t *rapid.T) FileFacts {
	digest := rapid.SampledFrom([]string{"", "a", "b", "c"})
	f := FileFacts{There: digest.Draw(t, "there"), Recorded: digest.Draw(t, "recorded"),
		Local: rapid.SampledFrom([]Local{LocalAbsent, LocalBlocked, LocalFile}).Draw(t, "local")}
	if f.Local == LocalFile {
		f.Here = rapid.SampledFrom([]string{"a", "b", "c"}).Draw(t, "here")
	}
	return f
}

func TestClassifyFileProperties(t *testing.T) {
	t.Parallel()
	rapid.Check(t, func(t *rapid.T) {
		f := fileFacts(t)
		got := ClassifyFile(f)
		if (got == FileRemoved) != (f.There == "") {
			t.Fatalf("%+v: %v", f, got)
		}
		if f.There != "" && f.Local == LocalFile && f.Here == f.There && got != FileSynced {
			t.Fatalf("the same content is %v", got)
		}
		switch got {
		case FileSynced, FileRemoved:
			// Checked above.
		case FileOutdated:
			// A pull replaces the copy here only while it holds what enbu
			// wrote: nobody's change here is lost.
			if f.Local != LocalFile || f.Here != f.Recorded {
				t.Fatalf("%+v is outdated, but the copy here changed", f)
			}
		case FileChanged:
			// A push sends it as it is only while the environment still
			// holds what this device took.
			if f.Local != LocalFile || f.There != f.Recorded {
				t.Fatalf("%+v is changed, but the environment changed too", f)
			}
		case FileDiverged:
			if f.Recorded == "" || f.Here == f.Recorded || f.There == f.Recorded {
				t.Fatalf("%+v is not diverged", f)
			}
		case FileNew, FileMissing:
			if f.Local != LocalAbsent || (got == FileMissing) != (f.Recorded != "") {
				t.Fatalf("%+v is %v", f, got)
			}
		case FileUntracked:
			// Something enbu did not write, or cannot read, is never
			// replaced or merged as if enbu knew it.
			if f.Local == LocalAbsent || f.Local == LocalFile && f.Recorded != "" {
				t.Fatalf("%+v is blocked", f)
			}
		}
	})
}

func TestPushableIsAChangeHere(t *testing.T) {
	t.Parallel()
	for _, s := range []FileState{FileSynced, FileChanged, FileOutdated, FileDiverged, FileNew, FileMissing, FileUntracked, FileRemoved} {
		if want := s == FileChanged || s == FileDiverged; s.Pushable() != want {
			t.Errorf("%s: Pushable() = %v", s, !want)
		}
	}
}
