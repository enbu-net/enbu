package wsp

import (
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/opencontainers/go-digest"
)

// Successor is the workspace founded again from a Control: a new genesis, in
// other storage, that lists what the Control did. A DAG grown near its limits
// starts over there with the same members, roles, environments and policy.
// The Control that names it is signed by a device its parent lets change the
// policy, which could already hand the workspace to anyone, so a device that
// finds it moves its trust to the new genesis without asking anyone.
type Successor struct {
	Genesis digest.Digest `cbor:"genesis"`
	Storage string        `cbor:"storage"`
}

func (s *Successor) validate() error {
	if s == nil {
		return nil
	}
	if err := validDigest(s.Genesis); err != nil {
		return invalid("control successor genesis: %v", err)
	}
	if s.Storage == "" || len(s.Storage) > maxStorageURL {
		return invalid("control successor storage URL is empty or too long")
	}
	return nil
}

func sameSuccessor(a, b *Successor) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func successorOf(c *Control) *Successor { return c.Successor }

// lessSuccessor orders successors by genesis, then storage.
func lessSuccessor(a, b *Successor) bool {
	if a.Genesis != b.Genesis {
		return a.Genesis < b.Genesis
	}
	return a.Storage < b.Storage
}

// namedSuccessor is the successor the heads named: base's when none named
// another, else the smallest any head named, so every merge of the same
// heads names the same one. It merges standing branches only: a device that
// followed one already left, so their merge keeps it. When every branch is
// discarded, only a successor every head names is kept, so a removed admin
// cannot hand the workspace on.
func namedSuccessor(base *Control, heads []Control) *Successor {
	out := base.Successor
	for i := range heads {
		h := heads[i].Successor
		if h != nil && !sameSuccessor(h, base.Successor) && (sameSuccessor(out, base.Successor) || lessSuccessor(h, out)) {
			out = h
		}
	}
	return out
}

// NewGenesisFrom signs, as the genesis of a workspace founded again in the
// storage at storageURL, what c lists: its principals, roles, environments
// and policy, with no history or takeovers. It names storageURL as its
// storage, so it never has the digest of an earlier genesis that listed the
// same, whose checkpoints would then not match. The signer must be one of
// its principals and allowed to change the policy.
func NewGenesisFrom(c *Control, storageURL string, signer signing.Signer) ([]byte, digest.Digest, error) {
	g := Control{Workspace: c.Workspace, Principals: c.Principals, Author: signer.Public().DeviceID(), Bindings: c.Bindings, Envs: c.Envs, Policy: c.Policy, Storage: storageURL}
	blob, err := SignControl(nil, g, signer)
	if err != nil {
		return nil, "", err
	}
	d := digest.SHA384.FromBytes(blob)
	if _, err := VerifyGenesis(c.Workspace, blob, d); err != nil {
		return nil, "", err
	}
	return blob, d, nil
}
