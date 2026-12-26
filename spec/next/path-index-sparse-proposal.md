# Candidate sparse path-page addressing (proposal, not protocol CDDL)

> **Historical candidate evidence (pre-2a12551).** This file records the
> former SHA-384/XChaCha and/or experimental addressing profile, not the
> current normative wire. The exact upstream SHA-256/AES-GCM protocol
> and new validation status are in [the migration record](candidate-normative-migration.md).
> Old timings, byte counts and transport experiments are not current proof.

The draft protocol's path-index has a positional array `pages: [* pack-ref]`
without a null placeholder or an explicit subtree ordinal. The load simulator
counts nonempty pages for its encoded-size estimate but uses
`paths[leaf/64]` to select a page. A compact array of nonempty pages cannot
provide this lookup when earlier subtrees are vacant. A dense positional
array would require empty placeholder pages at every hole. Neither is
implied unambiguously by the current CDDL.

For the isolated indexed fixture only, propose one canonical shape:

```
candidate-path-index = [
  upper: [* [* pack-ref / null]],
  pages: [* [subtree-ordinal: uint, page: pack-ref]]
]
```

Pages are strictly ordered by the unique uint64 ordinal. The ordinal is
the selected leaf index divided by 64. The upper rows keep the draft
positional format: depth levels below the root and above the subtree
root; page rows are top-down from the subtree root, with null placeholders
at vacant node positions. At depth up to three, the single page includes
the root row (which must exactly equal the signed tree root); the verifier
does not re-fetch it. Depth-one direct fixtures retain the existing empty
path index and are not treated as this indexed candidate.

The reference digest consumes 50 CBOR bytes (48-byte byte string + 2-byte
header). A tuple adds one-byte array header plus the CBOR uint ordinal.
For dense 1,000 leaves (16 pages, ordinals 0–15), the candidate adds 32 B
to the pages array (800→832 bytes excluding the same array header).
For 3,000 leaves (47 pages, ordinals 0–46), 24 ordinals take one byte and
23 two: +117 B (2,350→2,467 bytes). A single page in a sparse depth-32
address space has up to a 58-bit subtree ordinal: at most 60 B for that
tuple, versus 2^58 positional entries if every earlier subtree required a
placeholder. This is a page-index overhead only, not full tree/roster
size or runtime. The current upper rows can themselves become prohibitively
sparse at extreme depths; the candidate decoder rejects over-budget rows
and missing selected positions. Further upper-row sparse encoding would
require a separate reviewed spec choice, not an implicit fallback.

The candidate index is only a signed-addressed hint. The selected page
and interior objects must be fetched by their exact root-local IDs, their
headers/coordinates checked, and each candidate interior reference must
match the selected child seal in the already checked parent. The leaf
reference comes only from the last checked parent's seal. A failed/missing
hint is not a permission to search the whole tree or silently change modes.
Explicit direct traversal is a separate fixture mode. This proposal does
not modify protocol.cddl, model, storage, or normal product key handling.
