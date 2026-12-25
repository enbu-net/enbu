package nextwire

import (
	"bytes"
	"crypto/sha512"
	"unicode/utf8"

	"github.com/enbu-net/enbu/pkg/artifact"
)

const MaxRosterPagePersons = 64

type PersonID artifact.ID
type ApprovalID artifact.ID

type RosterRight string

const (
	ReadRight  RosterRight = "read"
	WriteRight RosterRight = "write"
)

type RosterState string

const (
	ActiveDevice    RosterState = "active"
	SuspendedDevice RosterState = "suspended"
)

type RosterDevice struct {
	_        struct{} `cbor:",toarray"`
	Device   DeviceID
	Approval ApprovalID
	State    RosterState
}

type RosterPerson struct {
	_       struct{} `cbor:",toarray"`
	ID      PersonID
	Name    string
	Rights  []RosterRight
	Leaf    *uint64
	Devices []RosterDevice
}

// The prose specifies read/write rights and write implies read. The
// draft CDDL references "right" without defining it; this initial codec
// deliberately implements only those two specified rights, not future
// extensions. Ordering of rights/devices is not normalized: exact signed
// commitment bytes retain their supplied array order.
func validRights(person *RosterPerson) bool {
	var read, write bool
	for _, right := range person.Rights {
		switch right {
		case ReadRight:
			if read {
				return false
			}
			read = true
		case WriteRight:
			if write {
				return false
			}
			write = true
		default:
			return false
		}
	}
	return len(person.Rights) > 0 && (!write || read) && (person.Leaf != nil) == read
}

type rosterValidation struct {
	last    PersonID
	hasLast bool
	devices map[DeviceID]bool
	leaves  map[uint64]bool
}

func newRosterValidation() rosterValidation {
	return rosterValidation{devices: make(map[DeviceID]bool), leaves: make(map[uint64]bool)}
}

func (v *rosterValidation) add(person *RosterPerson) bool {
	if v.hasLast && bytes.Compare(v.last[:], person.ID[:]) >= 0 ||
		!utf8.ValidString(person.Name) || !validRights(person) || len(person.Devices) == 0 {
		return false
	}
	if person.Leaf != nil {
		if v.leaves[*person.Leaf] {
			return false
		}
		v.leaves[*person.Leaf] = true
	}
	for _, d := range person.Devices {
		if v.devices[d.Device] || (d.State != ActiveDevice && d.State != SuspendedDevice) {
			return false
		}
		v.devices[d.Device] = true
	}
	// Copy only the last ID, so this validation does not retain a decoded
	// page through a pointer to one of its Persons.
	v.last = person.ID
	v.hasLast = true
	return true
}

func (v *rosterValidation) page(persons []RosterPerson) bool {
	if persons == nil || len(persons) > MaxRosterPagePersons {
		return false
	}
	for i := range persons {
		if !v.add(&persons[i]) {
			return false
		}
	}
	return true
}

// EncodeRosterPage emits only a deterministic plaintext payload. It is
// not a checked, encrypted, or authenticated Pack.
func EncodeRosterPage(persons []RosterPerson, limit int) ([]byte, error) {
	v := newRosterValidation()
	if !v.page(persons) {
		return nil, artifact.ErrInvalid
	}
	return artifact.EncodeBounded(persons, limit)
}

// DecodeRosterPage checks shape and local membership invariants. It does
// not validate a page fence, pack reference, key, or roster completeness.
func DecodeRosterPage(wire []byte, limit int) ([]RosterPerson, error) {
	v := newRosterValidation()
	return decodeRosterPage(wire, limit, &v)
}

func decodeRosterPage(wire []byte, limit int, v *rosterValidation) ([]RosterPerson, error) {
	var persons []RosterPerson
	if err := artifact.DecodeBounded(wire, &persons, limit); err != nil {
		return nil, err
	}
	if !v.page(persons) {
		return nil, artifact.ErrInvalid
	}
	return persons, nil
}

// A deterministic CBOR array header has the same argument bytes as its
// uint encoding, only a different major type. The limit of nine bytes
// covers every uint64 definite-length header.
func rosterArrayHeader(count uint64) ([]byte, error) {
	b, err := artifact.EncodeBounded(count, 9)
	if err != nil {
		return nil, err
	}
	b[0] |= 0x80
	return b, nil
}

// RosterCommitment returns SHA-384 of one canonical array containing all
// persons in supplied decrypted page order. It validates each canonical
// page, global ascending Person IDs, unique device IDs and leaf positions.
// The caller independently authenticates pack refs, index/fences and
// plaintext completeness. An empty roster uses zero pages; an empty
// page cannot have the required first-person fence. maxTotalBytes bounds
// the canonical flattened array, not storage ciphertext size. The digest
// is streamed over already validated canonical page payloads without a
// roster-sized re-encoding or concatenation.
func RosterCommitment(pages [][]byte, maxPageBytes, maxTotalBytes int) (MembershipDigest, error) {
	digest, _, err := rosterCommitment(nil, pages, maxPageBytes, maxTotalBytes)
	return digest, err
}

func rosterCommitment(entries []RosterRef, pages [][]byte, maxPageBytes, maxTotalBytes int) (MembershipDigest, *rosterValidation, error) {
	if maxTotalBytes < 1 || len(pages) > maxTotalBytes {
		return MembershipDigest{}, nil, artifact.ErrInvalid
	}
	v := newRosterValidation()
	count := uint64(0)
	total := 0
	offsets := make([]int, len(pages))
	for i, page := range pages {
		persons, err := decodeRosterPage(page, maxPageBytes, &v)
		if err != nil || len(persons) == 0 || (i < len(entries) && entries[i].First != persons[0].ID) {
			return MembershipDigest{}, nil, artifact.ErrInvalid
		}
		// Every validated page has 1..64 persons, so its canonical
		// definite-length header is exactly one or two bytes.
		offsets[i] = 1
		if len(persons) >= 24 {
			offsets[i] = 2
		}
		payload := len(page) - offsets[i]
		if maxTotalBytes < total || payload > maxTotalBytes-total {
			return MembershipDigest{}, nil, artifact.ErrInvalid
		}
		total += payload
		count += uint64(len(persons))
	}
	header, err := rosterArrayHeader(count)
	if err != nil {
		return MembershipDigest{}, nil, err
	}
	if maxTotalBytes < total || len(header) > maxTotalBytes-total {
		return MembershipDigest{}, nil, artifact.ErrInvalid
	}
	h := sha512.New384()
	_, _ = h.Write(header)
	for i, page := range pages {
		_, _ = h.Write(page[offsets[i]:])
	}
	var digest MembershipDigest
	copy(digest[:], h.Sum(nil))
	return digest, &v, nil
}
