package nexttrust

import (
	"bytes"
	"crypto/hpke"

	agefile "filippo.io/age"
	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
)

func candidateOpenRootSecret(t *candidateInitialTrust, found *candidateLocatedLeaf, identity *agefile.HybridIdentity) ([]byte, int, error) {
	secret, err := age.Decrypt(found.wrap, identity)
	if err != nil {
		return nil, 0, err
	}
	defer func() { clear(secret) }()
	pub := found.leaf.Public
	opens := 0
	for i := len(found.path) - 1; i >= 0; i-- {
		step := &found.path[i]
		parent, err := candidateOpenParent(t, step, secret, pub)
		if err != nil {
			return nil, opens, err
		}
		clear(secret)
		secret = parent
		pub = step.public
		opens++
	}
	return bytes.Clone(secret), opens, nil
}
func candidateOpenParent(t *candidateInitialTrust, step *candidateTreeStep, secret, pub []byte) ([]byte, error) {
	if len(secret) != 32 {
		return nil, artifact.ErrInvalid
	}
	priv, err := hpke.MLKEM768X25519().DeriveKeyPair(secret)
	if err != nil {
		return nil, err
	}
	if !bytes.Equal(priv.PublicKey().Bytes(), pub) {
		return nil, artifact.ErrAuthority
	}
	a := t.anchor
	info := candidateHPKEInfo(a.body.Workspace, a.body.Scope, step.generation, step.level, step.index, step.seal.Slot)
	recipient, err := hpke.NewRecipient(step.seal.Enc, priv, hpke.HKDFSHA384(), hpke.AES256GCM(), info)
	if err != nil {
		return nil, err
	}
	parent, err := recipient.Open(nil, step.seal.CT)
	if err != nil {
		return nil, err
	}
	if len(parent) != 32 {
		clear(parent)
		return nil, artifact.ErrInvalid
	}
	return parent, nil
}
