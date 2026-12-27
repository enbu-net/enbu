package nexttrust

import (
	"bytes"
	"context"
	"crypto/hpke"
	"errors"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

func candidateCheckRemovedTreePathForTest(ctx context.Context, reader candidateObjectReader, old *candidateAuthenticatedScope, t *candidateInitialTrust, root *candidateRootTree, plan *candidateTreePathPlan, removed *candidateLocatedLeaf, recipient *CandidateTreeEditRecipientForTest, b CandidateFixtureBudget) error {
	if _, err := candidateFindLeaf(ctx, reader, t, root, recipient.Device, b); !errors.Is(err, artifact.ErrAuthority) {
		if err != nil {
			return err
		}
		return ErrCandidateMembershipTransition
	}
	keys, err := candidateOldTreePathSecretsForTest(old.trust, removed, recipient)
	if err != nil {
		return err
	}
	defer func() {
		for _, key := range keys {
			clear(key)
		}
	}()
	// Previously known leaf/internal/root keys do not open any newly
	// introduced parent seal. This is a bounded actual synthetic key
	// check, not a claim of erasing previously obtained material.
	for _, raw := range plan.introduced {
		p, _, err := nextwire.DecodePack(raw, b.MaxPackBytes)
		if err != nil {
			return err
		}
		var level, index, generation uint64
		var seals []candidateChildSeal
		switch p.Content {
		case nextwire.TreeRoot:
			var r candidateRootTree
			if err = artifact.DecodeBounded(p.Payload, &r, b.Payload.MaxBytes); err != nil {
				return err
			}
			level, generation, seals = r.Level, r.Generation, r.Seals
		case nextwire.TreeNode:
			var n candidateTreeNode
			if err = artifact.DecodeBounded(p.Payload, &n, b.Payload.MaxBytes); err != nil {
				return err
			}
			level, index, generation, seals = n.Level, n.Index, n.Generation, n.Seals
		default:
			continue
		}
		for i := range seals {
			step := &candidateTreeStep{seal: &seals[i], generation: generation, level: level, index: index}
			for _, key := range keys {
				priv, err := hpke.MLKEM768X25519().DeriveKeyPair(key)
				if err != nil {
					return err
				}
				if got, err := candidateOpenParent(t, step, key, priv.PublicKey().Bytes()); err == nil {
					clear(got)
					return ErrCandidateRemovedLeafRetained
				}
			}
		}
	}
	return nil
}
func candidateOldTreePathSecretsForTest(t *candidateInitialTrust, found *candidateLocatedLeaf, in *CandidateTreeEditRecipientForTest) ([][]byte, error) {
	secret, err := age.Decrypt(found.wrap, in.Identity)
	if err != nil {
		return nil, err
	}
	keys := [][]byte{secret}
	keep := false
	defer func() {
		if !keep {
			for _, key := range keys {
				clear(key)
			}
		}
	}()
	pub := found.leaf.Public
	for i := len(found.path) - 1; i >= 0; i-- {
		step := &found.path[i]
		parent, err := candidateOpenParent(t, step, keys[len(keys)-1], pub)
		if err != nil {
			return nil, err
		}
		keys = append(keys, parent)
		pub = step.public
	}
	root, _, err := candidateOpenRootSecret(t, found, in.Identity)
	if err != nil {
		return nil, err
	}
	same := bytes.Equal(root, keys[len(keys)-1])
	clear(root)
	if !same {
		return nil, artifact.ErrAuthority
	}
	keep = true
	return keys, nil
}
