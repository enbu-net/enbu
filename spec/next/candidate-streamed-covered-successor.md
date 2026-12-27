# Candidate read-only observation of a streamed source covered by its immediate successor

This isolated application-neutral proof is deliberately different from the
rooted completion marker. It accepts separately verified known old and current
member witnesses, both with the member's own recipient identity, a literal
read-capable transport and the exact signed original intent. There is no
Authority private input, signer, stage capability or local/remote mutation.
The candidate does not discover heads, assert newest state, give permission
to write, change the marker, decide cleanup or retire anything.

Only one exact same-term successor with unchanged keys, roster, seats, tree,
path index, horizon and no deletion plan is supported. Old and new workspace,
scope, Grant, Root, authority and member identity must match; the new signed
Anchor's previous ref must be the exact original accepted Anchor. Both
independent member scopes are freshly opened, with separately bounded old
source and current proof phases. The original intent must pass the existing
complete fresh remote verification (including exact signed/encrypted prefix,
selected replay, all material and OCI shape). Original ordered version IDs and
private value descriptors are independently derived again from that verified
signed prefix. The current exact signed successor Coverage must contain the
original Commit statement ID and no handles. Coverage and Snapshot must each
be actually obtained, authenticated and decoded under the current exact scope.

The returned opaque read-only observation exposes typed version IDs and
dispositions only, with no material keys or plaintext. A surviving value
requires actual exact original metadata, blob size, SHA-256, ordered chunks
and DEK equality with the current authenticated version, original author,
then complete independently read/decrypted material from the current Snapshot
root under the explicit current read bounds. A surviving tombstone must match
the original deletion and author. An absent original version is classified
as superseded only under the independently accepted immediate ordinary
projection and when an alternate current version of the same artifact is
itself covered by that Cut. Absence alone is not enough. That classification
does not verify a substitute's material, claim that a retired version is
recoverable, or authorize deletion; it identifies the original output as no
longer current. Sorted version and Coverage arrays bound lookup to the
specific artifact. Any missing, invalid or unsupported evidence yields no
observation (Review/Unknown), including a valid source not in Coverage, a
mixed/wrong position, different recipient, corrupt intent or unavailable old
root. No partial results.

The actual local OCI test extends the previous two real StreamedService roots
and ordinary authority Cut, retaining original commitments and all unchanged
assertions. The first root's actual output states are superseded and live; the
second's are live, tombstone, live. Fresh observation GET17/49 and GET18/57
(manifest/blob; prospective original root reads1/6 each). A third actual valid
one-edit service publication (GET26/73 HEAD4 POST3 blob PUT3 manifest PUT1,
two own signatures) is omitted from the signed Cut. It independently
authenticates the original remote source (one prospective manifest read) but
returns coverage mismatch, not covered or partly accepted. The two-root Cut
counts remain unchanged. Wrong or unchanged accepted positions and wrong
Coverage locator reject before prospective root reads; wrong current actual
recipient, tampered signed intent, insufficient current material budget,
missing/corrupted original, current Snapshot and current Coverage manifests
all return no observation. The original two and unselected third rooted
markers and every Pack remain exact; ordinary service still returns Review
from the new accepted position, and no signer/provider write or authority
pin/outbox change occurs during these observations.

No higher-term, horizon advancement, old root GC, offline import or public
cleanup proof is implemented. Explicit bounded example only, not production
scale, real registry retention, application availability or power-loss claims.
