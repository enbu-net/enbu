package perf

import (
	"crypto/sha512"
	"encoding/hex"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/app/apptest"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/repository"
	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/storage"
)

// Build a signed fixture with all but the final member. The measurement
// therefore isolates admitting one device at size N from reading N successive
// Control snapshots. The application verifies this root through its normal path.
func (w *world) initialize(writers int) {
	workspace, scope := artifact.ID{1}, artifact.ID{2}
	w.loc = app.ArtifactLocation{Storage: "s3://artifact-perf", Workspace: hex.EncodeToString(workspace[:]), Scope: hex.EncodeToString(scope[:])}
	for range writers {
		w.devices = append(w.devices, &app.App{Identities: &apptest.Identities{}, DataDir: w.t.TempDir(), Storage: w.store})
	}
	var principals []repository.Principal
	for i := range w.members - 1 {
		var keys app.IdentityStore = &apptest.Identities{}
		if i < writers-1 {
			keys = w.devices[i].Identities
		}
		device, _, _, err := keys.Create(w.ctx, w.loc.Workspace)
		requireOK(w.t, err)
		p, err := repository.NewPrincipal(device.Signer.Public(), device.Identity.Recipient().String())
		requireOK(w.t, device.Close())
		requireOK(w.t, err)
		principals = append(principals, p)
	}
	admin := principals[0].Device
	slices.SortFunc(principals, func(a, b repository.Principal) int { return artifact.CompareDigest(a.Device, b.Device) })
	root := repository.Control{Workspace: workspace, Parents: []artifact.Digest{}, Members: principals, Policy: policy.DefaultSource(), Grants: []artifact.Digest{}}
	plan := repository.KeyPlan{Workspace: workspace, Scope: scope, Parents: root.Parents}
	for i := range principals {
		p := &principals[i]
		if admin == p.Device {
			root.Bindings = append(root.Bindings, repository.Binding{Device: admin, Role: "admin"})
		}
		root.Bindings = append(root.Bindings, repository.Binding{Device: p.Device, Role: "member"})
		plan.Readers = append(plan.Readers, repository.Reader{Device: p.Device, Recipient: p.Recipient})
	}
	device, err := w.devices[0].Identities.Load(w.ctx, w.loc.Workspace)
	requireOK(w.t, err)
	defer func() { requireOK(w.t, device.Close()) }()
	raw, keyID, err := plan.Rotate(device.Signer)
	requireOK(w.t, err)
	w.publishFixture(storage.ArtifactKeys, keyID, raw)
	root.Spaces = []repository.Space{{Scope: scope, Labels: map[string]string{}, Keys: keyID}}
	wire, id, err := root.Sign(device.Signer)
	requireOK(w.t, err)
	w.publishFixture(storage.ArtifactControl, id, wire)
	w.loc.Genesis = hex.EncodeToString(id[:])
}

// Encode the public wire page table for large fixtures. Check the address
// returned by Sign/Rotate so a format change cannot silently alter the fixture.
func (w *world) publishFixture(kind storage.Kind, id artifact.Digest, raw []byte) {
	if len(raw) > artifact.MaxFrameBytes {
		var table struct {
			_     struct{} `cbor:",toarray"`
			Size  int
			Pages []artifact.Digest
		}
		table.Size = len(raw)
		for page := range slices.Chunk(raw, artifact.MaxFrameBytes) {
			rev := storage.Sum(page)
			requireOK(w.t, w.store.Publish(w.ctx, storage.Object{Kind: storage.ArtifactPage, Rev: rev, Head: page}))
			table.Pages = append(table.Pages, sha512.Sum384(page))
		}
		var err error
		raw, err = artifact.EncodeFrame(&table)
		requireOK(w.t, err)
	}
	rev := storage.Sum(raw)
	if rev.Encoded() != hex.EncodeToString(id[:]) {
		w.t.Fatal("fixture address mismatch")
	}
	requireOK(w.t, w.store.Publish(w.ctx, storage.Object{Kind: kind, Rev: rev, Head: raw}))
}

func requireOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
