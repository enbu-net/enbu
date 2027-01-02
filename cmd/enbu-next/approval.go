package main

import (
	"strings"

	"github.com/enbu-net/enbu/pkg/next"
)

type approval struct {
	Path  string    `json:"path,omitempty"`
	Code  string    `json:"code"`
	Label string    `json:"label"`
	Role  next.Role `json:"role"`

	// Only the native picker can populate these fields. Keep the exact
	// bytes selected, even if the file changes during another dialog.
	selected []byte
	device   next.DeviceID
}

func (o *operation) approvalCodes() (map[string]*approval, error) {
	if o.Action != actApprove || len(o.Batch) == 0 || o.Path != "" || o.Code != "" || o.Label != "" || o.Role != "" || o.Recovery {
		return nil, next.ErrInvalid
	}
	if len(o.Batch) > 4095 {
		return nil, next.ErrLimit
	}
	codes := make(map[string]*approval, len(o.Batch))
	for i := range o.Batch {
		item := &o.Batch[i]
		code := strings.ToLower(item.Code)
		if code == "" || item.Label == "" || item.Role != next.Reader && item.Role != next.Writer {
			return nil, next.ErrInvalid
		}
		if codes[code] != nil {
			return nil, next.ErrConflict
		}
		codes[code] = item
	}
	return codes, nil
}

// Reject the entire request before any file dialog if any path came from
// the webview. Match each native choice to the independently entered code,
// never to the order in which the files happened to be selected.
func (d *Desktop) pickApprovals(o *operation) error {
	codes, err := o.approvalCodes()
	if err != nil {
		return err
	}
	for _, item := range codes {
		if item.Path != "" {
			return next.ErrInvalid
		}
	}
	if d.session == nil || d.session.c == nil {
		return next.ErrDenied
	}
	scope, err := d.session.selected(o.Scope)
	if err != nil {
		return err
	}
	for len(codes) > 0 {
		path, err := d.open()
		if err != nil {
			return err
		}
		if path == "" {
			return errCancel
		}
		raw, req, err := readRequest(path, scope)
		if err != nil {
			return err
		}
		code := strings.ToLower(req.ComparisonCode())
		item := codes[code]
		if item == nil {
			return next.ErrDenied
		}
		item.selected, item.device = raw, req.Device
		delete(codes, code)
	}
	return nil
}

func (s *session) approveMany(o *operation, scope next.Scope) error {
	if _, err := o.approvalCodes(); err != nil {
		return err
	}
	batch := make([]next.Admission, len(o.Batch))
	for i := range o.Batch {
		if err := s.ctx.Err(); err != nil {
			return err
		}
		item := &o.Batch[i]
		raw, id := item.selected, item.device
		if raw == nil {
			if item.Path == "" {
				return next.ErrInvalid
			}
			var err error
			raw, id, err = checkedRequest(item.Path, item.Code, scope)
			if err != nil {
				return err
			}
		}
		batch[i] = next.Admission{Request: raw, Device: id, Role: item.Role, Label: item.Label}
	}
	// AdmitMany validates every signature and the current invitation
	// before publishing one change for the entire list.
	return s.c.AdmitMany(s.ctx, scope, batch)
}
