//go:build identitye2e

package identitye2e

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"strings"
	"testing"
	"time"

	agecrypto "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/oci"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

func openOCIStore(t *testing.T, h *cliHarness) storage.Store {
	t.Helper()
	store, err := oci.New(strings.TrimSuffix(strings.TrimPrefix(h.storageURL, "oci://"), "?plain_http=true"), nil, true)
	if err != nil {
		t.Fatal(err)
	}
	return store
}

// approveSoftware makes x a member through the production CLI: it is another
// device, with its own software signing key, that leaves a signed join request
// in the workspace's storage; h's admin then approves it from the list.
func approveSoftware(t *testing.T, h *cliHarness, x *agecrypto.HybridIdentity) {
	t.Helper()
	ctx := context.Background()
	store := openOCIStore(t, h)
	_, key, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := signing.NewSoftwareSigner(key.Seed())
	if err != nil {
		t.Fatal(err)
	}
	request, err := wsp.NewJoinRequest(h.workspaceID, "", x.Recipient().String(), "", time.Now(), signer)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := wsp.PublishJoinRequest(ctx, store, request); err != nil {
		t.Fatal(err)
	}
	device := signer.Public().DeviceID()
	approved := h.run("member", "approve", "--device", string(device))
	if approved["action"] != "approve" {
		t.Fatalf("approve: %+v", approved)
	}
}

// decryptCurrent reads the current secrets state the way a client does, but as
// the holder of x: it verifies the Control DAG and the signed revisions before
// decrypting. It fails if x is not a recipient.
func decryptCurrent(t *testing.T, h *cliHarness, x *agecrypto.HybridIdentity) []byte {
	t.Helper()
	ctx := context.Background()
	store := openOCIStore(t, h)
	cfg, err := config.LoadProjectFrom(h.dir)
	if err != nil {
		t.Fatal(err)
	}
	view, err := wsp.LoadControl(ctx, store, h.workspaceID, digest.Digest(cfg.ControlGenesis), nil)
	if err != nil {
		t.Fatalf("control: %v", err)
	}
	sv, err := wsp.LoadStates(ctx, store, view, h.workspaceID, cfg.Resource("default"))
	if err != nil || len(sv.Heads) != 1 {
		t.Fatalf("states: %v (%d heads)", err, len(sv.Heads))
	}
	state := sv.Heads[0]
	// A new member is wrapped only the newest key and reaches the key the
	// revision was sealed with through the chain: approving rewrites no data,
	// and adds an extension that wraps the same key for the new member alone.
	bundles, err := wsp.LoadKeys(ctx, store, view, h.workspaceID, state.Resource)
	if err != nil {
		t.Fatalf("key bundles: %v", err)
	}
	heads := wsp.KeyHeads(bundles)
	if len(heads) != 1 {
		t.Fatalf("%d key heads", len(heads))
	}
	bundle := heads[0]
	var key []byte
	for {
		payload, err := wsp.ReadKeysPayload(ctx, store, bundle)
		if err != nil {
			t.Fatal(err)
		}
		if key == nil {
			if key, err = age.DecryptAny(payload.Wrapped, x); err != nil {
				t.Fatalf("not a recipient: %v", err)
			}
		}
		if !bundle.Opens(key) {
			t.Fatal("the key does not match the bundle's commitment")
		}
		if bundle.Digest == state.Keys {
			break
		}
		next := bundles[bundle.Extends] // an extension has its base's key
		for _, c := range payload.Chain {
			if b, ok := bundles[c.Parent]; ok && next == nil {
				if key, err = wsp.OpenParent(key, c); err != nil {
					t.Fatal(err)
				}
				next = b
			}
		}
		if next == nil {
			t.Fatalf("the newest key does not chain to %s", state.Keys)
		}
		bundle = next
	}
	ciphertext, err := wsp.ReadCiphertext(ctx, store, state)
	if err != nil {
		t.Fatal(err)
	}
	plaintext, err := wsp.Open(key, ciphertext, wsp.StateAD(state.Keys))
	if err != nil {
		t.Fatal(err)
	}
	return plaintext
}
