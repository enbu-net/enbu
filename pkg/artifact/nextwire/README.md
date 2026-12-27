# nextwire: records of the next protocol

Encodes and decodes the records of [spec/next/protocol.cddl](../../../spec/next/protocol.cddl)
and checks individual signatures. Nothing in the product imports this
package, and no result of it authorizes anyone: whether a signer, a Commit
or an Anchor is accepted is decided by the verifier above it.

## What it covers

| Records | Files |
| --- | --- |
| device card, record reference, Commit, Pack header | `wire.go` |
| Root, Grant, Anchor and their envelopes | `root.go`, `trust.go`, `trust_envelope.go` |
| join request | `join.go` |
| signature over the tagged statement | `signature.go` |
| roster page and index, membership commitment | `roster.go`, `roster_index.go` |
| seat page and index | `seat.go` |
| Changes, Snapshot and its audit digest, material | `changes_payload.go`, `snapshot.go`, `material.go` |
| coverage and deletion plan | `coverage_delta.go`, `deletion_plan.go` |

`history-grant`, the history pages and the key tree records have no codec
here yet.

## Rules the codec enforces

- Every record is deterministic CBOR; a frame that does not re-encode to the
  same bytes is refused.
- Every hash is SHA-256 (`Digest`, 32 bytes). An object ID is the digest
  OCI addresses the blob by.
- A signature covers `signing.Signer.Sign("enbu.sig.v1", CBOR [kind, body])`,
  so it never moves between statement kinds. A Commit or join request must be
  signed by the device it names.
- No two signers of a Root share a signing key, and Recovery Code keys do not
  count toward the threshold.
- Rights are `["read"]` or `["read", "write"]`, in this order. A person has a
  leaf exactly while one of their devices is active.
- Roster and seat pages hold at most 64 entries, in ascending order. A seat
  whose 16-byte prefix equals the next page's fence is refused, because it
  would be looked up on the wrong page.
- An empty value is inline. A chunked value has exactly the number of 4 MiB
  chunks its size needs; a repeated chunk is valid only where both positions
  have the same length.

`PayloadBudget` bounds the work of one call. `ErrPayloadBudget` says the
caller's budget was too small, never that the record is invalid.

## Stricter than the CDDL

The codec refuses a Changes payload that touches an artifact or observes a
version twice, and a deletion plan or a coverage pack that lists an ID twice.
The specification's models treat these as sets.

## Vectors

`testdata/` holds public keys, recipients and records. The tests rebuild every
record with a separate small encoder. The digests in the tests were computed
outside Go with Python's `hashlib` and `hmac`.
