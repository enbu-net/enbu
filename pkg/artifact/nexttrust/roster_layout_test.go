package nexttrust_test

import (
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func layoutPack(t *testing.T, workspace nextwire.WorkspaceID, scope nextwire.ScopeID, kind nextwire.ContentKind, marker byte) ([]byte, nextwire.ObjectID) {
	t.Helper()
	wire, id, err := nextwire.EncodePack(workspace, scope, kind, []byte{marker}, limit)
	if err != nil {
		t.Fatal(err)
	}
	return wire, id
}

func layoutPin(t *testing.T, r *nexttrust.RootProof, g *nexttrust.GrantProof, authority testDevice, id nextwire.ObjectID) *nexttrust.AnchorProof {
	t.Helper()
	body := anchorBody(t, r, g, 0, nil, []nextwire.RecordRef{})
	a, _, err := nextwire.DecodeAnchorBody(body, limit)
	if err != nil {
		t.Fatal(err)
	}
	a.Keys.Roster = id
	body, _, err = nextwire.EncodeAnchorBody(a, limit)
	if err != nil {
		t.Fatal(err)
	}
	return anchor(t, g, body, authority)
}

func layoutPerson(t *testing.T, n byte, d testDevice, name string) (nextwire.RosterPerson, []byte) {
	t.Helper()
	leaf := uint64(n)
	p := nextwire.RosterPerson{ID: nextwire.PersonID{n}, Name: name, Rights: []nextwire.RosterRight{nextwire.ReadRight}, Leaf: &leaf, Devices: []nextwire.RosterDevice{{Device: d.id, Approval: nextwire.ApprovalID{n}, State: nextwire.ActiveDevice}}}
	wire, err := nextwire.EncodeRosterPage([]nextwire.RosterPerson{p}, limit)
	if err != nil {
		t.Fatal(err)
	}
	return p, wire
}

func layoutIndex(t *testing.T, entries ...nextwire.RosterRef) []byte {
	t.Helper()
	wire, err := nextwire.EncodeRosterIndex(append([]nextwire.RosterRef{}, entries...), limit)
	if err != nil {
		t.Fatal(err)
	}
	return wire
}

func checkLayout(pin *nexttrust.AnchorProof, index, plain []byte, pages ...nexttrust.SuppliedRosterPage) (*nexttrust.UnauthenticatedRosterLayout, error) {
	return nexttrust.CheckSuppliedRosterLayout(pin, index, plain, pages, limit, limit, limit, limit)
}

func TestSuppliedRosterLayoutExactReferencesAndFences(t *testing.T) {
	t.Parallel()
	d := devices(t, 3)
	r := genesis(t, 1, []nextwire.RootSigner{rootSigner(d[0], false)}, d[0])
	g := grant(t, r, nil, 1, d[1], d[0])
	scope := nextwire.ScopeID{1}
	p, pp := layoutPerson(t, 1, d[1], "A")
	q, qp := layoutPerson(t, 2, d[2], "B")
	pw, pid := layoutPack(t, r.Workspace(), scope, nextwire.RosterPage, 1)
	qw, qid := layoutPack(t, r.Workspace(), scope, nextwire.RosterPage, 2)
	iw, iid := layoutPack(t, r.Workspace(), scope, nextwire.RosterIndex, 3)
	pin := layoutPin(t, r, g, d[1], iid)
	entries := []nextwire.RosterRef{{First: p.ID, Page: pid, Key: []byte{1}}, {First: q.ID, Page: qid, Key: []byte{2}}}
	ip := layoutIndex(t, entries...)
	pages := []nexttrust.SuppliedRosterPage{{PackWire: pw, Plaintext: pp}, {PackWire: qw, Plaintext: qp}}
	proof, err := checkLayout(pin, iw, ip, pages...)
	if err != nil {
		t.Fatal(err)
	}
	want, err := nextwire.RosterCommitment([][]byte{pp, qp}, limit, limit)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := proof.SuppliedCommitment(); err != nil || got != want {
		t.Fatal(got, err)
	}
	if _, err := checkLayout(pin, iw, ip, pages[:1]...); !errors.Is(err, nexttrust.ErrReference) {
		t.Fatal(err)
	}
	if _, err := checkLayout(pin, iw, ip, pages[1], pages[0]); !errors.Is(err, nexttrust.ErrReference) {
		t.Fatal(err)
	}
	other, _ := layoutPack(t, r.Workspace(), scope, nextwire.RosterIndex, 4)
	if _, err := checkLayout(pin, other, ip, pages...); !errors.Is(err, nexttrust.ErrReference) {
		t.Fatal(err)
	}
	entries[1].First[15]++
	if _, err := checkLayout(pin, iw, layoutIndex(t, entries...), pages...); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(err)
	}
	// A different supplied plaintext can be structurally well-formed.
	// The opaque Pack's digest is NOT evidence of plaintext decryption.
	_, different := layoutPerson(t, 2, d[2], "Different")
	pages[1].Plaintext = different
	unbound, err := checkLayout(pin, iw, ip, pages...)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := unbound.SuppliedCommitment(); err != nil || got == want {
		t.Fatal(got, err)
	}
	if _, err := (&nexttrust.UnauthenticatedRosterLayout{}).SuppliedCommitment(); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(err)
	}
}

func TestSuppliedRosterLayoutWrongHeaders(t *testing.T) {
	t.Parallel()
	d := devices(t, 2)
	r := genesis(t, 1, []nextwire.RootSigner{rootSigner(d[0], false)}, d[0])
	g := grant(t, r, nil, 1, d[1], d[0])
	scope := nextwire.ScopeID{1}
	p, pp := layoutPerson(t, 1, d[1], "A")
	for _, tc := range []struct {
		workspace nextwire.WorkspaceID
		scope     nextwire.ScopeID
		kind      nextwire.ContentKind
	}{
		{nextwire.WorkspaceID{2}, scope, nextwire.RosterPage}, {r.Workspace(), nextwire.ScopeID{2}, nextwire.RosterPage}, {r.Workspace(), scope, nextwire.Snapshot},
	} {
		pw, pid := layoutPack(t, tc.workspace, tc.scope, tc.kind, 1)
		iw, iid := layoutPack(t, r.Workspace(), scope, nextwire.RosterIndex, 3)
		pin := layoutPin(t, r, g, d[1], iid)
		ip := layoutIndex(t, nextwire.RosterRef{First: p.ID, Page: pid, Key: []byte{1}})
		if _, err := checkLayout(pin, iw, ip, nexttrust.SuppliedRosterPage{PackWire: pw, Plaintext: pp}); !errors.Is(err, nexttrust.ErrLink) {
			t.Fatal(err)
		}
	}
	iw, iid := layoutPack(t, r.Workspace(), scope, nextwire.RosterPage, 3)
	if _, err := checkLayout(layoutPin(t, r, g, d[1], iid), iw, layoutIndex(t)); !errors.Is(err, nexttrust.ErrLink) {
		t.Fatal(err)
	}
	iw, iid = layoutPack(t, r.Workspace(), scope, nextwire.RosterIndex, 3)
	if _, err := checkLayout(layoutPin(t, r, g, d[1], iid), iw, layoutIndex(t)); err != nil {
		t.Fatal(err)
	}
}
