package repository

import (
	"crypto/sha512"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/signing"
)

func TestSignedCommit(t *testing.T) {
	t.Parallel()
	signer, err := signing.NewSoftwareSigner(make([]byte, signing.SoftwareSeedSize))
	if err != nil {
		t.Fatal(err)
	}
	defer signer.Close()
	c := Commit{Workspace: artifact.ID{1}, Scope: artifact.ID{2}, Control: artifact.Digest{3}, Keys: artifact.Digest{4}, Payload: artifact.Digest{5}}
	frame, link, err := c.Sign(signer)
	if err != nil {
		t.Fatal(err)
	}
	if link != sha512.Sum384(frame) {
		t.Fatal("wrong commit ID")
	}
	key := signer.Public()
	got, err := VerifyCommit(frame, link, c.Workspace, c.Scope, key)
	if err != nil {
		t.Fatal(err)
	}
	if got.Payload != c.Payload || got.Control != c.Control || got.Keys != c.Keys {
		t.Fatal("commit links changed")
	}
	reject := func(data []byte, digest artifact.Digest, workspace, scope artifact.ID) {
		t.Helper()
		if _, err := VerifyCommit(data, digest, workspace, scope, key); err == nil {
			t.Fatal("accepted invalid commit")
		}
	}
	reject(frame, artifact.Digest{}, c.Workspace, c.Scope)
	reject(frame, link, c.Scope, c.Workspace)
	appended := append([]byte{}, frame...)
	appended = append(appended, 0)
	reject(appended, sha512.Sum384(appended), c.Workspace, c.Scope)
	var env signed
	if err := artifact.DecodeFrame(frame, &env); err != nil {
		t.Fatal(err)
	}
	env.Signature[0] ^= 1
	changed, err := artifact.EncodeFrame(&env)
	if err != nil {
		t.Fatal(err)
	}
	reject(changed, sha512.Sum384(changed), c.Workspace, c.Scope)
	env.Signature, err = signer.Sign("enbu.commit", env.Body)
	if err != nil {
		t.Fatal(err)
	}
	changed, err = artifact.EncodeFrame(&env)
	if err != nil {
		t.Fatal(err)
	}
	reject(changed, sha512.Sum384(changed), c.Workspace, c.Scope)
}

func TestCommitWireVersion(t *testing.T) {
	t.Parallel()
	signer, err := signing.NewSoftwareSigner(make([]byte, signing.SoftwareSeedSize))
	if err != nil {
		t.Fatal(err)
	}
	defer signer.Close()
	body := Commit{Workspace: artifact.ID{1}, Scope: artifact.ID{2}, Control: artifact.Digest{3}, Keys: artifact.Digest{4}, Payload: artifact.Digest{5}}
	frame, id, err := body.Sign(signer)
	if err != nil {
		t.Fatal(err)
	}
	key := signer.Public()
	got, err := VerifyCommit(frame, id, body.Workspace, body.Scope, key)
	if err != nil || got.Version != 1 {
		t.Fatalf("wrong wire version: %v, %v", got, err)
	}
	var envelope signed
	if err := artifact.DecodeFrame(frame, &envelope); err != nil {
		t.Fatal(err)
	}
	if err := signing.Verify(key, "enbu.artifact.v1", envelope.Body, envelope.Signature); err != nil {
		t.Fatal(err)
	}
	got.Version++
	other, link, err := signStatement(signer, got)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyCommit(other, link, body.Workspace, body.Scope, key); err == nil {
		t.Fatal("accepted another wire version")
	}
}
