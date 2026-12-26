# Exact retained base version observation (test-only)

The existing #932 rule for late edits requires a resolvable base
(version taken in or covered by an Anchor at or after the reader's
signed horizon); the merge hint itself replaces nothing and
authorizes nothing. This isolated same-term known-chain experiment
does not import or merge a late source. It independently reads the
source's exact signed direct Commit and decrypted Changes, derives
the single non-creation edit's Base from those bytes, and observes
whether that exact VersionID (ArtifactID and Commit StatementID) can
be supported through one of three explicitly chosen witness routes:

- Current Snapshot: verify the actual current accepted signed Anchor,
  selected scope, exact Snapshot locator, AEAD and Snapshot digest.
  Match the candidate VersionID, not merely that some candidate of the
  artifact exists.
- Retained Snapshot: the same exact checks against an earlier known
  Anchor at or after the current signed horizon. This is not a
  current-live observation.
- Retained covered Commit: explicitly selected exact old direct Commit
  root, actual source Anchor, signer/writer and Changes AEAD. The
  signed Commit must actually edit the named ArtifactID with the
  exact StatementID, and the retained immediate successor's Coverage
  must cover it; the complete supplied later retained coverage chain
  is independently checked. Source whose successor is already behind
  horizon is Unknown even if physically present.

Do not infer base from Coverage alone, another artifact under a single
Commit statement, display-only history, a Snapshot candidate's
Previous, or unverified caller assertions. No fallback root search.
A failed selected witness leaves Unknown (or no observation for
invalid selector/source); do not treat missing evidence as proof that
an edit never existed. ValuePresent only observes nonnil value rather
than a tombstone, not a full plaintext/chunk readability proof.
ObservedContainsBase checks that one signed list contains the exact
hint; it is not proof of every observed version, all edit applicability,
writer continuity to newest state, or an authorization. No plaintext,
material, DEK or metadata leaves the operation.

## Actual local fixture

At genesis an actual creation is covered by the first real local OCI
admission. Under seq1 its verified live version V0 is used as both
Observed and Base of two separately signed genuine direct updates.
Both source roots are physically published, but seq2 covers only the
winner: independently verified current state has the winner's exact
VersionID, same ArtifactID, and the other signed old update is
unlisted in the complete known retained window. Before seq2, V0 is
known in the current Snapshot (6 manifest/26 blob GETs). After seq2,
the current Snapshot does not establish V0 (7/26); the retained
seq1 Snapshot at the horizon establishes it (7/26). An explicit
alternative from the actual signed genesis creation Commit, its
actual immediate successor at horizon and later Coverage (9/50)
establishes the same V0. Counts are the individual operations in a
synthetic local-registry focused race run, not hosted GHCR or whole
admission performance measurements.

Missing or corrupt selected retained Snapshot fails that route;
independently selected covered Commit still succeeds when old Snapshot
manifest is unavailable. Missing actual required Coverage fails the
covered route while exact retained Snapshot still verifies. Missing
current/old Commit root, incomplete supplied Coverage and mixed
Snapshot locator fail closed. A genuinely signed negative update
references another ArtifactID under V0's same StatementID: Unknown.
A separately published canonical alternate Commit envelope has identical
statement but an independently verified invalid signature, and
Coverage cannot authenticate it. Another signed/descriptor-valid
synthetic base Commit has wrong-key Changes, independently non-opening
under actual scope; a valid direct source naming that exact base
cannot turn it into a known version. At seq3 the former retained
Snapshot and covered Commit's successor are now behind horizon:
both Unknown (6/16), notwithstanding retained physical bytes.

All observation calls check the exact existing local pin, issuance
absence and provider publication counters unchanged. No actual late
import/Origin/Handles, source rewriting, base material fetch,
multi-edit base resolution, all-observed proof, actual three-way
merge, automatic/user approval, pruning/deletion or production
discovery/activation. Explicit known witness locators are test-only;
normal product discovery, cross-term and GC contracts remain separate.
