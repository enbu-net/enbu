package repository

import (
	"context"
	"crypto/sha512"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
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
	if len(frame) <= artifact.MaxFrameBytes {
		return frame
	}
	table := pageTable{Size: len(frame)}
	for page := range slices.Chunk(frame, artifact.MaxFrameBytes) {
		table.Pages = append(table.Pages, sha512.Sum384(page))
	}
	raw, _ := artifact.EncodeFrame(&table) // bounded to 32 fixed-size entries
	return raw
}

func publishManagement(ctx context.Context, s storage.Store, kind storage.Kind, id artifact.Digest, frame []byte) error {
	if len(frame) > maxManagementBytes {
		return artifact.ErrInvalid
	}
	root := statementRoot(frame)
	if sha512.Sum384(root) != id {
		return artifact.ErrInvalid
	}
	if len(frame) > artifact.MaxFrameBytes {
		for page := range slices.Chunk(frame, artifact.MaxFrameBytes) {
			if err := s.Publish(ctx, storage.Object{Kind: storage.ArtifactPage, Rev: storage.Sum(page), Head: page}); err != nil {
				return err
			}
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
	result := make([]byte, 0, table.Size)
	for _, ref := range table.Pages {
		page, err := s.FetchHead(ctx, storage.ArtifactPage, address(ref))
		if err != nil {
			return nil, err
		}
		if err := checkManagementFrame(page, storage.ArtifactPage, ref); err != nil {
			return nil, err
		}
		if len(page) != min(artifact.MaxFrameBytes, table.Size-len(result)) {
			return nil, artifact.ErrInvalid
		}
		result = append(result, page...)
	}
	reads.remember(key, result)
	return result, nil
}

// VerifyStagedControl checks an unpublished management draft against the
// current, verified parents before retrying its publication.
func (r *Repository) VerifyStagedControl(ctx context.Context, stage storage.Store, current *Controls, scope artifact.ID, root, author artifact.Digest) error {
	frame, err := fetchManagement(ctx, stage, storage.ArtifactControl, root)
	if err != nil {
		return err
	}
	draft, err := parseControl(frame, root)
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
