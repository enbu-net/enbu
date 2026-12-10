package protocol

// OnMissing says what a write does to a resource with no trusted revision.
type OnMissing int

const (
	// MissingCreate applies the change to empty content.
	MissingCreate OnMissing = iota
	// MissingSkip has nothing to do (a sync, a delete).
	MissingSkip
	// MissingFail needs content to change (a resolution).
	MissingFail
)

// ReadInput is what a write learned from reading the resource.
type ReadInput struct {
	OnMissing OnMissing
	// Found says the resource has a trusted revision.
	Found bool
	// Stale says the heads differ from the ones the person decided on.
	Stale bool
	// Conflicted says the heads merge with conflicts a person must settle.
	Conflicted bool
	// Overwrites says the change replaces everything it read (a purge's
	// cleared tombstone), so it settles any conflict by itself.
	Overwrites bool
	// Committed says a revision this write already published is among the
	// heads read: an earlier attempt took effect.
	Committed bool
}

// ReadStep is what a write does after reading.
type ReadStep int

const (
	// ReadChange applies the change to what was read.
	ReadChange ReadStep = iota + 1
	// ReadSkip ends the write: there is nothing to change.
	ReadSkip
	// ReadMissing fails: there is nothing to change.
	ReadMissing
	// ReadStale fails: the person decided on other heads.
	ReadStale
	// ReadConflict fails until a person settles the conflicts.
	ReadConflict
	// ReadCommitted ends the write as done: an earlier attempt published it,
	// and it forked like any write that overlapped another. Readers see it
	// among the heads, so reporting a failure would hide a change that took
	// effect.
	ReadCommitted
)

// DecideRead decides what a write does with what it read.
func DecideRead(in ReadInput) ReadStep {
	switch {
	case !in.Found && in.OnMissing == MissingSkip:
		return ReadSkip
	case !in.Found && in.OnMissing == MissingFail:
		return ReadMissing
	case !in.Found:
		return ReadChange
	case in.Stale:
		return ReadStale
	case in.Conflicted && in.Committed:
		return ReadCommitted
	case in.Conflicted && !in.Overwrites:
		return ReadConflict
	}
	return ReadChange
}

// ChangeInput is what a write knows once it applied its change.
type ChangeInput struct {
	// Found says the resource had a trusted revision.
	Found bool
	// Committed says an earlier attempt of this write is among the heads
	// read; the change is not applied again, and the heads are merged.
	Committed bool
	// Changed says the change altered the content.
	Changed bool
	// Heads is how many heads the write read.
	Heads int
	// HeadCurrent says the one head's author may still write it.
	HeadCurrent bool
	// Sync says the write only brings the resource up to date, which a
	// device that may read but not write may do for the key.
	Sync bool
	// MayWrite says this device may write the resource.
	MayWrite bool
}

// ChangeStep is what a write publishes.
type ChangeStep int

const (
	// ChangePublish publishes a revision: the change, or the merge of
	// several heads, or the same content taken over from an author who may
	// no longer write it.
	ChangePublish ChangeStep = iota + 1
	// ChangeKeysOnly leaves the data and only replaces a key that is not
	// wrapped for exactly the current readers (see KeysCurrent).
	ChangeKeysOnly
	// ChangeNothing ends the write: there is nothing to store.
	ChangeNothing
)

// DecideChange decides what a write publishes. Every write brings the
// resource up to date: a change that changes nothing still publishes to merge
// several heads or to take over a head no current writer signed. Only a
// writer does that, since readers set aside a revision its author may not
// write; a device that may only read replaces the key and leaves the rest to
// the next writer.
func DecideChange(in ChangeInput) ChangeStep {
	if in.Committed || in.Changed {
		return ChangePublish
	}
	readOnly := in.Sync && in.Found && !in.MayWrite
	upToDate := in.Heads <= 1 && (!in.Found || in.HeadCurrent)
	switch {
	case !readOnly && !upToDate:
		return ChangePublish
	case in.Found:
		return ChangeKeysOnly
	}
	return ChangeNothing
}
