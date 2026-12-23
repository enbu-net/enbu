package repository

import (
	"bytes"
	"context"
	"crypto/sha512"
	"encoding/binary"
	"errors"
	"reflect"
	"slices"
	"testing"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/opencontainers/go-digest"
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

func thousandReaderKeys(tb testing.TB) (KeyPlan, []byte, artifact.Digest, signing.PublicKey, artifact.Digest, *age.KeyPair) {
	tb.Helper()
	signer, err := signing.NewSoftwareSigner(make([]byte, signing.SoftwareSeedSize))
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { signer.Close() })
	manager, err := authorID(signer.Public())
	if err != nil {
		tb.Fatal(err)
	}
	first, pair := testReader(tb, manager)
	plan := KeyPlan{Parents: []artifact.Digest{}, Readers: []Reader{first}}
	for i := 1; i < 1000; i++ {
		var device artifact.Digest
		binary.BigEndian.PutUint64(device[:8], uint64(i))
		plan.Readers = append(plan.Readers, Reader{Device: device, Recipient: first.Recipient})
	}
	slices.SortFunc(plan.Readers, func(a, b Reader) int { return artifact.CompareDigest(a.Device, b.Device) })
	raw, id, err := plan.Rotate(signer)
	if err != nil || len(raw) <= artifact.MaxFrameBytes {
		tb.Fatal(len(raw), err)
	}
	return plan, raw, id, signer.Public(), manager, pair
}

func TestArtifactThousandReaders(t *testing.T) {
	t.Parallel()
	plan, raw, id, key, manager, pair := thousandReaderKeys(t)
	ctx := t.Context()
	store := storagetest.NewMemory()
	if err := publishManagement(ctx, store, storage.ArtifactKeys, id, raw); err != nil {
		t.Fatal(err)
	}
	frame, err := fetchManagement(ctx, store, storage.ArtifactKeys, id)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := plan.Open(frame, id, key, manager, pair.Identity); err != nil {
		t.Fatal(err)
	}
	want, err := plan.verify(raw, id, key)
	if err != nil {
		t.Fatal(err)
	}
	cached := WithManagementReads(ctx)
	for range 2 {
		got, err := plan.fetchKeys(cached, store, id, key)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatal("verified paged keys differ", err)
		}
		if _, err := got.open(id, manager, pair.Identity); err != nil {
			t.Fatal(err)
		}
	}
	wrong := id
	wrong[0] ^= 1
	if _, err := plan.verify(raw, wrong, key); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal("raw keys accepted wrong root", err)
	}
	if _, err := plan.fetchKeys(cached, store, wrong, key); !errors.Is(err, storage.ErrNotFound) {
		t.Fatal("fetched keys accepted wrong root", err)
	}
	for _, corrupt := range []storage.Kind{storage.ArtifactKeys, storage.ArtifactPage} {
		tampered := storagetest.Wrap(store, storagetest.Hooks{
			FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, rev digest.Digest) ([]byte, error) {
				head, err := next.FetchHead(ctx, kind, rev)
				if err == nil && kind == corrupt {
					head[0] ^= 1
				}
				return head, err
			},
		})
		if _, err := plan.fetchKeys(ctx, tampered, id, key); !errors.Is(err, storage.ErrCorrupt) {
			t.Fatal("wrong addressed bytes reached keys decoder", corrupt, err)
		}
	}
	// A validly addressed frame with the wrong signer must still be refused.
	other, err := signing.NewSoftwareSigner(bytes.Repeat([]byte{1}, signing.SoftwareSeedSize))
	if err != nil {
		t.Fatal(err)
	}
	defer other.Close()
	if _, err := plan.fetchKeys(cached, store, id, other.Public()); err == nil {
		t.Fatal("wrong signer accepted")
	}
}

func BenchmarkPagedKeysDecode(b *testing.B) {
	plan, raw, id, key, _, _ := thousandReaderKeys(b)
	ctx := WithManagementReads(b.Context())
	store := storagetest.NewMemory()
	if err := publishManagement(ctx, store, storage.ArtifactKeys, id, raw); err != nil {
		b.Fatal(err)
	}
	if _, err := fetchManagement(ctx, store, storage.ArtifactKeys, id); err != nil {
		b.Fatal(err)
	}
	for _, checked := range []bool{false, true} {
		name := "Rehash"
		if checked {
			name = "VerifiedPages"
		}
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(raw)))
			for b.Loop() {
				if checked {
					if _, err := plan.fetchKeys(ctx, store, id, key); err != nil {
						b.Fatal(err)
					}
				} else {
					frame, err := fetchManagement(ctx, store, storage.ArtifactKeys, id)
					if err != nil {
						b.Fatal(err)
					}
					if _, err := plan.verify(frame, id, key); err != nil {
						b.Fatal(err)
					}
				}
			}
		})
	}
}

func thousandMemberControl(tb testing.TB) ([]byte, artifact.Digest, signing.PublicKey) {
	tb.Helper()
	signer, err := signing.NewSoftwareSigner(make([]byte, signing.SoftwareSeedSize))
	if err != nil {
		tb.Fatal(err)
	}
	tb.Cleanup(func() { signer.Close() })
	author, err := authorID(signer.Public())
	if err != nil {
		tb.Fatal(err)
	}
	c := Control{Workspace: artifact.ID{1}, Parents: []artifact.Digest{}, Grants: []artifact.Digest{}, Bindings: []Binding{{Device: author, Role: "admin"}}, Policy: policy.DefaultSource(), Spaces: []Space{}}
	for i := range 1000 {
		var seed [signing.SoftwareSeedSize]byte
		binary.BigEndian.PutUint64(seed[:8], uint64(i))
		member, err := signing.NewSoftwareSigner(seed[:])
		if err != nil {
			tb.Fatal(err)
		}
		reader, _ := testReader(tb, artifact.Digest{})
		p, err := NewPrincipal(member.Public(), reader.Recipient)
		member.Close()
		if err != nil {
			tb.Fatal(err)
		}
		c.Members = append(c.Members, p)
	}
	slices.SortFunc(c.Members, func(a, b Principal) int { return artifact.CompareDigest(a.Device, b.Device) })
	wire, id, err := c.Sign(signer)
	if err != nil || len(wire) <= artifact.MaxFrameBytes {
		tb.Fatal(err, len(wire))
	}
	return wire, id, signer.Public()
}

func TestArtifactThousandMemberControl(t *testing.T) {
	t.Parallel()
	wire, id, key := thousandMemberControl(t)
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
	wrong := id
	wrong[0] ^= 1
	if _, err := parseControl(raw, wrong); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal("raw parser accepted a different address", err)
	}
	if err := signing.Verify(key, signatureDomain, draft.envelope.Body, draft.envelope.Signature); err != nil {
		t.Fatal(err)
	}
	checkFetchedControlDraft(t, ctx, store, draft)
	pageID := storage.Sum(wire[:artifact.MaxFrameBytes])
	if err := store.Delete(ctx, storage.ArtifactPage, pageID); err != nil {
		t.Fatal(err)
	}
	if _, err := fetchManagement(ctx, store, storage.ArtifactControl, id); err == nil {
		t.Fatal("accepted a partial roster")
	}
	if _, err := fetchControlDraft(ctx, store, id); !errors.Is(err, storage.ErrNotFound) {
		t.Fatal("draft accepted a partial roster", err)
	}
}

// A paged draft must match the raw checked parser, including cached pages;
// a store which returns wrong bytes for a root or page cannot reach decoding.
func checkFetchedControlDraft(t *testing.T, ctx context.Context, store storage.Store, raw *controlDraft) {
	t.Helper()
	cached := WithManagementReads(ctx)
	for range 2 {
		got, err := fetchControlDraft(cached, store, raw.id)
		if err != nil || got.id != raw.id || !bytes.Equal(got.envelope.Body, raw.envelope.Body) ||
			!bytes.Equal(got.envelope.Signature, raw.envelope.Signature) || len(got.body.Members) != len(raw.body.Members) {
			t.Fatal("fetched draft differs from raw", err)
		}
	}
	for _, corrupt := range []storage.Kind{storage.ArtifactControl, storage.ArtifactPage} {
		tampered := storagetest.Wrap(store, storagetest.Hooks{
			FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, rev digest.Digest) ([]byte, error) {
				head, err := next.FetchHead(ctx, kind, rev)
				if err == nil && kind == corrupt {
					head[0] ^= 1
				}
				return head, err
			},
		})
		if _, err := fetchControlDraft(ctx, tampered, raw.id); !errors.Is(err, storage.ErrCorrupt) {
			t.Fatal("wrong addressed bytes reached decoding", corrupt, err)
		}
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

// Both paths retrieve and decode the exact same cached paged Control. The
// baseline recomputes its page-table address, the candidate uses the verified
// table from fetchManagement. Neither benchmark includes signature approval.
func BenchmarkPagedControlDecode(b *testing.B) {
	wire, id, _ := thousandMemberControl(b)
	store := storagetest.NewMemory()
	ctx := WithManagementReads(b.Context())
	if err := publishManagement(ctx, store, storage.ArtifactControl, id, wire); err != nil {
		b.Fatal(err)
	}
	if _, err := fetchManagement(ctx, store, storage.ArtifactControl, id); err != nil {
		b.Fatal(err)
	}
	for _, checked := range []bool{false, true} {
		name := "Rehash"
		if checked {
			name = "VerifiedPages"
		}
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(wire)))
			for b.Loop() {
				if checked {
					if _, err := fetchControlDraft(ctx, store, id); err != nil {
						b.Fatal(err)
					}
				} else {
					frame, err := fetchManagement(ctx, store, storage.ArtifactControl, id)
					if err != nil {
						b.Fatal(err)
					}
					if _, err := parseControl(frame, id); err != nil {
						b.Fatal(err)
					}
				}
			}
		})
	}
}
