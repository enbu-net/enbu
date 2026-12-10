package app

import (
	"context"
	"errors"

	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// resourceLimitError marks a deterministic resource work bound. Member
// removal may quarantine only the target member's revisions after this error;
// ordinary reads fail closed.
type resourceLimitError struct{ reason string }

func (e *resourceLimitError) Error() string { return "resource " + e.reason }

func (e *resourceLimitError) Unwrap() error { return wsp.ErrInvalid }

func newResourceLimitError(reason string) error { return &resourceLimitError{reason: reason} }

var errQuarantinedRevision = errors.New("revision quarantined during member removal")

// decryptedContent keeps the accounting established before its map was
// materialized, so a later merge can charge cached content to the same budget.
type decryptedContent struct {
	content environment.Content
	measure contentMeasure
}

// resourceDecryptor owns one merge's aggregate budgets and cache. A content
// map is retained once and shared read-only by merge steps; callers that need
// to mutate content clone the final resourceRead as before.
type resourceDecryptor struct {
	s                   *session
	ciphertextRemaining int
	plaintextRemaining  int
	allocationRemaining int
	contents            map[digest.Digest]decryptedContent
}

func newResourceDecryptor(s *session) *resourceDecryptor {
	return &resourceDecryptor{
		s:                   s,
		ciphertextRemaining: s.app.Limits.resourceCiphertextBytes(),
		plaintextRemaining:  s.app.Limits.resourcePlaintextBytes(),
		allocationRemaining: s.app.Limits.resourceAllocationBytes(),
		contents:            map[digest.Digest]decryptedContent{},
	}
}

func (d *resourceDecryptor) decrypt(ctx context.Context, st *wsp.VerifiedState) (environment.Content, error) {
	if d.s.quarantined[st.Resource][st.Digest] {
		return nil, errQuarantinedRevision
	}
	if cached, ok := d.contents[st.Digest]; ok {
		return cached.content, nil
	}
	if cached, ok := d.s.plain[st.Digest]; ok {
		if err := d.reserve(cached.measure); err != nil {
			return nil, wspError(err)
		}
		d.contents[st.Digest] = cached
		return cached.content, nil
	}
	if d.ciphertextRemaining <= 0 {
		return nil, wspError(newResourceLimitError("ciphertext exceeds the aggregate read budget"))
	}
	ciphertext, err := wsp.ReadCiphertextLimit(ctx, d.s.store, st, int64(d.ciphertextRemaining))
	if errors.Is(err, storage.ErrTooLarge) {
		return nil, wspError(newResourceLimitError("ciphertext exceeds the aggregate read budget"))
	}
	if errors.Is(err, storage.ErrNotFound) {
		return nil, d.s.missingCiphertext(st, err)
	}
	if err != nil {
		return nil, wspError(err)
	}
	d.ciphertextRemaining -= len(ciphertext)
	plaintext, err := d.s.open(ctx, st, ciphertext)
	if err != nil {
		return nil, err
	}
	measure, err := measureContent(plaintext)
	if err != nil {
		return nil, invalidContent(err)
	}
	if err := d.reserve(measure); err != nil {
		return nil, wspError(err)
	}
	content, err := environment.Decode(plaintext)
	if err != nil {
		return nil, invalidContent(err)
	}
	cached := decryptedContent{content: content, measure: measure}
	d.contents[st.Digest] = cached
	if d.s.plain == nil {
		d.s.plain = map[digest.Digest]decryptedContent{}
	}
	d.s.plain[st.Digest] = cached
	return content, nil
}

// reserve charges retained plaintext and three working representations:
// decoded content, exploded variables, and merge/conflict output.
func (d *resourceDecryptor) reserve(measure contentMeasure) error {
	const mergeWorkingCopies = 3
	allocation := measure.allocation * mergeWorkingCopies
	if measure.plaintext > d.plaintextRemaining {
		return newResourceLimitError("plaintext exceeds the aggregate read budget")
	}
	if allocation > d.allocationRemaining {
		return newResourceLimitError("decoded content exceeds the aggregate allocation budget")
	}
	d.plaintextRemaining -= measure.plaintext
	d.allocationRemaining -= allocation
	return nil
}
