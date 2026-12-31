package next

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"io"
	"slices"

	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// A single resumable upload per journal. The source may be an ordinary
// file or a pipe. A retry rereads its local prefix but skips all acknowledged
// remote parts. Neither the journal nor RAM grows with the object size.
type transfer struct {
	_        struct{} `cbor:",toarray"`
	Scope    Scope
	Anchor   ID
	Access   ID
	Name     string
	Expected string
	Stream   *stream
	Proof    ID
	Move     *moveSource
}

type Progress struct {
	ID          ID
	Scope       Scope
	Name        string
	Confirmed   uint64
	MoveFrom    string
	NeedsReview bool
}

func (c *Client) Progress() (Progress, bool) {
	u := c.state.Upload
	if u == nil {
		return Progress{}, false
	}
	from := ""
	if u.Move != nil {
		from = u.Move.Name
	}
	return Progress{MoveFrom: from, ID: u.Stream.ID, Scope: u.Scope, Name: u.Name, Confirmed: u.Stream.Size, NeedsReview: c.pinned.Scopes[u.Scope] != u.Anchor}, true
}

// Upload persists an encrypted intent before transferring any bytes.
// The source must always start at offset zero, including on retry.
// No publication is visible until the signed descriptor is durable.
func (c *Client) Upload(ctx context.Context, s Scope, e Edit, src io.Reader) (ID, error) {
	return c.upload(ctx, s, e, src, nil)
}
func (c *Client) upload(ctx context.Context, s Scope, e Edit, src io.Reader, move *moveSource) (ID, error) {
	if src == nil || e.Delete || e.Data != nil {
		return ID{}, ErrInvalid
	}
	if err := c.refresh(ctx); err != nil {
		return ID{}, err
	}
	v, err := c.uploadView(ctx, s, e.Name, move)
	if err != nil {
		return ID{}, err
	}
	defer v.close()
	if !v.canWrite(c.id) {
		return ID{}, ErrDenied
	}
	if v.pending+v.invalid != 0 {
		return ID{}, ErrIncomplete
	}
	if err := c.acknowledge(ctx, v); err != nil {
		return ID{}, err
	}
	if err := v.validateEdits(move.edits(e)); err != nil {
		return ID{}, err
	}
	resuming := c.state.Upload != nil
	u, err := c.resume(v, e, move)
	if err != nil {
		return ID{}, err
	}
	initial := u.Stream.Size
	if err := c.transfer(ctx, u, src, resuming); err != nil {
		return ID{}, err
	}
	if resuming && initial == u.Stream.Size {
		// A prior PUT might have succeeded without a receipt. A shorter
		// local retry must not silently turn that suffix into an orphan.
		key := part(prefix(u.Scope, u.Stream.ID), partCount(initial))
		if _, err = c.remote.Get(ctx, key); err == nil {
			return ID{}, ErrConflict
		}
		if !errors.Is(err, ErrAbsent) {
			return ID{}, err
		}
	}
	return c.finalizeUpload(ctx, v, u)
}

func (c *Client) resume(v *view, e Edit, move *moveSource) (*transfer, error) {
	if prev := c.state.Upload; prev != nil {
		if !prev.Move.equal(move) || prev.Scope != v.scope || prev.Name != e.Name || prev.Expected != e.Expected {
			return nil, ErrPending
		}
		if prev.Access != v.access || (prev.Anchor != v.anchor && e.Anchor != v.anchor) {
			return nil, ErrLate
		}
		if prev.Anchor != v.anchor {
			return c.bindUpload(v, prev)
		}
		return prev, nil
	}
	d := c.fresh(v, e.Name)
	d.Sum = hash(nil)
	u := &transfer{Move: move, Scope: v.scope, Anchor: v.anchor, Access: v.access, Name: e.Name, Expected: e.Expected, Stream: d}
	// Only the private journal stores the opening. The descriptor and
	// all published changes carry just its commitment in Salt.
	rand.Read(u.Proof[:])
	d.Salt = commitment(u.Proof)
	d.ID = streamID(v.scope, v.access, c.id, e.Name, d.Salt)
	st := c.state
	st.Upload = u
	if err := c.save(&st); err != nil {
		return nil, err
	}
	return u, nil
}

func (c *Client) checkpointUpload(u *transfer, size uint64, sum ID) error {
	st := c.state
	next := *u
	d := *u.Stream
	d.Sum, d.Size = sum, size
	next.Stream = &d
	st.Upload = &next
	if err := c.save(&st); err != nil {
		return err
	}
	*u = next
	return nil
}

func (c *Client) transfer(ctx context.Context, u *transfer, src io.Reader, uncertain bool) error {
	buf := make([]byte, ChunkSize)
	defer clear(buf)
	sum := sha256.New()
	d := u.Stream
	// Verify every already confirmed local byte before accepting a suffix.
	for remaining := d.Size; remaining > 0; {
		if err := ctx.Err(); err != nil {
			return err
		}
		n := min(uint64(len(buf)), remaining)
		if got, err := readPart(src, buf[:n]); err != nil || got != len(buf[:n]) {
			return ErrConflict
		}
		sum.Write(buf[:n])
		remaining -= n
	}
	if !bytes.Equal(sum.Sum(nil), d.Sum[:]) {
		return ErrConflict
	}
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		n, err := readPart(src, buf)
		if err != nil {
			return err
		}
		if n == 0 {
			return nil
		}
		if u.Stream.Size%ChunkSize != 0 {
			return ErrConflict
		}
		if n < 0 || uint64(n) > ^uint64(0)-u.Stream.Size {
			return ErrLimit
		}
		if err := c.uploadPart(ctx, u, buf[:n], uncertain); err != nil {
			return err
		}
		uncertain = false
		sum.Write(buf[:n])
		if err := c.checkpointUpload(u, u.Stream.Size+uint64(n), ID(sum.Sum(nil))); err != nil {
			return err
		}
		if n < len(buf) {
			return nil
		}
	}
}

func (c *Client) uploadPart(ctx context.Context, u *transfer, data []byte, uncertain bool) error {
	x := u.Stream
	i := partCount(x.Size)
	name := part(prefix(u.Scope, x.ID), i)
	// Only the first unconfirmed ordinal can have a lost acknowledgement.
	// New ordinals use conditional creation and always verify the readback.
	if uncertain {
		raw, err := c.remote.Get(ctx, name)
		if err == nil {
			return x.verifyPreviousPart(i, raw, data)
		}
		if !errors.Is(err, ErrAbsent) {
			return err
		}
	}
	sealed, err := x.piece(i, data, true)
	if err != nil {
		return err
	}
	return put(ctx, c.remote, name, sealed)
}

func (x *stream) verifyPreviousPart(i uint64, raw, data []byte) error {
	if len(raw) > ChunkSize+64 {
		return ErrInvalid
	}
	old, err := x.piece(i, raw, false)
	if err != nil {
		return err
	}
	defer clear(old)
	if !bytes.Equal(old, data) {
		return ErrConflict
	}
	return nil
}

func (c *Client) commitUpload(ctx context.Context, v *view, u *transfer) (ID, error) {
	value, err := u.Stream.value(u.Name)
	if err != nil {
		return ID{}, err
	}
	defer wipe(value)
	edit := wire.Edit{Artifact: fileID(u.Scope, u.Name), Observed: v.heads(u.Name), Value: value}
	ch := wire.ChangesPayload{ObservedAnchor: anchor(u.Anchor), Edits: []wire.Edit{edit}}
	if m := u.Move; m != nil {
		if err := v.validateEdits(m.edits(Edit{Name: u.Name})); err != nil {
			return ID{}, err
		}
		ch.Edits = append(ch.Edits, wire.Edit{Artifact: fileID(u.Scope, m.Name), Observed: v.heads(m.Name)})
	}
	q := &queued{Scope: u.Scope, Anchor: u.Anchor}
	if err := c.sealChange(v, q, &ch); err != nil {
		return ID{}, err
	}
	st := c.state
	st.Upload = nil
	st.Outbox = append(slices.Clone(st.Outbox), q)
	if err := c.save(&st); err != nil {
		return ID{}, err
	}
	clear(u.Proof[:])
	clear(u.Stream.Key)
	return q.ID, c.Send(ctx, q.ID)
}

// Download never buffers a file. The destination is provisional until
// this call returns nil. Use a private temporary file and expose it only
// after verification. Write errors and a failed final hash are fatal.
func (c *Client) Download(ctx context.Context, s Scope, name string, version ID, dst io.Writer) error {
	if dst == nil {
		return ErrInvalid
	}
	if err := c.refresh(ctx); err != nil {
		return err
	}
	v, err := c.fileView(ctx, s, name)
	if err != nil {
		return err
	}
	defer v.close()
	value, err := v.choose(name, version)
	if err != nil {
		return err
	}
	return copyValue(s, value, c.reader(ctx), dst)
}

// RestoreDraft reads a protected local edit. A streaming draft references
// the uncommitted ciphertext already stored at its remote address.
func (c *Client) RestoreDraft(ctx context.Context, id ID, name string, dst io.Writer) error {
	if dst == nil {
		return ErrInvalid
	}
	_, q, err := c.find(id)
	if err != nil {
		return err
	}
	ch, err := wire.DecodeChangesPayload(q.Draft, budget())
	if err != nil {
		return err
	}
	defer clearEdits(ch.Edits)
	reader := c.reader(ctx)
	if len(q.Parts) > 0 {
		reader = c.local.Read
	}
	for i := range ch.Edits {
		x := ch.Edits[i].Value
		if x != nil && x.Metadata.Name == name {
			err := copyValue(q.Scope, x, reader, dst)
			if errors.Is(err, ErrAbsent) {
				return errors.Join(ErrDraftUnavailable, err)
			}
			return err
		}
	}
	return ErrMissing
}
