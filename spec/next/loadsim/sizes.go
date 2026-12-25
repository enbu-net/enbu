// Command loadsim is a load simulator of the next protocol (spec/next).
//
// It builds the records the specification describes (Anchors, key tree
// nodes and leaves, roster, seat and path pages and their indexes, Inbox
// tags) as sized objects in an in-memory store, runs the discovery,
// catch-up and membership procedures of README.md and keys.md against it,
// and counts requests, bytes and round trips per operation. It does no
// cryptography: sizes come from the CDDL (protocol.cddl) and the measured
// primitive sizes below, so it checks the targets of performance.md, not
// an implementation.
package main

// Primitive sizes in bytes. ML-DSA-87 and the X-Wing (ML-KEM-768 + X25519)
// numbers are FIPS 204 and the HPKE draft; the seal, node key and device
// wrap sizes were measured with Go 1.27.5 crypto/hpke and age (keys.md).
const (
	digestSize   = 48   // SHA-384
	idSize       = 16   // random id
	cborField    = 2    // typical CBOR head per field
	mldsaSig     = 4627 // ML-DSA-87 signature
	p256Sig      = 64   // canonical ECDSA r||s (also Ed25519 signature size)
	mldsaPub     = 2592 // ML-DSA-87 public key
	p256Pub      = 33   // canonical compressed P-256 point
	ed25519Pub   = 32   // canonical Ed25519 public key
	xwingPub     = 1216 // node or person public key
	xwingEnc     = 1120 // HPKE encapsulated key
	sealedSecret = 48   // 32-byte secret + AES-GCM tag
	deviceWrap   = 1900 // age-wrapped 32-byte seed to one hybrid recipient
	recipientStr = 1959 // measured software hybrid age recipient in public fixture
	pageKeyBox   = 60   // nonce || AES-256-GCM(page key)
	manifestBase = 400  // OCI image manifest without layers
	manifestPer  = 160  // one layer descriptor with annotations
	listEntry    = 60   // one tag in a tags/list page, JSON
	listBase     = 200  // tags/list page envelope and headers
)

// Derived record sizes.
const (
	packRef   = digestSize + cborField
	recordRef = 2*digestSize + 3*cborField
	signature = digestSize + mldsaSig + p256Sig + 4*cborField // signer + composite value
	// The explicit alg/key CBOR map has 28 bytes overhead for Ed25519,
	// 25 for P-256. DeviceCard itself has 22 bytes framing overhead.
	cardSize  = max(mldsaPub+ed25519Pub+28, mldsaPub+p256Pub+25) + recipientStr + 22
	childSeal = 1 + packRef + xwingEnc + sealedSecret + 4*cborField
	recSeal   = digestSize + xwingEnc + sealedSecret + 3*cborField
	// A person on a roster page: id, name, rights, leaf, and per device its
	// id, state and approval value.
	personBase = idSize + 24 + 8 + 4 + 6*cborField
	rosterDev  = digestSize + 1 + idSize + 3*cborField
	seatSize   = digestSize + 4 + 16 + 3*cborField // device, leaf, pause
	seatRef    = idSize + packRef + 2*cborField    // fence: first 16 bytes of the device ID
	rosterRef  = idSize + packRef + pageKeyBox + 3*cborField
)

// anchorSize is an Anchor record as protocol.cddl draws it, signed once.
func anchorSize(skips, codes int) int {
	fixed := 2*idSize + 3*recordRef + 2*cborField // workspace, scope, grant, previous, horizon, seq
	packs := 4*packRef + digestSize + packRef     // snapshot, history, coverage, deletions, digest
	keys := recordRef + 4*packRef + 8 + codes*recSeal + skips*recordRef
	return 20 + fixed + packs + keys + signature
}

// nodeSize is a tree-node with present children (the root has no key pair).
func nodeSize(children int, root bool) int {
	n := 4*cborField + 8 + digestSize + children*childSeal
	if !root {
		n += xwingPub
	}
	return n
}

// leafSize is a tree-leaf wrapping the person seed to its active devices.
func leafSize(devices int) int {
	return 4*cborField + idSize + xwingPub + digestSize + devices*deviceWrap
}

func rosterPageSize(persons, devicesEach int) int {
	return 28 + persons*(personBase+devicesEach*rosterDev)
}

func manifestSize(layers int) int { return manifestBase + layers*manifestPer }

// skipCount is the number of skip links of an Anchor at seq n: n-1, n-2,
// n-4, ... down to seq 0.
func skipCount(n int) int {
	c := 0
	for d := 1; d <= n; d *= 2 {
		c++
	}
	return c
}
