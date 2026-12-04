package app

import (
	"context"
	"fmt"
	"reflect"
	"testing"
	"time"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/wsp"
)

// A flood of newer requests hides an older one instead of stopping every
// operation; deleting old requests brings it back into the listing.
func TestRequestFloodPreservesMembershipAndAllowsRecovery(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	now := alice.now()
	bob := newDevice(t, alice)
	if bob.Runtime == nil {
		bob.Runtime = &Runtime{}
	}
	bob.Runtime.Clock = clock.NewFakeAt(now.AddDate(0, 0, -10))
	pending := requestJoin(t, bob)
	before, err := alice.ListMembers(bg)
	if err != nil {
		t.Fatal(err)
	}
	publish := func(label string, at int64) {
		junk := []byte(label)
		if err := alice.Storage.Publish(bg, storage.Object{Kind: storage.KindRequest, Scope: storage.RequestScope(at), Rev: storage.Sum(junk), Head: junk}); err != nil {
			t.Fatal(err)
		}
	}
	// A flood newer than bob's request fills the whole listing, and a few
	// requests dated ahead of every clock come first.
	for i := range storage.MaxRequestRefs {
		publish(fmt.Sprintf("request-flood-%d", i), now.AddDate(0, 0, -5).Unix()+int64(i%7))
	}
	for i := range 3 {
		publish(fmt.Sprintf("future-%d", i), now.AddDate(0, 0, 31).Unix())
	}
	if requests, err := alice.ListJoinRequests(bg); err != nil || len(requests) != 0 {
		t.Fatalf("requests under a flood = %v, %v", requests, err)
	}
	if err := alice.ApproveMember(bg, pending.DeviceID, ""); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("approving a request the flood hid: %v", err)
	}
	after, err := alice.ListMembers(bg)
	if err != nil || !reflect.DeepEqual(before, after) {
		t.Fatalf("flood changed membership: %v", err)
	}
	if err := alice.AddVariable(bg, Env("default"), "", "DURING_FLOOD", "kept"); err != nil {
		t.Fatal(err)
	}
	if _, err := bob.DeleteOldJoinRequests(bg, 1); err == nil {
		t.Fatal("a pending device deleted requests")
	}
	if n, err := alice.DeleteOldJoinRequests(bg, 30); err != nil || n != 3 {
		t.Fatalf("deleted %d requests dated ahead, %v", n, err)
	}
	if n, err := alice.DeleteOldJoinRequests(bg, 3); err != nil || n != storage.MaxRequestRefs {
		t.Fatalf("deleted %d old requests, %v", n, err)
	}
	// A clock set to another time zone is hours off, so a request a day
	// ahead is still one a device may have filed.
	publish("tomorrow", now.AddDate(0, 0, 1).Unix())
	if n, err := alice.DeleteOldJoinRequests(bg, 30); err != nil || n != 0 {
		t.Fatalf("deleted %d requests a day ahead, %v", n, err)
	}
	// Bob's request was beyond the listing, so it is still there.
	if requests, err := alice.ListJoinRequests(bg); err != nil || len(requests) != 1 || requests[0].DeviceID != pending.DeviceID {
		t.Fatalf("requests after deleting the flood = %v, %v", requests, err)
	}
	if err := alice.ApproveMember(bg, pending.DeviceID, ""); err != nil {
		t.Fatal(err)
	}
	mustRead(t, bob, "DURING_FLOOD", "kept")
}

func TestRejectingAJoinRequestDeletesOnlyThatDevice(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob, carol := newDevice(t, alice), newDevice(t, alice)
	bobRequest, carolRequest := requestJoin(t, bob), requestJoin(t, carol)
	if _, err := bob.RejectJoinRequest(bg, carolRequest.DeviceID); !apperr.Is(err, apperr.CodeNotMember) && !apperr.Is(err, apperr.CodeAccessDenied) {
		t.Fatalf("a pending device rejected another: %v", err)
	}
	if n, err := alice.RejectJoinRequest(bg, carolRequest.DeviceID); err != nil || n != 1 {
		t.Fatalf("rejected %d, %v", n, err)
	}
	requests, err := alice.ListJoinRequests(bg)
	if err != nil || len(requests) != 1 || requests[0].DeviceID != bobRequest.DeviceID {
		t.Fatalf("requests after rejecting carol = %v, %v", requests, err)
	}
	if _, err := alice.RejectJoinRequest(bg, carolRequest.DeviceID); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("rejecting again: %v", err)
	}
	if err := alice.ApproveMember(bg, carolRequest.DeviceID, ""); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("approved a rejected request: %v", err)
	}
}

func TestApprovalChecksConflictsBeyondTheDisplayCap(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := newDevice(t, alice)
	pending := requestJoin(t, bob)
	ws := mustWorkspace(t, alice)
	other := newDevice(t, alice)
	recipient, _, _, err := other.Identities.Create(context.Background(), ws)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = recipient.Close() }()
	signer, err := loadSigner(bob, ws)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = signer.Close() }()
	blob, err := wsp.NewJoinRequest(ws, "", recipient.Identity.Recipient().String(), time.Unix(1700000000, 0), signer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wsp.PublishJoinRequest(bg, alice.Storage, blob); err != nil {
		t.Fatal(err)
	}
	alice.Limits.JoinRequests = 1
	displayed, err := alice.ListJoinRequests(bg)
	if err != nil || len(displayed) != 1 {
		t.Fatalf("display limit = %d, %v", len(displayed), err)
	}
	if err := alice.ApproveMember(bg, pending.DeviceID, ""); !apperr.Is(err, apperr.CodeInvalidArgument) {
		t.Fatalf("approval picked one recipient because the other was not displayed: %v", err)
	}
	if _, err := bob.ListVariables(bg, "default", ""); !apperr.Is(err, apperr.CodeNotMember) {
		t.Fatalf("ambiguous device became a member: %v", err)
	}
}
