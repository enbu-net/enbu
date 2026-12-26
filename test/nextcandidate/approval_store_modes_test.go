//go:build enbu_next_candidate

package nextcandidate_test

import (
	"bytes"
	"context"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nextissuancelocal"
	"github.com/enbu-net/enbu/pkg/artifact/nextpinlocal"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
	"github.com/enbu-net/enbu/pkg/signing"
)

type approvalFixtureStore struct {
	commit  func(*nexttrust.CandidatePinReceipt, *nexttrust.CandidateScaleAuthorityReceipt, uint64)
	service func(bool) (*nextissuancelocal.Service, error)
	read    func() (*nexttrust.CandidatePinState, error)
}

func newApprovalFixtureStore(t *testing.T, f *taggedWorkspaceFixture, dir string, signed bool, card []byte, owner signing.Signer, initial *nexttrust.CandidateFixtureInput) *approvalFixtureStore {
	t.Helper()
	ctx := t.Context()
	publication := nextfixtureoci.LocalFixturePublicationBudget{Roots: f.oci, MaxBlobBytes: recordLimit, MaxPublishedBytes: 16 << 20, Mode: nextfixtureoci.ReuseUploadedBlobInOperation}
	if !signed {
		store, err := nextpinlocal.Open(dir)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.Close() })
		return &approvalFixtureStore{
			commit: func(r *nexttrust.CandidatePinReceipt, _ *nexttrust.CandidateScaleAuthorityReceipt, expected uint64) {
				if _, e := store.Commit(ctx, r, expected); e != nil {
					t.Fatal(e)
				}
			},
			service: func(bool) (*nextissuancelocal.Service, error) {
				return nextissuancelocal.NewMembership(store, f.host, controlRepo, dataRepo, f.bindings, publication)
			},
			read: func() (*nexttrust.CandidatePinState, error) { return store.Read(ctx) },
		}
	}
	store, err := nextpinlocal.OpenSignedCheckpoint(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return &approvalFixtureStore{
		commit: func(r *nexttrust.CandidatePinReceipt, a *nexttrust.CandidateScaleAuthorityReceipt, expected uint64) {
			var current *nexttrust.CandidatePinState
			if expected != 0 {
				got, e := store.Read(ctx, card, nil)
				if e != nil {
					t.Fatal(e)
				}
				state, e := got.State()
				if e != nil {
					t.Fatal(e)
				}
				current = &state
			}
			next, changed, e := nexttrust.ApplyCandidatePin(current, r, expected)
			if e != nil || !changed {
				t.Fatal(next, changed, e)
			}
			p, e := nexttrust.PrepareCandidateSignedLocalCheckpoint(next, r, a, card, owner)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = store.Commit(ctx, r, p, card, expected); e != nil {
				t.Fatal(e)
			}
		},
		service: func(fresh bool) (*nextissuancelocal.Service, error) {
			local := store
			if fresh {
				var e error
				local, e = nextpinlocal.OpenSignedCheckpoint(dir)
				if e != nil {
					return nil, e
				}
				t.Cleanup(func() { _ = local.Close() })
			}
			return nextissuancelocal.NewSignedMembership(ctx, local, f.host, controlRepo, dataRepo, f.bindings, publication, initial, f.budget, func(context.Context) (signing.Signer, error) {
				return signing.NewSoftwareSigner(bytes.Repeat([]byte{1}, signing.SoftwareSeedSize))
			})
		},
		read: func() (*nexttrust.CandidatePinState, error) {
			got, e := store.Read(ctx, card, nil)
			if e != nil {
				return nil, e
			}
			state, e := got.State()
			if e != nil {
				return nil, e
			}
			return &state, nil
		},
	}
}

type approvalMode struct {
	name   string
	signed bool
}

func approvalModes() []approvalMode {
	return []approvalMode{{name: "v1"}, {name: "signed", signed: true}}
}
