package nexttrust

import (
	"context"
	"slices"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/secretmem"
)

// CandidateRosterChoice is only a verified-page display observation.
// A choice is not authorization; SelectCandidateExistingDevice reopens
// its actual seat and device card before creating any selection.
type CandidateRosterChoice struct {
	Name    string
	Writer  bool
	Devices []nextwire.DeviceID
}
type CandidateRosterChoicePage struct {
	Page, TotalPages int
	Choices          []CandidateRosterChoice
}

// ReadCandidateScaleRosterChoices reopens the authority proof and reads
// only the requested roster page, not the entire roster. Never expose
// approval IDs, page keys, transport locators or authority's own devices.
func ReadCandidateScaleRosterChoices(ctx context.Context, base *CandidateDeltaFixtureReader, initial *CandidateFixtureInput, prior *CandidateScaleAuthorityReceipt, page int, b CandidateFixtureBudget) (*CandidateRosterChoicePage, error) {
	if base == nil || initial == nil || !prior.valid() || page < 0 {
		return nil, artifact.ErrInvalid
	}
	return secretmem.Run(func() (*CandidateRosterChoicePage, error) {
		r, err := base.openScaleOperation(prior.proof, nil)
		if err != nil {
			return nil, err
		}
		old, err := candidateReopenScaleAuthorityReceipt(ctx, r, initial, prior.proof, b)
		if err != nil {
			return nil, err
		}
		defer old.scope.close()
		s := old.scope
		authority := s.roles[s.trust.device]
		if authority == nil || s.trust.grant.body.Authority != s.trust.device || s.membership == nil {
			return nil, artifact.ErrAuthority
		}
		if page >= len(s.roster) {
			return nil, artifact.ErrInvalid
		}
		raw, err := s.openRosterPage(ctx, r, &s.roster[page], b)
		if err != nil {
			return nil, err
		}
		defer clear(raw)
		people, err := nextwire.DecodeRosterPage(raw, b.Payload.MaxBytes)
		if err != nil {
			return nil, err
		}
		if err = candidateRosterFences(s.roster, page, people); err != nil {
			return nil, err
		}
		return candidateRosterChoices(people, authority.person.ID, old.retiredScaleDevices, s.membership, page, len(s.roster), b.Payload.MaxItems)
	})
}

func candidateRosterChoices(people []nextwire.RosterPerson, own nextwire.PersonID, retired map[nextwire.DeviceID]bool, membership *candidateRosterMembership, page, total, limit int) (*CandidateRosterChoicePage, error) {
	out := &CandidateRosterChoicePage{Page: page, TotalPages: total, Choices: make([]CandidateRosterChoice, 0, len(people))}
	remaining := limit
	for i := range people {
		p := &people[i]
		if p.ID == own || p.Leaf == nil || !slices.Contains(p.Rights, nextwire.ReadRight) {
			continue
		}
		if !membership.hasLeaf(*p.Leaf) {
			return nil, ErrCandidateMembershipTransition
		}
		row := CandidateRosterChoice{Name: p.Name, Writer: slices.Contains(p.Rights, nextwire.WriteRight)}
		for _, d := range p.Devices {
			if d.State != nextwire.ActiveDevice {
				continue
			}
			if retired[d.Device] || !membership.hasDevice(d.Device) {
				return nil, ErrCandidateMembershipTransition
			}
			if remaining <= 0 {
				return nil, nextwire.ErrPayloadBudget
			}
			remaining--
			row.Devices = append(row.Devices, d.Device)
		}
		if len(row.Devices) > 0 {
			out.Choices = append(out.Choices, row)
		}
	}
	return out, nil
}
