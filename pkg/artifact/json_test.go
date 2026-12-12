package artifact

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
)

func TestArtifactJSONAddressesPreserveWireEncoding(t *testing.T) {
	t.Parallel()
	v := Version{Commit: Digest{0xff}, Artifact: ID{0xab}}
	encoded, err := json.Marshal(v)
	if err != nil || !bytes.Contains(encoded, []byte("ab"+strings.Repeat("0", 30))) || !bytes.Contains(encoded, []byte("ff"+strings.Repeat("0", 94))) {
		t.Fatal(string(encoded), err)
	}
	var got Version
	if err := json.Unmarshal(encoded, &got); err != nil || got != v {
		t.Fatal(got, err)
	}
	if err := json.Unmarshal(bytes.Replace(encoded, []byte("ab"), []byte("AB"), 1), &got); err == nil {
		t.Fatal("accepted noncanonical address")
	}
	raw, err := EncodeFrame(&v)
	if err != nil || len(raw) != 68 || raw[1] != 0x58 || raw[2] != 48 || raw[51] != 0x50 {
		t.Fatal("changed CBOR encoding", raw, err)
	}
}
