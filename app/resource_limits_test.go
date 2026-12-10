package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"testing"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

func TestMergeRejectsHeadFloodBeforeDecryption(t *testing.T) {
	t.Parallel()
	s := &session{app: &App{Limits: Limits{ResourceHeads: 1}}}
	resource := "secrets/test"
	heads := []*wsp.VerifiedState{
		{State: wsp.State{Resource: resource}, Digest: digest.SHA384.FromString("one")},
		{State: wsp.State{Resource: resource}, Digest: digest.SHA384.FromString("two")},
	}
	_, err := s.mergeResourceHeads(context.Background(), resource, &wsp.StateView{}, heads, nil)
	var limit *resourceLimitError
	if !errors.As(err, &limit) {
		t.Fatalf("head flood = %v", err)
	}
	if len(s.plain) != 0 {
		t.Fatalf("head flood materialized %d revisions", len(s.plain))
	}
}

func TestMergeBudgetChargesCachedContent(t *testing.T) {
	t.Parallel()
	resource := "secrets/test"
	rev := digest.SHA384.FromString("cached")
	content := environment.Content{"A": "1"}
	measure := contentMeasure{plaintext: 8, allocation: 16}
	s := &session{app: &App{Limits: Limits{ResourcePlaintextBytes: measure.plaintext - 1}},
		sessionCache: sessionCache{plain: map[digest.Digest]decryptedContent{rev: {content: content, measure: measure}}}}
	_, err := newResourceDecryptor(s).decrypt(context.Background(), &wsp.VerifiedState{State: wsp.State{Resource: resource}, Digest: rev})
	var limit *resourceLimitError
	if !errors.As(err, &limit) {
		t.Fatalf("cached content over budget = %v", err)
	}

	s.app.Limits.ResourcePlaintextBytes = measure.plaintext
	s.app.Limits.ResourceAllocationBytes = measure.allocation * 3
	got, err := newResourceDecryptor(s).decrypt(context.Background(), &wsp.VerifiedState{State: wsp.State{Resource: resource}, Digest: rev})
	if err != nil || !maps.Equal(got, content) {
		t.Fatalf("cached content at budget = %v, %v", got, err)
	}
}

func TestDecodeContentRejectsEntryAllocationFlood(t *testing.T) {
	t.Parallel()
	c := make(environment.Content, maxContentEntries+1)
	for i := range maxContentEntries + 1 {
		c[fmt.Sprintf("K%d", i)] = "v"
	}
	_, err := measureContent(c.Encode())
	var limit *resourceLimitError
	if !errors.As(err, &limit) {
		t.Fatalf("entry flood = %v", err)
	}
}

func TestRemoveMemberQuarantinesTargetHeadFlood(t *testing.T) {
	t.Parallel()
	alice := newAlice(t)
	bob := approved(t, alice)
	target := mustMember(t, alice, bob).DeviceID
	s, err := bob.openSession(bg)
	if err != nil {
		t.Fatal(err)
	}
	resource := s.resource("default")
	read, err := s.readResource(bg, resource, false)
	if err != nil {
		t.Fatal(err)
	}
	parents := read.parents()
	attackerHeads := map[digest.Digest]bool{}
	for i := range 3 {
		st, err := s.writeState(bg, resource, asEnvContent(map[string]string{"BOB": fmt.Sprintf("%d", i)}), parents)
		if err != nil {
			t.Fatal(err)
		}
		attackerHeads[st.Digest] = true
	}
	s.Close()

	alice.Limits.ResourceHeads = 2
	alice.Storage = storagetest.Wrap(alice.Storage, storagetest.Hooks{
		OpenPayload: func(ctx context.Context, next storage.Store, kind storage.Kind, scope string, rev digest.Digest) (io.ReadCloser, error) {
			if kind == storage.KindState && attackerHeads[rev] {
				t.Errorf("opened quarantined payload %s", rev)
			}
			return next.OpenPayload(ctx, kind, scope, rev)
		},
	})
	removal := alice.RemoveMember(bg, target)
	if !apperr.Is(removal, apperr.CodeRemovalWriteRace) {
		t.Fatalf("removal after head flood: %v", removal)
	}
	if targets := removalReviewTargets(removal); len(targets) != len(attackerHeads) {
		t.Fatalf("quarantined review targets = %v", targets)
	}
	members, err := alice.ListMembers(bg)
	if err != nil || len(members) != 1 || !members[0].Self {
		t.Fatalf("membership after quarantine: %+v, %v", members, err)
	}
	if got := listOK(t, alice); got["KEY"] != "v1" || got["BOB"] != "" {
		t.Fatalf("content after quarantine: %v", got)
	}
}
