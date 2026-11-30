package app

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

type MemberInfo struct {
	DeviceID    string `json:"device_id"`
	Fingerprint string `json:"fingerprint"`
	// Name is the device's own label from its join request; display only.
	Name      string `json:"name"`
	Recipient string `json:"recipient"`
	Algorithm string `json:"algorithm"`
	Admin     bool   `json:"admin"`
	// Roles are the roles the member holds; Env is the resource of an
	// environment-scoped role.
	Roles []RoleBinding `json:"roles"`
	Self  bool          `json:"self"`
}

func (a *App) selfDevice(workspace string) signing.DeviceID {
	if a.Identities == nil {
		return ""
	}
	info, err := a.Identities.Info(workspace)
	if err != nil {
		return ""
	}
	return signing.DeviceID(info.DeviceID)
}

// ListMembers returns the principals of the verified Control.
func (a *App) ListMembers(ctx context.Context) (members []MemberInfo, err error) {
	defer apperr.NormalizeInto(&err)
	s, err := a.openControl(ctx)
	if err != nil {
		return nil, err
	}
	self := a.selfDevice(s.workspace)
	for _, p := range s.head.Principals {
		roles := []RoleBinding{}
		for _, b := range s.head.Bindings {
			if b.Device == p.ID {
				roles = append(roles, RoleBinding{Role: b.Role, Env: b.Env})
			}
		}
		members = append(members, MemberInfo{DeviceID: string(p.ID), Fingerprint: p.ID.Fingerprint(), Name: p.Name, Recipient: p.Recipient,
			Algorithm: string(p.Signing.Alg), Admin: s.head.HasRole(p.ID, adminRole), Roles: roles, Self: p.ID == self})
	}
	return members, nil
}

// ApproveMember adds a pending device to the workspace Control as a member,
// then re-encrypts every environment for the new recipient set. The caller is expected to have
// shown the device's fingerprint to the admin. name is what the admin calls
// the member; "" keeps the name the device asked under. The device chose
// that one itself, so the caller shows it as unconfirmed until approval.
func (a *App) ApproveMember(ctx context.Context, deviceID, name string) (err error) {
	defer apperr.NormalizeInto(&err)
	device := signing.DeviceID(deviceID)
	if err := device.Validate(); err != nil {
		return apperr.New(apperr.CodeInvalidArgument, "invalid device id", nil)
	}
	name = strings.TrimSpace(name)
	if err := wsp.ValidateDeviceName(name); err != nil {
		return apperr.New(apperr.CodeInvalidArgument, err.Error(), nil)
	}
	return a.changeMembers(ctx, true, nil, policy.MemberApprove, policy.Target{}, func(s *session, c *wsp.Control) error {
		if _, member := c.Principal(device); member {
			return apperr.New(apperr.CodeInvalidArgument, "device is already a member", nil)
		}
		req, err := s.requestFor(ctx, device)
		if err != nil {
			return err
		}
		if name == "" {
			name = req.Name
		}
		c.Principals = append(c.Principals, wsp.Principal{ID: device, Signing: req.Signing, Recipient: req.Recipient, Name: name})
		c.SetBinding(wsp.Binding{Device: device, Role: memberRole}, true)
		return nil
	})
}

// RemoveMember removes a principal and re-encrypts every environment without
// its recipient. Plaintext the member already obtained cannot be revoked.
func (a *App) RemoveMember(ctx context.Context, deviceID string) (err error) {
	defer apperr.NormalizeInto(&err)
	device := signing.DeviceID(deviceID)
	removal := &memberRemoval{device: device, observed: map[string][]digest.Digest{}}
	return a.changeMembers(ctx, true, removal, policy.MemberRemove, policy.Target{Device: deviceID}, func(s *session, c *wsp.Control) error {
		if _, member := c.Principal(device); !member {
			return apperr.New(apperr.CodeInvalidArgument, "device is not a member", nil)
		}
		c.RemovePrincipal(device)
		if err := requireAdmin(c); err != nil {
			return err
		}
		// The current Control still authorizes the member's last writes.
		// After publishing the new Control, those writes need a checkpoint.
		if err := s.acceptCurrentStates(ctx, removal); err != nil {
			return err
		}
		latest, err := a.openControlView(ctx)
		if err != nil {
			return err
		}
		head, err := latest.view.Head()
		if err != nil {
			return err
		}
		if head.Digest != s.head.Digest || latest.cfg.Storage != s.cfg.Storage {
			return apperr.New(apperr.CodeConflict, "workspace membership or storage changed during removal; retry", nil)
		}
		return nil
	})
}

// The roles of the default policy that enbu itself hands out: every approved
// device is a member, and the founder an admin too (wsp.FounderRoles).
const (
	adminRole  = "admin"
	memberRole = "member"
)

// requireAdmin keeps the workspace manageable: a Control whose policy lets
// nobody change it could never be changed again.
func requireAdmin(c *wsp.Control) error {
	if !c.Decides() {
		return apperr.New(apperr.CodeInvalidArgument, "the workspace needs at least one admin", nil)
	}
	return nil
}

// SetAdmin gives or takes away the admin role. It does not change which
// secrets a member can read.
func (a *App) SetAdmin(ctx context.Context, deviceID string, admin bool) (err error) {
	defer apperr.NormalizeInto(&err)
	device := signing.DeviceID(deviceID)
	action := policy.RoleUnassign
	if admin {
		action = policy.RoleAssign
	}
	return a.changeMembers(ctx, false, nil, action, policy.Target{Role: adminRole}, func(s *session, c *wsp.Control) error {
		if _, member := c.Principal(device); !member {
			return apperr.New(apperr.CodeInvalidArgument, "device is not a member", nil)
		}
		c.SetBinding(wsp.Binding{Device: device, Role: adminRole}, admin)
		return requireAdmin(c)
	})
}

// changeMembers appends a Control that mutate makes, which needs action on
// target. When reencrypt is set it then re-encrypts every environment for
// the new recipient set. Changing who is an admin does not change the
// recipients, so it passes false.
func (a *App) changeMembers(ctx context.Context, reencrypt bool, removal *memberRemoval, action policy.Action, target policy.Target, mutate func(*session, *wsp.Control) error) error {
	s, err := a.openSession(ctx)
	if err != nil {
		return err
	}
	if _, member := s.head.Principal(signing.DeviceID(target.Device)); target.Device != "" && !member {
		s.Close()
		return apperr.New(apperr.CodeInvalidArgument, "device is not a member", nil)
	}
	if !s.allows(action, target) {
		s.Close()
		return apperr.New(apperr.CodeAccessDenied, "only a workspace admin can change members", nil)
	}
	v, err := wsp.UpdateControl(ctx, s.store, s.view, s.signer, func(c *wsp.Control) error { return mutate(s, c) })
	s.Close()
	if err != nil {
		var appErr *apperr.Error
		if errors.As(err, &appErr) {
			return err // validation from mutate keeps its own code
		}
		return wspError(err)
	}
	// The new Control is published. Record it so storage cannot later hide it.
	if err := a.acceptControlHead(ctx, v); err != nil {
		return err
	}
	if !reencrypt {
		return nil
	}
	// The Control is already committed here, so a failure leaves membership
	// changed but some environments still encrypted for the old recipient set.
	// Say so explicitly: retrying approve/remove would fail on the new state.
	if err := a.reencryptAll(ctx, removal); err != nil {
		if targets := removalReviewTargets(err); len(targets) != 0 {
			return apperr.Wrap(apperr.CodeRemovalWriteRace, "member removed but concurrent revisions need review before re-encryption", err, apperr.Params{
				"targets": strings.Join(targets, "\n"),
			})
		}
		return apperr.Wrap(apperr.CodeReencryptIncomplete, "membership changed but re-encryption is incomplete; run 'enbu sync' for each environment", err, nil)
	}
	return nil
}

func removalReviewTargets(err error) []string {
	switch e := err.(type) {
	case *removalWriteRace:
		return []string{e.resource + " " + e.revision.String()}
	case interface{ Unwrap() []error }:
		var targets []string
		for _, cause := range e.Unwrap() {
			targets = append(targets, removalReviewTargets(cause)...)
		}
		return targets
	default:
		if cause := errors.Unwrap(err); cause != nil {
			return removalReviewTargets(cause)
		}
		return nil
	}
}

// acceptControlHead reloads the Control DAG, which records the newest heads in
// the checkpoint, and checks that v is part of it.
func (a *App) acceptControlHead(ctx context.Context, v *wsp.Verified) error {
	s, err := a.openControlView(ctx)
	if err != nil {
		return err
	}
	if _, ok := s.view.Get(v.Digest); !ok {
		return wspError(fmt.Errorf("%w: the control just published is missing from storage", wsp.ErrRollback))
	}
	return nil
}

// acceptCurrentStates records each environment in this device's checkpoint
// before removing an author whose writes it may not have seen yet.
func (s *session) acceptCurrentStates(ctx context.Context, removal *memberRemoval) error {
	// Unknown scopes beyond the discovery budget must not prevent revocation.
	// The subsequent re-encryption reports any incomplete coverage.
	targets, _, err := s.environmentResources(ctx)
	if err != nil {
		return err
	}
	for _, t := range targets {
		_, err := s.readResourceChecked(ctx, t.resource, nil, true, func(view *wsp.StateView) error {
			observed := removal.observed[t.resource][:0]
			for _, head := range view.Heads {
				if head.Author == removal.device {
					observed = append(observed, head.Digest)
				}
			}
			removal.observed[t.resource] = observed
			return checkRemovalMetadata(view)
		})
		if IsNotFoundError(err) {
			continue // An environment without revisions has nothing to preserve.
		}
		if err != nil {
			return fmt.Errorf("reading %s before removing a member: %w", t.name, err)
		}
	}
	return nil
}

func checkRemovalMetadata(sv *wsp.StateView) error {
	for _, rev := range sv.Unavailable {
		if !sv.Compacted.Excuses(rev) {
			return wspError(fmt.Errorf("%w: revision %s metadata is unavailable", wsp.ErrInvalid, rev))
		}
	}
	return nil
}
