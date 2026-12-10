package app

import (
	"context"
	"errors"
	"fmt"
	"github.com/enbu-net/enbu/pkg/environment"
	"maps"
	"testing"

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
