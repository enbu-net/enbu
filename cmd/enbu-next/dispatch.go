package main

import (
	"errors"

	"github.com/enbu-net/enbu/pkg/next"
)

func (s *session) call(o *operation) *response {
	o.normalize()
	if err := o.check(); err != nil {
		return failure(err)
	}
	o.Store, o.NewStore = canonicalStore(o.Store), canonicalStore(o.NewStore)
	r := &response{OK: true}
	if err := s.dispatch(o, r); err != nil {
		failed := failure(err)
		if o.Action == actBulk || o.Action == actSaveGroup {
			failed.Count, failed.Skipped, failed.Name = r.Count, r.Skipped, r.Name
			failed.LocalName = r.LocalName
			failed.Message = partial(failed, failed.Message)
		}
		failed.Withheld = r.Withheld
		return s.reportWithheld(failed)
	}
	if o.Paged && r.View != nil {
		s.paginate(r.View, o.Catalog)
	}
	return s.reportWithheld(r)
}

func (s *session) dispatch(o *operation, r *response) error {
	switch o.Action {
	case actCheck:
		return checkStorage(s.ctx, o, r)
	case actClose:
		s.close()
		return nil
	case actBrowse:
		return s.browse(o, r)
	case actInspect, actJoin:
		return s.join(o, r)
	}
	if s.c == nil {
		if err := s.connect(o, next.Pin{}); err != nil {
			return err
		}
		return s.first(o, r)
	}
	if o.Action == actInit || o.Store != "" && !samePlace(o.Store, s.url) {
		return next.ErrConflict
	}
	return s.perform(o, r)
}

// first runs the operation that opened this session. When the opening view
// cannot be read, keep nothing: the next attempt may bring other credentials
// or another address. A failure of an established session never closes it.
func (s *session) first(o *operation, r *response) error {
	err := s.perform(o, r)
	if err == nil {
		return nil
	}
	switch o.Action {
	case actInit:
		err = errors.Join(errCreated, err)
		s.close()
	case actOpen, actStatus, actEnvs, actOverview:
		s.close()
	}
	return err
}

func (s *session) perform(o *operation, r *response) error {
	switch o.Action {
	case actOpen, actInit, actStatus:
		return s.status(o, r)
	case actSwitchStorage:
		return s.switchStorage(o, r)
	case actOverview:
		return s.overview(o, r)
	case actSaveGroup:
		return s.saveGroup(o, r)
	case actPurgeDownload:
		return s.c.DiscardDownload()
	case actRemoveAll:
		return s.removeDevice(o, r)
	case actEnvs:
		return s.environments(r)
	case actCreate:
		scope, err := s.c.CreateEnvironment(s.ctx, o.Label)
		r.ID = hexValue(scope[:])
		return err
	case actMaintain:
		return s.maintain(o, r)
	case actPrune:
		var err error
		r.Count, r.More, err = s.c.Prune(s.ctx, 512)
		return err
	case actRestore, actForget, actCancel, actRetry:
		return s.draft(o)
	case actDesignate, actDisable, actTakeover:
		return s.authority(o)
	case actInvite:
		if s.url == "" {
			return next.ErrDenied
		}
		if o.Recovery {
			return s.invite(next.Scope{}, r)
		}
	}
	scope, err := s.selected(o.Scope)
	if err != nil {
		return err
	}
	return s.scoped(o, r, scope)
}

func (s *session) selected(raw string) (next.Scope, error) {
	if raw != "" {
		return parseScope(raw)
	}
	scopes := s.c.Info().Scopes
	if len(scopes) != 1 {
		return next.Scope{}, errScope
	}
	return scopes[0], nil
}

func (s *session) scoped(o *operation, r *response, scope next.Scope) error {
	switch o.Action {
	case actSuggest, actMerge, actSelect, actUndo:
		return s.resolve(o, r, scope)
	case actCompare:
		return s.compare(o, r, scope)
	case actBulk:
		return s.uploadFiles(o, r, scope)
	case actUpload:
		id, err := s.upload(o, r, scope)
		r.ID = hexValue(id[:])
		return err
	case actDownload:
		return s.download(o, r, scope)
	case actDelete:
		e, err := o.edit()
		if err != nil {
			return err
		}
		e.Delete, e.Recycle = true, true
		_, err = s.c.Share(s.ctx, scope, []next.Edit{e})
		return err
	case actInvite:
		return s.invite(scope, r)
	case actApprove:
		return s.approve(o, scope)
	case actConfig, actRename:
		return s.configure(o, scope)
	case actStartRekey:
		var a next.ID
		if err := parseHex(o.Anchor, a[:]); err != nil {
			return err
		}
		return s.c.StartRekey(s.ctx, scope, a)
	case actRole, actEmergency, actOffboard:
		return s.permissions(o, scope)
	case actCut:
		return s.c.Cut(s.ctx, scope)
	case actRekey:
		return s.c.RekeyStep(s.ctx, scope, next.AutoParts)
	default:
		return next.ErrInvalid
	}
}
