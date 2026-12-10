package app

import (
	"context"
	"errors"
	"fmt"
	"maps"

	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// ciphertextGoneError is a verified revision whose ciphertext storage no longer has.
type ciphertextGoneError struct{ rev digest.Digest }

func (e ciphertextGoneError) Error() string {
	return "the ciphertext of " + e.rev.String() + " is gone"
}

// decrypt reads the ciphertext of one verified revision, checks it is the one
// the signed State names, and decrypts it. This is the only place a revision's
// blob is transferred, so only revisions whose content is used cost anything.
func (s *session) decrypt(ctx context.Context, st *wsp.VerifiedState) (environment.Content, error) {
	if cached, ok := s.plain[st.Digest]; ok {
		return maps.Clone(cached.content), nil
	}
	cached, err := s.fetchAndDecrypt(ctx, st)
	if err != nil {
		return nil, err
	}
	if s.plain == nil {
		s.plain = map[digest.Digest]decryptedContent{}
	}
	s.plain[st.Digest] = cached
	return maps.Clone(cached.content), nil
}

func (s *session) fetchAndDecrypt(ctx context.Context, st *wsp.VerifiedState) (decryptedContent, error) {
	ciphertext, err := wsp.ReadCiphertext(ctx, s.store, st)
	// A signed state exists, so a missing blob is lost data, never an empty
	// environment. Treating it as not-found lets mutations replace its content.
	if errors.Is(err, storage.ErrNotFound) {
		return decryptedContent{}, s.missingCiphertext(st, err)
	}
	if err != nil {
		return decryptedContent{}, wspError(err)
	}
	plaintext, err := s.open(ctx, st, ciphertext)
	if err != nil {
		return decryptedContent{}, err
	}
	measure, err := measureContent(plaintext)
	if err != nil {
		return decryptedContent{}, invalidContent(err)
	}
	content, err := environment.Decode(plaintext)
	if err != nil {
		return decryptedContent{}, invalidContent(err)
	}
	return decryptedContent{content: content, measure: measure}, nil
}

func (s *session) missingCiphertext(st *wsp.VerifiedState, err error) error {
	return wspError(fmt.Errorf("%w: ciphertext for %s is missing: %w", wsp.ErrRollback, st.Digest, errors.Join(ciphertextGoneError{st.Digest}, err)))
}

func invalidContent(err error) error { return wspError(fmt.Errorf("%w: %w", wsp.ErrInvalid, err)) }
