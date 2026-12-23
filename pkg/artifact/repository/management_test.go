package repository

import (
	"bytes"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
)

func TestArtifactManagementPages(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	store := storagetest.NewMemory()
	for _, size := range []int{artifact.MaxFrameBytes - 1, artifact.MaxFrameBytes, artifact.MaxFrameBytes + 1, 3*artifact.MaxFrameBytes + 7} {
		frame := bytes.Repeat([]byte{1}, size)
		id := sha512.Sum384(statementRoot(frame))
		if err := publishManagement(ctx, store, storage.ArtifactControl, id, frame); err != nil {
			t.Fatal(err)
		}
		got, err := fetchManagement(ctx, store, storage.ArtifactControl, id)
		if err != nil || !bytes.Equal(frame, got) {
			t.Fatal(size, err)
		}
	}
}

func TestManagementPublishesPreciselyTheOrderedPageAddresses(t *testing.T) {
	t.Parallel()
	frame := bytes.Repeat([]byte{1}, artifact.MaxFrameBytes*2+7)
	frame[artifact.MaxFrameBytes] = 2
	frame[artifact.MaxFrameBytes*2] = 3
	pages := []artifact.Digest{
		sha512.Sum384(frame[:artifact.MaxFrameBytes]),
		sha512.Sum384(frame[artifact.MaxFrameBytes : 2*artifact.MaxFrameBytes]),
		sha512.Sum384(frame[2*artifact.MaxFrameBytes:]),
	}
	root, err := artifact.EncodeFrame(&pageTable{Size: len(frame), Pages: pages})
	if err != nil {
		t.Fatal(err)
	}
	id := sha512.Sum384(root)
	store := storagetest.NewMemory()
	wrong := id
	wrong[0] ^= 1
	if err := publishManagement(t.Context(), store, storage.ArtifactControl, wrong, frame); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatalf("wrong root: %v", err)
	}
	if got, err := store.Discover(t.Context(), storage.ArtifactPage); err != nil || len(got) != 0 {
		t.Fatalf("rejected root wrote pages: %v, %v", got, err)
	}
	if err := publishManagement(t.Context(), store, storage.ArtifactControl, id, frame); err != nil {
		t.Fatal(err)
	}
	got, err := store.FetchHead(t.Context(), storage.ArtifactControl, address(id))
	if err != nil || !bytes.Equal(got, root) {
		t.Fatalf("root: %v", err)
	}
	for i, page := range pages {
		got, err := store.FetchHead(t.Context(), storage.ArtifactPage, address(page))
		if err != nil || !bytes.Equal(got, frame[i*artifact.MaxFrameBytes:min((i+1)*artifact.MaxFrameBytes, len(frame))]) {
			t.Fatalf("page %d: %v", i, err)
		}
	}
}

func TestArtifactThousandReaders(t *testing.T) {
	t.Parallel()
	signer, err := signing.NewSoftwareSigner(make([]byte, signing.SoftwareSeedSize))
	if err != nil {
		t.Fatal(err)
	}
	defer signer.Close()
	manager, err := authorID(signer.Public())
	if err != nil {
		t.Fatal(err)
	}
	first, pair := testReader(t, manager)
	plan := KeyPlan{Parents: []artifact.Digest{}, Readers: []Reader{first}}
	for i := 1; i < 1000; i++ {
		var device artifact.Digest
		binary.BigEndian.PutUint64(device[:8], uint64(i))
		plan.Readers = append(plan.Readers, Reader{Device: device, Recipient: first.Recipient})
	}
	slices.SortFunc(plan.Readers, func(a, b Reader) int { return artifact.CompareDigest(a.Device, b.Device) })
	raw, id, err := plan.Rotate(signer)
	if err != nil || len(raw) <= artifact.MaxFrameBytes {
		t.Fatal(len(raw), err)
	}
	ctx := t.Context()
	store := storagetest.NewMemory()
	if err := publishManagement(ctx, store, storage.ArtifactKeys, id, raw); err != nil {
		t.Fatal(err)
	}
	frame, err := fetchManagement(ctx, store, storage.ArtifactKeys, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := plan.Open(frame, id, signer.Public(), manager, pair.Identity); err != nil {
		t.Fatal(err)
	}
}

func TestArtifactThousandMemberControl(t *testing.T) {
	t.Parallel()
	signer, err := signing.NewSoftwareSigner(make([]byte, signing.SoftwareSeedSize))
	if err != nil {
		t.Fatal(err)
	}
	defer signer.Close()
	author, err := authorID(signer.Public())
	if err != nil {
		t.Fatal(err)
	}
	c := Control{Workspace: artifact.ID{1}, Parents: []artifact.Digest{}, Grants: []artifact.Digest{}, Bindings: []Binding{{Device: author, Role: "admin"}}, Policy: policy.DefaultSource(), Spaces: []Space{}}
	for i := range 1000 {
		var seed [signing.SoftwareSeedSize]byte
		binary.BigEndian.PutUint64(seed[:8], uint64(i))
		member, err := signing.NewSoftwareSigner(seed[:])
		if err != nil {
			t.Fatal(err)
		}
		reader, _ := testReader(t, artifact.Digest{})
		p, err := NewPrincipal(member.Public(), reader.Recipient)
		member.Close()
		if err != nil {
			t.Fatal(err)
		}
		c.Members = append(c.Members, p)
	}
	slices.SortFunc(c.Members, func(a, b Principal) int { return artifact.CompareDigest(a.Device, b.Device) })
	wire, id, err := c.Sign(signer)
	if err != nil || len(wire) <= artifact.MaxFrameBytes {
		t.Fatal(err, len(wire))
	}
	store := storagetest.NewMemory()
	ctx := t.Context()
	if err := publishManagement(ctx, store, storage.ArtifactControl, id, wire); err != nil {
		t.Fatal(err)
	}
	raw, err := fetchManagement(ctx, store, storage.ArtifactControl, id)
	if err != nil {
		t.Fatal(err)
	}
	draft, err := parseControl(raw, id)
	if err != nil || len(draft.body.Members) != 1000 {
		t.Fatal(err)
	}
	if err := signing.Verify(signer.Public(), signatureDomain, draft.envelope.Body, draft.envelope.Signature); err != nil {
		t.Fatal(err)
	}
	pageID := storage.Sum(wire[:artifact.MaxFrameBytes])
	if err := store.Delete(ctx, storage.ArtifactPage, pageID); err != nil {
		t.Fatal(err)
	}
	if _, err := fetchManagement(ctx, store, storage.ArtifactControl, id); err == nil {
		t.Fatal("accepted a partial roster")
	}
}

// These byte slices exercise framing only: a transport failure must not be
// mistaken for a conclusive format failure at the addressed digest.
func TestManagementFrameLengthErrorClassification(t *testing.T) {
	t.Parallel()
	for _, kind := range []storage.Kind{storage.ArtifactControl, storage.ArtifactKeys, storage.ArtifactPage} {
		outsideFormat := make([]byte, artifact.MaxFrameBytes+1)
		maximum := outsideFormat[:artifact.MaxFrameBytes]
		if err := checkManagementFrame(maximum, kind, sha512.Sum384(maximum)); err != nil {
			t.Fatalf("%s: rejected exact frame limit: %v", kind, err)
		}
		if err := checkManagementFrame(outsideFormat, kind, sha512.Sum384(outsideFormat)); !errors.Is(err, artifact.ErrInvalid) || !skippableControl(err) {
			t.Fatalf("%s: expected definitive format failure: %v", kind, err)
		}
		if err := checkManagementFrame(outsideFormat, kind, sha512.Sum384(maximum)); !errors.Is(err, storage.ErrCorrupt) || skippableControl(err) {
			t.Fatalf("%s: expected hard integrity failure: %v", kind, err)
		}
		outsideTransport := make([]byte, int(kind.HeadLimit())+1)
		if err := checkManagementFrame(outsideTransport, kind, sha512.Sum384(outsideTransport)); !errors.Is(err, storage.ErrTooLarge) || skippableControl(err) {
			t.Fatalf("%s: expected hard limit failure: %v", kind, err)
		}
	}
}
