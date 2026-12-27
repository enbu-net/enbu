# Candidate actual streamed member publication through ordinary authority Cut

Scope: test-only integration on the isolated candidate, using distinct synthetic
authority, writer and reader identities and the actual loopback OCI publisher.
No default CLI, application or GUI change, existing durable authority pin update,
provider discovery, live GHCR or deletion. Explicit fixture-only workload bounds
allow the binary material workload; production limits are unchanged.

TestCandidateActualStreamedServiceRootsOrdinaryAuthorityCut exercises the actual
StreamedService.Begin twice, using the independently read-back original first
immutable source as selected input to the second. The first signed Changes
creates two values; the second replaces the initial live material, deletes the
first-created artifact and creates another binary. Each actual published root
contains three Packs. Each is independently completed and marked under its
original accepted context before entering the exact local routing witness.
There is no buffered source bundle substitution, injected source or replay
publication. The authority receives only exact selected locators, not the
member's private keys or staging readers.

The ordinary Cut prepares and independently verifies the two roots, applies
all five edits, publishes only the three new Anchor/Snapshot/Coverage roots,
and independently reopens them. The current Snapshot retains exact original
ciphertext for the surviving first-root value and all surviving second-root
chunks; the new Coverage and grouped history preserve both original Commit
IDs, the actual writer identity and exact ordered edit lists. Separate reader
and writer identities authenticate and decrypt the three current values, checking
complete SHA-256 and size (including multi-chunk values); both see the same
single tombstone. The sequence advances once, generation remains 3 (two earlier
admissions, then writer promotion), and the durable local authority pin and
issuance store remain unchanged.

Focused actual loopback observations (GET numbers are manifest/blob requests,
not RTT or aggregate lifecycle claims):

| Operation | GET | HEAD | POST | blob PUT | manifest PUT |
| --- | ---: | ---: | ---: | ---: | ---: |
| Member service Begin, 2 edits | 26/75 | 6 | 5 | 5 | 1 |
| Member service Begin, 3 edits | 30/103 | 6 | 5 | 5 | 1 |
| Authority Cut prepare | 8/30 | 0 | 0 | 0 | 0 |
| Authority publication | not separately counted | 13 | 5 | 5 | 3 |
| Independent authority readback | 11/43 | 0 | 0 | 0 | 0 |
| Independent reader | 8/21 | 0 | 0 | 0 | 0 |
| Independent writer | 7/21 | 0 | 0 | 0 | 0 |

Each Begin uses exactly two own signatures; authority prepare signs once. The
first and second root manifests are never republished by the Cut. Additional
completion/marker/negative/history verification requests are intentionally not
included in the per-operation table. Omitting the selected dependency,
duplicate selected root, insufficient replay bound, missing/corrupted original
manifest or material each denies planning before signing or publication.

Both original local markers remain exact, including all staged Pack bytes, and
do not grant any authority under the new accepted position: explicit marking
fails with pin identity mismatch and zero prospective root reads, original
service Resume and new delete-only Begin return ReviewRequired with no signer
or remote mutation. Post-Cut historical completion and cleanup are not proved
or implemented by this experiment; neither local Packs nor remote roots are
deleted. No claims about real provider retention, overall scale or product
availability.

The complete previous Draft description, including previous implementation
evidence and limitations, is archived verbatim in
[candidate-review-evidence-history-2.md](candidate-review-evidence-history-2.md).
