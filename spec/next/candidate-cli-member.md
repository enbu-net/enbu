# Candidate local own-member CLI (local candidate)

Explicit enbu_next_candidate root, no entry in main/subcommands or
product installer. Only one argv mode enum begin/resume, no flags,
unknown/extra argv rejected with fixed safe error. Disable Cobra flag
parsing/subcommand lookup to avoid echoing mistakenly pasted secret.
Read one bounded exact JSON positional input from stdin (can redirect
request JSON file: begin < request.json; resume < prior-position.json).
No provider URL, raw key, locator, invite token or plaintext argv.
Use the already isolated typed desktop/app adapter and actual own
member service. Shared pure JSON parser moves below RPC into tagged
desktop interface; RPC remains same header/params behavior tested.
No duplicated decoder or CLI-over-RPC, exact uint64 semantic IDs and
metadata/aggregate data bounds unchanged. Local 2MiB JSON/1MiB decoded
transport cap, not whole protocol arbitrary-file size cap; separate
streaming design required for larger material.

Begin [position, selected statement IDs, edits], Resume [position],
same tuples as candidate RPC. Explicit mode, Resume uses persisted
signed intent only, no signer, new selected roots or edits. Context
cancel before/after input returns safe interruption without provider
operation. Generic blocking stdin reader cannot be forcibly
interrupted; as existing CLI readLine, returning cancellation leaves
read for exiting process, no operation callback. No plaintext logs;
clear raw input buffer after command, not a zeroization guarantee.
Success only for checked Completed (published Commit, not Cut) or
NoPending observation. PendingUnknown/review/conflict/stage uncertain
emit one typed JSON failure envelope (OK false) and nonzero error,
no VersionIDs or raw error detail. Malformed input returns safe error.
No command registration/UI/production provider or installed binary
claim. Lower-layer actual process-death evidence not a product claim.

Actual proper upper test: unknown Begin from stdin JSON file
content, duplicate/invalid/oversize/extra argv and read failure no
write or signer; cancelled input no operation; exact fresh store and
candidate CLI Resume no signer/edits, completion exact versions,
empty NoPending, actual next selected replace/delete. Existing RPC
and app tests rerun with moved shared parser. Actual final focused race upper6.478s (new CLI1.66s, existing
app1.85/RPC1.91), desktop1.156/RPC1.064, lint0/vet/archlint.
First partial Begin uses actual caller-created synthetic JSON file
redirected as stdin; service does not write plaintext. Fresh Resume
GET23 manifests/58 blobs, no signer acquisition; actual selected
replace/delete GET43/112 own two signatures. Actual blocked stdin
cancel returned and no provider operation, exact pending preserved
on conflict; raw argv/read error and payload redacted. Default
command absence tested. Historical full prior public PR evidence
archive retained separately for subsequent PR description compaction.
