# Candidate migration to the exact revised next specification

Normative baseline: enbu #932 commit
`2a12551fff21deff3602c26f3a2a6209294f5fe1`.
The five upstream changed normative files are preserved verbatim:
README.md, protocol.cddl, keys.md, performance.md, loadsim/sizes.go.
The isolated historical candidate tree `51d1b30c3befeee2ec0917ea7150ee6e26f36e7c`
is retained separately and is not evidence about this wire.

- Protocol object/statement/device/material/roster/audit digests use
  independent typed SHA-256 values. Existing artifact/v1 is unchanged.
- OCI blob content descriptor digest **is** the protocol object
  digest. Actual OCI manifest digest and root/owner bindings remain
  distinct; expected byte size and exact owner manifest are checked.
  Local known-size direct content lookup provides no ownership,
  retention, availability or authorization proof. No global search.
- Normative pack payloads use AES-256-GCM with random 12-byte nonce
  prefix and 16-byte tag, direct role key (DEK, roster page key, scope
  key), exact canonical tuple AAD, and no extra per-pack HKDF.
  Roster page boxes use the current scope key and exact domain/workspace/
  scope/generation/page-digest AAD. HPKE X-Wing uses HKDF-SHA256
  and AES256GCM; asymmetric recipient age wrapping is unchanged.
- Existing signature transcript and normalized distinct root-key
  requirements now match the normative definition; exact rights order
  and all-suspended null leaf and seat page maximum 64 are enforced.
- The local-only selection, candidate issuance checksum and signed
  routed outbox binding retain explicit separate SHA-384 uses. These
  are not network object IDs or protocol digests, and do not authorize
  accepting a previous 48-byte protocol reference. No automatic import
  or compatibility claim for older prototype local files; current v1
  product is not affected.

The historical proposal documents retain their original measurements.
No GHCR write or live provider claim. Current product activation and
unresolved discovery/retention/owner-directory and sparse path-index
contract remain outside this isolated implementation. Current validation
and measurements are recorded only after actual exact tests.
