package main

import (
	"context"
	"errors"
	"os"

	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"
)

const (
	actSwitchStorage = "switch-storage"
	actOverview      = "overview"
	actPurgeDownload = "discard-download"
	actBulk          = "upload-files"
	actSaveGroup     = "save-files"
	actCheck         = "check-storage"
	actRemoveAll     = "remove-device"
	actRename        = "rename"
	actConfig        = "configure-environment"
	actInit          = "init"
	actOpen          = "open"
	actJoin          = "join"
	actStatus        = "status"
	actUpload        = "upload"
	actDownload      = "download"
	actCompare       = "compare"
	actDelete        = "delete"
	actApprove       = "approve"
	actDesignate     = "designate"
	actRestore       = "restore"
	actInvite        = "invite"
	actCreate        = "create"
	actRole          = "role"
	actOffboard      = "offboard"
	actStartRekey    = "start-rekey"
	actEmergency     = "emergency-remove"
	actTakeover      = "takeover"
	actDisable       = "disable-recovery"
	actPrune         = "prune"
	actCut           = "cut"
	actRekey         = "rekey"
	actForget        = "forget"
	actRetry         = "retry"
	actCancel        = "cancel-upload"
	actClose         = "close"
	actEnvs          = "environments"
	actInspect       = "inspect"
	actSuggest       = "suggest"
	actMerge         = "merge"
	actSelect        = "select-version"
	actUndo          = "undo"
	actMaintain      = "maintain"
	actBrowse        = "browse"
)

var (
	errAuth    = errors.New("provider credentials required")
	errConfirm = errors.New("explicit confirmation required")
	errScope   = errors.New("select an environment")
	errRole    = errors.New("name the new role or ask for removal")
	errCreated = errors.New("the workspace exists but could not be shown")
)

type operation struct {
	NewStore     string      `json:"newStore"`
	Scopes       []string    `json:"scopes"`
	Files        []string    `json:"files"`
	Selections   []selection `json:"selections"`
	SessionToken string      `json:"sessionToken"`
	Region       string      `json:"region"`
	// SystemCredentials allows this computer's AWS settings for a custom endpoint.
	SystemCredentials bool `json:"systemCredentials"`
	Remove            bool `json:"remove"`
	Folder            bool `json:"folder"`
	group             *fileGroup

	Batch []approval `json:"batch,omitempty"`

	Archived       bool `json:"archived"`
	source         os.FileInfo
	Paged          bool   `json:"paged"`
	Offset         int    `json:"offset"`
	SortSize       bool   `json:"sortSize"`
	Catalog        string `json:"catalog"`
	Exact          bool   `json:"exact"`
	Review         string `json:"review"`
	ShowInputs     bool   `json:"showInputs"`
	Preview        bool   `json:"preview"`
	CopyAs         string `json:"copyAs"`
	CopyExpected   string `json:"copyExpected"`
	Action         string `json:"action"`
	Store          string `json:"store"`
	Scope          string `json:"scope"`
	Name           string `json:"name"`
	Path           string `json:"path"`
	Expected       string `json:"expected"`
	Version        string `json:"version"`
	ID             string `json:"id"`
	Anchor         string `json:"anchor"`
	Device         string `json:"device"`
	Role           string `json:"role"`
	From           string `json:"from"`
	Code           string `json:"code"`
	Invite         string `json:"invite"`
	Label          string `json:"label"`
	Confirm        bool   `json:"confirm"`
	StorageRevoked bool   `json:"storageRevoked"`
	Resolve        bool   `json:"resolve"`
	Recovery       bool   `json:"recovery"`
	User           string `json:"user"`
	Token          string `json:"token"`
	DeleteToken    string `json:"deleteToken"`
}
type response struct {
	Names []string `json:"names,omitempty"`
	// Recreated names on this page were deleted and will be shared again.
	Recreated []string    `json:"recreated,omitempty"`
	Recreates int         `json:"recreates,omitempty"` // On every page.
	Rejected  []rejection `json:"rejected,omitempty"`
	Blocked   int         `json:"blocked,omitempty"`
	Skipped   int         `json:"skipped,omitempty"`

	Endpoint     string               `json:"endpoint,omitempty"`
	LocalName    string               `json:"localName,omitempty"`
	Affected     []next.AffectedScope `json:"affected,omitempty"`
	Inputs       []string             `json:"inputs,omitempty"`
	Decision     string               `json:"decision,omitempty"`
	Rows         []fileInfo           `json:"rows,omitempty"`
	Text         string               `json:"text,omitempty"`
	Changed      bool                 `json:"changed,omitempty"`
	OK           bool                 `json:"ok"`
	Code         string               `json:"code,omitempty"`
	Message      string               `json:"message,omitempty"`
	View         *view                `json:"view,omitempty"`
	Environments []environment        `json:"environments,omitempty"`
	Invite       string               `json:"invite,omitempty"`
	Comparison   string               `json:"comparison,omitempty"`
	ID           string               `json:"id,omitempty"`
	More         bool                 `json:"more,omitempty"`
	Count        int                  `json:"count,omitempty"`
	Name         string               `json:"name,omitempty"`
	Size         string               `json:"size,omitempty"`
	Recovery     bool                 `json:"recovery,omitempty"`
	Withheld     []withheld           `json:"withheld,omitempty"`
}

func failure(err error) *response {
	if err == nil {
		return &response{OK: true}
	}
	r := &response{Code: "io", Message: explain(err)}
	if errors.Is(err, errDevice) && errors.Is(err, next.ErrAbsent) {
		r.Code = "not_joined"
		return r
	}
	if bad, ok := errors.AsType[*next.NameError](err); ok {
		r.Code, r.Name, r.Message = "invalid", visibleName(bad.Name), nameMessage(bad)
		return r
	}
	if review, ok := errors.AsType[*next.ReviewRequiredError](err); ok {
		r.Affected = review.Affected
		r.Code, r.ID, r.Count = "review_required", hexValue(review.Review[:]), review.Changes
		return r
	}
	for _, x := range []struct {
		err  error
		code string
	}{
		{errCreated, "created"}, {store.ErrInUse, "in_use"}, {errEndpoint, "endpoint_confirmation"}, {errRole, "select_role"},
		{next.ErrUncertain, "uncertain"}, {next.ErrPaused, "paused"}, {next.ErrDraftUnavailable, "draft_unavailable"},
		{next.ErrFull, "full"}, {errAuth, "credentials"}, {errAWS, "credentials"}, {errConnection, "connection"}, {errScope, "select_scope"}, {errConfirm, "confirmation_required"},
		{errDevice, "device"}, {next.ErrFork, "fork"}, {next.ErrInvalid, "invalid"}, {next.ErrDenied, "denied"}, {next.ErrIncomplete, "incomplete"},
		{next.ErrDeletedName, "deleted_name"}, {next.ErrConflict, "conflict"}, {next.ErrMissing, "missing"}, {next.ErrPending, "pending"}, {next.ErrLate, "late"}, {next.ErrLimit, "budget"},
		{os.ErrExist, "exists"}, {os.ErrNotExist, "not_found"}, {errCancel, cancelled}, {context.Canceled, cancelled},
	} {
		if errors.Is(err, x.err) {
			r.Code = x.code
			break
		}
	}
	return r
}

func (o *operation) check() error {
	if o.Action == actOffboard && !o.StorageRevoked {
		return errConfirm
	}
	if o.Action != actOffboard && o.StorageRevoked || o.Action == actOffboard && o.Role != "" {
		return next.ErrInvalid
	}
	// A forgotten role must never read as a removal.
	if o.Remove && o.Action != actRole {
		return next.ErrInvalid
	}
	if o.Action == actRole && o.Remove == (o.Role != "") {
		return errRole
	}
	switch o.Action {
	case actRemoveAll:
		if !o.Preview && !o.Confirm {
			return errConfirm
		}
	case actSwitchStorage, actPurgeDownload, actSaveGroup, actRename, actConfig, actInit, actJoin, actDelete, actApprove, actDesignate, actRole, actEmergency, actTakeover, actDisable,
		actPrune, actCut, actRekey, actOffboard, actStartRekey, actForget, actCancel, actMerge, actSelect, actUndo, actMaintain:
		if !o.Confirm {
			return errConfirm
		}
	case actUpload:
		if (o.Expected != "" || o.Resolve || o.CopyAs != "" || o.CopyExpected != "" || o.Review != "") && !o.Confirm {
			return errConfirm
		}
	case actBulk:
		if !o.Preview && !o.Confirm {
			return errConfirm
		}
	case actCheck, actOverview, actCompare, actBrowse, actSuggest, actOpen, actStatus, actDownload, actRestore, actInvite, actCreate, actRetry, actClose, actEnvs, actInspect:
	default:
		return next.ErrInvalid
	}
	return nil
}
