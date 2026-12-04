package wsp

import (
	"context"
	"crypto/sha512"
	"slices"
	"sync"

	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/opencontainers/go-digest"
)

// ControlMemo remembers the views LoadControl built. A view is a function of
// the workspace, the trusted genesis, the Controls storage lists (each named
// by the digest of its content) and the checkpoint: given the same four, a
// load verifies the same objects into the same view. So a load that finds the
// same listing and checkpoint takes the view built before after listing
// alone, instead of fetching and checking every Control again. Every read
// and write of a device opens a session that loads the Control, most of them
// on a DAG that has not changed.
//
// One device keeps one (app.Memory); a view says what this device accepted,
// so devices never share one. The zero value is ready to use.
type ControlMemo struct {
	mu      sync.Mutex
	entries []controlMemoEntry // newest last
	// states are the resource views LoadStates built on views of this memo.
	states []stateMemoEntry // newest last
	// revisions are the revisions verified on views of this memo, with the
	// size of their metadata.
	revisions map[digest.Digest]rememberedRevision
	// objects are the Controls, key bundles and join requests this device
	// verified.
	objects *Verifieds
	// payloads are the decoded payloads of key bundles, by bundle digest.
	payloads map[digest.Digest]*KeysPayload
}

// maxKeysPayloads bounds how many decoded key payloads a memo keeps.
const maxKeysPayloads = 4096

func (m *ControlMemo) keysPayload(d digest.Digest) *KeysPayload {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.payloads[d]
}

func (m *ControlMemo) rememberKeysPayload(d digest.Digest, p *KeysPayload) {
	if m == nil {
		return
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.payloads == nil || len(m.payloads) >= maxKeysPayloads {
		m.payloads = map[digest.Digest]*KeysPayload{}
	}
	m.payloads[d] = p
}

func (m *ControlMemo) verifieds() *Verifieds {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.objects == nil {
		m.objects = &Verifieds{}
	}
	return m.objects
}

type rememberedRevision struct {
	state *VerifiedState
	size  int
}

// revisionMemoSize bounds the verified revisions a ControlMemo keeps; past it
// the memo starts over.
const revisionMemoSize = 16384

func (m *ControlMemo) revision(d digest.Digest) (*VerifiedState, int, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	r, ok := m.revisions[d]
	return r.state, r.size, ok
}

func (m *ControlMemo) putRevision(st *VerifiedState, size int) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.revisions == nil || len(m.revisions) >= revisionMemoSize {
		m.revisions = map[digest.Digest]rememberedRevision{}
	}
	m.revisions[st.Digest] = rememberedRevision{state: st, size: size}
}

type stateMemoEntry struct {
	key  [sha512.Size384]byte
	view StateView
}

// stateMemoSize bounds the resource views a ControlMemo keeps: every
// environment of a workspace is read for its name on most operations.
const stateMemoSize = 64

type controlMemoEntry struct {
	key  [sha512.Size384]byte
	view *ControlView
}

// msgTrustedGenesis is the error a malformed trusted genesis digest gives.
const msgTrustedGenesis = "trusted genesis digest: %v"

// controlMemoSize bounds the views a ControlMemo keeps: a session loads the
// same view a few times (its own, then the newest for compactions), and a
// write adds one Control.
const controlMemoSize = 8

func (m *ControlMemo) get(key [sha512.Size384]byte) *ControlView {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range m.entries {
		if e.key == key {
			return e.view
		}
	}
	return nil
}

func (m *ControlMemo) put(key [sha512.Size384]byte, v *ControlView) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.entries) >= controlMemoSize {
		m.entries = slices.Delete(m.entries, 0, 1)
	}
	m.entries = append(m.entries, controlMemoEntry{key: key, view: v})
}

// controlKey names what a view is a function of.
func controlKey(workspace string, genesis digest.Digest, revs, cp []digest.Digest) [sha512.Size384]byte {
	h := sha512.New384()
	write := func(s string) {
		h.Write([]byte(s))
		h.Write([]byte{0})
	}
	write(workspace)
	write(string(genesis))
	listed := slices.Clone(revs)
	sortDigests(listed)
	for _, d := range listed {
		write(string(d))
	}
	write("checkpoint")
	accepted := slices.Clone(cp)
	sortDigests(accepted)
	for _, d := range slices.Compact(accepted) {
		write(string(d))
	}
	var key [sha512.Size384]byte
	h.Sum(key[:0])
	return key
}

// LoadControlWith is LoadControl remembering its views in memo (see
// ControlMemo). A nil memo remembers nothing.
func (l Limits) LoadControlWith(ctx context.Context, store storage.Store, memo *ControlMemo, workspace string, genesis digest.Digest, cp []digest.Digest) (*ControlView, error) {
	if memo == nil {
		return l.LoadControl(ctx, store, workspace, genesis, cp)
	}
	if err := validDigest(genesis); err != nil {
		return nil, invalid(msgTrustedGenesis, err)
	}
	revs, err := store.Discover(ctx, storage.KindControl, "")
	if err != nil {
		return nil, err
	}
	key := controlKey(workspace, genesis, revs, cp)
	if v := memo.get(key); v != nil {
		return v, nil
	}
	v, err := l.loadControl(ctx, store, memo, workspace, genesis, cp, revs)
	if err != nil {
		return nil, err
	}
	if v.partial {
		return v, nil
	}
	v.memo, v.memoKey = memo, key
	memo.put(key, v)
	return v, nil
}

// stateKey names what LoadStates builds on a remembered view: the view, the
// resource, what storage lists of it and the revisions the caller added.
// Revisions are named by the digest of their content, so the same names
// verify into the same view.
func stateKey(view [sha512.Size384]byte, workspace, resource string, revs, also []digest.Digest) [sha512.Size384]byte {
	h := sha512.New384()
	h.Write(view[:])
	write := func(s string) {
		h.Write([]byte(s))
		h.Write([]byte{0})
	}
	write(workspace)
	write(resource)
	for _, list := range [][]digest.Digest{revs, also} {
		sorted := slices.Clone(list)
		sortDigests(sorted)
		for _, d := range slices.Compact(sorted) {
			write(string(d))
		}
		write("also")
	}
	var key [sha512.Size384]byte
	h.Sum(key[:0])
	return key
}

// state is a copy of the resource view remembered under key, if any. The copy
// shares the graph and the verified revisions, which nobody changes, and has
// no compaction records, which the caller fills in.
func (m *ControlMemo) state(key [sha512.Size384]byte) (*StateView, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	for i := range m.states {
		if m.states[i].key == key {
			sv := m.states[i].view
			return &sv, true
		}
	}
	return nil, false
}

func (m *ControlMemo) putState(key [sha512.Size384]byte, sv *StateView) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if len(m.states) >= stateMemoSize {
		m.states = slices.Delete(m.states, 0, 1)
	}
	m.states = append(m.states, stateMemoEntry{key: key, view: *sv})
}
