# Historical direct source / authenticated coverage observation (test only)

This isolated fixture builds on the opaque known-chain historical control
witness. It is not auto-import implementation or a permission/acceptance
receipt. It accepts only an explicitly supplied known historical Anchor
and exact source Commit root in the local loopback registry, reopens
actual permanent control, verifies the old writer's exact card and
Commit signature, decrypts and structurally validates that Commit's
Changes under the actual old scope key, and checks its ObservedAnchor.
The existing direct-only verifier rejects any Origin; the writer
continuity observation for these direct sources derives signer and
original-author identity from the actual signed Commit. No caller
asserted original author, names, raw keys or decrypted values are returned.
No external material chunk fetch, base resolution, whole-Commit replay,
import, approval or deletion.

For coverage, the selected current signed Anchor's known exact horizon
and actual retained Anchor records establish a same-term complete window.
Each required cut's explicit known Coverage root locator must match its
owner/role/root and actual content descriptor; for the current cut it
must be the exact locator in the verified receipt. The Coverage pack
digest signed by that cut and actual AEAD plaintext are independently
checked. Every necessary cut from the source's immediate successor to
the pinned current Anchor is read, including any later handles sets.
A missing/wrong locator, missing/corrupt actual root or pack, or
ambiguous/conflicting certification returns Unknown, not a negative
coverage result or a late-import decision. If the source's successor is
behind the signed horizon, status stays Unknown even if old Coverage is
physically still readable; an immediately preceding source whose
successor is at the horizon can still be observed by the exact previous
link. The current Anchor's own direct source is pending current.

This reducer treats repeated/conflicting certification, Covered outside
the immediate successor or Handles at that successor as unresolved,
conservatively. Pure reducer cases exercise Handles and conflicts; the
actual fixture does not author/import/handle a late source. No claim
that this observation is a normative validation change.

## Actual local fixture

A genuine extra genesis creation is authored and signed before the first
admission but withheld from publication until after its first successor.
The fixture already has a different genuine genesis creation that is
covered by the first admission. Both are independently verified as
actual old signed direct source material (Changes, not external chunks),
while observing exact actual Coverage ciphertexts.

| Pinned seq / signed horizon | Covered original | Withheld source | Checked actual Coverage cuts | Known writer positions | GET manifest/blob per source observation |
|---|---|---|---:|---:|---:|
| 0 / current | pending current | still local, not queried | 0 | 1 | 7/32 |
| 1 / genesis | covered | unlisted in complete known window | 1 | 2 | 14/58 |
| 2 / seq1 | covered | unlisted (source immediately before horizon) | 2 | 3 | 21/82 |
| 3 / seq2 | Unknown | Unknown (behind horizon) | 0 | 4 | 23/74 |

These are actual loopback observation request counts with fresh proof
sessions and an existing fixture-only transport, not ordinary runtime
performance or full admission limits. The explicit history continuity
audit is linear over its bounded known same-term chain, and cannot
prove newest provider state. UnlistedKnownWindow does not itself prove
the base resolves or authorize an import.

An exact, descriptor-valid alternate envelope with the same Statement ID
and a modified invalid signature is published only in the synthetic
loopback fixture, independently fails signature verification and is
rejected as an authenticated source. Wrong source Anchor, missing source
manifest and corrupt actual source bytes also fail. Omitted/wrong/duplicate
Coverage locator, missing/corrupt actual required Coverage root or pack,
including missing second cut after the first cut has been verified,
remain Unknown. Withheld source and retained coverage still verify
when the old genesis Snapshot manifest and its pack blob are unavailable.
At seq3 behind horizon the result is Unknown both with old Coverage
physically present and with it unavailable. Actual observations preserve
durable pin/outbox and do not issue provider writes; the initial synthetic
fixture publication/mutations are test setup only.

Remaining: actual signed Origin/handle sources, source base/current
version and material identity resolution, reviewed recovery, actual
newest discovery, cross-term and horizon transitions, durable archive
design and application integration. There is no live GHCR test, no
physical deletion/retirement guarantee, and no product activation.
