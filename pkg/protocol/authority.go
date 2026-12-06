package protocol

import "slices"

// Authority decides which revisions of one resource count by write
// authority, over the Control DAG given as names: who could write when, which
// Control took a right away, and what a takeover or a compaction keeps
// (spec/takeover.qnt, spec/takeover_fork.qnt). The app supplies the DAG and
// the policy's answers; Authority holds no I/O.
type Authority struct {
	// Since lists the Controls from the Control named from up to head, it first, as
	// wsp.ControlView.Since does: every descendant of from that head
	// descends from, and the Controls beside them on the way. It is empty
	// when head does not descend from from.
	Since func(from, head string) []string
	// Parents are the parents of Control c, and CountedParents those its
	// history counts (a resolution leaves out the branches it discards).
	Parents        func(c string) []string
	CountedParents func(c string) []string
	// MayWrite reports whether Control c lets device write the resource.
	MayWrite func(c, device string) (bool, error)
	// TakeoverHeads lists the revisions Control c vouches for in the
	// resource (Control.Takeovers).
	TakeoverHeads func(c string) []string
	// Memo, when set, keeps the answers of MayWriteBetween.
	Memo map[Between]bool
}

// Between names an answer of MayWriteBetween.
type Between struct {
	Control, Head, Device string
}

// Authored is a revision as Authority judges it: its name, its author and
// the Control it names.
type Authored struct {
	Rev, Author, Control string
}

// MayWriteBetween reports whether device could write the resource from
// control to head: both let it, and no Control in force between them took
// the right away.
func (a *Authority) MayWriteBetween(control, head, device string) (bool, error) {
	key := Between{control, head, device}
	if may, ok := a.Memo[key]; ok {
		return may, nil
	}
	controls := a.Since(control, head)
	_, lost, err := a.tookRightIn(controls, control, head, device)
	if err != nil {
		return false, err
	}
	may := !lost && len(controls) > 0
	if a.Memo != nil {
		a.Memo[key] = may
	}
	return may, nil
}

// TookRight returns the first Control from control to head that ends
// device's right to write the resource, and whether there is one.
func (a *Authority) TookRight(control, head, device string) (string, bool, error) {
	return a.tookRightIn(a.Since(control, head), control, head, device)
}

func (a *Authority) tookRightIn(controls []string, control, head, device string) (string, bool, error) {
	for i, c := range controls {
		lost, err := a.lostWrite(c, i == 0 || c == head, control, device)
		if err != nil || lost {
			return c, lost, err
		}
	}
	return "", false, nil
}

// lostWrite reports whether c ends device's right to write: c does not let
// device write, and c is an end of the walk, which must both let it, or a
// Control c follows did. A Control beside the one a revision names, on a
// branch that never gave the device the right, takes nothing away: an admin
// changing something else at the same time must not set aside what a writer
// wrote under a role another branch gave it.
func (a *Authority) lostWrite(c string, end bool, control, device string) (bool, error) {
	if may, err := a.MayWrite(c, device); err != nil || may {
		return false, err
	}
	if end {
		return true, nil
	}
	for _, p := range a.rightGivers(c, control) {
		if may, err := a.MayWrite(p, device); err != nil || may {
			return may, err
		}
	}
	return false, nil
}

// rightGivers are the parents of c whose right to write c ends when it does
// not give it itself. A Control that follows control ends what any parent
// gave, a discarded branch's too: a join that drops the branch which gave
// the right is where the right ends, and stays so when a later Control gives
// it again. A Control beside control, such as another resolution of the same
// fork, ends only what the parents its history counts gave: the branch it
// discarded is one the resolution control follows may have kept.
func (a *Authority) rightGivers(c, control string) []string {
	if len(a.Since(control, c)) > 0 {
		return a.Parents(c)
	}
	counted := a.CountedParents(c)
	return slices.DeleteFunc(slices.Clone(a.Parents(c)), func(p string) bool { return !slices.Contains(counted, p) })
}

// Current reports whether r's author could write under every Control from
// the one r names to head (authorMayWrite).
func (a *Authority) Current(r Authored, head string) (bool, error) {
	return a.MayWriteBetween(r.Control, head, r.Author)
}

// TookOver reports whether c is the Control that took the right to write
// from r's author: every Control from the one r names to c's parent let the
// author write, and c does not. A revision set aside earlier, or one whose
// author c leaves able to write, is not c's to vouch for: a member who lost
// the right could otherwise list their own late revision in any change the
// policy still lets them make.
func (a *Authority) TookOver(c string, r Authored) (bool, error) {
	parents := a.Parents(c)
	if len(parents) != 1 {
		return false, nil
	}
	if after, err := a.MayWrite(c, r.Author); err != nil || after {
		return false, err
	}
	return a.MayWriteBetween(r.Control, parents[0], r.Author)
}

// Vouched reports whether the Control that took the right to write from r's
// author, since the one r names and up to head, vouches for r: it lists r, or
// a revision covering it (covers reports whether listed descends from r).
// When concurrent changes each took the right away, every one of them must
// vouch for r: one of them alone would let an admin vouch, beside another
// admin's revocation, for a revision written after it.
func (a *Authority) Vouched(r Authored, head string, covers func(listed string) bool) (bool, error) {
	vouched := false
	for i, c := range a.Since(r.Control, head) {
		if i == 0 {
			continue // the Control r names
		}
		took, err := a.TookOver(c, r)
		if err != nil {
			return false, err
		}
		if !took {
			continue
		}
		if !slices.ContainsFunc(a.TakeoverHeads(c), func(listed string) bool { return listed == r.Rev || covers(listed) }) {
			return false, nil
		}
		vouched = true
	}
	return vouched, nil
}

// KeptByCompaction reports whether r is one of the floors of the compaction
// records head lists, written by someone allowed to write it then: the admin
// who compacted kept r and removed what came before, so r stands for that
// history. Like a revision the admin writes, it counts whatever happened to
// its author since.
func (a *Authority) KeptByCompaction(r Authored, head string, floors []string) (bool, error) {
	if !slices.Contains(floors, r.Rev) || len(a.Since(r.Control, head)) == 0 {
		return false, nil
	}
	return a.MayWrite(r.Control, r.Author)
}
