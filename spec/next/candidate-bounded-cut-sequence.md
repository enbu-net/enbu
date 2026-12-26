# Isolated candidate authenticated bounded cut reader

> **Historical candidate evidence (pre-2a12551).** This file records the
> former SHA-384/XChaCha and/or experimental addressing profile, not the
> current normative wire. The exact upstream SHA-256/AES-GCM protocol
> and new validation status are in [the migration record](candidate-normative-migration.md).
> Old timings, byte counts and transport experiments are not current proof.

This is the same nonnormative initial-key fixture with a read-only
sequence of actual same-term successor Anchors. It is not a durable pin,
real registry, deletion/pruning, cross-term, late auto-import, or
membership admission/rekey implementation.

The independently checked initial Root/Grant/Anchor, actual scope key
path and emergency roster are retained only in this operation. The
initial Snapshot and empty Coverage are actually decrypted. Each epoch
then reads exact current Commit records and encrypted Changes,
authenticates the writer, evaluates whole-Commit dependencies and
replay, checks the exact signed immediate successor with unchanged
Root/roster/seat/tree/path/key-generation and no deletion plan, opens
its exact Coverage and Snapshot, checks the applied whole-Commit set
against Coverage and signed HMAC plus full canonical Snapshot plaintext
against the projection. Handles and rekey are unsupported.

The reader retains a contiguous exact authenticated suffix specified
by the newest signed horizon. A higher skip that lands on any currently
retained position must name its exact checked object and statement.
Other old skip positions are not asserted verified. The horizon may
advance to the new cut itself (null) or an exact retained Anchor, but
cannot go backward to an omitted or unknown predecessor. The local
retained-anchor and receipt budgets are bounds on in-memory work,
not automatic retention policy: exceeding either returns incomplete
(i.e. budget error), never silently discards necessary evidence.
Only after every cut gate succeeds does the in-memory observation roll
forward; no storage mutation takes place. A fresh exact read session
per epoch avoids a growing manifest cache, while the previously
authenticated key/roster role context remains valid only because all
its exact signed references are unchanged.

Late query states are deliberately limited: a query naming an exact
retained current Anchor is current/pending; a query naming an exact
retained earlier Anchor is listed/not-listed in its immediate
successor's actual decrypted Coverage. An absent Anchor is unknown,
including behind-horizon history, with no old-root search and no
claim of void/uncovered. The immediately-before-horizon case is also
unknown in this fixture unless its Anchor is retained; the draft's
broader boundary proof requires an exact independently supplied
verified predecessor, which this fixture does not accept. A query is
not a trusted source Commit, authorization, fork verdict, or import.

## Measured local OCI read operation counts

Actual synthetic fixture with one device and one current artifact is
read over loopback through the exact typed OCI fixture adapter:

| sequential same-term cuts | exact manifest GETs | exact blob GETs | peak retained Anchors | peak retained receipts |
| --- | ---: | ---: | ---: | ---: |
| 6 | 29 | 44 | 4 | 4 |
| 60 | 245 | 314 | 4 | 4 |

Fixed initial bootstrap costs five manifests and fourteen blob GETs.
Every current cut reads exactly four additional manifests and five
blobs (Commit record and Changes, Anchor, native Snapshot, Coverage).
The sequence fixture reads all 60 separately authenticated cuts; it
does not claim a fresh device should fetch all history or that an
ordinary production sync/admission has these same counts. Historical
objects remain preseeded in the test registry; after a horizon moves,
a query for an absent old Anchor does not issue additional GETs.
The measured live state is the one artifact and the retained suffix
is four Anchors/four receipt statements. The per-cut observation list
of numeric test results is separate from the retained reader state.
Malformed exact higher skip, backward horizon, incorrect decrypted
Coverage, and a signed growing horizon requiring more retained
anchors than the local budget all reject.

The 60-cut fixture is read/replay with unchanged key generation. It
does not resolve the old protocol's 60 membership-admission test;
actual membership/rekey, old and new authority transition, durable
pin, real deletion/retirement, and genuine provider performance
remain separate release gates.
