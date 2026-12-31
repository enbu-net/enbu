package main

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"sync"

	"github.com/enbu-net/enbu/pkg/next"
)

// Desktop is the whole webview interface. The view never supplies a
// local path. Each source comes from a native picker and is bound to a
// single-use ticket. Every export opens a native save dialog.
type Desktop struct {
	mu        sync.Mutex
	stopMu    sync.Mutex
	stop      context.CancelFunc
	session   *session
	many      func() ([]string, error)
	directory func() (string, error)
	group     *fileGroup
	open      func() (string, error)
	save      func(string) (string, error)
	ticket    string
	path      string
	selected  os.FileInfo
	target    pickerTarget
}

func (d *Desktop) Cancel() {
	d.stopMu.Lock()
	defer d.stopMu.Unlock()
	if d.stop != nil {
		d.stop()
	}
}

func (d *Desktop) Execute(data string) string {
	reply := d.execute(data)
	raw, err := json.Marshal(reply)
	if err != nil {
		return `{"ok":false,"code":"invalid"}`
	}
	return string(raw)
}

func (d *Desktop) execute(data string) *response {
	if !d.mu.TryLock() {
		return failure(next.ErrPending)
	}
	defer d.mu.Unlock()
	o, err := parseOperation([]byte(data))
	if err != nil || o.Path != "" || o.Files != nil {
		return failure(next.ErrInvalid)
	}
	if o.Action == "choose" {
		d.group = nil
		return d.choose(o.Scope)
	}
	if err := o.check(); err != nil {
		return failure(err)
	}
	switch o.Action {
	case actOffboard, actStartRekey, actCut, actPrune, actRekey:
		// Manual scheduling and cleanup are reserved for the CLI.
		return failure(next.ErrInvalid)
	case actBulk, actCompare, actUpload, actDelete, actSuggest, actMerge, actUndo, actSelect, actRole:
		if o.Anchor == "" {
			return failure(next.ErrInvalid)
		}
	}
	if err := d.localPath(o); err != nil {
		return failure(err)
	}
	parent := d.session.ctx
	ctx, cancel := context.WithCancel(parent)
	d.stopMu.Lock()
	d.stop = cancel
	d.stopMu.Unlock()
	defer func() {
		cancel()
		d.stopMu.Lock()
		d.stop = nil
		d.stopMu.Unlock()
		d.session.ctx = parent
	}()
	d.session.ctx = ctx
	if o.Action == actBulk {
		return d.bulk(o)
	}
	if o.Action == actClose || o.Action == actSwitchStorage {
		d.group = nil
		d.ticket, d.path, d.selected = "", "", nil
	}
	return d.session.call(o)
}

func (d *Desktop) choose(scope string) *response {
	d.ticket, d.path, d.selected = "", "", nil
	path, err := d.open()
	if err != nil {
		return failure(err)
	}
	if path == "" {
		return failure(errCancel)
	}
	path, err = filepath.Abs(path)
	if err != nil {
		return failure(err)
	}
	f, err := openSource(path)
	if err != nil {
		return failure(err)
	}
	_ = f.file.Close()
	target, err := d.session.pickerTarget(scope, path)
	if err != nil {
		return failure(err)
	}
	d.ticket, d.path, d.selected, d.target = rand.Text(), path, f.before, target
	return &response{OK: true, Name: target.name, LocalName: target.localName, ID: d.ticket, Size: strconv.FormatInt(f.before.Size(), 10)}
}

func (d *Desktop) localPath(o *operation) error {
	var err error
	switch o.Action {
	case actCompare, actUpload:
		if d.selected == nil || o.ID != d.ticket || !d.target.matches(d.session, o) {
			return next.ErrDenied
		}
		o.Path, o.source = d.path, d.selected
		if o.Action == actCompare {
			return nil
		}
		d.ticket, d.path, d.selected = "", "", nil
	case actDesignate, actApprove:
		if o.Batch != nil {
			return d.pickApprovals(o)
		}
		o.Path, err = d.open()
	case actSaveGroup:
		o.Path, err = d.directory()
	case actJoin:
		o.Path, err = d.save("enbu-request.bin")
	case actDownload, actRestore:
		name := filepath.Base(o.Name)
		if name == "." || !filepath.IsLocal(name) {
			name = "download.bin"
		}
		o.Path, err = d.save(name)
	default:
		return nil
	}
	if err != nil {
		return err
	}
	if o.Path == "" {
		return errCancel
	}
	return nil
}
