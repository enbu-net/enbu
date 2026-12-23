package repository

import (
	"bytes"
	"io"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func testReader(tb testing.TB, device artifact.Digest) (Reader, *age.KeyPair) {
	tb.Helper()
	key, err := age.GenerateKeyPair()
	if err != nil {
		tb.Fatal(err)
	}
	return Reader{Device: device, Recipient: key.PublicKey}, key
}

func TestAdmissionAndExplicitHistory(t *testing.T) {
	t.Parallel()
	signer, err := signing.NewSoftwareSigner(make([]byte, signing.SoftwareSeedSize))
	if err != nil {
		t.Fatal(err)
	}
	defer signer.Close()
	managerID, err := authorID(signer.Public())
	if err != nil {
		t.Fatal(err)
	}
	admin, adminAge := testReader(t, managerID)
	member, memberAge := testReader(t, artifact.Digest{7})
	plan := KeyPlan{Workspace: artifact.ID{1}, Scope: artifact.ID{2}, Parents: []artifact.Digest{}, Readers: []Reader{admin}}
	oldFrame, oldID, err := plan.Rotate(signer)
	if err != nil {
		t.Fatal(err)
	}
	old, err := plan.Open(oldFrame, oldID, signer.Public(), admin.Device, adminAge.Identity)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := plan.Open(oldFrame, oldID, signer.Public(), member.Device, memberAge.Identity); err == nil {
		t.Fatal("unlisted device received old key")
	}
	descriptor, err := plan.Describe(oldFrame, oldID, signer.Public())
	if err != nil || descriptor.Identity != nil {
		t.Fatal("public epoch", err)
	}
	s := storagetest.NewMemory()
	previous, err := old.StoreBlob(t.Context(), s, bytes.NewReader([]byte("old value")))
	if err != nil {
		t.Fatal(err)
	}
	control := artifact.Digest{12}
	plan.Parents = []artifact.Digest{control}
	plan.Readers = append(plan.Readers, member)
	slices.SortFunc(plan.Readers, func(a, b Reader) int { return bytes.Compare(a.Device[:], b.Device[:]) })
	nextFrame, nextID, err := plan.Rotate(signer)
	if err != nil {
		t.Fatal(err)
	}
	current, err := plan.Open(nextFrame, nextID, signer.Public(), member.Device, memberAge.Identity)
	if err != nil || current.Recipient == old.Recipient {
		t.Fatalf("rotation: %v", err)
	}
	if err := current.LoadBlob(t.Context(), s, previous, io.Discard); err == nil {
		t.Fatal("join exposed prior material")
	}
	checkHistoryGrant(t, old, descriptor, current, member, memberAge, signer, control, s, previous)
}

func checkHistoryGrant(t *testing.T, old, descriptor, current *Epoch, member Reader, memberAge *age.KeyPair, signer signing.Signer, control artifact.Digest, s *storagetest.Memory, ref *artifact.BlobReference) {
	t.Helper()
	grant, id, err := old.GrantHistory(control, member, signer)
	if err != nil {
		t.Fatal(err)
	}
	key, err := descriptor.OpenHistory(grant, id, control, member.Device, signer.Public(), memberAge.Identity)
	if err != nil {
		t.Fatal(err)
	}
	if err := key.LoadBlob(t.Context(), s, ref, io.Discard); err != nil {
		t.Fatal(err)
	}
	if _, err := descriptor.OpenHistory(grant, id, artifact.Digest{}, member.Device, signer.Public(), memberAge.Identity); err == nil {
		t.Fatal("grant used outside approving transition")
	}
	if _, err := current.OpenHistory(grant, id, control, member.Device, signer.Public(), memberAge.Identity); err == nil {
		t.Fatal("grant applied to another epoch")
	}
}
