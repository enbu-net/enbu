package nextwire_test

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

const rosterLimit = 8 << 20

func rosterPerson(i, deviceCount int) nextwire.RosterPerson {
	var p nextwire.RosterPerson
	binary.BigEndian.PutUint64(p.ID[8:], uint64(i))
	leaf := uint64(i)
	p.Leaf = &leaf
	p.Name = "試験"
	p.Rights = []nextwire.RosterRight{nextwire.ReadRight, nextwire.WriteRight}
	p.Devices = make([]nextwire.RosterDevice, deviceCount)
	for j := range p.Devices {
		binary.BigEndian.PutUint64(p.Devices[j].Device[16:], uint64(i))
		binary.BigEndian.PutUint64(p.Devices[j].Device[24:], uint64(j))
		p.Devices[j].State = nextwire.ActiveDevice
	}
	return p
}

func encodeRoster(t *testing.T, persons []nextwire.RosterPerson) []byte {
	t.Helper()
	b, err := nextwire.EncodeRosterPage(persons, rosterLimit)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestRosterIndependentCommitmentVector(t *testing.T) {
	t.Parallel()
	p1 := rosterPerson(0, 1)
	copy(p1.ID[:], bytes.Repeat([]byte{1}, 16))
	p1.Name = "Ali"
	p1.Rights = []nextwire.RosterRight{nextwire.ReadRight}
	copy(p1.Devices[0].Device[:], bytes.Repeat([]byte{0x11}, 32))
	copy(p1.Devices[0].Approval[:], bytes.Repeat([]byte{0x21}, 16))
	p2 := rosterPerson(1, 1)
	copy(p2.ID[:], bytes.Repeat([]byte{2}, 16))
	p2.Name = "Bob"
	p2.Rights = []nextwire.RosterRight{nextwire.ReadRight, nextwire.WriteRight}
	p2.Leaf = nil
	copy(p2.Devices[0].Device[:], bytes.Repeat([]byte{0x12}, 32))
	copy(p2.Devices[0].Approval[:], bytes.Repeat([]byte{0x22}, 16))
	p2.Devices[0].State = nextwire.SuspendedDevice
	page1, page2 := encodeRoster(t, []nextwire.RosterPerson{p1}), encodeRoster(t, []nextwire.RosterPerson{p2})
	// Independent hand-coded deterministic CBOR, then hashlib.sha256.
	want1 := "8185500101010101010101010101010101010163416c6981647265616400818358201111111111111111111111111111111111111111111111111111111111111111502121212121212121212121212121212166616374697665"
	want2 := "8185500202020202020202020202020202020263426f62826472656164657772697465f681835820121212121212121212121212121212121212121212121212121212121212121250222222222222222222222222222222226973757370656e646564"
	if hex.EncodeToString(page1) != want1 || hex.EncodeToString(page2) != want2 {
		t.Fatalf("wire mismatch\n%x\n%x", page1, page2)
	}
	want := "3d8a2c72e9c356eaab5a18345de2f9fbacc9ad7e465ba36090637c670788bc37"
	for _, pages := range [][][]byte{{page1, page2}, {encodeRoster(t, []nextwire.RosterPerson{p1, p2})}} {
		digest, err := nextwire.RosterCommitment(pages, rosterLimit, rosterLimit)
		if err != nil || hex.EncodeToString(digest[:]) != want {
			t.Fatal(digest, err)
		}
	}
	p2.Rights = []nextwire.RosterRight{nextwire.WriteRight, nextwire.ReadRight}
	if _, err := nextwire.EncodeRosterPage([]nextwire.RosterPerson{p2}, rosterLimit); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal("reversed rights accepted", err)
	}
	if d, err := nextwire.RosterCommitment(nil, 1, 1); err != nil || hex.EncodeToString(d[:]) != "76be8b528d0075f7aae98d6fa57a6d3c83ae480a8469e668d7b0af968995ac71" {
		t.Fatal(d, err)
	}
}

func TestRosterCommitmentBoundariesAndPagePartition(t *testing.T) {
	t.Parallel()
	for _, count := range []int{1, 23, 24, 63, 64, 65, 255, 256, 1000} {
		persons := make([]nextwire.RosterPerson, count)
		for i := range persons {
			persons[i] = rosterPerson(i, 3)
		}
		flat, err := artifact.EncodeBounded(persons, rosterLimit)
		if err != nil {
			t.Fatal(err)
		}
		want := nextwire.MembershipDigest(sha256.Sum256(flat))
		for _, size := range []int{17, 64} {
			var pages [][]byte
			for i := 0; i < count; i += size {
				pages = append(pages, encodeRoster(t, persons[i:min(i+size, count)]))
			}
			d, err := nextwire.RosterCommitment(pages, rosterLimit, len(flat))
			if err != nil || d != want {
				t.Fatalf("count %d size %d: %v %v", count, size, d, err)
			}
			if _, err := nextwire.RosterCommitment(pages, rosterLimit, len(flat)-1); !errors.Is(err, artifact.ErrInvalid) {
				t.Fatal("total bound ignored", err)
			}
		}
	}
}

func TestRosterThousandSeparateDeviceCase(t *testing.T) {
	t.Parallel()
	persons := make([]nextwire.RosterPerson, 1000)
	for i := range persons {
		persons[i] = rosterPerson(i, 1)
	}
	flat, err := artifact.EncodeBounded(persons, rosterLimit)
	if err != nil {
		t.Fatal(err)
	}
	var pages [][]byte
	for i := 0; i < len(persons); i += 64 {
		pages = append(pages, encodeRoster(t, persons[i:min(i+64, len(persons))]))
	}
	digest, err := nextwire.RosterCommitment(pages, rosterLimit, rosterLimit)
	if err != nil || digest != nextwire.MembershipDigest(sha256.Sum256(flat)) {
		t.Fatal(digest, err)
	}
}

func TestRosterPageRejectsMalformedPayload(t *testing.T) {
	t.Parallel()
	tests := map[string]func([]nextwire.RosterPerson){
		"duplicate person":     func(p []nextwire.RosterPerson) { p[1].ID = p[0].ID },
		"descending persons":   func(p []nextwire.RosterPerson) { p[0], p[1] = p[1], p[0] },
		"duplicate device":     func(p []nextwire.RosterPerson) { p[1].Devices[0].Device = p[0].Devices[0].Device },
		"duplicate own device": func(p []nextwire.RosterPerson) { p[0].Devices[1] = p[0].Devices[0] },
		"duplicate leaf":       func(p []nextwire.RosterPerson) { p[1].Leaf = p[0].Leaf },
		"empty rights":         func(p []nextwire.RosterPerson) { p[0].Rights = []nextwire.RosterRight{} },
		"duplicate right": func(p []nextwire.RosterPerson) {
			p[0].Rights = []nextwire.RosterRight{nextwire.ReadRight, nextwire.ReadRight}
		},
		"unknown right":       func(p []nextwire.RosterPerson) { p[0].Rights = []nextwire.RosterRight{"admin", nextwire.ReadRight} },
		"write without read":  func(p []nextwire.RosterPerson) { p[0].Rights = []nextwire.RosterRight{nextwire.WriteRight} },
		"active without leaf": func(p []nextwire.RosterPerson) { p[0].Leaf = nil },
		"reversed rights": func(p []nextwire.RosterPerson) {
			p[0].Rights = []nextwire.RosterRight{nextwire.WriteRight, nextwire.ReadRight}
		},
		"all suspended with leaf": func(p []nextwire.RosterPerson) {
			for i := range p[0].Devices {
				p[0].Devices[i].State = nextwire.SuspendedDevice
			}
		},
		"empty devices": func(p []nextwire.RosterPerson) { p[0].Devices = []nextwire.RosterDevice{} },
		"unknown state": func(p []nextwire.RosterPerson) { p[0].Devices[0].State = "unknown" },
		"invalid UTF-8": func(p []nextwire.RosterPerson) { p[0].Name = "\xff" },
	}
	for name, mutate := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			p := []nextwire.RosterPerson{rosterPerson(1, 2), rosterPerson(2, 2)}
			mutate(p)
			if _, err := nextwire.EncodeRosterPage(p, rosterLimit); !errors.Is(err, artifact.ErrInvalid) {
				t.Fatal(err)
			}
			// Forge only a synthetic raw CBOR input, independently of encoder checks.
			raw, err := artifact.EncodeBounded(p, rosterLimit)
			if err == nil {
				if _, err := nextwire.DecodeRosterPage(raw, rosterLimit); !errors.Is(err, artifact.ErrInvalid) {
					t.Fatal(err)
				}
			}
		})
	}
	persons := make([]nextwire.RosterPerson, 65)
	for i := range persons {
		persons[i] = rosterPerson(i, 1)
	}
	if _, err := nextwire.EncodeRosterPage(persons, rosterLimit); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(err)
	}
	raw, err := artifact.EncodeBounded(persons, rosterLimit)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := nextwire.DecodeRosterPage(raw, rosterLimit); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := nextwire.DecodeRosterPage([]byte{0x98, 0}, rosterLimit); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(err)
	}
	if _, err := nextwire.DecodeRosterPage([]byte{0xf6}, rosterLimit); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(err)
	}
	if out, err := nextwire.DecodeRosterPage([]byte{0x80}, rosterLimit); err != nil || len(out) != 0 || out == nil {
		t.Fatal(out, err)
	}
}

func TestRosterCommitmentRejectsCrossPageDuplicatesAndMissingFence(t *testing.T) {
	t.Parallel()
	p := rosterPerson(1, 1)
	q := rosterPerson(2, 1)
	a := encodeRoster(t, []nextwire.RosterPerson{p})
	b := encodeRoster(t, []nextwire.RosterPerson{q})
	sameDevice := q
	sameDevice.Devices = append([]nextwire.RosterDevice(nil), q.Devices...)
	sameDevice.Devices[0].Device = p.Devices[0].Device
	sameLeaf := q
	sameLeaf.Leaf = p.Leaf
	for _, pages := range [][][]byte{{b, a}, {a, a}, {a, encodeRoster(t, []nextwire.RosterPerson{sameDevice})}, {a, encodeRoster(t, []nextwire.RosterPerson{sameLeaf})}, {a, {0x80}}} {
		if _, err := nextwire.RosterCommitment(pages, rosterLimit, rosterLimit); !errors.Is(err, artifact.ErrInvalid) {
			t.Fatal(err)
		}
	}
	if _, err := nextwire.RosterCommitment([][]byte{a}, len(a)-1, rosterLimit); !errors.Is(err, artifact.ErrInvalid) {
		t.Fatal(err)
	}
}
