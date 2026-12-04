package app

import (
	"context"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
)

// noDelete is a backend that cannot delete, like a registry without a provider API.
type noDelete struct{ storage.Store }

func (noDelete) CanDelete() bool { return false }

func (noDelete) Delete(context.Context, storage.Kind, string, digest.Digest) error {
	return storage.ErrUnsupported
}

// Purging must not delete secrets for a deletion that will then be refused.
func TestDeleteEnvironmentPurgingChecksEverythingBeforeDeleting(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	// "default" is the current environment, which cannot be deleted.
	deleted, err := alice.DeleteEnvironment(bg, "default", true)
	if !apperr.Is(err, apperr.CodeInvalidArgument) || deleted.Purged != 0 {
		t.Fatalf("deleting the current environment: %+v %v", deleted, err)
	}
	if left := revisionsOf(t, alice, "default"); len(left) == 0 {
		t.Fatal("secrets were deleted although the environment could not be")
	}
	if _, err := alice.DeleteEnvironment(bg, "missing", true); !apperr.Is(err, apperr.CodeEnvironmentMissing) {
		t.Fatalf("deleting an environment that does not exist: %v", err)
	}

	// A backend that cannot delete, or a device that may not, also stops it first.
	if err := alice.CreateEnvironment(bg, "dev"); err != nil {
		t.Fatal(err)
	}
	if err := alice.AddVariable(bg, Env("dev"), "", "D", "1"); err != nil {
		t.Fatal(err)
	}
	if err := alice.SwitchEnvironment(bg, "default"); err != nil {
		t.Fatal(err)
	}
	storeReal := alice.Storage
	alice.Storage = noDelete{storeReal}
	if _, err := alice.DeleteEnvironment(bg, "dev", true); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("a backend that cannot delete: %v", err)
	}
	alice.Storage = storeReal
	if envs, _ := alice.ListEnvironments(bg); len(envs) != 2 {
		t.Fatalf("the environment was removed anyway: %+v", envs)
	}
	if left := revisionsOf(t, alice, "dev"); len(left) == 0 {
		t.Fatal("secrets were deleted although the environment stayed")
	}

	deleted, err = alice.DeleteEnvironment(bg, "dev", true)
	// The revision that created it and the one that added D.
	if err != nil || deleted.Purged != 2 {
		t.Fatalf("deleting with purge: %+v %v", deleted, err)
	}
	if envs, _ := alice.ListEnvironments(bg); len(envs) != 1 {
		t.Fatalf("environments = %+v", envs)
	}
}

// Deleting an environment without --purge only marks it deleted; its
// revisions can still be reclaimed afterwards through the incarnation.
func TestPurgeIncarnationReclaimsWhatAPlainDeleteLeft(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	if err := alice.CreateEnvironment(bg, "dev"); err != nil {
		t.Fatal(err)
	}
	if err := alice.AddVariable(bg, Env("dev"), "", "D", "1"); err != nil {
		t.Fatal(err)
	}
	envs, _ := alice.ListEnvironments(bg)
	var incarnation string
	for _, e := range envs {
		if e.Name == "dev" {
			incarnation = e.Incarnation
		}
	}
	if incarnation == "" {
		t.Fatal("the environment has no incarnation to remember")
	}
	scope := storage.StateScope(mustWorkspace(t, alice), "secrets/"+incarnation)

	if _, err := alice.PurgeIncarnation(bg, incarnation); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("purging the lineage of a live environment: %v", err)
	}
	if err := alice.SwitchEnvironment(bg, "default"); err != nil {
		t.Fatal(err)
	}
	if _, err := alice.DeleteEnvironment(bg, "dev", false); err != nil {
		t.Fatal(err)
	}
	// Created, D added, marked deleted.
	if revs, _ := alice.Storage.Discover(bg, storage.KindState, scope); len(revs) != 3 {
		t.Fatalf("the plain delete should leave the revisions: %v", revs)
	}
	if _, err := alice.PurgeIncarnation(bg, "not-a-uuid"); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("a malformed incarnation: %v", err)
	}
	n, err := alice.PurgeIncarnation(bg, incarnation)
	if err != nil || n != 3 {
		t.Fatalf("purge by incarnation: %d %v", n, err)
	}
	// One revision says it was deleted, so devices that read the environment
	// accept that it is gone. It holds no secrets.
	if revs, _ := alice.Storage.Discover(bg, storage.KindState, scope); len(revs) != 1 {
		t.Fatalf("revisions left: %v", revs)
	}
	s, err := alice.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	read, err := s.readResource(bg, "secrets/"+incarnation, false)
	if err != nil || len(read.content.Visible()) != 0 || read.content[environment.DeletedKey] == "" {
		t.Fatalf("what a purge left = %v, %v", read, err)
	}
}

// A device that read an environment before an admin purged it carries on.
func TestPurgedEnvironmentIsNoRollbackElsewhere(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	if err := alice.CreateEnvironment(bg, "dev"); err != nil {
		t.Fatal(err)
	}
	if err := alice.AddVariable(bg, Env("dev"), "", "D", "1"); err != nil {
		t.Fatal(err)
	}
	if got := mustSecrets(t, bob, "dev"); got["D"] != "1" {
		t.Fatalf("bob reads %v", got)
	}
	if err := alice.SwitchEnvironment(bg, "default"); err != nil {
		t.Fatal(err)
	}
	if _, err := alice.DeleteEnvironment(bg, "dev", true); err != nil {
		t.Fatal(err)
	}
	envs, err := bob.ListEnvironments(bg)
	if err != nil || len(envs) != 1 || envs[0].Name != "default" {
		t.Fatalf("bob's environments after the purge = %v, %v", envs, err)
	}
}

// A purge that publishes the tombstone and then fails to delete takes the
// environment off the list, so the error names the incarnation that finishes
// the job.
func TestPurgeThatStopsAfterTheTombstoneNamesTheIncarnation(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	if err := alice.CreateEnvironment(bg, "dev"); err != nil {
		t.Fatal(err)
	}
	if err := alice.AddVariable(bg, Env("dev"), "", "D", "1"); err != nil {
		t.Fatal(err)
	}
	if err := alice.SwitchEnvironment(bg, "default"); err != nil {
		t.Fatal(err)
	}
	incarnation := resourceOf(t, alice, "dev")[len("secrets/"):]
	storeReal := alice.Storage
	alice.Storage = storagetest.Wrap(storeReal, storagetest.Hooks{
		Delete: func(context.Context, storage.Store, storage.Kind, string, digest.Digest) error {
			return errors.New("storage went away")
		},
	})
	deleted, err := alice.DeleteEnvironment(bg, "dev", true)
	p := apperr.PayloadOf(err)
	if p.Code != apperr.CodePurgeIncomplete || p.Params["incarnation"] != incarnation || p.Params["name"] != "dev" {
		t.Fatalf("payload: %#v", p)
	}
	if deleted.Purged != 0 {
		t.Fatalf("deletion: %+v", deleted)
	}
	alice.Storage = storeReal
	if envs, _ := alice.ListEnvironments(bg); len(envs) != 1 {
		t.Fatalf("the tombstone did not take it off the list: %+v", envs)
	}
	scope := storage.StateScope(mustWorkspace(t, alice), "secrets/"+incarnation)
	n, err := alice.PurgeIncarnation(bg, incarnation)
	if err != nil || n == 0 {
		t.Fatalf("retry by incarnation: %d %v", n, err)
	}
	if revs, _ := alice.Storage.Discover(bg, storage.KindState, scope); len(revs) != 1 {
		t.Fatalf("revisions left: %v", revs)
	}
}
