package repository

import (
	"context"
	"crypto/sha512"
	"slices"
	"sync"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
)

// Control and Keys have bounded logical sizes. Their physical objects use the
// same one MiB budget as small statements. A page table is itself addressed
// by digest, so names, byte order, count and length are bound before parsing.
const maxManagementBytes = 32 << 20

type pageTable struct {
	_     struct{} `cbor:",toarray"`
	Size  int
	Pages []artifact.Digest
}

func statementLimit(v any) int {
	switch v.(type) {
	case *Control, *keys:
		return maxManagementBytes
	default:
		return artifact.MaxFrameBytes
	}
}

func statementRoot(frame []byte) []byte {
	root, _ := statementPages(frame)
	return root
}

// statementPages computes the exact ordered page addresses once. Publishing
// uses these same addresses; each backend still validates its object bytes.
func statementPages(frame []byte) ([]byte, []artifact.Digest) {
	if len(frame) <= artifact.MaxFrameBytes {
		return frame, nil
	}
	table := pageTable{Size: len(frame), Pages: make([]artifact.Digest, 0, (len(frame)-1)/artifact.MaxFrameBytes+1)}
	for page := range slices.Chunk(frame, artifact.MaxFrameBytes) {
		table.Pages = append(table.Pages, sha512.Sum384(page))
	}
	raw, _ := artifact.EncodeFrame(&table) // bounded to 32 fixed-size entries
	return raw, table.Pages
}

func publishManagement(ctx context.Context, s storage.Store, kind storage.Kind, id artifact.Digest, frame []byte) error {
	if len(frame) > maxManagementBytes {
		return artifact.ErrInvalid
	}
	root, pages := statementPages(frame)
	if sha512.Sum384(root) != id {
		return artifact.ErrInvalid
	}
	for i, rev := range pages {
		lo := i * artifact.MaxFrameBytes
		hi := min(lo+artifact.MaxFrameBytes, len(frame))
		if err := s.Publish(ctx, storage.Object{Kind: storage.ArtifactPage, Rev: address(rev), Head: frame[lo:hi]}); err != nil {
			return err
		}
	}
	return s.Publish(ctx, storage.Object{Kind: kind, Rev: address(id), Head: root})
}

func fetchManagement(ctx context.Context, s storage.Store, kind storage.Kind, id artifact.Digest) ([]byte, error) {
	raw, err := s.FetchHead(ctx, kind, address(id))
	if err != nil {
		return nil, err
	}
	if err := checkManagementFrame(raw, kind, id); err != nil {
		return nil, err
	}
	// Both encodings are two-element arrays. Only a table starts with a uint.
	if len(raw) < 2 || raw[0] != 0x82 || raw[1]>>5 != 0 {
		return raw, nil
	}
	var table pageTable
	if err := artifact.DecodeFrame(raw, &table); err != nil {
		return nil, err
	}
	if table.Size <= artifact.MaxFrameBytes || table.Size > maxManagementBytes || len(table.Pages) != (table.Size+artifact.MaxFrameBytes-1)/artifact.MaxFrameBytes {
		return nil, artifact.ErrInvalid
	}
	// The freshly checked root binds the complete ordered table. Reuse only
	// the bytes assembled from that exact table, never a previous decision.
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	reads, _ := ctx.Value(managementReadKey{}).(*managementReads)
	key := managementRef{kind: kind, id: id}
	if cached := reads.lookup(key); cached != nil {
		return cached, nil
	}
	result, err := fetchManagementPages(ctx, s, &table)
	if err != nil {
		return nil, err
	}
	reads.remember(key, result)
	return result, nil
}

// Only immutable, independently addressed pages are read concurrently.
// The first read can establish the registry's dependency locator; subsequent
// reads use bounded waves, preserving page order, individual digest/length
// checks and the first error in table order. No partial result is cached.
func fetchManagementPages(ctx context.Context, s storage.Store, table *pageTable) ([]byte, error) {
	result := make([]byte, table.Size)
	if err := fetchManagementPage(ctx, s, table.Pages[0], result[:artifact.MaxFrameBytes]); err != nil {
		return nil, err
	}
	const width = 4
	for start := 1; start < len(table.Pages); start += width {
		end := min(start+width, len(table.Pages))
		var wg sync.WaitGroup
		var errs [width]error
		for i := start; i < end; i++ {
			wg.Go(func() {
				lo := i * artifact.MaxFrameBytes
				hi := min(lo+artifact.MaxFrameBytes, len(result))
				errs[i-start] = fetchManagementPage(ctx, s, table.Pages[i], result[lo:hi])
			})
		}
		wg.Wait()
		for _, err := range errs[:end-start] {
			if err != nil {
				return nil, err
			}
		}
	}
	return result, nil
}

func fetchManagementPage(ctx context.Context, s storage.Store, ref artifact.Digest, dst []byte) error {
	page, err := s.FetchHead(ctx, storage.ArtifactPage, address(ref))
	if err != nil {
		return err
	}
	if err := checkManagementFrame(page, storage.ArtifactPage, ref); err != nil {
		return err
	}
	if len(page) != len(dst) {
		return artifact.ErrInvalid
	}
	copy(dst, page)
	return nil
}

// fetchControlDraft binds the complete ordered canonical page table and every
// assembled page before decoding. A frame larger than MaxFrameBytes can only
// come from those checked pages (or an owned copy of them). Hashing the same
// pages again would construct the exact same canonical table and address.
// Keep the raw-frame check for an unpaged or caller-supplied Control.
func fetchControlDraft(ctx context.Context, s storage.Store, id artifact.Digest) (*controlDraft, error) {
	frame, err := fetchManagement(ctx, s, storage.ArtifactControl, id)
	if err != nil {
		return nil, err
	}
	if len(frame) <= artifact.MaxFrameBytes {
		return parseControl(frame, id)
	}
	return decodeControl(frame, id)
}

// fetchKeys is the only alternate address-verification path for Keys. A paged
// frame from fetchManagement has its canonical ordered table, individual
// page addresses and lengths checked before assembly (including cache hits).
// Unpaged and caller-supplied frames keep verify's raw-frame address check.
func (p *KeyPlan) fetchKeys(ctx context.Context, s storage.Store, id artifact.Digest, manager signing.PublicKey) (*keys, error) {
	frame, err := fetchManagement(ctx, s, storage.ArtifactKeys, id)
	if err != nil {
		return nil, err
	}
	if len(frame) <= artifact.MaxFrameBytes {
		return p.verify(frame, id, manager)
	}
	var k keys
	if err := verifyAddressedStatement(frame, manager, &k, maxManagementBytes); err != nil {
		return nil, err
	}
	return p.validateKeys(&k, manager)
}

// VerifyStagedControl checks an unpublished management draft against the
// current, verified parents before retrying its publication.
func (r *Repository) VerifyStagedControl(ctx context.Context, stage storage.Store, current *Controls, scope artifact.ID, root, author artifact.Digest) error {
	draft, err := fetchControlDraft(ctx, stage, root)
	if err != nil {
		return err
	}
	if draft.body.Author != author {
		return artifact.ErrAuthority
	}
	if !slices.Equal(draft.body.Parents, current.Heads()) {
		return artifact.ErrControlFork
	}
	parents, err := current.mutationParents(scope, &draft.body)
	if err != nil {
		return err
	}
	_, err = draft.verify(ctx, r.Genesis, parents)
	return err
}

// Transport failures do not establish what the addressed bytes contain.
// Once the digest matches, a format violation only invalidates this record.
func checkManagementFrame(raw []byte, kind storage.Kind, id artifact.Digest) error {
	if int64(len(raw)) > kind.HeadLimit() {
		return storage.ErrTooLarge
	}
	if sha512.Sum384(raw) != id {
		return storage.ErrCorrupt
	}
	if len(raw) > artifact.MaxFrameBytes {
		return artifact.ErrInvalid
	}
	return nil
}
