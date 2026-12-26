package nextrepo

import (
	"crypto/hpke"
	"crypto/rand"
	"encoding/binary"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func (p *genesisPacks) makeTree(person nextwire.PersonID, secret []byte) error {
	a := p.a
	seed := make([]byte, 32)
	if _, err := rand.Read(seed); err != nil {
		return err
	}
	defer clear(seed)
	priv, err := hpke.MLKEM768X25519().DeriveKeyPair(seed)
	if err != nil {
		return err
	}
	wrap, err := age.EncryptForPublicKeys(seed, []string{a.card.Recipient})
	if err != nil {
		return err
	}
	leafPlain, err := artifact.EncodeBounded([]any{uint64(0), person, priv.PublicKey().Bytes(), []any{[]any{a.device, wrap}}, a.device}, a.budget.Payload.MaxBytes)
	if err != nil {
		return err
	}
	leaf, leafID, err := a.pack(nextwire.TreeLeaf, leafPlain)
	if err != nil {
		return err
	}
	info := append([]byte("enbu.tree.v1"), a.workspace[:]...)
	info = append(info, a.scope[:]...)
	for _, n := range []uint64{1, 1, 0, 0} {
		info = binary.BigEndian.AppendUint64(info, n)
	}
	enc, sender, err := hpke.NewSender(priv.PublicKey(), hpke.HKDFSHA256(), hpke.AES256GCM(), info)
	if err != nil {
		return err
	}
	ct, err := sender.Seal(nil, secret)
	if err != nil {
		return err
	}
	rootPlain, err := artifact.EncodeBounded([]any{uint64(1), uint64(1), []any{[]any{uint64(0), leafID, enc, ct}}, a.device}, a.budget.Payload.MaxBytes)
	if err != nil {
		return err
	}
	root, rootID, err := a.pack(nextwire.TreeRoot, rootPlain)
	if err != nil {
		return err
	}
	p.tree = rootID
	p.control = append(p.control, leaf, root)
	return nil
}
