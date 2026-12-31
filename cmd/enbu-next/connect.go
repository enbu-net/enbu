package main

import (
	"encoding/base64"
	"encoding/json"
	"errors"

	"context"
	"os"
	"strings"

	"github.com/enbu-net/enbu/pkg/identity"
	"github.com/enbu-net/enbu/pkg/next"
	"github.com/enbu-net/enbu/pkg/next/store"

	"oras.land/oras-go/v2/registry/remote/auth"
)

const program = "enbu-next"

var errDevice = errors.New("cannot open protected device identity")

type invite struct {
	Store string     `json:"store"`
	Pin   next.Pin   `json:"pin"`
	Scope next.Scope `json:"scope"`
}

func encodeInvite(i invite) (string, error) {
	b, err := json.Marshal(i)
	if err != nil {
		return "", err
	}
	return "enbu5-" + base64.RawURLEncoding.EncodeToString(b), nil
}
func parseInvite(token string) (invite, error) {
	var i invite
	if !strings.HasPrefix(token, "enbu5-") || len(token) > 4096 {
		return i, next.ErrInvalid
	}
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimPrefix(token, "enbu5-"))
	if err != nil || json.Unmarshal(b, &i) != nil || i.Pin.Genesis == (next.ID{}) || i.Pin.Head == (next.ID{}) {
		return invite{}, next.ErrInvalid
	}
	canonical, err := encodeInvite(i)
	if err != nil || canonical != token {
		return invite{}, next.ErrInvalid
	}
	_, err = location(i.Store)
	return i, err
}

type session struct {
	ctx      context.Context
	c        *next.Client
	url      string
	release  func()
	progress func(int64)
	index    *catalog
	visible  *catalog
}

func (s *session) close() {
	if s.release != nil {
		s.release()
	}
	s.c, s.release, s.url = nil, nil, ""
	s.index, s.visible = nil, nil
}

func backend(o *operation) (next.Remote, error) {
	u, err := location(o.Store)
	if err != nil {
		return nil, err
	}
	if u.Scheme == schemeS3 {
		client, err := awsClient(o, u)
		if err != nil {
			return nil, err
		}
		return store.NewS3(client, u.Host, u.Path)
	}
	if o.User == "" || o.Token == "" {
		return nil, errAuth
	}
	cred := auth.StaticCredential(u.Host, auth.Credential{Username: o.User, Password: o.Token})
	deletion := o.DeleteToken
	return store.NewOCI(u.Host+u.Path, cred, nil, func() (string, error) {
		if deletion == "" {
			return "", errAuth
		}
		return deletion, nil
	})
}

// initialize can be repeated by the device that has just created this
// workspace, when the creation succeeded but showing it did not.
func initialize(ctx context.Context, r next.Remote, j next.Journal, k next.Keys) (*next.Client, error) {
	c, err := next.Init(ctx, r, j, k)
	if !errors.Is(err, next.ErrConflict) {
		return c, err
	}
	c, openErr := next.Open(ctx, r, j, k, next.ID{})
	if openErr != nil {
		return nil, errors.Join(err, openErr)
	}
	if info := c.Info(); info.Owner != c.Device() || info.Number != 0 {
		return nil, err
	}
	return c, nil
}

func (s *session) connect(o *operation, pin next.Pin) error {
	if s.c != nil {
		return next.ErrConflict
	}
	r, err := backend(o)
	if err != nil {
		return err
	}
	base, err := os.UserConfigDir()
	if err != nil {
		return err
	}
	dir, j, err := deviceJournal(base, o.Store, o.Action == actInit || o.Action == actJoin)
	if err != nil {
		return err
	}
	m, name := keysFor(dir)
	var d *identity.Device
	if o.Action == actInit || o.Action == actJoin {
		d, _, _, err = m.Create(s.ctx, name)
	} else {
		d, err = m.Load(s.ctx, name)
	}
	if err != nil {
		_ = j.Close()
		return errors.Join(errDevice, err)
	}
	s.release = func() { _ = d.Close(); _ = j.Close() }
	k := next.Keys{Identity: d.Identity, Signer: d.Signer, Recipient: d.Identity.Recipient().String()}
	switch o.Action {
	case actInit:
		s.c, err = initialize(s.ctx, r, j, k)
	case actJoin:
		s.c, err = next.OpenAt(s.ctx, r, j, k, pin)
	default:
		s.c, err = next.Open(s.ctx, r, j, k, next.ID{})
	}
	if err != nil {
		s.close()
		return err
	}
	s.url = o.Store
	return nil
}
