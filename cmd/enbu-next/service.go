package main

import (
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"time"

	"github.com/enbu-net/enbu/pkg/clock"
	"github.com/enbu-net/enbu/pkg/next"
)

const actService = "service"
const serviceInterval = 30 * time.Second

// This command only reopens an existing identity. Keep it outside the
// operations accepted by RPC and by the desktop's command dispatch.
func serviceArguments(args []string, in io.Reader) (*operation, error) {
	o, err := arguments(args, in)
	if err != nil {
		return nil, err
	}
	o.Store = canonicalStore(o.Store)
	allowed := &operation{SystemCredentials: o.SystemCredentials, Action: actService, Store: o.Store, User: o.User, Token: o.Token, DeleteToken: o.DeleteToken, SessionToken: o.SessionToken, Region: o.Region}
	if o.Store == "" || !reflect.DeepEqual(allowed, o) {
		return nil, next.ErrInvalid
	}
	if _, err := location(o.Store); err != nil {
		return nil, err
	}
	allowed.Action = actOpen
	return allowed, nil
}

func (s *session) runService(args []string, in io.Reader, out io.Writer) error {
	enc := json.NewEncoder(out)
	o, err := serviceArguments(args, in)
	if err == nil {
		err = s.connect(o, next.Pin{})
	}
	if err != nil {
		if writeErr := enc.Encode(failure(err)); writeErr != nil {
			return writeErr
		}
		return errReported
	}
	return s.serve(enc, clock.New())
}

// Work never overlaps. Report status transitions only, with no object,
// file, or device names and no backend diagnostics containing credentials.
func (s *session) serve(enc *json.Encoder, c clock.Clock) error {
	var last string
	for s.ctx.Err() == nil {
		_, err := s.c.MaintainOwner(s.ctx)
		if s.ctx.Err() != nil {
			break
		}
		r := failure(err)
		if err == nil {
			r.Code = "running"
		}
		if last != r.Code {
			if writeErr := enc.Encode(response{OK: r.OK, Code: r.Code, Message: r.Message}); writeErr != nil {
				return writeErr
			}
			last = r.Code
		}
		// An invalid or unreadable cleanup ticket must not disable future ticks.
		if s.c.Info().Owner != s.c.Device() || errors.Is(err, next.ErrFork) || errors.Is(err, errAuth) {
			return errReported
		}
		if clock.Wait(s.ctx, c, serviceInterval) != nil {
			break
		}
	}
	return enc.Encode(response{OK: true, Code: "stopped"})
}
