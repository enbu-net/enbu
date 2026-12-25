package nextwire

import (
	"errors"
	"slices"
	"unicode/utf8"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/fxamacker/cbor/v2"
)

type ArtifactID artifact.ID

type VersionID struct {
	_        struct{} `cbor:",toarray"`
	Commit   StatementID
	Artifact ArtifactID
}

type MergeKind string

const (
	MergeOpaque        MergeKind = "opaque"
	MergeText          MergeKind = "text"
	MergeDotenv        MergeKind = "dotenv"
	MaterialChunkBytes uint64    = 4 << 20
)

type Metadata struct {
	_           struct{} `cbor:",toarray"`
	Name        string
	MediaType   string
	Merge       MergeKind
	Tags        []string
	Annotations map[string]string
}

type ArtifactMaterial struct {
	Inline []byte
	Blob   *BlobMaterial
}

type BlobMaterial struct {
	Size   uint64
	SHA384 artifact.Digest
	DEK    []byte
	Chunks []ObjectID
}

type ArtifactValue struct {
	Metadata Metadata
	Material ArtifactMaterial
}

type inlineMaterialWire struct {
	_    struct{} `cbor:",toarray"`
	Kind uint64
	Data []byte
}

type blobMaterialWire struct {
	_      struct{} `cbor:",toarray"`
	Kind   uint64
	Size   uint64
	SHA384 artifact.Digest
	DEK    []byte
	Chunks []ObjectID
}

type artifactValueWire struct {
	_        struct{} `cbor:",toarray"`
	Metadata Metadata
	Material cbor.RawMessage
}

// payloadCounter limits aggregate dynamic list/map entries and lower-bound
// bytes before output allocation. Exact final encoded bytes are checked by
// the canonical encoder. Each nested fixed record is counted by its
// containing entry; strings/opaque bytes count against bytes. Counts are
// local work budgets, not normative protocol cardinalities.
type payloadCounter struct{ items, bytes int }

func newPayloadCounter(b PayloadBudget) *payloadCounter {
	return &payloadCounter{items: b.MaxItems, bytes: b.MaxBytes}
}
func (c *payloadCounter) takeItems(n int) bool {
	if n < 0 || n > c.items {
		return false
	}
	c.items -= n
	return true
}
func (c *payloadCounter) takeBytes(n int) bool {
	if n < 0 || n > c.bytes {
		return false
	}
	c.bytes -= n
	return true
}
func (c *payloadCounter) takeFixedBytes(n, size int) bool {
	if c.bytes < 0 || n < 0 || n > c.bytes/size {
		return false
	}
	c.bytes -= n * size
	return true
}

func (m *Metadata) check(c *payloadCounter) error {
	if m.Tags == nil || m.Annotations == nil || (m.Merge != MergeOpaque && m.Merge != MergeText && m.Merge != MergeDotenv) {
		return artifact.ErrInvalid
	}
	if !c.takeBytes(len(m.Name)) || !c.takeBytes(len(m.MediaType)) || !c.takeItems(len(m.Tags)) || !c.takeItems(len(m.Annotations)) {
		return ErrPayloadBudget
	}
	if !utf8.ValidString(m.Name) || !utf8.ValidString(m.MediaType) {
		return artifact.ErrInvalid
	}
	for _, tag := range m.Tags {
		if !c.takeBytes(len(tag)) {
			return ErrPayloadBudget
		}
		if !utf8.ValidString(tag) {
			return artifact.ErrInvalid
		}
	}
	for k, v := range m.Annotations {
		if !c.takeBytes(len(k)) || !c.takeBytes(len(v)) {
			return ErrPayloadBudget
		}
		if !utf8.ValidString(k) || !utf8.ValidString(v) {
			return artifact.ErrInvalid
		}
	}
	return nil
}

func (m *ArtifactMaterial) check(c *payloadCounter) error {
	if (m.Inline == nil) == (m.Blob == nil) {
		return artifact.ErrInvalid
	}
	if m.Inline != nil {
		if !c.takeBytes(len(m.Inline)) {
			return ErrPayloadBudget
		}
		return nil
	}
	b := m.Blob
	// The empty value must be inline. 1+(size-1)/chunk is safe for all
	// nonzero uint64 sizes; compare without allocating from declared size.
	if b.Size == 0 || len(b.DEK) == 0 || uint64(len(b.Chunks)) != 1+(b.Size-1)/MaterialChunkBytes {
		return artifact.ErrInvalid
	}
	// Repeated digests are deliberately valid; each occurrence occupies
	// one chunk position. Actual chunk authentication and full content digest are checked
	// by a later material verifier.
	if !c.takeItems(len(b.Chunks)) || !c.takeBytes(len(b.DEK)) || !c.takeFixedBytes(len(b.Chunks), 50) {
		return ErrPayloadBudget
	}
	// A repeated final digest is impossible when the final plaintext
	// is shorter than a full chunk and that same object is also needed
	// at a full-size position. Do not reject legitimate full/full reuse.
	if b.Size%MaterialChunkBytes != 0 && len(b.Chunks) > 1 {
		tail := b.Chunks[len(b.Chunks)-1]
		if slices.Contains(b.Chunks[:len(b.Chunks)-1], tail) {
			return artifact.ErrInvalid
		}
	}
	return nil
}

func (v *ArtifactValue) check(c *payloadCounter) error {
	if v == nil {
		return artifact.ErrInvalid
	}
	if err := v.Metadata.check(c); err != nil {
		return err
	}
	return v.Material.check(c)
}

func encodeArtifactValue(v *ArtifactValue, budget PayloadBudget) (*artifactValueWire, error) {
	if v == nil {
		return nil, artifact.ErrInvalid
	}
	var material []byte
	var err error
	if v.Material.Inline != nil {
		material, err = artifact.EncodeBounded(&inlineMaterialWire{Data: v.Material.Inline}, budget.MaxBytes)
	} else {
		b := v.Material.Blob
		material, err = artifact.EncodeBounded(&blobMaterialWire{Kind: 1, Size: b.Size, SHA384: b.SHA384, DEK: b.DEK, Chunks: b.Chunks}, budget.MaxBytes)
	}
	if err != nil {
		return nil, ErrPayloadBudget
	}
	return &artifactValueWire{Metadata: v.Metadata, Material: material}, nil
}

func decodeArtifactValue(w *artifactValueWire, budget PayloadBudget) (*ArtifactValue, error) {
	if w == nil {
		return nil, artifact.ErrInvalid
	}
	var inline inlineMaterialWire
	inlineErr := decodeBudgetedPayload(w.Material, &inline, budget, len(w.Material))
	if inlineErr == nil && inline.Kind == 0 && inline.Data != nil {
		return &ArtifactValue{Metadata: w.Metadata, Material: ArtifactMaterial{Inline: inline.Data}}, nil
	}
	var blob blobMaterialWire
	blobErr := decodeBudgetedPayload(w.Material, &blob, budget, len(w.Material))
	if blobErr == nil && blob.Kind == 1 {
		return &ArtifactValue{Metadata: w.Metadata, Material: ArtifactMaterial{Blob: &BlobMaterial{Size: blob.Size, SHA384: blob.SHA384, DEK: blob.DEK, Chunks: blob.Chunks}}}, nil
	}
	if errors.Is(inlineErr, ErrPayloadBudget) || errors.Is(blobErr, ErrPayloadBudget) {
		return nil, ErrPayloadBudget
	}
	return nil, artifact.ErrInvalid
}
