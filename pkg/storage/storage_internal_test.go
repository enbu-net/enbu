package storage

import (
	"bytes"
	"testing"
)

func TestNameAndPrefix(t *testing.T) {
	t.Parallel()
	rev := SumString("frame")
	for _, kind := range []Kind{ArtifactControl, ArtifactCommit, ArtifactChanges, ArtifactChunk, ArtifactManifest, ArtifactCheckpoint, ArtifactBaseline, ArtifactGrant, ArtifactKeys, ArtifactRetirement, ArtifactPage, ArtifactInventory} {
		name, err := Name(kind, rev)
		if err != nil || len(name) > 128 || name != string(kind)+"-"+rev.Encoded() {
			t.Fatal(name, err)
		}
		prefix, err := NamePrefix(kind)
		if err != nil {
			t.Fatal(err)
		}
		if d, ok := RevFromName(prefix, name); !ok || d != rev {
			t.Fatal(name)
		}
		for _, bad := range []string{"s-" + rev.Encoded(), "c-" + rev.Encoded(), name + "x", prefix + "../"} {
			if _, ok := RevFromName(prefix, bad); ok {
				t.Fatal(bad)
			}
		}
	}
}

func TestValidateObject(t *testing.T) {
	t.Parallel()
	head := []byte("data")
	rev := Sum(head)
	for _, o := range []Object{
		{Kind: ArtifactCommit, Head: head, Rev: Sum(nil)},
		{Kind: ArtifactControl, Rev: rev},
		{Kind: "state", Head: head, Rev: rev},
		{Kind: ArtifactCommit, Head: bytes.Repeat(head, MaxHeadBytes), Rev: rev},
	} {
		if err := ValidateObject(o); err == nil {
			t.Fatal("invalid object")
		}
	}
}
