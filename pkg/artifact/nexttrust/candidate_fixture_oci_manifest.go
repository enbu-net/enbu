package nexttrust

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"sort"
	"strconv"
	"strings"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/opencontainers/go-digest"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
)

const candidateObjectMedia = "application/vnd.enbu.fixture.object.v1"
const candidateObjectAnnotation = "enbu.fixture.object.sha384"

func candidateDecodeOCIManifest(raw []byte, loc *CandidateFixtureLocator, b CandidateOCIBudget) (map[nextwire.ObjectID]ocispec.Descriptor, error) {
	if err := candidateUniqueJSON(raw); err != nil {
		return nil, err
	}
	var manifest ocispec.Manifest
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&manifest); err != nil {
		return nil, err
	}
	if manifest.SchemaVersion != 2 || manifest.MediaType != ocispec.MediaTypeImageManifest || manifest.Subject != nil || len(manifest.Layers) == 0 || len(manifest.Layers) > b.MaxObjectsPerRoot {
		return nil, artifact.ErrInvalid
	}
	if err := candidateManifestBinding(&manifest, loc); err != nil {
		return nil, err
	}
	descriptors := make([]candidateFixtureDescriptor, 0, len(manifest.Layers))
	byObject := make(map[nextwire.ObjectID]ocispec.Descriptor, len(manifest.Layers))
	for i := range manifest.Layers {
		layer := &manifest.Layers[i]
		d, err := candidateLayer(layer)
		if err != nil {
			return nil, err
		}
		if _, ok := byObject[d.Object]; ok {
			return nil, artifact.ErrInvalid
		}
		byObject[d.Object] = *layer
		descriptors = append(descriptors, d)
	}
	sort.Slice(descriptors, func(i, j int) bool { return bytes.Compare(descriptors[i].Object[:], descriptors[j].Object[:]) < 0 })
	canonical, err := artifact.EncodeBounded(descriptors, b.MaxManifestBytes)
	if err != nil {
		return nil, err
	}
	if CandidateFixtureManifestID(sha256.Sum256(canonical)) != loc.Manifest {
		return nil, ErrReference
	}
	return byObject, nil
}
func candidateManifestBinding(m *ocispec.Manifest, loc *CandidateFixtureLocator) error {
	a := m.Annotations
	if a["enbu.fixture.root"] != hex.EncodeToString(loc.Root[:]) || a["enbu.fixture.owner.statement"] != hex.EncodeToString(loc.Owner.Statement[:]) || a["enbu.fixture.owner.object"] != hex.EncodeToString(loc.Owner.Object[:]) || a["enbu.fixture.role"] != strconv.Itoa(int(loc.Role)) || a["enbu.fixture.placement"] != strconv.Itoa(int(loc.Placement)) || a["enbu.fixture.index"] != hex.EncodeToString(loc.Manifest[:]) {
		return ErrReference
	}
	// Recognize only our small synthetic empty configuration declaration.
	if m.Config.MediaType != ocispec.MediaTypeEmptyJSON || m.Config.Size != 2 || m.Config.Digest != digest.FromBytes([]byte("{}")) || len(m.Config.URLs) != 0 || len(m.Config.Data) != 0 {
		return artifact.ErrInvalid
	}
	return nil
}
func candidateLayer(d *ocispec.Descriptor) (candidateFixtureDescriptor, error) {
	if d.MediaType != candidateObjectMedia || d.Digest.Validate() != nil || d.Digest.Algorithm() != digest.SHA256 || d.Size <= 0 || len(d.URLs) != 0 || len(d.Data) != 0 || d.Platform != nil {
		return candidateFixtureDescriptor{}, artifact.ErrInvalid
	}
	digestBytes, err := hex.DecodeString(d.Digest.Encoded())
	if err != nil || len(digestBytes) != 32 {
		return candidateFixtureDescriptor{}, artifact.ErrInvalid
	}
	object := d.Annotations[candidateObjectAnnotation]
	id, err := hex.DecodeString(object)
	if err != nil || len(id) != 48 || hex.EncodeToString(id) != object {
		return candidateFixtureDescriptor{}, artifact.ErrInvalid
	}
	return candidateFixtureDescriptor{Object: nextwire.ObjectID(id), Descriptor: CandidateFixtureDescriptorID(digestBytes), Bytes: uint64(d.Size)}, nil
}

// Go's normal JSON object decoding permits duplicates. Reject duplicate
// keys using the standard token stream before decoding the bounded
// synthetic manifest, so another parser cannot choose another value.
func candidateUniqueJSON(raw []byte) error {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	if err := candidateJSONValue(d, 0); err != nil {
		return err
	}
	if _, err := d.Token(); err != io.EOF {
		return artifact.ErrInvalid
	}
	return nil
}
func candidateJSONValue(d *json.Decoder, depth int) error {
	if depth > 12 {
		return artifact.ErrInvalid
	}
	tok, err := d.Token()
	if err != nil {
		return err
	}
	delim, ok := tok.(json.Delim)
	if !ok {
		return nil
	}
	switch delim {
	case '{':
		if err := candidateJSONObject(d, depth); err != nil {
			return err
		}
	case '[':
		if err := candidateJSONArray(d, depth); err != nil {
			return err
		}
	default:
		return artifact.ErrInvalid
	}
	end, err := d.Token()
	if err != nil {
		return err
	}
	if delim == '{' && end != json.Delim('}') || delim == '[' && end != json.Delim(']') {
		return artifact.ErrInvalid
	}
	return nil
}

func candidateJSONObject(d *json.Decoder, depth int) error {
	seen := make(map[string]bool)
	for d.More() {
		tok, err := d.Token()
		if err != nil {
			return err
		}
		key, ok := tok.(string)
		key = strings.ToLower(key)
		if !ok || seen[key] {
			return artifact.ErrInvalid
		}
		seen[key] = true
		if err := candidateJSONValue(d, depth+1); err != nil {
			return err
		}
	}
	return nil
}
func candidateJSONArray(d *json.Decoder, depth int) error {
	for d.More() {
		if err := candidateJSONValue(d, depth+1); err != nil {
			return err
		}
	}
	return nil
}
