# Next-wire structural codec (not integrated into product)

Base: draft PR #932, f276afd63711c4832961bac8ceec447ea6b5e37e.
This initial slice changes no existing wire format, signer, storage, authorization or
application path. Decode functions are structural checks only. They do not
establish that a signer has a role, a signature is valid, a reference points
to the right bytes, or a pack is authenticated/decryptable. The Commit only
has a structural one-signature/author match; tests use fake signatures.

## Implemented slice

- Device-card, record-ref, Commit body + signed-record envelope, Pack
  header, and unsigned Root, Grant and Anchor bodies according to the CDDL.
- Root uses exact two/three-field signer variants, checks genesis shape and
  threshold against distinct ordinary device-card entries (recovery entries
  do not count), and canonically re-decodes nested raw signer records.
  This is not proof that signing keys are distinct: a later trust verifier
  must normalize and validate signing public keys independently of card IDs.
- Grant distinguishes its normal base from emergency membership. Anchor
  checks the number of same-term skip links, the first skip against its
  previous field and distinct recovery-seal recipient IDs. It does not
  validate actual referenced records, membership rights or HPKE seals.
- Typed SHA-384 IDs: DeviceID hashes exact deterministic CBOR card; StatementID
  hashes body; ObjectID hashes exact stored envelope (or Pack). Re-encoding
  exact bytes rejects noncanonical encodings, shape/type/length mismatches
  and trailing bytes. This uses the existing artifact bounded codec.
- Pack kind enum and caller-supplied byte limit. A 4 MiB material payload
  tests that the old 1 MiB frame limit cannot be assumed for all next packs.
- Independent fixed Commit/Root/Grant/Anchor body, envelope, pack and
  structural card vectors written
  by a minimal Python CBOR encoder and hashed with hashlib SHA-384;
  a second independent manual encoder in tests reconstructs them. Fake key
  and signature bytes in these vectors are deliberately not cryptographic
  acceptance evidence.
- A test-only candidate key-suite mapping probes both current composite
  signing algorithms, checking the public key and allowed hybrid recipient
  with existing package functions. It does not sign or verify new records.

## Wire decisions before implementing signing and trust verification

1. Exact signed transcript. CDDL/README say
   `"enbu.sig.v1" || kind || body`. Current signing's domain interface uses
   `domain || 0x00 || body`, and composite signatures additionally bind
   the composite algorithm and outer domain internally. A test demonstrates
   the literal and domain-separated message bytes differ. Recommendation:
   specify a call to the existing Signer.Sign with a named domain and
   exact canonical body/explicit kind placement, document its separator and
   composite semantics, and freeze independently reviewed vectors. Do not
   add a bespoke signing primitive or claim this codec verifies signatures.
2. The draft public-key shape has a single suite literal "enbu.sign.v1" but
   current signing.PublicKey carries an algorithm. Today the composite
   classical halves differ by length (MLDSA87PublicKeySize + 32 or + 33);
   candidatePublicKey demonstrates that mapping for both. It is a candidate
   interpretation, not a specified rule. Prefer an explicit algorithm
   discriminator while compatibility is out of scope, or pin exact lengths
   and canonical validation to this suite in the CDDL/README.
3. Limits. Current artifact decoder bounds arrays/maps at 4096 and nested
   levels at 12; the next protocol has unbounded CDDL arrays (Coverage,
   Snapshot, etc.) and 4 MiB material chunks. Caller-local wire limits
   suffice for the small supported headers, not every future payload.
   Define record/payload-specific byte and entry bounds before accepting
   real next records. CDDL canonical encoding does not by itself impose
   semantic uniqueness/order, threshold counts, or role invariants.
4. Strict shape is not trust. The Root/Grant/Anchor structural codecs
   implement local field rules only. Threshold signature and authority
   verification require separately reviewed semantics, including distinct
   normalized signing public keys independent of encryption-key/card changes.
   Body hash and object hash both must be checked at every reference;
   comparison/authority checks occur only in verified typed state.
   The pin is not advanced until the signed record chain and new
   Snapshot/Coverage/required material are verified. Explicit recovery
   across the horizon must preserve whole-commit and origin semantics.

No product support claim, migration or beta change is made by this slice.
The new package is pure and has one existing-package dependency (artifact);
no current importer is changed. The key suite probe is test-only. Wire
decisions and Root/Grant/Anchor authority verification remain separate
reviewable work.

The stacked draft's existing CI and deterministic simulation workflows
intentionally report the non-main-base guard; actual jobs are skipped
until it is retargeted after its specification base is integrated. Local
focused verification is not a claim of hosted CI success.
