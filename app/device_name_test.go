package app

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/wsp"
)

// The name a device asks to join under reaches the admin's request list and,
// once approved, the member list, so people can tell devices apart.
func TestJoinRequestNameBecomesMemberName(t *testing.T) {
	t.Parallel()
	alice := newEmptyAlice(t)
	bob := newDevice(t, alice)
	result, err := bob.InitializeRepository(bg, InitOptions{Name: "  Bob's laptop  "})
	if err != nil {
		t.Fatal(err)
	}
	if !result.Pending || result.Name != "Bob's laptop" {
		t.Fatalf("init = %+v", result)
	}
	requests, err := alice.ListJoinRequests(bg)
	if err != nil {
		t.Fatal(err)
	}
	if len(requests) != 1 || requests[0].Name != "Bob's laptop" {
		t.Fatalf("requests = %+v", requests)
	}
	if err := alice.ApproveMember(bg, requests[0].DeviceID, ""); err != nil {
		t.Fatal(err)
	}
	members, err := bob.ListMembers(bg)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, m := range members {
		if m.DeviceID == requests[0].DeviceID && !m.Self {
			t.Fatalf("bob is not marked as self: %+v", m)
		}
		names = append(names, m.Name)
	}
	if !strings.Contains(strings.Join(names, ","), "Bob's laptop") {
		t.Fatalf("members = %+v", members)
	}
}

// A name that could break a line or reorder text never reaches storage.
func TestInitRejectsUnsafeDeviceName(t *testing.T) {
	t.Parallel()
	alice := newEmptyAlice(t)
	bob := newDevice(t, alice)
	for _, name := range []string{"bob\nadmin", "evil\u202egnp", strings.Repeat("x", wsp.MaxDeviceNameBytes+1)} {
		if _, err := bob.InitializeRepository(bg, InitOptions{Name: name}); !apperr.Is(err, apperr.CodeInvalidArgument) {
			t.Errorf("name %q: %v", name, err)
		}
	}
}

func TestDeviceNameFromSystem(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ who, host, want string }{
		{"kota", "MacBook-Pro", "kota@MacBook-Pro"},
		{"", "MacBook-Pro", "MacBook-Pro"},
		{"kota", "", "kota"},
		{"ko\x00ta", "pc\u200b", "kota@pc"},
		{"", "", ""},
		{strings.Repeat("あ", 30), "host", strings.Repeat("あ", 21)},
	} {
		got := deviceName(tc.who, tc.host)
		if got != tc.want {
			t.Errorf("deviceName(%q, %q) = %q, want %q", tc.who, tc.host, got, tc.want)
		}
		if err := wsp.ValidateDeviceName(got); err != nil {
			t.Errorf("deviceName(%q, %q) = %q: %v", tc.who, tc.host, got, err)
		}
	}
	if err := wsp.ValidateDeviceName(DefaultDeviceName()); err != nil {
		t.Errorf("DefaultDeviceName: %v", err)
	}
}

// The name in the member list is the approving admin's word, not the
// device's: a device may claim anyone's name in its request.
func TestApprovingAdminNamesTheMember(t *testing.T) {
	t.Parallel()
	alice := newEmptyAlice(t)
	mallory := newDevice(t, alice)
	if _, err := mallory.InitializeRepository(bg, InitOptions{Name: "alice@laptop"}); err != nil {
		t.Fatal(err)
	}
	requests, err := alice.ListJoinRequests(bg)
	if err != nil || len(requests) != 1 {
		t.Fatalf("requests = %+v, %v", requests, err)
	}
	if err := alice.ApproveMember(bg, requests[0].DeviceID, "bad\nname"); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("unsafe name: %v", err)
	}
	if err := alice.ApproveMember(bg, requests[0].DeviceID, " mallory "); err != nil {
		t.Fatal(err)
	}
	members, err := alice.ListMembers(bg)
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range members {
		if m.DeviceID == requests[0].DeviceID && m.Name != "mallory" {
			t.Fatalf("member name = %q, want the admin's", m.Name)
		}
	}
}

// A device that asks again under another name, with the same keys, shows the
// newest name, whatever order storage lists the requests in.
func TestNewestJoinRequestNameWins(t *testing.T) {
	t.Parallel()
	alice := newEmptyAlice(t)
	bob := newDevice(t, alice)
	if _, err := bob.InitializeRepository(bg, InitOptions{Name: "old name"}); err != nil {
		t.Fatal(err)
	}
	workspace := mustWorkspace(t, bob)
	d, err := bob.Identities.Load(context.Background(), workspace)
	if err != nil {
		t.Fatal(err)
	}
	recipient := d.Identity.Recipient().String()
	signer := d.Signer
	_ = d.Close()
	for _, name := range []string{"newest", "aaa older"} {
		at := time.Now().Add(time.Hour)
		if name != "newest" {
			at = time.Now().Add(-time.Hour)
		}
		blob, err := wsp.NewJoinRequest(workspace, name, recipient, "", at, signer)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := wsp.PublishJoinRequest(bg, bob.Storage, blob); err != nil {
			t.Fatal(err)
		}
	}
	requests, err := alice.ListJoinRequests(bg)
	if err != nil {
		t.Fatal(err)
	}
	if len(requests) != 1 || requests[0].Name != "newest" {
		t.Fatalf("requests = %+v", requests)
	}
}
