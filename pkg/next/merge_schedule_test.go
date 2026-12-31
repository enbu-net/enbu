package next_test

import (
	"fmt"
	"math/rand/v2"
	"slices"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/next"
)

// The reviewer and each of the three writers have separate signing keys
// and durable journals. Schedule by logical role, never by random IDs.
type reviewRun struct {
	*team
	writers [3]*device
	ids     [3]next.ID
	e       next.Edit
	digest  next.ID
}

const (
	editLeft   = "one\nsecond\n"
	editRight  = "first\ntwo\n"
	editMerged = "one\ntwo\n"
	editThird  = "third\n"
)

func prepareReview(t *testing.T, reverse bool) *reviewRun {
	t.Helper()
	r := &reviewRun{team: setup(t)}
	for i := range r.writers {
		d := r.newDevice()
		r.join(d, r.s, next.Writer)
		r.writers[i] = d
	}
	_, err := r.admin.Upload(r.ctx, r.s, next.Edit{Name: secretFile}, strings.NewReader(original))
	ok(t, err)
	ok(t, r.admin.Cut(r.ctx, r.s))
	base := observed(r.team)
	for i, data := range []string{editLeft, editRight, editThird} {
		r.ids[i], err = r.writers[i].Stage(r.ctx, r.s, write(data, base.Expected))
		ok(t, err)
	}
	order := []int{0, 1}
	if reverse {
		slices.Reverse(order)
	}
	for _, i := range order {
		r.restart(r.writers[i])
		ok(t, r.writers[i].Send(r.ctx, r.ids[i]))
	}
	r.e = observed(r.team)
	var b []byte
	b, r.digest, err = r.admin.Suggest(r.ctx, r.s, r.e)
	ok(t, err)
	if string(b) != editMerged {
		t.Fatal("review was not the union of disjoint edits")
	}
	return r
}

func (r *reviewRun) checkViews(expected ...string) {
	r.t.Helper()
	slices.Sort(expected)
	var token string
	for _, d := range []*device{r.admin, r.writers[0], r.writers[1], r.writers[2]} {
		r.restart(d)
		st := r.status(d)
		if st.Invalid+st.Waiting != 0 || len(st.Files) != 1 {
			r.t.Fatal("incomplete view")
		}
		f := st.Files[0]
		if f.Token == "" || (token != "" && token != f.Token) {
			r.t.Fatal("divergent observed versions")
		}
		token = f.Token
		var values []string
		for _, v := range f.Versions {
			b, err := d.Read(r.ctx, r.s, secretFile, v.ID)
			ok(r.t, err)
			values = append(values, string(b))
		}
		slices.Sort(values)
		if !slices.Equal(values, expected) {
			r.t.Fatalf("got %q want %q", values, expected)
		}
	}
}

func (r *reviewRun) decision(fault string) []string {
	t := r.t
	third := r.writers[2]
	deliver := func() { ok(t, third.Send(r.ctx, r.ids[2])) }
	accept := func() error {
		_, err := r.admin.Accept(r.ctx, r.s, r.e, r.digest)
		return err
	}
	switch fault {
	case "early":
		deliver()
		want(t, accept(), next.ErrConflict)
		return []string{editLeft, editRight, editThird}
	case "regrant":
		ok(t, r.admin.SetRole(r.ctx, r.s, third.Device(), next.Writer, next.Reader))
		ok(t, r.admin.SetRole(r.ctx, r.s, third.Device(), next.Reader, next.Writer))
		want(t, accept(), next.ErrLate)
		want(t, third.Send(r.ctx, r.ids[2]), next.ErrLate)
		return []string{editLeft, editRight}
	case "late":
		ok(t, accept())
		deliver()
	default:
		remote := &simulated{Memory: r.repo, random: rand.New(rand.NewPCG(23, 89)), cap: 5}
		client, err := next.Open(r.ctx, remote, r.admin.local, r.admin.keys, next.ID{})
		ok(t, err)
		r.admin.Client = client
		remote.fault, remote.before = "e-", fault == "quota"
		if remote.before {
			want(t, accept(), next.ErrFull)
		} else {
			want(t, accept(), errOffline)
		}
		deliver()
		r.restart(r.admin)
		if !remote.before {
			ok(t, r.admin.Cut(r.ctx, r.s))
			r.prune(2)
		}
		_, err = r.admin.Maintain(r.ctx)
		ok(t, err)
	}
	return []string{editMerged, editThird}
}

func TestDSTReviewedMergeSchedules(t *testing.T) {
	t.Parallel()
	for _, reverse := range []bool{false, true} {
		for _, fault := range []string{"early", "late", "lost-ack", "quota", "regrant"} {
			t.Run(fmt.Sprintf("%s/reverse=%t", fault, reverse), func(t *testing.T) {
				t.Parallel()
				r := prepareReview(t, reverse)
				expected := r.decision(fault)
				r.checkViews(expected...)
				ok(t, r.admin.Cut(r.ctx, r.s))
				r.prune(1)
				r.checkViews(expected...)
				for i, d := range r.writers {
					if i == 2 && fault == "regrant" {
						b, err := d.Recover(r.ids[i], secretFile)
						ok(t, err)
						if string(b) != editThird || len(d.Pending()) != 1 || !d.Pending()[0].Review {
							t.Fatal("lost or automatically authorized offline draft")
						}
					} else if len(d.Pending()) != 0 {
						t.Fatal("missing receipt")
					}
				}
				if len(r.admin.Pending()) != 0 {
					t.Fatal("unconfirmed result")
				}
			})
		}
	}
}
