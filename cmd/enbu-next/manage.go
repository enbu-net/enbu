package main

import (
	"io"
	"strings"

	wire "github.com/enbu-net/enbu/pkg/artifact/nextwire"
	"github.com/enbu-net/enbu/pkg/next"
)

const joinLimit = 64 << 10

func (s *session) join(o *operation, r *response) error {
	inv, err := parseInvite(o.Invite)
	if err != nil {
		return err
	}
	r.Name = inv.Store
	p, err := location(inv.Store)
	if err != nil {
		return err
	}
	r.Endpoint = p.Endpoint
	r.Recovery = inv.Scope == (next.Scope{})
	if o.Action == actInspect {
		return nil
	}
	if o.Store != "" && o.Store != inv.Store {
		return next.ErrConflict
	}
	o.Store = inv.Store
	if err := s.connect(o, inv.Pin.ForAdmission()); err != nil {
		return err
	}
	defer s.close()
	period := s.c.AdmissionPeriod()
	raw, err := s.c.Request(s.ctx, inv.Scope)
	if err != nil {
		return err
	}
	if s.c.AdmissionPeriod() != period {
		return next.ErrLate
	}
	req, err := wire.DecodeJoinRequest(raw, joinLimit)
	if err != nil {
		return err
	}
	r.Comparison = req.ComparisonCode()
	return saveBytes(o.Path, raw)
}

func (s *session) invite(scope next.Scope, r *response) error {
	if scope != (next.Scope{}) {
		status, err := s.c.Describe(s.ctx, scope)
		if err != nil {
			return err
		}
		if status.Archived {
			return next.ErrDenied
		}
	} else if err := s.c.Refresh(s.ctx); err != nil {
		return err
	}
	if s.c.Info().Owner != s.c.Device() {
		return next.ErrDenied
	}
	var err error
	r.Invite, err = encodeInvite(invite{Store: s.url, Pin: s.c.Pin(), Scope: scope})
	return err
}

func readRequest(path string, scope next.Scope) ([]byte, *wire.UnverifiedJoinRequest, error) {
	f, err := openSource(path)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = f.file.Close() }()
	raw, err := io.ReadAll(io.LimitReader(f, joinLimit+1))
	if err != nil {
		return nil, nil, err
	}
	req, err := wire.DecodeJoinRequest(raw, joinLimit)
	if err != nil || req.Request.Scope != scope {
		return nil, nil, next.ErrInvalid
	}
	return raw, req, nil
}

func checkedRequest(path, code string, scope next.Scope) ([]byte, next.DeviceID, error) {
	raw, req, err := readRequest(path, scope)
	if err != nil {
		return nil, next.DeviceID{}, err
	}
	if !strings.EqualFold(req.ComparisonCode(), code) {
		return nil, next.DeviceID{}, next.ErrDenied
	}
	return raw, req.Device, nil
}

func (s *session) approve(o *operation, scope next.Scope) error {
	if o.Batch != nil {
		return s.approveMany(o, scope)
	}
	raw, id, err := checkedRequest(o.Path, o.Code, scope)
	if err != nil {
		return err
	}
	if o.Action == actDesignate {
		return s.c.DesignateRecovery(s.ctx, raw, id)
	}
	if o.Label == "" {
		return next.ErrInvalid
	}
	return s.c.AdmitMany(s.ctx, scope, []next.Admission{{Request: raw, Device: id, Role: next.Role(o.Role), Label: o.Label}})
}

func (s *session) permissions(o *operation, scope next.Scope) error {
	var id next.DeviceID
	if err := parseHex(o.Device, id[:]); err != nil {
		return err
	}
	from, to := next.Role(o.From), next.Role(o.Role)
	if o.Review != "" {
		if o.Action != actRole || from != next.Writer || to != next.Reader {
			return next.ErrInvalid
		}
		return s.reviewDowngrade(o, scope, id)
	}
	if o.Action == actRole && o.Anchor == "" {
		return s.c.SetRole(s.ctx, scope, id, from, to)
	}
	var a next.ID
	if err := parseHex(o.Anchor, a[:]); err != nil {
		return err
	}
	switch o.Action {
	case actRole:
		return s.c.SetRoleAt(s.ctx, scope, a, id, from, to)
	case actOffboard:
		return s.c.Offboard(s.ctx, scope, a, id, from)
	case actEmergency:
		if o.ID != "" {
			var review next.ID
			if parseHex(o.ID, review[:]) != nil || review == (next.ID{}) {
				return next.ErrInvalid
			}
			return s.c.StopReviewed(s.ctx, scope, a, id, from, review)
		}
		return s.c.EmergencyRemove(s.ctx, scope, a, id, from)
	default:
		return next.ErrInvalid
	}
}

func (s *session) authority(o *operation) error {
	if o.Action == actDesignate {
		return s.approve(o, next.Scope{})
	}
	var id next.DeviceID
	if err := parseHex(o.Device, id[:]); err != nil {
		return err
	}
	var review next.ID
	if o.Review != "" && (parseHex(o.Review, review[:]) != nil || review == (next.ID{})) {
		return next.ErrInvalid
	}
	if o.Action == actTakeover {
		return s.c.TakeOverReviewed(s.ctx, id, review)
	}
	return s.c.DisableRecoveryReviewed(s.ctx, id, review)
}

func (s *session) reviewDowngrade(o *operation, scope next.Scope, id next.DeviceID) error {
	var review, anchor next.ID
	if parseHex(o.Review, review[:]) != nil || review == (next.ID{}) {
		return next.ErrInvalid
	}
	if o.Anchor != "" {
		if err := parseHex(o.Anchor, anchor[:]); err != nil {
			return err
		}
	} else {
		st, err := s.c.Describe(s.ctx, scope)
		if err != nil {
			return err
		}
		anchor = st.Anchor
	}
	return s.c.DowngradeReviewed(s.ctx, scope, anchor, id, review)
}

func (s *session) removeDevice(o *operation, r *response) error {
	var id next.DeviceID
	if o.Scope != "" || o.Anchor != "" || o.Role != "" || o.From != "" || parseHex(o.Device, id[:]) != nil {
		return next.ErrInvalid
	}
	if o.Preview {
		if o.Review != "" {
			return next.ErrInvalid
		}
		plan, err := s.c.PreviewDeviceRemoval(s.ctx, id)
		if err != nil {
			return err
		}
		r.ID, r.Affected = hexValue(plan.Review[:]), plan.Affected
		return nil
	}
	var review next.ID
	if parseHex(o.Review, review[:]) != nil || review == (next.ID{}) {
		return next.ErrInvalid
	}
	return s.c.RemoveDevice(s.ctx, id, review)
}
