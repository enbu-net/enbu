package wsp

import (
	"bytes"
	"slices"

	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/opencontainers/go-digest"
)

// Successor is the workspace founded again from a Control: a new genesis, in
// other storage, that lists what the Control did. A DAG grown near its limits
// starts over there with the same members, roles, environments and policy.
// The Control that names it is signed by a device its parent lets change the
// policy, which could already hand the workspace to anyone, so a device that
// finds it moves its trust to the new genesis without asking anyone.
//
// Naming takes two Controls: first Pending, while the admin carries the
// content there and every device keeps working where it is but writes
// nothing, then without it, which every device follows. So nobody works
// there before everything written here arrived.
type Successor struct {
	Genesis digest.Digest `cbor:"genesis"`
	Storage string        `cbor:"storage"`
	Pending bool          `cbor:"pending,omitempty"`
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

// lessSuccessor orders successors by genesis, then storage, a carried one
// before the same still pending.
func lessSuccessor(a, b *Successor) bool {
	if a.Genesis != b.Genesis {
		return a.Genesis < b.Genesis
	}
	if a.Storage != b.Storage {
		return a.Storage < b.Storage
	}
	return !a.Pending && b.Pending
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

// CheckSuccessorGenesis refuses a successor genesis that lets a device read
// an environment, listed or not, that head does not let it read. Only the
// admin who founded it signed the genesis, and policy.CheckWidening, which
// every Control change obeys, does not reach across to a new genesis: without
// this, an admin who may not read an environment could found the workspace
// again listing itself, or a member removed since, as a reader, and the next
// writer would hand over the key.
func CheckSuccessorGenesis(head, genesis *Control) error {
	was, err := head.Decision()
	if err != nil {
		return err
	}
	now, err := genesis.Decision()
	if err != nil {
		return err
	}
	if device, env, ok := now.NewReader([]*policy.Decision{was}); ok {
		return invalid("the workspace founded again lets %s read %s, which the Control it was founded from does not", device, env)
	}
	return nil
}

// FoundedFrom reports whether genesis lists what c lists, so a genesis left by
// an earlier attempt to found the workspace again from c can be reused.
func FoundedFrom(genesis, c *Control) bool {
	g, h := genesis.canonical(), c.canonical()
	return samePrincipals(g.Principals, h.Principals) && slices.Equal(g.Bindings, h.Bindings) &&
		slices.EqualFunc(g.Envs, h.Envs, sameEnv) && bytes.Equal(g.Policy, h.Policy)
}
