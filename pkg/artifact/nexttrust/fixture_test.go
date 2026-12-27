package nexttrust_test

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"os"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/signing"
)

const limit = 64 << 10

type testDevice struct {
	card   *nextwire.DeviceCard
	wire   []byte
	id     nextwire.DeviceID
	signer signing.Signer
}

func recipient(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("../nextwire/testdata/recipient-" + name + ".txt")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func makeCard(t *testing.T, s signing.Signer, recipientName string) testDevice {
	t.Helper()
	wire, id, err := nextwire.EncodeDeviceCard(s.Public(), recipient(t, recipientName), limit)
	if err != nil {
		t.Fatal(err)
	}
	card, decoded, err := nextwire.DecodeDeviceCard(wire, limit)
	if err != nil || decoded != id {
		t.Fatal(err)
	}
	return testDevice{card: card, wire: wire, id: id, signer: s}
}

func devices(t *testing.T, n int) []testDevice {
	t.Helper()
	out := make([]testDevice, 0, n)
	for i := range n {
		s, err := signing.NewSoftwareSigner(bytes.Repeat([]byte{byte(i + 1)}, signing.SoftwareSeedSize))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = s.Close() })
		out = append(out, makeCard(t, s, "ed25519"))
	}
	return out
}

func p256Device(t *testing.T) testDevice {
	t.Helper()
	key, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), bytes.Repeat([]byte{2}, 32))
	if err != nil {
		t.Fatal(err)
	}
	classical, err := signing.NewP256Signer(key)
	if err != nil {
		t.Fatal(err)
	}
	s, err := signing.NewCompositeSigner(bytes.Repeat([]byte{3}, signing.MLDSASeedSize), classical)
	if err != nil {
		_ = classical.Close()
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return makeCard(t, s, "p256")
}

func rootSigner(d testDevice, recovery bool) nextwire.RootSigner {
	return nextwire.RootSigner{Card: *d.card, Recovery: recovery}
}

func rootBody(t *testing.T, previous *nexttrust.RootProof, threshold uint64, signers ...nextwire.RootSigner) []byte {
	t.Helper()
	r := &nextwire.Root{Threshold: threshold, Signers: signers, Directory: nextwire.ScopeID{1}, Grants: []nextwire.RecordRef{}}
	if previous != nil {
		workspace, ref := previous.Workspace(), previous.Ref()
		r.Workspace = &workspace
		r.Previous = &ref
		r.Number = previous.Number() + 1
	}
	wire, _, err := nextwire.EncodeRootBody(r, limit)
	if err != nil {
		t.Fatal(err)
	}
	return wire
}

func signatures(t *testing.T, kind nextwire.StatementKind, body []byte, signers ...testDevice) []nextwire.Signature {
	t.Helper()
	out := make([]nextwire.Signature, 0, len(signers))
	for _, s := range signers {
		sig, err := nextwire.SignStatement(kind, body, s.card, s.signer, limit)
		if err != nil {
			t.Fatal(err)
		}
		out = append(out, sig)
	}
	return out
}

func signed(t *testing.T, kind nextwire.StatementKind, body []byte, signers ...testDevice) ([]byte, nextwire.RecordRef) {
	t.Helper()
	wire, ref, err := nextwire.EncodeTrustEnvelope(kind, body, signatures(t, kind, body, signers...), limit)
	if err != nil {
		t.Fatal(err)
	}
	return wire, ref
}

func genesis(t *testing.T, threshold uint64, signers []nextwire.RootSigner, signedBy ...testDevice) *nexttrust.RootProof {
	t.Helper()
	body := rootBody(t, nil, threshold, signers...)
	wire, ref := signed(t, nextwire.RootStatement, body, signedBy...)
	r, err := nexttrust.CheckGenesis(ref, wire, limit)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func update(t *testing.T, prev *nexttrust.RootProof, threshold uint64, signers []nextwire.RootSigner, signedBy ...testDevice) *nexttrust.RootProof {
	t.Helper()
	body := rootBody(t, prev, threshold, signers...)
	wire, ref := signed(t, nextwire.RootStatement, body, signedBy...)
	r, err := nexttrust.CheckRootUpdate(prev, ref, wire, limit)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func grantBody(t *testing.T, root *nexttrust.RootProof, previous *nexttrust.GrantProof, scope nextwire.ScopeID, term uint64, authority testDevice) []byte {
	t.Helper()
	g := &nextwire.Grant{Workspace: root.Workspace(), Scope: scope, Root: root.Ref(), Term: term, Authority: authority.id, Membership: &nextwire.MembershipDigest{1}}
	if previous != nil {
		ref := previous.Ref()
		g.Previous = &ref
	}
	wire, _, err := nextwire.EncodeGrantBody(g, limit)
	if err != nil {
		t.Fatal(err)
	}
	return wire
}

func grant(t *testing.T, root *nexttrust.RootProof, previous *nexttrust.GrantProof, term uint64, authority testDevice, signedBy ...testDevice) *nexttrust.GrantProof {
	t.Helper()
	body := grantBody(t, root, previous, nextwire.ScopeID{1}, term, authority)
	wire, ref := signed(t, nextwire.GrantStatement, body, signedBy...)
	g, err := nexttrust.CheckGrant(root, previous, ref, wire, limit)
	if err != nil {
		t.Fatal(err)
	}
	return g
}

func anchorBody(t *testing.T, root *nexttrust.RootProof, g *nexttrust.GrantProof, seq uint64, previous *nextwire.RecordRef, skips []nextwire.RecordRef) []byte {
	t.Helper()
	a := &nextwire.Anchor{Workspace: root.Workspace(), Scope: nextwire.ScopeID{1}, Grant: g.Ref(), Seq: seq, Previous: previous,
		Keys: nextwire.KeysHead{Root: root.Ref(), Recovery: []nextwire.RecoverySeal{}, Skips: skips}}
	wire, _, err := nextwire.EncodeAnchorBody(a, limit)
	if err != nil {
		t.Fatal(err)
	}
	return wire
}

func anchor(t *testing.T, g *nexttrust.GrantProof, body []byte, authority testDevice) *nexttrust.AnchorProof {
	t.Helper()
	wire, ref := signed(t, nextwire.AnchorStatement, body, authority)
	a, err := nexttrust.CheckAnchor(g, ref, wire, authority.wire, limit)
	if err != nil {
		t.Fatal(err)
	}
	return a
}
