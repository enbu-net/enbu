package app

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/wsp"
)

// The founder alone reads the environments nobody restricted; giving up the
// member role would leave them unreadable for good.
func TestAChangeLeavingNoReaderIsRefused(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	if err := alice.AddVariable(bg, Env("default"), "", "K", "v1"); err != nil {
		t.Fatal(err)
	}
	self := mustMember(t, alice, alice).DeviceID
	err := alice.SetRole(bg, self, "member", "", false)
	if !apperr.Is(err, apperr.CodeNoReaderLeft) {
		t.Fatalf("dropping the last reader: %v, want no_reader_left", err)
	}
	if e, ok := errors.AsType[*apperr.Error](err); !ok || e.Params()["name"] != "default" {
		t.Fatalf("the refusal %+v does not name default", err)
	}
	if !hasRole(mustMember(t, alice, alice), "member", "") {
		t.Fatal("the refused change was published")
	}
	// Once someone else reads them, the founder may stop.
	bob := approved(t, alice)
	if err := alice.SetRole(bg, self, "member", "", false); err != nil {
		t.Fatal(err)
	}
	if got, err := readAs(t, bob, environment.ResourcePrefix+environment.DefaultName); err != nil || got["K"] != "v1" {
		t.Fatalf("bob reads %v, %v", got, err)
	}
}

// A restricted environment keeps its last editor until someone else may
// read it.
func TestTheLastReaderOfARestrictedEnvironmentStays(t *testing.T) {
	t.Parallel()
	alice, bob, dev := restrictedDev(t)
	self := mustMember(t, alice, alice).DeviceID
	if err := alice.SetRole(bg, self, "editor", "dev", false); !apperr.Is(err, apperr.CodeNoReaderLeft) {
		t.Fatalf("dropping the only editor: %v, want no_reader_left", err)
	}
	bobID := mustMember(t, alice, bob).DeviceID
	if err := alice.SetRole(bg, bobID, "viewer", "dev", true); err != nil {
		t.Fatal(err)
	}
	if err := alice.SetRole(bg, self, "editor", "dev", false); err != nil {
		t.Fatal(err)
	}
	if err := alice.RemoveMember(bg, bobID); !apperr.Is(err, apperr.CodeNoReaderLeft) {
		t.Fatalf("removing the only viewer: %v, want no_reader_left", err)
	}
	if _, err := readAs(t, bob, dev); err != nil {
		t.Fatalf("the viewer lost access: %v", err)
	}
}

// A purged environment has nothing left to lose, so its last reader may go.
// A plain deletion keeps the secrets, so it still counts.
func TestAPurgedEnvironmentNeedsNoReader(t *testing.T) {
	t.Parallel()
	alice, _, dev := restrictedDev(t)
	self := signing.DeviceID(mustMember(t, alice, alice).DeviceID)
	dropEditor := func() error {
		return alice.changeMembers(bg, false, nil, []policy.Request{{Action: policy.RoleUnassign, Target: policy.Target{Role: editorRole, Env: dev}}}, func(_ *session, c *wsp.Control) error {
			c.SetBinding(wsp.Binding{Device: self, Role: editorRole, Env: dev}, false)
			return nil
		})
	}
	// Its last file goes first, so the tombstone a plain delete leaves looks
	// like a purge's; the history under it still holds the file.
	if err := alice.RemoveFiles(bg, Env("dev"), []string{environment.OutputFile("dev")}); err != nil {
		t.Fatal(err)
	}
	if err := alice.SwitchEnvironment(bg, "default"); err != nil {
		t.Fatal(err)
	}
	if _, err := alice.DeleteEnvironment(bg, "dev", false); err != nil {
		t.Fatal(err)
	}
	if err := dropEditor(); !apperr.Is(err, apperr.CodeNoReaderLeft) {
		t.Fatalf("dropping the reader of a deleted environment: %v, want no_reader_left", err)
	}
	if _, err := alice.PurgeIncarnation(bg, strings.TrimPrefix(dev, environment.ResourcePrefix)); err != nil {
		t.Fatal(err)
	}
	if err := dropEditor(); err != nil {
		t.Fatalf("dropping the reader of a purged environment: %v", err)
	}
}

func TestReaderGuardCoversUnlistedEnvironmentsAndUnknownNames(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	s, err := alice.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	next := s.head.Control
	resources, err := s.guardedResources(bg, &next)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(resources, policy.UnlistedEnv) {
		t.Fatalf("storage holds an unlisted environment, guarded = %v", resources)
	}
	listed := next.WithEnv(environment.ResourcePrefix + environment.DefaultName)
	if resources, err = s.guardedResources(bg, &listed); err != nil || slices.Contains(resources, policy.UnlistedEnv) {
		t.Fatalf("every environment is listed, guarded = %v, %v", resources, err)
	}
	if got := s.environmentLabel(bg, &next, environment.ResourcePrefix+"unknown"); got != environment.ResourcePrefix+"unknown" {
		t.Fatalf("an unknown environment is labeled %q", got)
	}
	if got := s.environmentLabel(bg, &next, policy.UnlistedEnv); got != environment.DefaultName {
		t.Fatalf("the unlisted environments are labeled %q", got)
	}
}
