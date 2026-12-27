# Tagged candidate application port for borrowed streamed member input

The explicit enbu_next_candidate constructor binds the actual local
StreamedService and an operation-owned runtime (exact public accepted witness,
own recipient identity, known immutable Commit resolver, signer provider).
The typed request contains only logical position, selected StatementIDs and
create/replace/delete edits with metadata, uint64 declared lengths and
borrowed one-shot readers. No file paths, arbitrary physical references,
provider addresses, keys or raw payload are returned. The app never reads,
buffers, stores or closes plaintext; reader ownership remains with the caller.
The lower streamed service retains its existing bounded chunk/memory, exact
length/EOF, authorization, replay, remote readback and single-rooted-lock
contracts. This candidate path is for nonempty streamed blob values; no new
claim about empty-file representation or general product file support.

The existing tagged buffered application and new port share one exact
owner/expected complete signed-position validator. Existing buffered
behavior, API and untagged default are unchanged. Streamed app preflights
typed shape, selected IDs, actual known resolver statement and scope,
then obtains one operation-owned signer handle on Begin and closes it once.
A conflict can acquire that handle before the lower service checks the
single lock, but cannot sign/consume another reader or write. Resume takes
position only, opens no signer, calls no selected resolver or reader, and
uses only the actual previously staged signed intent. PublishedPendingRetained
and AlreadyPublishedPendingRetained are explicitly different from completion
or cleanup. PendingUnknown, ReviewRequired, Conflict, NoPending and
StageUncertain preserve the lower service's distinctions; there is no
physical locator or invented logical version result and no raw provider,
signer, resolver, runtime or reader error detail.

Actual upper candidate test (not installed GUI or registered CLI/RPC):
distinct admitted reader and writer, actual writer promotion, existing
fixture real loopback OCI. Explicit local test-only material bounds allow
values larger than 4MiB; no default changes. First two streamed creates
produce three Pack objects, dropped actual blob upload acknowledgement
leads to PendingUnknown (GET20 manifest/51 blob, two own signatures).
The source readers have no large plaintext backing buffer; both consumed
exact lengths and were not closed by the app. Independent test-only stale
stage oracle verifies signed intent, ordered logical IDs and actual Pack
digests. Competing Begin doesn't consume its one-shot reader, sign or write.
Fresh store and new app construction Resume GET12/32 verifies actual
publication without signer/reader/resolver; exact signed pending and all
Pack bytes remain. Independent actual remote completion verifies binding.
Repeat Resume returns AlreadyPublishedPendingRetained, no writes/signing.

The second independent rooted test store selects that first genuine
published root, replaces, deletes and creates another multi-chunk binary.
Actual partial GET23/69 (three Pack objects and two more own signatures),
fresh signerless/readerless/resolverless Resume GET14/42; exact same
original order and source binding reverified independently. Both original
stores retain exact signed intents and Pack sizes/hash. No deletion.
The app does not claim the resulting Commit was accepted by an authority
Cut; existing independent lower protocol integration proves that separately.

Actual negative cases: real admitted read-only participant's own identity
and signer cannot sign/consume reader/write; stale or mismatched accepted
Anchor envelope/device, duplicate/wrong selected ID, mismatched resolver,
malformed typed edits, canceled Begin/Resume, private runtime/signer
unavailability, short/long/failing Reader each fail safely; no leaked raw
details/signatures/provider writes. Lower stage uncertainty is not silently
converted into absence, retry or cleanup. Focused final normal/race includes
the existing buffered app tests: both remain green, pinned app/upper lint0.

No product activation, default app registration, new CLI/RPC endpoint,
actual file-picker or real installed GUI, local/remote cleanup, durable
authority pin update, live-provider or scale claim. Next separate candidate
can adapt an explicit file reader to this typed port.
