package next

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding"
	"errors"
	hashpkg "hash"
	"maps"
	"slices"

	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// Each entry is private to this device and authenticated in the encrypted
// journal. Key by immutable source stream, not by the current snapshot.
// The SHA state may include a short plaintext tail. Never export it.
type rewrap struct {
	_      struct{} `cbor:",toarray"`
	Scope  Scope
	Dest   *stream
	Digest []byte
	Access ID
	Name   string
	Proof  ID
}

func (c *Client) finishRewrites(st *journal) error {
	previous := c.state.Rewrite
	done := st.Completing
	st.Completing = nil
	if len(done) > 0 {
		st.Rewrite = maps.Clone(previous)
	}
	for _, id := range done {
		delete(st.Rewrite, id)
	}
	if err := c.save(st); err != nil {
		return err
	}
	for _, id := range done {
		if w := previous[id]; w != nil {
			clear(w.Dest.Key)
			clear(w.Digest)
		}
	}
	return nil
}

// A replaced source can make unfinished work obsolete. A published
// destination is normally removed atomically with pin advancement. One
// still in use was published without our knowledge and is only released.
func (c *Client) trimWork(v *view) error {
	if len(c.state.Rewrite) == 0 {
		return nil
	}
	unused := map[ID]*rewrap{}
	for id, w := range c.state.Rewrite {
		if w.Scope == v.scope {
			unused[id] = w
		}
	}
	if len(unused) == 0 {
		return nil
	}
	keep := map[string]bool{}
	v.retainHistory(keep)
	for _, x := range v.live {
		if d, _ := descriptor(x.Value); d != nil {
			clear(d.Key)
			delete(unused, d.ID)
			keep[prefix(v.scope, d.ID)] = true
		}
	}
	return c.discardWork(unused, keep)
}

func (c *Client) discardWork(unused map[ID]*rewrap, keep map[string]bool) error {
	if len(unused) == 0 {
		return nil
	}
	st := c.state
	st.Abandoned = slices.Clone(st.Abandoned)
	for id, w := range unused {
		st.Completing = append(st.Completing, id)
		if keep[prefix(w.Scope, w.Dest.ID)] {
			continue
		}
		d := discard{Scope: w.Scope, Stream: w.Dest.ID, Count: partCount(w.Dest.Size) + 1, Rewritten: true, Audience: c.recipientSet()}
		// A former owner cannot check for use. The ticket lets the
		// current owner do so before deleting anything.
		var err error
		d.Ticket, err = c.cancellation(&transfer{Scope: w.Scope, Access: w.Access, Name: w.Name, Stream: w.Dest, Proof: w.Proof}, d.Count)
		if err != nil {
			return err
		}
		st.Abandoned = append(st.Abandoned, d)
	}
	return c.finishRewrites(&st)
}

func (c *Client) recordWork(src ID, w *rewrap) error {
	st := c.state
	st.Rewrite = maps.Clone(st.Rewrite)
	if st.Rewrite == nil {
		st.Rewrite = map[ID]*rewrap{}
	}
	st.Rewrite[src] = w
	if len(st.Rewrite) > 4096 {
		return ErrLimit
	}
	return c.save(&st)
}

func (c *Client) beginWork(v *view, old *stream, name string) (*rewrap, hashpkg.Hash, error) {
	digest := sha256.New()
	if w := c.state.Rewrite[old.ID]; w != nil {
		if w.Scope != v.scope || w.Dest.Size > old.Size {
			return nil, nil, ErrInvalid
		}
		if w.Dest.Size > 0 {
			decoder, ok := digest.(encoding.BinaryUnmarshaler)
			if !ok || decoder.UnmarshalBinary(w.Digest) != nil {
				return nil, nil, ErrInvalid
			}
		}
		return w, digest, nil
	}
	w := &rewrap{Scope: v.scope, Dest: c.fresh(v, name), Access: v.access, Name: name}
	rand.Read(w.Proof[:])
	w.Dest.Salt = commitment(w.Proof)
	w.Dest.ID = streamID(v.scope, v.access, c.id, name, w.Dest.Salt)
	return w, digest, c.recordWork(old.ID, w)
}

func (c *Client) rewritePiece(ctx context.Context, w *rewrap, old *stream, sum hashpkg.Hash, uncertain bool) (*rewrap, error) {
	d := *w.Dest
	i := partCount(d.Size)
	raw, err := c.remote.Get(ctx, part(prefix(w.Scope, old.ID), i))
	if err != nil {
		return nil, err
	}
	if len(raw) > ChunkSize+64 {
		return nil, ErrInvalid
	}
	data, err := old.piece(i, raw, false)
	defer clear(data)
	if err != nil || uint64(len(data)) != min(ChunkSize, old.Size-d.Size) {
		return nil, ErrInvalid
	}
	if err := c.uploadPart(ctx, &transfer{Scope: w.Scope, Stream: &d}, data, uncertain); err != nil {
		return nil, err
	}
	d.Size += uint64(len(data))
	sum.Write(data)
	encoder, ok := sum.(encoding.BinaryMarshaler)
	if !ok {
		return nil, ErrInvalid
	}
	digest, err := encoder.MarshalBinary()
	if err != nil {
		return nil, err
	}
	next := &rewrap{Scope: w.Scope, Dest: &d, Digest: digest, Access: w.Access, Name: w.Name, Proof: w.Proof}
	if err = c.recordWork(old.ID, next); err != nil {
		return nil, err
	}
	clear(w.Digest)
	return next, nil
}

func (c *Client) rewrite(ctx context.Context, v *view, value *wire.ArtifactValue, left *int) error {
	old, err := descriptor(value)
	if err != nil || old == nil {
		return ErrInvalid
	}
	defer clear(old.Key)
	uncertain := c.state.Rewrite[old.ID] != nil
	w, sum, err := c.beginWork(v, old, value.Metadata.Name)
	if err != nil {
		return err
	}
	for w.Dest.Size < old.Size {
		if *left == 0 {
			return errYield
		}
		w, err = c.rewritePiece(ctx, w, old, sum, uncertain)
		if err != nil {
			return err
		}
		uncertain = false
		*left--
	}
	if ID(sum.Sum(nil)) != old.Sum {
		return ErrInvalid
	}
	d := *w.Dest
	d.Generation, d.Sum = v.snap.Rotation.Generation, old.Sum
	replacement, err := d.value(value.Metadata.Name)
	if err != nil {
		return err
	}
	v.done = append(v.done, old.ID)
	v.retired = append(v.retired, chunks(v.scope, value)...)
	replacement.Metadata.Annotations = value.Metadata.Annotations
	wipe(value)
	*value = *replacement
	return nil
}

var errYield = errors.New("chunk budget reached")

// RekeyStep limits both file and part work. No snapshot is published for
// an incomplete destination. New streams in this generation need no work.
func (c *Client) RekeyStep(ctx context.Context, s Scope, parts int) error {
	return c.rekey(ctx, s, parts, parts)
}

func (c *Client) Rekey(ctx context.Context, s Scope, count int) error {
	return c.rekey(ctx, s, count, int(^uint(0)>>1))
}

func (c *Client) rekey(ctx context.Context, s Scope, count, parts int) error {
	if count < 1 {
		return ErrLimit
	}
	err := c.update(ctx, s, func(v *view) error {
		if v.pending+v.invalid != 0 {
			return ErrIncomplete
		}
		keys := v.rewrites(min(count, 4096))
		if len(keys) == 0 {
			return ErrMissing
		}
		for _, target := range keys {
			if err := c.rewrite(ctx, v, v.live[target.id].Value, &parts); err != nil {
				if errors.Is(err, errYield) && len(v.done) > 0 {
					break
				}
				return err
			}
			if parts == 0 {
				break
			}
		}
		return nil
	})
	if errors.Is(err, errYield) {
		return nil
	}
	return err
}
