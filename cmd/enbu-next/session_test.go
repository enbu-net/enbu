package main

import (
	"crypto/rand"
	"testing"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
	"github.com/enbu-net/enbu/pkg/signing"
)

func testKeys(t *testing.T) next.Keys {
	t.Helper()
	pair, err := age.GenerateKeyPair()
	must(t, err)
	seed := make([]byte, signing.SoftwareSeedSize)
	rand.Read(seed)
	defer clear(seed)
	signer, err := signing.NewSoftwareSigner(seed)
	must(t, err)
	t.Cleanup(func() { _ = signer.Close() })
	return next.Keys{Identity: pair.Identity, Signer: signer, Recipient: pair.PublicKey}
}

// This session never connects to a provider. Only the test binary has
// the in-memory workspace and identities.
func testSession(t *testing.T) *session {
	t.Helper()
	ctx := t.Context()
	r := store.NewMemory()
	c, err := next.Init(ctx, r, store.NewMemory(), testKeys(t))
	must(t, err)
	s := &session{ctx: ctx, c: c, url: "s3://example/team"}
	t.Cleanup(s.close)
	scope := c.Info().Scopes[0]
	reader, err := next.OpenAt(ctx, r, store.NewMemory(), testKeys(t), c.Pin())
	must(t, err)
	request, err := reader.Request(ctx, scope)
	must(t, err)
	must(t, c.AdmitMany(ctx, scope, []next.Admission{{
		Request: request, Device: reader.Device(), Role: next.Reader, Label: "田中",
	}}))
	return s
}

func withConflict(t *testing.T, s *session) {
	t.Helper()
	const name = "打ち合わせ.txt"
	scope := s.c.Info().Scopes[0]
	_, err := s.c.Share(s.ctx, scope, []next.Edit{{Name: name, Data: []byte("集合　9時\n場所　駅前\n")}})
	must(t, err)
	st, err := s.c.Sync(s.ctx, scope)
	must(t, err)
	token := st.Files[0].Token
	pending, err := s.c.Stage(s.ctx, scope, []next.Edit{{Name: name, Expected: token, Data: []byte("集合　10時\n場所　駅前\n")}})
	must(t, err)
	_, err = s.c.Share(s.ctx, scope, []next.Edit{{Name: name, Expected: token, Data: []byte("集合　9時\n場所　東口の時計台\n")}})
	must(t, err)
	must(t, s.c.Send(s.ctx, pending))
	must(t, s.c.Cut(s.ctx, scope))
}
