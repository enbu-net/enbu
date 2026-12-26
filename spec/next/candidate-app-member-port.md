# Candidate app own-member publication port (local candidate)

Build-tag enbu_next_candidate only. Explicit constructor binds the
workspace, scope, own member device and exact internally accepted
Root/Grant/Anchor object position. The runtime supplies its known
public witness/own recipient handle on each operation. UI-style
public input includes only term, sequence and Anchor statement ID,
typed selected Commit statement IDs + typed create/replace/delete
edits. It cannot supply physical locators, signed/pin proof handles,
raw keys or transport addresses. The internal resolver must return
the matching known Commit locator; the underlying actual service
independently verifies the accepted state, role, causal replay,
material, exact signature and root binding. Duplicate IDs,
wrong statement and a changed exact envelope with unchanged public
statement refuse before signing. New position requires explicit
runtime reconstruction. No remote discovery claim.

Operation-owned signer acquired only by Begin, closed on return;
Resume invokes neither resolver nor signer and uses exact persisted
intent. Competing Begin may acquire a signer handle, but service
locks before signing and does not create a second signed intent.
This app-level port does not persist a signer, plaintext, or pin.
Results contain typed state and exact VersionIDs only for checked
Completed, which means published immutable member Commit; it does
not mean authority Cut accepted or UI live state. Pending/unknown
and review do not expose versions or root locator. Errors are coarse
typed safe descriptions, never wraps of callback/provider paths,
secrets, ciphertext, or raw detail.

Actual independent higher-layer test/nextcandidate fixture (existing
tagged writable loopback registry, not lower-layer reverse import): promoted member, two-artifact Begin missing
blob unknown, no versions/physical locator/secret error exposure,
existing pending conflict before another signature, stale or changed
envelope refusal, fresh store/app port Resume with no signer
acquisition, exact VersionIDs/cleanup/no additional writes when
empty. A second actual selected-root replace/delete proves typed
public IDs instead of hand-supplied physical refs; duplicate and
changed resolver statement refuse. All with the literal-loopback
fixture and actual own composite signers. No CLI/desktop endpoint,
installed GUI, production/live GHCR or product registration. Exact higher-layer focused normal 0.559s and race 2.291s;
partial Resume GET23 manifests/58 blobs, no signer acquisition.
Second selected replace/delete Begin GET43 manifests/112 blobs,
exact two own signatures; genuine read-only participant with correct
own keys rejected before signing/staging/provider writes. Wrong
own device/changed exact envelope refused. Lint0, vet, archlint.
Earlier lower-layer experimental test was moved rather than weakening
archlint; only these proper higher-layer measurements are final.
