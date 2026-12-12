//go:build scenario

package test

import (
	"bytes"
	"os"
	"testing"
)

// Each path has its own history. Editing the same variable in a different
// file does not merge it across development and production.
func TestScenarioIndependentFiles(t *testing.T) {
	t.Parallel()
	alice := startWorkspace(t)
	bob := newActor(t)
	bob.request(alice)
	alice.publish(".env", []byte("API=dev\n"))
	production := "config/.env.production"
	bob.publish(production, []byte("API=prod\n"))
	alice.run("pull", "--yes")
	bob.run("pull", "--yes")
	alice.write(".env", []byte("API=dev2\n"))
	bob.write(production, []byte("API=prod2\n"))
	alice.run("push")
	bob.run("push")
	late := newActor(t)
	late.request(alice)
	for _, actor := range []*actor{alice, bob, late} {
		actor.run("pull", "--yes")
		actor.check(".env", []byte("API=dev2\n"))
		actor.check(production, []byte("API=prod2\n"))
	}
	bob.run("rm", production)
	bob.check(production, []byte("API=prod2\n"))
	alice.run("pull", ".env")
	alice.check(".env", []byte("API=dev2\n"))
	if len(alice.status().Artifacts) != 2 {
		t.Fatal("lost an independent history")
	}
}

func TestScenarioBinaryAndLocalEdits(t *testing.T) {
	t.Parallel()
	alice := startWorkspace(t)
	name := "certificates/鍵.bin"
	data := bytes.Repeat([]byte{0, 1, 255, 13, 10}, 12000)
	alice.write(name, data)
	alice.run("add", name)
	alice.run("push")
	bob := newActor(t)
	bob.request(alice)
	bob.run("pull", "--yes")
	bob.check(name, data)
	local := []byte("local changes")
	bob.write(name, local)
	alice.write(name, []byte("new revision"))
	alice.run("push")
	bob.refuse("pull", name)
	bob.check(name, local)
	if err := os.Remove(bob.file(name)); err != nil {
		t.Fatal(err)
	}
	bob.run("pull", name)
	bob.check(name, []byte("new revision"))
}
