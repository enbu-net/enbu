# Isolated current-only retained route compaction

This independent candidate is a local fixture transport representation,
not a protocol wire change, provider ownership contract or authenticated
remote locator directory. It takes the exact opaque verified current
authority receipt and existing explicit reader bindings, validates
the exact historical owner locators and ancestry as before, keeps **every
owner root** in verified order, and copies only the current Anchor's
retained object→owner hints. Historical duplicate route maps are omitted.
The input maps are not mutated or aliased. Compaction is structural: it
does not contact the provider or claim that old roots/blobs are present.
Every selected actual read still independently checks the physical
owning root, descriptor digest, size, object hash and signed protocol
context. No global search, unowned blob fetch, cap increase, or deletion.

The next candidate operation can use this current-only route context
because the actual opaque prior receipt already verifies its exact
chain, and current owner links are freshly opened. The pending and
new published Anchor are checked against the exact prior, all newly
introduced objects independently consumed, and old required objects
still fetched from their explicit actual owners. During transition
both the prior current retained map and the incoming new map are
needed. Only compact **after** independent verified readback has
established the new current receipt. Current-only routes are not
a complete historical replay witness.

## Actual measured comparisons

One authored plan per transition, actual loopback OCI publication via
the existing public local membership service with compact prior
routes, independent full and compact verification of the same exact
pending wire and the same published objects. Fresh separate readback
returns the same exact pin and status; no full check is reduced.

| Workload | Total historical route entries → current-only | Deterministic comparison CBOR bytes, full → compact | Fresh per-transition independent GET sum manifest/blob, full → compact |
| --- | --- | --- | --- |
| 16 additions, 17 total admitted readers | 1,434 → 172 | 54,038 → 8,593 | 155/771 → 155/771 |
| 60 additions, 61 total admitted readers | 20,926 → 701 | 770,030 → 34,276 | 638/3134 → 638/3134 |

The byte measurements encode the same full ordered owner table and
sorted (ObjectID, owner ordinal) tuples for both shapes. These are
**actual bytes of an experimental canonical comparison encoding only**,
not durable checkpoint/outbox wire bytes or a normative directory format.
The large reduction is duplicate hint representation (−84.1% /−95.5%
comparison bytes), not improved actual HTTP GET count, wall time or
cryptographic work. Current exact authority status GET6/17 and 7/17
respectively are unchanged, live/history 1/1. Current map itself still
grows with historical unique object IDs, and all immutable owner roots
remain declared. Neither workload satisfies the production 1000-person
or full lifecycle request target.

## Fresh process/known-history boundary and failure evidence

In each workload the 16th admission has actual interrupted publication
and exact existing staged pending/prior pin. Close and reopen the local
store, independently reconstruct prior from its known 15-step actual
signed sequence (GET180/750), reject wrong explicit mode without
writes or state changes, then resume exact pending with no signing
and require actual verified readback to advance exactly once.

After all admissions, reconstruct from actual signed genesis, explicit
known Join/Cut sequence and actual retained roots with the existing
DeriveCandidateScalePublishedRoutes; verify each exact new publication
before compacting. This **separate** full known-chain reconstruction
takes GET192/802 (16 additions) and GET763/3165 (60 additions), and
recovers the same final opaque prior identity/current route map and
durable pin. No provider publication. Old context using only a later
compact route tape fails closed; an old raw pin cannot mint a
historical proof. This is not bounded production cold discovery or
actual late-import/recovery after GC.

Actual current authority read rejects missing required retained route,
structurally eligible but physically wrong prior owner, missing actual
old authority leaf blob and corrupt exact old owning manifest, with
same local pin/no provider writes. Returned map copy cannot mutate the
same private reader; restored bytes verify current status again.
Existing ordinary/positional, role, authority, membership, outbox and
retention checks are not weakened. No runtime/default activation, new
signed/routed checkpoint format, actual GHCR, or storage retirement.
