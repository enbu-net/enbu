package next

import (
	"context"
	"errors"
	"slices"

	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
)

// An object that no authorized writer could have produced is quarantined.
// It is counted and never applied or acknowledged. It cannot stop work,
// because anyone who can write to storage can create one. Transport
// failures are never quarantined: they say nothing about the object.
func (v *view) quarantine(key string) {
	v.invalid++
	// The next checkpoint closes this inbox. Reclaim only exact names.
	if allowedName(v.scope, key) {
		v.retired = append(v.retired, key)
	}
}

// Withheld is a signed change that cannot be certified: it depends on a
// change absent from the inbox, or its body is missing or damaged. It gets
// no receipt, so its author keeps the draft for review.
type Withheld struct {
	Scope    Scope
	ID       ID
	Author   DeviceID
	Names    []string
	Unusable bool // The body itself is missing or damaged.
}

func (v *view) withhold(x *change, unusable bool) {
	w := Withheld{Scope: v.scope, ID: ID(x.id), Author: x.author, Unusable: unusable}
	for i := range x.edits {
		name := v.names[x.edits[i].Artifact]
		if value := x.edits[i].Value; value != nil {
			name = value.Metadata.Name
		}
		if validFile(name) {
			w.Names = append(w.Names, name)
		}
	}
	v.pending++
	v.withheld = append(v.withheld, w)
	x.wipe()
}

// holding carries findings between attempts at the same checkpoint.
type holding struct {
	skip     map[wire.StatementID]bool
	verified map[ID]bool
}

// unusableBodiesError names changes whose exact content is provably unusable.
type unusableBodiesError struct{ ids []wire.StatementID }

func (*unusableBodiesError) Error() string { return "shared content missing or damaged" }
func (*unusableBodiesError) Unwrap() error { return ErrIncomplete }

func unusable(err error) bool {
	return errors.Is(err, ErrAbsent) || errors.Is(err, ErrInvalid) || errors.Is(err, ErrLimit)
}

// update retries without changes whose bodies cannot be read. Dropping one
// can expose an older version, so continue until every body is confirmed.
// Each round excludes at least one more change.
func (c *Client) update(ctx context.Context, s Scope, edit func(*view) error) error {
	hold := &holding{skip: map[wire.StatementID]bool{}, verified: map[ID]bool{}}
	for {
		err := c.updateHolding(ctx, s, hold, edit)
		var bad *unusableBodiesError
		if !errors.As(err, &bad) {
			return err
		}
		before := len(hold.skip)
		for _, id := range bad.ids {
			hold.skip[id] = true
		}
		if len(hold.skip) == before {
			return err
		}
	}
}

// Pages of one listing can straddle two dependent uploads. Only a second
// complete listing establishes that a dependency is really missing.
func (c *Client) readHolding(ctx context.Context, s Scope, hold *holding) (*view, error) {
	for again := false; ; again = true {
		v, err := c.readSnapshot(ctx, s)
		if err != nil {
			return nil, err
		}
		v.hold = hold
		if err := c.readInbox(ctx, v); err != nil {
			v.close()
			return nil, err
		}
		if again || v.pending == len(hold.skip) {
			return v, nil
		}
		v.close()
	}
}

// TakeWithheld returns changes left out by published checkpoints, once.
func (c *Client) TakeWithheld() []Withheld {
	list := c.withheld
	c.withheld = nil
	return list
}

// Keep the notice bounded when nobody collects it.
func (c *Client) noteWithheld(v *view) {
	list := slices.Concat(c.withheld, v.withheld)
	c.withheld = list[max(0, len(list)-256):]
}
