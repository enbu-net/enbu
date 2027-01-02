# Artifact protocol checks

[artifact.md](artifact.md) specifies the repository and
[artifact.cddl](artifact.cddl) specifies the closed wire types.

| Quint module | Behavior | CI depth |
| --- | --- | --- |
| `artifact_epoch` | Membership changes, current-only access and late edits | 7 |
| `artifact_lifecycle` | Outbox transitions, repeated cuts and recovery | 12 |
| `artifact_replica` | Independent observations and imports | 9 |
| `artifact_register` | Dependencies and atomic Commit delivery | 10 |

[next/](next/README.md) drafts the next protocol (Root, Grant, Anchor,
Commit, Pack) with its CDDL and four Quint models under `next/`, which
`task spec/test` and `task spec/next` (also part of `task spec/simulate`)
run. [next/runtime/](next/runtime/README.md) specifies format 5, which the
experimental client in `pkg/next` uses. It is a separate, single-owner profile
with its own small models. The models of the draft do not cover it.

Run `task spec/test` for type checking and examples, `task spec/bmc MODULE=artifact_epoch LENGTH=7`
for a bounded Apalache check, and `task spec/simulate` for randomized
histories. These finite models abstract away cryptography and storage I/O.
The Go suites in `pkg/artifact`, `pkg/artifact/repository` and
`test/simulation` exercise the implementation.

`task spec/tamarin` runs [join.spthy](join.spthy) with Tamarin and Maude.
The symbolic model assumes an authentic descriptor and an independent
device comparison. It covers signed enrollment and approval, composite
signatures, hybrid key wrapping and an independent epoch after removal.
It abstracts away encodings, policy evaluation, history grants and
concurrent administrators. The corresponding code lives in
`pkg/artifact/repository`, `pkg/signing` and `pkg/age`.

The [workflow](../.github/workflows/spec.yaml) runs on changes to the
models and the tools that check them, and nightly. The checks read no Go
code, so a pull request that changes the protocol in code must change its
model too for them to say anything about it.

`artifact_lifecycle` is checked in sixteen parts on four runners (`SHARD` and
`SHARDS` of `task spec/bmc`, [spec_bmc.py](../scripts/spec_bmc.py)): one for
the first ten steps, and fifteen that share out the invariants of the
eleventh and the transitions of the twelfth. Together they check what one
run would.
