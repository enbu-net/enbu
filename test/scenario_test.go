//go:build scenario

package test

import (
	"bytes"
	"fmt"
	"os"
	"testing"

	"github.com/enbu-net/enbu/pkg/dotenv"
)

func TestScenarioAddPushPullAndRemove(t *testing.T) {
	t.Parallel()
	u := startWorkspace(t)
	if len(u.status().Artifacts) != 0 {
		t.Fatal("nonempty new workspace")
	}
	u.run("push")
	u.run("pull", "--yes")
	u.missing(".env")
	u.refuse("rm", "missing")
	values := map[string]string{"SPECIAL": "spaces 'quotes' # $ Á 日本語\nsecond line"}
	for i := range 200 {
		values[fmt.Sprintf("ITEM_%d", i)] = fmt.Sprintf("value-%d", i)
	}
	want, err := dotenv.Format(values)
	if err != nil {
		t.Fatal(err)
	}
	u.publish(".env", want)
	id, first := u.version()
	u.run("push")
	if _, commit := u.version(); commit != first {
		t.Fatal("unchanged push published a commit")
	}
	if err := os.Remove(u.file(".env")); err != nil {
		t.Fatal(err)
	}
	if result := u.run("pull"); bytes.Contains(result, []byte("value-199")) {
		t.Fatal("pull printed a secret")
	}
	u.check(".env", want)
	next := []byte("ITEM_1=changed\n")
	u.write(".env", next)
	u.run("push")
	if got := u.run("export", id); !bytes.Equal(got, next) {
		t.Fatal("edit was lost")
	}
	if got := u.run("export", id, first, "--history"); !bytes.Equal(got, want) {
		t.Fatal("historical export changed")
	}
	u.write(".env", want)
	u.run("push")
	if got := u.run("export", id); !bytes.Equal(got, want) {
		t.Fatal("restore did not preserve bytes")
	}
	u.run("rm", ".env")
	u.check(".env", want)
	u.refuse("export", id)
	if u.onlyArtifact().Candidates[0].Metadata != nil {
		t.Fatal("rm did not publish a tombstone")
	}
}

func TestScenarioApprovalRotationAndRemoval(t *testing.T) {
	t.Parallel()
	admin := startWorkspace(t)
	admin.publish(".env", []byte("KEY=first\n"))
	bob, carol := newActor(t), newActor(t)
	id := bob.request(admin)
	bob.run("pull")
	bob.missing(".env")
	bob.run("pull", "--yes")
	bob.check(".env", []byte("KEY=first\n"))
	bob.write(".env", []byte("KEY=second\n"))
	bob.run("push")
	carol.request(admin)
	carol.run("pull", ".env")
	carol.check(".env", []byte("KEY=second\n"))
	admin.run("pull")
	admin.check(".env", []byte("KEY=second\n"))
	admin.run("member", "remove", id)
	admin.write(".env", []byte("KEY=third\n"))
	admin.run("push")
	bob.refuse("pull", "--yes")
	bob.check(".env", []byte("KEY=second\n"))
	bob.write(".env", []byte("KEY=denied\n"))
	bob.refuse("push")
	carol.run("pull")
	carol.check(".env", []byte("KEY=third\n"))
}

func TestScenarioConcurrentEditsMergeOrNeedAChoice(t *testing.T) {
	t.Parallel()
	alice := startWorkspace(t)
	alice.publish(".env", []byte("A=1\nB=1\n"))
	bob := newActor(t)
	bob.request(alice)
	bob.run("pull", "--yes")
	alice.write(".env", []byte("A=2\nB=1\n"))
	bob.write(".env", []byte("A=1\nB=3\n"))
	alice.run("push")
	bob.run("push")
	alice.run("pull")
	bob.run("pull")
	want := []byte("A=2\nB=3\n")
	alice.check(".env", want)
	bob.check(".env", want)
	if len(alice.onlyArtifact().Candidates) != 2 {
		t.Fatal("reading a merge published it")
	}
	alice.write(".env", []byte("A=4\nB=3\n"))
	bob.write(".env", []byte("A=5\nB=3\n"))
	alice.run("push")
	bob.run("push")
	conflict := alice.onlyArtifact()
	if len(conflict.Candidates) != 2 {
		t.Fatal("lost a concurrent edit")
	}
	alice.refuse("export", conflict.ID)
	alice.refuse("pull", ".env")
	alice.check(".env", []byte("A=4\nB=3\n"))
	left, right := conflict.Candidates[0].Commit, conflict.Candidates[1].Commit
	chosen := alice.run("export", conflict.ID, left)
	alice.run("resolve", conflict.ID, "--take", left, "--base", left, "--base", right)
	bob.refuse("resolve", conflict.ID, "--take", right, "--base", left, "--base", right)
	bob.run("pull")
	bob.check(".env", chosen)
}
