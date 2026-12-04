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
)

type MemberInfo struct {
	DeviceID    string `json:"device_id"`
	Fingerprint string `json:"fingerprint"`
	// Name is the device's own label from its join request; display only.
	Name      string `json:"name"`
	Recipient string `json:"recipient"`
	Algorithm string `json:"algorithm"`
	// ManagesMembers is whether the policy lets the device approve others.
	ManagesMembers bool `json:"manages_members"`
	// Roles are the roles the member holds; Env is the resource of an
	// environment-scoped role.
	Roles []RoleBinding `json:"roles"`
	Self  bool          `json:"self"`
}

func (a *App) selfDevice(ctx context.Context, workspace string) signing.DeviceID {
	if a.Identities == nil {
		return ""
	}
	info, err := a.Identities.Info(ctx, workspace)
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
	self := a.selfDevice(ctx, s.workspace)
	d, err := s.decisionAt(s.head)
	if err != nil {
		return nil, err
	}
	for _, p := range s.head.Principals {
		roles := []RoleBinding{}
		for _, b := range s.head.Bindings {
			if b.Device == p.ID {
				roles = append(roles, RoleBinding{Role: b.Role, Env: b.Env})
			}
		}
		members = append(members, MemberInfo{DeviceID: string(p.ID), Fingerprint: p.ID.Fingerprint(), Name: p.Name, Recipient: p.Recipient,
			Algorithm: string(p.Signing.Alg), ManagesMembers: d.Allowed(string(p.ID), policy.MemberApprove, policy.Target{}), Roles: roles, Self: p.ID == self})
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
			// The id is derived from the device's signing key, so this is
			// the same device, approved before: finish re-encrypting.
			return errAlreadyChanged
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
	removal := &memberRemoval{device: device}
	return a.changeMembers(ctx, true, removal, policy.MemberRemove, policy.Target{Device: deviceID}, func(s *session, c *wsp.Control) error {
		if _, member := c.Principal(device); !member {
			return apperr.New(apperr.CodeInvalidArgument, msgNotMember, nil)
		}
		c.RemovePrincipal(device)
		if err := requireAdmin(c); err != nil {
			return err
		}
		// The current Control still authorizes the member's last writes.
		// After publishing the new Control, those writes need a checkpoint.
		if err := s.acceptCurrentStates(ctx); err != nil {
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

// errAlreadyChanged is returned by a member change that the Control already
// holds: a retry after re-encryption failed part way.
var errAlreadyChanged = errors.New("member change already published")

// wasPrincipal reports whether any verified Control listed device, so running
// a removal again re-encrypts instead of failing, while an id that was never a
// member still fails.
func (s *session) wasPrincipal(device signing.DeviceID) bool {
	for _, d := range s.view.Digests() {
		if c, ok := s.view.Get(d); ok {
			if _, member := c.Principal(device); member {
				return true
			}
		}
	}
	return false
}

// requireAdmin keeps the workspace manageable: a Control whose policy lets
// nobody change it could never be changed again.
func requireAdmin(c *wsp.Control) error {
	ok, err := c.Decides()
	if err != nil {
		return wspError(err)
	}
	if !ok {
		return apperr.New(apperr.CodeInvalidArgument, "the workspace needs at least one admin", nil)
	}
	return nil
}

// changeMembers appends a Control that mutate makes, which needs action on
// target, then brings the key of every environment this device reads up to
// date with the new readers. When finishable is set, a target device that is
// no longer a member means a removal that stopped part way, and running it
// again only finishes the re-encryption.
func (a *App) changeMembers(ctx context.Context, finishable bool, removal *memberRemoval, action policy.Action, target policy.Target, mutate func(*session, *wsp.Control) error) error {
	err := a.changeMembersOnce(ctx, finishable, false, removal, action, target, mutate)
	if apperr.Is(err, apperr.CodeControlForked) {
		// The change may be published beside another admin's, which forked
		// the Control after it was checked. An admin of both heads joins
		// them when it opens the workspace again. If the join kept the
		// change, it is finished as usual, re-encryption included, instead
		// of reported as failed although it took effect. A change the join
		// left out (two different policies) is not made again over the
		// other admin's: the fork stays the answer. Anyone who is not an
		// admin of both heads still sees the fork.
		if again := a.changeMembersOnce(ctx, finishable, true, removal, action, target, mutate); !errors.Is(again, wsp.ErrNotKept) {
			err = again
		}
	}
	return err
}

func (a *App) changeMembersOnce(ctx context.Context, finishable, kept bool, removal *memberRemoval, action policy.Action, target policy.Target, mutate func(*session, *wsp.Control) error) error {
	s, err := a.openSession(ctx)
	if err != nil {
		return err
	}
	var v *wsp.Verified
	if action, target, err = s.changeTarget(finishable, kept, action, target); err != nil && !errors.Is(err, errAlreadyChanged) {
		s.Close()
		return err
	}
	// A change found again after a fork was allowed by the head it was
	// published on; the join may have taken that right away (another admin
	// restricted the environment), but only whether the join kept the
	// change is asked here.
	if !kept {
		if err := s.require(action, target, "only a workspace admin can change members"); err != nil {
			s.Close()
			return err
		}
	}
	if err == nil && kept {
		// A change that cannot be made on the joined head at all (the other
		// admin removed the device it promotes) was not kept either.
		if _, err = wsp.CheckControlKept(ctx, s.view, s.signer, func(c *wsp.Control) error { return mutate(s, c) }); err != nil {
			s.Close()
			return wsp.ErrNotKept
		}
	} else if err == nil {
		v, err = s.publishMemberChange(ctx, removal == nil, mutate)
		if removal != nil {
			removal.before = s.head.Digest
		}
	}
	s.Close()
	if errors.Is(err, errAlreadyChanged) && !kept {
		// The change is already in the Control, so only the re-encryption
		// it started may be left. Rewrite what is still encrypted for the
		// old member list. A removal joined from a fork in this same call
		// keeps what it observed, so a write the removed device raced in
		// is still reviewed.
		removal = nil
	} else if err != nil && !errors.Is(err, errAlreadyChanged) {
		if _, ok := errors.AsType[*apperr.Error](err); ok {
			return err // validation from mutate keeps its own code
		}
		return wspError(err)
	}
	// The new Control is published. Record it so storage cannot later hide it.
	if v != nil {
		if err := a.acceptControlHead(ctx, v); err != nil {
			return err
		}
	}
	return a.reencryptAfterChange(ctx, removal)
}

// changeTarget is what a member change must be allowed to do. A change about
// a device that is no longer a member returns errAlreadyChanged when it may
// finish a removal that was published but not fully re-encrypted: the policy
// decides only about current devices, so an admin who may approve devices may
// finish it.
func (s *session) changeTarget(finishable, kept bool, action policy.Action, target policy.Target) (policy.Action, policy.Target, error) {
	if _, member := s.head.Principal(signing.DeviceID(target.Device)); target.Device == "" || member {
		return action, target, nil
	}
	if !finishable || !s.wasPrincipal(signing.DeviceID(target.Device)) {
		if kept {
			return action, target, wsp.ErrNotKept // the join removed the device
		}
		return action, target, apperr.New(apperr.CodeInvalidArgument, msgNotMember, nil)
	}
	return policy.MemberApprove, policy.Target{}, errAlreadyChanged
}

// reencryptAfterChange brings the keys up to date after a Control change.
func (a *App) reencryptAfterChange(ctx context.Context, removal *memberRemoval) error {
	// Every Control change may change who reads or writes an environment
	// (a role, a label, the policy), so each one brings the keys up to date.
	// The Control is already committed here, so a failure leaves access
	// changed but some environments still keyed for the old readers. Say so
	// explicitly: running the same command again finishes the rest.
	if err := a.reencryptAll(ctx, removal); err != nil {
		if targets := removalReviewTargets(err); len(targets) != 0 {
			return apperr.Wrap(apperr.CodeRemovalWriteRace, "member removed but concurrent revisions need review before re-encryption", err, apperr.Params{
				"targets": apperr.List(targets),
			})
		}
		return apperr.Wrap(apperr.CodeReencryptIncomplete, "access changed but re-encryption is incomplete; run the same command again to finish", err, nil)
	}
	return nil
}

// publishMemberChange publishes mutate's change to the Control head with the
// takeovers it needs. A change may take env.write from the author of a head
// this device has not accepted yet; once it is published, that head would no
// longer be trusted here and its content would be lost. Unless the change is
// a removal (accept false), which does so itself, what the current Control
// authorizes is accepted first, so the head is taken over instead.
func (s *session) publishMemberChange(ctx context.Context, accept bool, mutate func(*session, *wsp.Control) error) (*wsp.Verified, error) {
	return wsp.UpdateControl(ctx, s.store, s.view, s.signer, func(c *wsp.Control) error {
		if accept {
			if err := s.acceptReadable(ctx); err != nil {
				return err
			}
		}
		if err := mutate(s, c); err != nil {
			return err
		}
		return s.listTakeovers(ctx, c)
	})
}

func removalReviewTargets(err error) []string {
	switch e := err.(type) {
	case *removalWriteRaceError:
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
func (s *session) acceptCurrentStates(ctx context.Context) error {
	// Unknown scopes beyond the discovery budget must not prevent revocation.
	// The subsequent re-encryption reports any incomplete coverage.
	targets, _, err := s.environmentResources(ctx)
	if err != nil {
		return err
	}
	for _, t := range targets {
		// An environment this device may not read is left to its readers.
		if ok, err := s.canRead(t.resource); err != nil {
			return err
		} else if !ok {
			continue
		}
		_, err := s.readResourceWith(ctx, t.resource, readOptions{record: true, check: checkRemovalMetadata})
		if IsNotFoundError(err) {
			continue // An environment without revisions has nothing to preserve.
		}
		if err != nil {
			return fmt.Errorf("reading %s before removing a member: %w", t.name, err)
		}
	}
	return nil
}

// acceptReadable records the current heads of every environment this device
// reads in its checkpoint.
func (s *session) acceptReadable(ctx context.Context) error {
	targets, _, err := s.environmentResources(ctx)
	if err != nil {
		return err
	}
	for _, t := range targets {
		if ok, err := s.canRead(t.resource); err != nil {
			return err
		} else if !ok {
			continue
		}
		_, err := s.readResourceWith(ctx, t.resource, readOptions{record: true, check: checkRemovalMetadata})
		if IsNotFoundError(err) {
			continue
		}
		if err != nil {
			return fmt.Errorf("reading %s before changing access: %w", t.name, err)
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
