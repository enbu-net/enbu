# Symmetric AEAD format comparison (local proposal, not normative)

> **Historical candidate evidence (pre-2a12551).** This file records the
> former SHA-384/XChaCha and/or experimental addressing profile, not the
> current normative wire. The exact upstream SHA-256/AES-GCM protocol
> and new validation status are in [the migration record](candidate-normative-migration.md).
> Old timings, byte counts and transport experiments are not current proof.

The [first AES-GCM proposal](roster-aead-proposal.md) and its vector are
under review. This comparison does not change CDDL or activate a codec.
The preferred alternative below is **XChaCha20-Poly1305** if the maintainer
accepts the explicit departure from AES-GCM already named for roster
pages and page-key wraps. Use one format across symmetric Packs; keep
asymmetric age and tree HPKE as already specified. Do not support
multiple alternatives/fallback decoders in the product.

## Comparison against #932 constraints

| Candidate | Per-Pack overhead | 32-byte wrapped page key | Operational constraint | Interop/spec compatibility |
| --- | ---: | ---: | --- | --- |
| Direct AES-256-GCM, random 96-bit nonce | 28 B | 60 B | Aggregate ≤2^32 new seals per key across all clients/retries, per Go API; bound and coordinate scope-key life | NIST SP 800-38D; closest to explicit roster AES-GCM; still must specify raw symmetric Pack format |
| XChaCha20-Poly1305, random 192-bit nonce, derived role key | 40 B | 72 B | No shared nonce counter; fresh random nonce and explicit per-object/usage bounds; no nonce reuse | Go x/crypto v0.61.0 (already indirect dependency) and libsodium; XChaCha draft expired, not an IETF RFC; changes explicit roster AES-GCM design |
| Per-message HKDF AES-256-GCM, 32-byte salt and fixed all-zero 96-bit nonce | 48 B | 80 B | Exactly one new seal per derived key/salt, including across clients and restored backups; never re-seal with same salt | Standard primitives, custom composition; changes nonce framing and page-key wrap length |
| Per-message HKDF AES-256-GCM, 32-byte salt and random 96-bit nonce (first proposal) | 60 B | 92 B | Fresh salt and nonce on every new seal; one-message key; extra layer and overhead | Standard primitives, custom composition; closest AES primitive but different frame |

A fixed-nonce per-message derivation could use a 24-byte random salt for
40-byte overhead, but needs the same explicit one-seal-per-salt invariant
and reviewed composition; it saves no bytes over the standard XChaCha
construction. Do not assume deterministic object IDs are unique nonces:
the object ID depends on ciphertext, and encrypting changed data under a
reused content ID/nonce is not safe. Reusing an **existing ciphertext**
across roots is not a new encryption and does not consume another nonce.

Go's [random GCM API](https://pkg.go.dev/crypto/cipher#NewGCMWithRandomNonce)
sets an aggregate 2^32-message cap for random nonce collision risk.
#932 changes a scope key when readers change, not at a global seal count.
A workspace with unchanged membership can push indefinitely and multiple
clients use the same key; no global distributed counter/rotation bound
currently exists. A per-client 2^32 cap cannot establish the aggregate cap.
A standard extended nonce fits this architecture without a new counter
or HKDF call per message. For orientation only, the birthday upper bound
`q(q-1)/2^(n+1)` gives about 2^-33 vs 2^-129 random nonce collision
probability at q=2^32 for 96 vs 192 bits; it is **not** an overall AEAD
security proof, permission for unlimited use, or a guarantee under a
broken/replayed random source. Maintain explicit object-size and usage
limits and review authentication/tag and data-volume bounds. The
[Go NewX API](https://pkg.go.dev/golang.org/x/crypto@v0.61.0/chacha20poly1305#NewX)
expects 32-byte keys and 24-byte nonces; [libsodium](https://doc.libsodium.org/secret-key_cryptography/aead/chacha20-poly1305/xchacha20-poly1305_construction)
implements the interoperable combined ciphertext/tag form. Contrast
[NIST AES-GCM](https://csrc.nist.gov/pubs/sp/800/38/d/final) with the
[archived XChaCha Internet-Draft](https://datatracker.ietf.org/doc/draft-irtf-cfrg-xchacha/).
No FIPS requirement is currently stated; if formal NIST/FIPS compatibility
becomes a requirement, prefer reviewed bounded AES-GCM design instead.

## Alternative exact XChaCha design (only if chosen)

Keep the first proposal's exact 32-byte root/data/page/DEK lengths, scope
key derivation, trusted context selection, ciphertext reference checks,
version framing and non-circular associated data. Derive context/domain
keys once per base key and role (not for each message); use a fresh
random 24-byte nonce for each new seal. HKDF is RFC 5869; nonce and tag
are ordinary XChaCha framing, not a new crypto primitive. For a Pack:

```
aad = deterministic-CBOR(["enbu.pack", 1, workspace, scope, content])
key = HKDF-SHA384(ikm=base_key, salt=absent,
                 info=ASCII("enbu.pack.xchacha.v1") || aad, length=32)
payload = nonce[24] || XChaCha20-Poly1305(key, nonce, plaintext, aad)
```

The encrypted output includes the 16-byte tag. For the page-key wrap,
keep the exact existing raw AAD including the page's already-computed
ciphertext object ID; use a distinct role key:

```
aad = ASCII("enbu.roster.v1") || workspace[16] || scope[16]
      || uint64be(generation) || page_object_sha384[48]
key = HKDF-SHA384(ikm=scope_key, salt=absent,
                 info=ASCII("enbu.roster.wrap.xchacha.v1")
                      || workspace[16] || scope[16] || uint64be(generation),
                 length=32)
roster-ref.key = nonce[24] || XChaCha20-Poly1305(key, nonce, page_key[32], aad)
```

No page digest is in its own Pack AAD. That digest is only in the key-wrap
AAD after ciphertext exists. Existing unchanged page Packs retain their
page key and ciphertext across generation rotations; new authenticated
index rewraps those keys under the next scope role key. Old audience
history pages retain old scope base keys and role contexts, with no
public generation field added. Material chunks preserve per-version DEK
and exact referenced ciphertext reuse. Snapshot HMAC derivation separate.
Pack payload AAD must match the expected canonical header, not an
untrusted header alone; after authentication still validate plaintext
source context, shape, membership, revocation and pins. No format
fallback, no decrypt acceptance until this spec decision and models are
reviewed. The 40B overhead is 20B less than the first proposal; for 16
roster wraps that reduces the index by 320 payload bytes, and there is
no per-message HKDF (a role key may be cached in existing secret-memory
lifetime). Verify actual CPU/allocations separately on target CPUs, not
infer performance solely from overhead.

## Independent interoperability and rotation fixture

[Public XChaCha vector](roster-xchacha-proposal-vector.json) is separate
from the AES candidate. The test uses manually encoded deterministic
CBOR, Python cryptography HKDF-SHA384, and libsodium's combined
`crypto_aead_xchacha20poly1305_ietf_encrypt` for the fixed public vector.
An isolated Go 1.27.5 cross-check used the already resolved
`golang.org/x/crypto v0.61.0` `chacha20poly1305.NewX` and repository's
structural Pack/index/page codecs. Scope key, both canonical AADs,
role-specific key bytes, all ciphertexts, page-key wrap and both Pack
SHA-384 IDs matched byte-for-byte. No fixed nonce from the test vector is
permitted in production.

A scratch-only synthetic rotation fixture additionally used a changed
32-byte root secret and generation 8 and verified:

- the new wrap opens to the same page key and **exact existing page
  ciphertext** opens without re-sealing or generation binding in page AAD;
- old scope role key cannot authenticate the new index/new wrap; old
  generation AAD and altered referenced page digest fail wrap auth;
- altered Pack header AAD fails auth;
- a changed page under a new independent page key cannot authenticate
  under the old page key.

This demonstrates the stated wire proposal's interoperability and those
specific local reuse/rotation properties, not correctness of the full
key tree, cryptographic proof of the protocol, authorization/revocation
policy, or acceptance of unauthenticated supplied plaintext. The actual
repository decrypt path is deferred until spec-owner review and the
normative format amendment are complete.
