# Proposed symmetric Pack/roster AEAD contract (not yet normative)

> **Historical candidate evidence (pre-2a12551).** This file records the
> former SHA-384/XChaCha and/or experimental addressing profile, not the
> current normative wire. The exact upstream SHA-256/AES-GCM protocol
> and new validation status are in [the migration record](candidate-normative-migration.md).
> Old timings, byte counts and transport experiments are not current proof.

Status: alternative design proposal, not an implementation or a CDDL/model
change. [Comparison and preferred XChaCha alternative](roster-aead-comparison.md)
are separate; neither is currently normative. The existing draft derives a symmetric scope data key but labels
several encrypted packs `age`. The existing `pkg/age` supports hybrid
asymmetric recipients and identities; raw HKDF output is not an age
identity. `protocol.cddl` specifies AES-256-GCM for page keys/pages but
leaves nonce/framing and page payload associated data underspecified.
This proposal is intended to make those boundaries explicit; no existing
protocol or product path is changed.

## Proposed primitive and lengths

Use standardized AES-256-GCM (96-bit random nonce, 128-bit tag) and
HKDF-SHA-384, both Go standard-library primitives. The repository already
uses `aes.NewCipher` and `cipher.NewGCMWithRandomNonce` in
`pkg/auth/tpm_store.go`; reuse the same standard construction, not the
TPM-specific key derivation. All root secrets, scope data keys, page keys
and per-version DEKs are exactly 32 bytes. The existing asymmetric key
wraps stay age/HPKE as specified: device/person-seed recipients, explicit
history grant copies, join request name encryption to an Authority, and
HPKE tree nodes/recovery seals. Do not adapt symmetric bytes to age or
weaken an asymmetric hybrid recipient format.

For clarity define:

```
scope_key = HKDF-SHA384(ikm = root_secret, salt = absent,
    info = ASCII("enbu.data-key.v1") || workspace[16] || scope[16]
           || uint64be(generation), length = 32)
```

The empty HKDF salt uses RFC 5869's default. Root secret is consumed
only by this derivation; data keys never encrypt tree secrets. Scope
key generation binds both workspace and scope and never falls back to an
older key to publish new data. Existing independent Snapshot HMAC
key derivation `enbu.snapshot.digest.v1` is unchanged.

## Encrypted Pack payload (outer Pack format version 1)

For an opaque encrypted Pack, use the base key indicated by content:

- `roster-page`: its random 32-byte page key, regenerated whenever the
  page changes. It is not a generation-specific scope key.
- `material`: that version's random 32-byte DEK (replaced per the
  reader-removal protocol).
- `snapshot`, `changes`, `coverage`, `deletions`, `history-index`,
  `history-page`, `roster-index`: the applicable scope data key, using
  the existing semantics (e.g. history page uses the accepted Anchor's
  audience key, not the resulting new generation's key).
- plaintext key tree/seat/path packs stay plaintext.

For every new sealing operation, draw independent cryptographically
random 32-byte `salt` and 12-byte GCM `nonce`. Derive a **one-message**
AEAD key, with exact deterministic CBOR AAD:

```
aad = deterministic-CBOR(["enbu.pack", 1, workspace, scope, content])
key = HKDF-SHA384(ikm = base_key, salt = salt[32],
                 info = ASCII("enbu.pack.aead.v1") || aad, length = 32)
payload = salt[32] || nonce[12] || AES-256-GCM(key, nonce, plaintext, aad)
```

The GCM result is ciphertext followed by its 16-byte authentication tag.
The `payload` field is one byte string; minimum 60 bytes (including tag).
The outer version and content kind determine the construction; no
plaintext fallback or try-other-format is permitted. In Go the final
28+plaintext bytes are produced by `cipher.NewGCMWithRandomNonce` with
nil caller nonce: that standard API generates and prefixes the nonce.
The extra random HKDF salt avoids needing a distributed per-generation
GCM nonce counter for all independent clients and chunks. The salt is
public, and changing it changes the derived key. Every new seal obtains
fresh salt from the system CSPRNG; if randomness fails, fail closed. No
reuse of a cached derived message key. A 256-bit random salt makes a
subkey collision negligible for realistic message counts; this is a
probabilistic uniqueness argument, not an absolute nonce-uniqueness proof.
The additional independent 96-bit nonce also follows the standard GCM
API. Keep explicit per-object size budgets; there is one AES-GCM seal
per bounded object (material ≤4 MiB plaintext). Random salt adds 32
bytes per object versus bare GCM's 28-byte nonce/tag overhead. At
1,000 people/16 roster pages, wrap overhead adds 512 bytes to the index;
benchmark and update load estimates only if the contract is accepted.

The AAD is the exact canonical outer header *without the payload*.
Neither a ciphertext's own object digest nor the future signed Anchor is
included, avoiding a circular reference. Do not add generation to the
AAD for all objects: a roster page encrypted with its own unchanged page
key survives scope key rotation, an existing material chunk can be held
by different roots, and a history page is read with prior audience keys
without revealing its generation in the index. The key selection and
verified reference/inner payload context are separate checks. For every
read, validate the exact Pack digest and outer header expected by the
verified parent, derive the key under the allowed context, authenticate
before parsing plaintext, and check shape/content/limits. Successful
AEAD authentication alone is not trust acceptance.

## Sealed roster page key

Retain the draft's exact non-circular AAD for a page-key wrap. The page
Pack is encrypted and hashed before its key is sealed into the index.
Use a distinct domain-separated single-message key, not the Pack AEAD
key, and the same random salt/nonce layout:

```
aad = ASCII("enbu.roster.v1") || workspace[16] || scope[16]
      || uint64be(generation) || page_object_sha384[48]
key = HKDF-SHA384(ikm = scope_key, salt = salt[32],
                 info = ASCII("enbu.roster.wrap-key.v1") || aad,
                 length = 32)
roster-ref.key = salt[32] || nonce[12]
                 || AES-256-GCM(key, nonce, page_key[32], aad)
```

The sealed key field is exactly 92 bytes in the proposed contract. Index
Pack encryption uses the scope key and the Pack header AAD above. On
scope rotation, write an authenticated new index with fresh wraps of
unchanged page keys; unchanged page ciphertext stays the same. Changed
pages get fresh page keys. A revoked device holding old scope/page keys
may still see what it already held, never the new generation's index or
new page keys. The proposed construction does not itself prove rekey,
revocation, or honest-authority behavior; existing key-tree and rekey
models/acceptance still must establish those.

## Vectors and review gates

[Independent vector](roster-aead-proposal-vector.json) contains one
canonical roster page, its page object digest, its generation-7 wrapped
page key, and the canonical index encrypted under the derived scope key.
It was created with Python cryptography HKDF/AESGCM and manually encoded
CBOR headers; fixed salt/nonce are public **test vectors only**, never
production inputs. A scratch-only cross-check with standard Go HKDF/AES-GCM and the
actual deterministic index/page Pack codecs matched the scope key,
page/index ciphertext and object IDs, and sealed key exactly. The
vector and cross-check do not implement or authorize any decryption path.

Before adoption:

1. Review the one-message salt strategy and per-object limits in the
   key-rotation/distributed writer context, including random-source
   assumptions; no nonce/key reuse across retries or processes except
   exact ciphertext re-use (which does not seal again).
2. Confirm applicability to all symmetric Pack types, unchanged-roster
   reuse, prior audience-key history reads and chunk sharing. Validate key
   length and forbid old format fallback; no migration while this draft
   is not active.
3. Amend CDDL/prose and load simulator explicitly in a separate reviewed
   specification commit; do not treat this document as the current
   normative contract.
4. Only then implement authenticated roster loading with actual key
   provenance, failure/limit handling and exact parent refs. Test altered
   workspace/scope/kind, generation/digest, salt/nonce/tag, missing
   page/index, old/new scope key and unchanged/changed page behavior. A
   checked pass must not skip seat/tree/activation/revocation/durable-pin
   validation.
