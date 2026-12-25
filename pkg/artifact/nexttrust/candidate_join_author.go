package nexttrust

import (
	"context"
	"crypto/rand"
	"unicode/utf8"

	agefile "filippo.io/age"

	"github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
	"github.com/enbu-net/enbu/pkg/signing"
)

const candidateJoinNameLimit = 256

// CandidateJoinAuthority contains only exact public records and authority
// card from the invite's chosen initial Root/Grant. A new requester need
// not possess any scope key; these actual signatures are checked first.
type CandidateJoinAuthority struct {
	Genesis, Grant                     nextwire.RecordRef
	RootWire, GrantWire, AuthorityCard []byte
}
type CandidateJoinPlan struct {
	Ref     nextwire.RecordRef
	Device  nextwire.DeviceID
	Nonce   artifact.ID
	Locator CandidateFixtureLocator
	Bundle  CandidateFixtureBundle
}
type CandidateReaderApproval struct {
	Join           CandidateFixtureLocator
	ExpectedDevice nextwire.DeviceID
	ExpectedNonce  artifact.ID
	Name           string
}

func validCandidateJoinName(name string) bool {
	return len(name) > 0 && len(name) <= candidateJoinNameLimit && utf8.ValidString(name)
}

// PrepareCandidateJoinRequest makes a real self-signed new-device
// request with an authority-encrypted display name and random comparison
// nonce. No scope access, registration, publication or approval follows
// from creating this signed public request.
func PrepareCandidateJoinRequest(ctx context.Context, a *CandidateJoinAuthority, signer signing.Signer, recipient, name string, b CandidateFixtureBudget) (*CandidateJoinPlan, error) {
	if a == nil || signer == nil || !validCandidateJoinName(name) {
		return nil, artifact.ErrInvalid
	}
	if b.MaxRecordBytes <= 0 || b.MaxRecordBytes > 64<<20 {
		return nil, nextwire.ErrPayloadBudget
	}
	return secretmem.Run(func() (*CandidateJoinPlan, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		r, err := CheckGenesis(a.Genesis, a.RootWire, b.MaxRecordBytes)
		if err != nil {
			return nil, err
		}
		g, err := CheckGrant(r, nil, a.Grant, a.GrantWire, b.MaxRecordBytes)
		if err != nil {
			return nil, err
		}
		if g.body.Term != 1 || g.recoveryOnly || g.body.Base != nil {
			return nil, ErrHandoverUnsupported
		}
		if err := candidateEligible(r, g); err != nil {
			return nil, err
		}
		card, id, err := nextwire.DecodeDeviceCard(a.AuthorityCard, b.MaxRecordBytes)
		if err != nil {
			return nil, err
		}
		if id != g.body.Authority {
			return nil, artifact.ErrAuthority
		}
		return candidateAuthorJoin(ctx, g, card, signer, recipient, name, b)
	})
}
func candidateAuthorJoin(ctx context.Context, g *GrantProof, authority *nextwire.DeviceCard, signer signing.Signer, recipient, name string, b CandidateFixtureBudget) (*CandidateJoinPlan, error) {
	cardWire, id, err := nextwire.EncodeDeviceCard(signer.Public(), recipient, b.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	card, _, err := nextwire.DecodeDeviceCard(cardWire, b.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	plain := []byte(name)
	sealed, err := age.EncryptForPublicKeys(plain, []string{authority.Recipient})
	clear(plain)
	if err != nil {
		return nil, err
	}
	var nonce artifact.ID
	if _, err := rand.Read(nonce[:]); err != nil {
		return nil, err
	}
	body, author, err := nextwire.EncodeJoinRequestBody(g.body.Workspace, g.body.Scope, card, sealed, nil, nonce, b.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	if author != id {
		return nil, ErrReference
	}
	sig, err := nextwire.SignStatement(nextwire.JoinStatement, body, card, signer, b.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	wire, ref, err := nextwire.EncodeJoinRequestEnvelope(body, sig, b.MaxRecordBytes)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	bundle := CandidateFixtureBundle{Role: CandidateFixtureJoinRequest, Owner: ref, Objects: [][]byte{wire}}
	_, locs, err := BuildCandidateFixtureReader([]CandidateFixtureBundle{bundle}, CandidateFixtureReaderBudget{MaxRoots: 1, MaxObjects: 1, MaxBytes: b.MaxRecordBytes + 4096})
	if err != nil {
		return nil, err
	}
	return &CandidateJoinPlan{Ref: ref, Device: id, Nonce: nonce, Locator: locs[0], Bundle: bundle}, nil
}
func candidateVerifyReaderApproval(ctx context.Context, reader candidateObjectReader, base *candidateFirstCutBase, in *CandidateFirstCutInput, approval *CandidateReaderApproval, b CandidateFixtureBudget) (*nextwire.UnverifiedJoinRequest, []byte, error) {
	return candidateVerifyAuthorityJoin(ctx, reader, base.scope.trust, in.Initial.Identity, approval, b)
}
func candidateReadAuthorityJoin(ctx context.Context, reader candidateObjectReader, t *candidateInitialTrust, loc *CandidateFixtureLocator, b CandidateFixtureBudget) (*nextwire.UnverifiedJoinRequest, []byte, error) {
	if loc == nil || t == nil {
		return nil, nil, artifact.ErrInvalid
	}
	wire, err := candidateRecord(ctx, reader, loc, CandidateFixtureJoinRequest, b.MaxRecordBytes)
	if err != nil {
		return nil, nil, err
	}
	join, err := nextwire.DecodeJoinRequest(wire, b.MaxRecordBytes)
	if err != nil {
		return nil, nil, err
	}
	j := &join.Request
	if join.Ref != loc.Owner || j.Workspace != t.anchor.body.Workspace || j.Scope != t.anchor.body.Scope || j.Pause != nil ||
		join.Device == t.device || j.Card.Key.Equal(t.card.Key) || j.Card.Recipient == t.card.Recipient {
		return nil, nil, artifact.ErrAuthority
	}
	if err := nextwire.VerifyStatementSignature(nextwire.JoinStatement, join.Body, join.Signature, &j.Card, b.MaxRecordBytes); err != nil {
		return nil, nil, err
	}
	card, id, err := nextwire.EncodeDeviceCard(j.Card.Key, j.Card.Recipient, b.MaxRecordBytes)
	if err != nil {
		return nil, nil, err
	}
	if id != join.Device {
		return nil, nil, ErrReference
	}
	return join, card, nil
}
func candidateOpenJoinDisplayName(join *nextwire.UnverifiedJoinRequest, identity *agefile.HybridIdentity) ([]byte, error) {
	if join == nil || identity == nil {
		return nil, artifact.ErrInvalid
	}
	plain, err := age.Decrypt(join.Request.Name, identity)
	if err != nil {
		return nil, err
	}
	if len(plain) == 0 || len(plain) > candidateJoinNameLimit || !utf8.Valid(plain) {
		clear(plain)
		return nil, artifact.ErrInvalid
	}
	return plain, nil
}
func candidateVerifyAuthorityJoin(ctx context.Context, reader candidateObjectReader, t *candidateInitialTrust, identity *agefile.HybridIdentity, approval *CandidateReaderApproval, b CandidateFixtureBudget) (*nextwire.UnverifiedJoinRequest, []byte, error) {
	if identity == nil || approval == nil || !validCandidateJoinName(approval.Name) {
		return nil, nil, artifact.ErrInvalid
	}
	join, card, err := candidateReadAuthorityJoin(ctx, reader, t, &approval.Join, b)
	if err != nil {
		return nil, nil, err
	}
	if join.Device != approval.ExpectedDevice || join.Request.Nonce != approval.ExpectedNonce {
		return nil, nil, artifact.ErrAuthority
	}
	plain, err := candidateOpenJoinDisplayName(join, identity)
	if err != nil {
		return nil, nil, err
	}
	clear(plain)
	return join, card, nil
}
