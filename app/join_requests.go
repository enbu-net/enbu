package app

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

type JoinRequestInfo struct {
	DeviceID    string `json:"device_id"`
	Fingerprint string `json:"fingerprint"`
	// Name is what the device calls itself; display only, so an admin still
	// compares the fingerprint.
	Name        string    `json:"name"`
	Recipient   string    `json:"recipient"`
	Algorithm   string    `json:"algorithm"`
	RequestedAt time.Time `json:"requested_at"`
}

// ListJoinRequests returns verified requests from devices that are not yet
// principals, newest first, from the newest requests storage holds. Invalid
// requests are skipped: they are only hints. A device that asked twice with
// different key material appears once per distinct recipient and the admin
// chooses.
func (a *App) ListJoinRequests(ctx context.Context) (requests []JoinRequestInfo, err error) {
	defer apperr.NormalizeInto(&err)
	s, err := a.openControl(ctx)
	if err != nil {
		return nil, err
	}
	pending, err := s.pendingRequests(ctx)
	if err != nil {
		return nil, err
	}
	for i := range pending {
		p := &pending[i]
		if len(requests) >= a.Limits.joinRequests() {
			break
		}
		requests = append(requests, JoinRequestInfo{DeviceID: string(p.DeviceID()), Fingerprint: p.DeviceID().Fingerprint(), Name: p.Name, Recipient: p.Recipient,
			Algorithm: string(p.Signing.Alg), RequestedAt: time.Unix(p.CreatedAt, 0).UTC()})
	}
	sort.Slice(requests, func(i, j int) bool {
		if !requests[i].RequestedAt.Equal(requests[j].RequestedAt) {
			return requests[i].RequestedAt.After(requests[j].RequestedAt)
		}
		if requests[i].DeviceID != requests[j].DeviceID {
			return requests[i].DeviceID < requests[j].DeviceID
		}
		return requests[i].Recipient < requests[j].Recipient
	})
	return requests, nil
}

// pendingRequests lists the verified requests of devices that are not members
// and were not answered (answeredRequests), with the requests of one device
// for one key merged into the newest. The protocol loader bounds work. Keep
// the complete verified set here: approval must detect a conflicting
// recipient even when that request lies beyond the UI display cap.
func (s *session) pendingRequests(ctx context.Context) ([]wsp.PendingRequest, error) {
	all, err := wsp.ListJoinRequestsWith(ctx, s.store, s.app.Memory.controlMemo(), s.workspace)
	if err != nil {
		return nil, wspError(err)
	}
	all = slices.DeleteFunc(all, func(p wsp.PendingRequest) bool {
		_, member := s.head.Principal(p.DeviceID())
		return member
	})
	answered := s.answeredRequests(all)
	type key struct {
		device    signing.DeviceID
		recipient string
	}
	// A device that asked again under another name files a second request with
	// the same key; the newest one says what it wants to be called. Storage
	// order is arbitrary, so ties go to the smaller name.
	at := map[key]int{}
	var out []wsp.PendingRequest
	for i := range all {
		p := &all[i]
		if answered[p.Rev] {
			continue
		}
		k := key{p.DeviceID(), p.Recipient}
		i, seen := at[k]
		if !seen {
			at[k] = len(out)
			out = append(out, *p)
			continue
		}
		if p.CreatedAt > out[i].CreatedAt || (p.CreatedAt == out[i].CreatedAt && p.Name < out[i].Name) {
			out[i] = *p
		}
	}
	return out, nil
}

// answeredRequests are those of requests that a Control in the counted
// history of the heads lists as listed when it approved their device
// (Principal.Requests): the request a removed device was approved with, or
// one it filed before, does not ask to join again, whichever time it was
// signed at. An approval on a discarded branch changed nothing
// (CountedParents), so it answers nothing either.
func (s *session) answeredRequests(requests []wsp.PendingRequest) map[digest.Digest]bool {
	answered := map[digest.Digest]bool{}
	if len(requests) == 0 {
		return answered
	}
	devices := map[signing.DeviceID]bool{}
	for i := range requests {
		devices[requests[i].DeviceID()] = true
	}
	seen := map[digest.Digest]bool{}
	var queue []*wsp.Verified
	for _, h := range s.view.Heads {
		seen[h.Digest] = true
		queue = append(queue, h)
	}
	for len(queue) > 0 {
		c := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		for device := range devices {
			for _, r := range approvedWith(c, device) {
				answered[r] = true
			}
		}
		for _, d := range s.view.CountedParents(c) {
			if p, ok := s.view.Get(d); ok && !seen[d] {
				seen[d] = true
				queue = append(queue, p)
			}
		}
	}
	return answered
}

// approvedWith returns the requests c lists for device as a principal.
func approvedWith(c *wsp.Verified, device signing.DeviceID) []digest.Digest {
	// A verified Control lists its principals sorted by id.
	i, found := slices.BinarySearchFunc(c.Principals, device, func(p wsp.Principal, id signing.DeviceID) int {
		return strings.Compare(string(p.ID), string(id))
	})
	if !found {
		return nil
	}
	return c.Principals[i].Requests
}

var errNoRequest = apperr.New(apperr.CodeInvalidArgument, "no join request from that device", nil)

// requestFor returns the one pending request of device, and every request of
// it that is pending, or an error when the device filed requests with
// different recipients and a person has to look.
func (s *session) requestFor(ctx context.Context, device signing.DeviceID) (*wsp.PendingRequest, []digest.Digest, error) {
	pending, err := s.pendingRequests(ctx)
	if err != nil {
		return nil, nil, err
	}
	var found []wsp.PendingRequest
	for i := range pending {
		if pending[i].DeviceID() == device {
			found = append(found, pending[i])
		}
	}
	switch len(found) {
	case 0:
		return nil, nil, errNoRequest
	case 1:
		listed, err := s.listedRequests(ctx, device)
		return &found[0], listed, err
	default:
		return nil, nil, apperr.New(apperr.CodeInvalidArgument, "that device filed requests with different recipients; ask it to run 'enbu init' again after removing the stale ones", nil)
	}
}

// listedRequests are the digests of every listed request of device, sorted.
func (s *session) listedRequests(ctx context.Context, device signing.DeviceID) ([]digest.Digest, error) {
	all, err := wsp.ListJoinRequestsWith(ctx, s.store, s.app.Memory.controlMemo(), s.workspace)
	if err != nil {
		return nil, wspError(err)
	}
	var out []digest.Digest
	for i := range all {
		if all[i].DeviceID() == device {
			out = append(out, all[i].Rev)
		}
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

// staleRequestDays is how old a join request is when the GUI offers to delete
// it: long after anyone would still wait for an answer.
const staleRequestDays = 30

// RejectJoinRequest deletes every join request of device from storage, so it
// is no longer listed. The device may ask again. Returns how many requests
// were deleted.
func (a *App) RejectJoinRequest(ctx context.Context, deviceID string) (deleted int, err error) {
	defer apperr.NormalizeInto(&err)
	device := signing.DeviceID(deviceID)
	if err := device.Validate(); err != nil {
		return 0, apperr.New(apperr.CodeInvalidArgument, "invalid device id", nil)
	}
	s, err := a.openRequestCleanup(ctx)
	if err != nil {
		return 0, err
	}
	defer s.Close()
	requests, err := wsp.ListJoinRequestsWith(ctx, s.store, s.app.Memory.controlMemo(), s.workspace)
	if err != nil {
		return 0, wspError(err)
	}
	var refs []storage.RequestRef
	for i := range requests {
		if requests[i].DeviceID() == device {
			refs = append(refs, requests[i].RequestRef)
		}
	}
	if len(refs) == 0 {
		return 0, errNoRequest
	}
	return deleteRequests(ctx, s.store, refs)
}

// dropJoinRequests deletes the join requests of a removed device that were
// answered (answeredRequests): they would otherwise wait in storage, as if
// the device, which may be lost or stolen, had just asked to join. A request
// it files once removed stays. It is best effort: storage that cannot delete,
// or a policy that does not let this device delete requests, leaves them,
// and they are neither listed nor approved.
func (a *App) dropJoinRequests(ctx context.Context, device signing.DeviceID) {
	s, err := a.openRequestCleanup(ctx)
	if err != nil {
		return
	}
	defer s.Close()
	requests, err := wsp.ListJoinRequestsWith(ctx, s.store, s.app.Memory.controlMemo(), s.workspace)
	if err != nil {
		return
	}
	requests = slices.DeleteFunc(requests, func(r wsp.PendingRequest) bool { return r.DeviceID() != device })
	answered := s.answeredRequests(requests)
	var refs []storage.RequestRef
	for i := range requests {
		if answered[requests[i].Rev] {
			refs = append(refs, requests[i].RequestRef)
		}
	}
	_, _ = deleteRequests(ctx, s.store, refs)
}

// DeleteOldJoinRequests deletes from storage the join requests, among the
// newest storage lists, dated more than the given number of days away from
// this device's clock either way: a clock set to another time zone is hours
// off, and one far ahead keeps junk at the top of the listing. Anyone able
// to write to storage can file requests, and listing reads only the newest.
// It reads names only, so it deletes junk under a request name too. A name that is no request name is never listed and stays. Returns how
// many it deleted.
func (a *App) DeleteOldJoinRequests(ctx context.Context, days int) (deleted int, err error) {
	defer apperr.NormalizeInto(&err)
	if days <= 0 {
		days = staleRequestDays
	}
	s, err := a.openRequestCleanup(ctx)
	if err != nil {
		return 0, err
	}
	defer s.Close()
	listed, err := s.store.DiscoverRequests(ctx)
	if err != nil {
		return 0, storageError(err)
	}
	now := a.now()
	oldest, latest := now.AddDate(0, 0, -days).Unix(), now.AddDate(0, 0, days).Unix()
	var refs []storage.RequestRef
	for _, r := range listed {
		if at := storage.RequestTime(r.Scope); at < oldest || at > latest {
			refs = append(refs, r)
		}
	}
	return deleteRequests(ctx, s.store, refs)
}

// openRequestCleanup opens a session of a member that may approve members,
// on storage that can delete.
func (a *App) openRequestCleanup(ctx context.Context) (*session, error) {
	s, err := a.openSession(ctx)
	if err != nil {
		return nil, err
	}
	if err := s.require(policy.MemberApprove, policy.Target{}, "only a workspace admin can delete join requests"); err != nil {
		s.Close()
		return nil, err
	}
	if !storage.CanDelete(s.store) {
		s.Close()
		return nil, apperr.New(apperr.CodeInvalidArgument, msgCannotDelete, nil)
	}
	return s, nil
}

func deleteRequests(ctx context.Context, store storage.Store, refs []storage.RequestRef) (int, error) {
	deleted := 0
	for _, r := range refs {
		err := store.Delete(ctx, storage.KindRequest, r.Scope, r.Rev)
		if errors.Is(err, storage.ErrNotFound) {
			continue
		}
		if err != nil {
			return deleted, storageError(err)
		}
		deleted++
	}
	return deleted, nil
}
