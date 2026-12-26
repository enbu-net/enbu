# Actual candidate normal handover with independent owned roots

> **Historical candidate evidence (pre-2a12551).** This file records the
> former SHA-384/XChaCha and/or experimental addressing profile, not the
> current normative wire. The exact upstream SHA-256/AES-GCM protocol
> and new validation status are in [the migration record](candidate-normative-migration.md).
> Old timings, byte counts and transport experiments are not current proof.

The #932 normal handover uses a newer threshold-signed Grant under
the pinned Root and an exact base Anchor. The new Authority must
already read the scope at that base; a valid Grant alone does not
confer decryption access. It continues from the newest old-term
Anchor it has actually found, preserving the horizon and carrying
the needed Coverage separately. Its first new-term Snapshot owns
all live material independently; the old Authority may still
execute old-term deletion plans. This fixture verifies one narrow
supplied complete path, not discovery of the newest possible term.

The positive fixture uses a genuine 2-of-2 Root and both Grants
with the two required device signatures. The new Authority is a
different actual prior reader, with its own device card, age
identity, leaf secret and HPKE key path. The old Authority's
signed ordinary Commit and same-term cut are independently checked
by both readers. The newer Grant supersedes the old in the supplied
verified observations. The new Authority signs its own first
Anchor and uses the exact known old cut as base and previous.

This candidate intentionally selects the optional whole-tree
refresh by a trusted new Authority allowed in keys.md: fresh
generation 2, unchanged reader set, unchanged authenticated roster
page refs/keys, and newly wrapped scope root. It does not claim
that an unchanged tree made by the old Authority is universally
invalid; this is not supported by this narrow candidate checker.
There is no Root update, emergency/recovery review, unknown stale
branch or membership change in this slice.

The new Anchor keeps the previous retained horizon; the distinct
new-term Coverage carry root owns the two exact old Coverage
packs signed by the old initial/cut Anchors. Both are decrypted
with the old key, checked against the original Coverage values,
and preserved independently. The new first Anchor's own Coverage
is empty (no further Commits); the authenticated new Snapshot
compares canonically to the complete audited old projection.
Both actual old/new Snapshot roots are full-read for the same
17-byte retained material. The positive local read-only fixture
previously used 14 manifest GET and 60 blob GET, not a production cost claim.

Negative checks cover stale base requiring review, wrong previous
link, missing required threshold signature, wrong new Authority
signer, a valid nonreader device that cannot open the base, missing
carry or Snapshot material, and substituting the old term's
Snapshot locator instead of the new term's own.

The separate strict loopback publication/retirement fixture first
checks the authenticated handover and every object of the owned
new Snapshot and carry roots. It then models deletion of the
covered old Commit, prior Snapshot and old Coverage roots using the
explicit local graph rule: a blob survives only while an extant
manifest in its own repository references it. Fresh clients check
all survivor objects again and confirm the retired root locators are
unavailable, with no permanent control root deletion. This is a
local mock contract, not a claim that GHCR behaves this way, nor an
authorized production deletion plan. Real backend retention remains
unverified; #932's required copy fallback must be preserved.

No durable pin, actual storage activation, automatic review,
multiple crossed Grants, cut after unknown latest discovery,
retirement planner, cross-generation old Coverage keys, or
generalized whole-tree handover claim follows.
