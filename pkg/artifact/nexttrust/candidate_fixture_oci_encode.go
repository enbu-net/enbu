package nexttrust

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

type CandidateOCIFixtureBlob struct {
	Descriptor ocispec.Descriptor
	Bytes      []byte
}
type CandidateOCIFixtureEncodedRoot struct {
	Binding       CandidateOCIRootBinding
	Manifest      ocispec.Descriptor
	ManifestBytes []byte
	Blobs         []CandidateOCIFixtureBlob
}

// EncodeCandidateOCIFixtureRoot creates only the existing nonnormative
// fixture manifest shape. It independently checks the exact logical
// locator and canonical descriptor-index digest before any shell I/O.
// The returned blob slices borrow immutable caller fixture bytes.
func EncodeCandidateOCIFixtureRoot(bundle *CandidateFixtureBundle, loc *CandidateFixtureLocator, b CandidateOCIBudget) (*CandidateOCIFixtureEncodedRoot, error) {
	if bundle == nil || loc == nil || len(bundle.Objects) == 0 || len(bundle.Objects) > b.MaxObjectsPerRoot || b.MaxManifestBytes <= 0 || b.MaxManifestBytes > 64<<20 {
		return nil, artifact.ErrInvalid
	}
	if err := candidateOwner(loc, bundle.Owner, bundle.Role); err != nil {
		return nil, err
	}
	if loc.Root != fixtureRootAddress(loc.Role, loc.Owner) {
		return nil, ErrReference
	}
	config := []byte("{}")
	configDescriptor := candidateFixtureOCIConfig()
	layers := make([]ocispec.Descriptor, 0, len(bundle.Objects))
	blobs := make([]CandidateOCIFixtureBlob, 0, len(bundle.Objects)+1)
	blobs = append(blobs, CandidateOCIFixtureBlob{Descriptor: configDescriptor, Bytes: config})
	for _, raw := range bundle.Objects {
		if len(raw) == 0 {
			return nil, artifact.ErrInvalid
		}
		d := ocispec.Descriptor{MediaType: candidateObjectMedia, Digest: digest.FromBytes(raw), Size: int64(len(raw))}
		layers = append(layers, d)
		blobs = append(blobs, CandidateOCIFixtureBlob{Descriptor: d, Bytes: raw})
	}
	enc, err := candidateEncodeFixtureOCIManifest(loc, layers, b)
	if err != nil {
		return nil, err
	}
	return &CandidateOCIFixtureEncodedRoot{Binding: enc.binding, Manifest: enc.manifest, ManifestBytes: enc.wire, Blobs: blobs}, nil
}

type candidateFixtureOCIManifestEncoding struct {
	binding  CandidateOCIRootBinding
	manifest ocispec.Descriptor
	wire     []byte
}

func candidateFixtureOCIConfig() ocispec.Descriptor {
	config := []byte("{}")
	return ocispec.Descriptor{MediaType: ocispec.MediaTypeEmptyJSON, Digest: digest.FromBytes(config), Size: int64(len(config))}
}

// Shared exact existing fixture encoding; descriptor-only result does
// not accidentally occupy the full-bundle publisher type.
func candidateEncodeFixtureOCIManifest(loc *CandidateFixtureLocator, layers []ocispec.Descriptor, b CandidateOCIBudget) (*candidateFixtureOCIManifestEncoding, error) {
	if loc == nil || len(layers) == 0 || len(layers) > b.MaxObjectsPerRoot || b.MaxManifestBytes <= 0 || b.MaxManifestBytes > 64<<20 {
		return nil, artifact.ErrInvalid
	}
	m := ocispec.Manifest{SchemaVersion: 2, MediaType: ocispec.MediaTypeImageManifest, Config: candidateFixtureOCIConfig(), Annotations: candidateFixtureOCIAnnotations(loc), Layers: layers}
	raw, err := json.Marshal(m)
	if err != nil {
		return nil, err
	}
	if len(raw) > b.MaxManifestBytes {
		return nil, nextwire.ErrPayloadBudget
	}
	if _, err = candidateDecodeOCIManifest(raw, loc, b); err != nil {
		return nil, err
	}
	binding := CandidateOCIRootBinding{Locator: *loc, Manifest: CandidateOCIManifestID(sha256.Sum256(raw))}
	return &candidateFixtureOCIManifestEncoding{binding: binding, manifest: ocispec.Descriptor{MediaType: m.MediaType, Digest: digest.FromBytes(raw), Size: int64(len(raw))}, wire: raw}, nil
}

func candidateFixtureOCIAnnotations(loc *CandidateFixtureLocator) map[string]string {
	return map[string]string{
		"enbu.fixture.root":            hex.EncodeToString(loc.Root[:]),
		"enbu.fixture.owner.statement": hex.EncodeToString(loc.Owner.Statement[:]),
		"enbu.fixture.owner.object":    hex.EncodeToString(loc.Owner.Object[:]),
		"enbu.fixture.role":            strconv.Itoa(int(loc.Role)),
		"enbu.fixture.placement":       strconv.Itoa(int(loc.Placement)),
		"enbu.fixture.index":           hex.EncodeToString(loc.Manifest[:]),
	}
}
