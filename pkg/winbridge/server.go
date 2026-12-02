package winbridge

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"filippo.io/age"
	"github.com/enbu-net/enbu/pkg/identity"
	"github.com/enbu-net/enbu/pkg/signing"
)

// Store is what the bridge exposes of this device's keys: the app's identity
// store. identity.Manager implements it.
type Store interface {
	Create(ctx context.Context, workspaceID string) (*identity.Device, identity.PublicInfo, string, error)
	Load(ctx context.Context, workspaceID string) (*identity.Device, error)
	Info(ctx context.Context, workspaceID string) (identity.PublicInfo, error)
	Doctor(ctx context.Context) identity.Diagnosis
}

// Server answers one WSL enbu on r and w. Loaded identities and signers stay
// open in this process until the WSL side closes them or the stream ends, so
// a TPM connection is reused for one command.
type Server struct {
	Version    string
	Identities Store
	GitHubAuth func(context.Context, string, json.RawMessage) (any, error)

	handles map[uint64]io.Closer
	next    uint64
}

// Serve runs until r ends. Every handle still open is closed then.
func (s *Server) Serve(ctx context.Context, r io.Reader, w io.Writer) error {
	s.handles = map[uint64]io.Closer{}
	defer s.closeAll()
	dec := json.NewDecoder(bufio.NewReader(r))
	out := bufio.NewWriter(w)
	enc := json.NewEncoder(out)
	greeted := false
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		var req request
		if err := dec.Decode(&req); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return fmt.Errorf("reading bridge request: %w", err)
		}
		var result any
		var err error
		switch {
		case req.Method == methodHello:
			result, err = s.hello(req.Params)
			greeted = err == nil
		case !greeted:
			err = errors.New("the bridge expects hello first")
		default:
			result, err = s.dispatch(ctx, req.Method, req.Params)
		}
		resp := response{ID: req.ID}
		if err != nil {
			resp.Error = encodeError(err)
		} else if resp.Result, err = json.Marshal(result); err != nil {
			resp.Error = encodeError(err)
		}
		if err := enc.Encode(resp); err != nil {
			return fmt.Errorf("writing bridge response: %w", err)
		}
		if err := out.Flush(); err != nil {
			return fmt.Errorf("writing bridge response: %w", err)
		}
	}
}

func (s *Server) hello(raw json.RawMessage) (any, error) {
	var p helloParams
	if err := json.Unmarshal(raw, &p); err != nil {
		return nil, err
	}
	if p.Protocol != Protocol {
		return nil, fmt.Errorf("%s: WSL enbu speaks %d, Windows enbu.exe %s speaks %d; install the same enbu version in Windows and in WSL", errIncompatibleProtocol, p.Protocol, s.Version, Protocol)
	}
	return helloResult{Protocol: Protocol, Version: s.Version}, nil
}

// handlers answers each method; a handler decodes its own parameters.
var handlers = map[string]func(s *Server, ctx context.Context, raw json.RawMessage) (any, error){
	methodCreate: withParams((*Server).create),
	methodLoad:   withParams((*Server).load),
	methodInfo:   withParams((*Server).info),
	methodUnwrap: withParams((*Server).unwrap),
	methodSign:   withParams((*Server).sign),
	methodClose:  withParams((*Server).closeHandle),
	methodDoctor: func(s *Server, ctx context.Context, _ json.RawMessage) (any, error) {
		return s.Identities.Doctor(ctx), nil
	},
	methodGitHubAuth: (*Server).githubAuth,
}

// withParams decodes a method's parameters before calling fn.
func withParams[P any](fn func(*Server, context.Context, P) (any, error)) func(*Server, context.Context, json.RawMessage) (any, error) {
	return func(s *Server, ctx context.Context, raw json.RawMessage) (any, error) {
		p, err := decode[P](raw)
		if err != nil {
			return nil, err
		}
		return fn(s, ctx, p)
	}
}

func (s *Server) dispatch(ctx context.Context, method string, raw json.RawMessage) (any, error) {
	if h, ok := handlers[method]; ok {
		return h(s, ctx, raw)
	}
	return nil, fmt.Errorf("%s %q", errUnknownMethod, method)
}

func (s *Server) create(ctx context.Context, p workspaceParams) (any, error) {
	d, info, warning, err := s.Identities.Create(ctx, p.WorkspaceID)
	if err != nil {
		return nil, err
	}
	r := s.device(d, info)
	r.Warning = warning
	return r, nil
}

func (s *Server) load(ctx context.Context, p workspaceParams) (any, error) {
	d, err := s.Identities.Load(ctx, p.WorkspaceID)
	if err != nil {
		return nil, err
	}
	return s.device(d, identity.PublicInfo{}), nil
}

func (s *Server) info(ctx context.Context, p workspaceParams) (any, error) {
	i, err := s.Identities.Info(ctx, p.WorkspaceID)
	if err != nil {
		return nil, err
	}
	return infoResult{Info: i, Created: i.Created}, nil
}

func (s *Server) unwrap(_ context.Context, p unwrapParams) (any, error) {
	id, err := handle[age.Identity](s, p.Handle)
	if err != nil {
		return nil, err
	}
	key, err := id.Unwrap(p.Stanzas)
	if err != nil {
		return nil, err
	}
	return unwrapResult{FileKey: key}, nil
}

func (s *Server) sign(_ context.Context, p signParams) (any, error) {
	signer, err := handle[signing.Signer](s, p.Handle)
	if err != nil {
		return nil, err
	}
	sig, err := signer.Sign(p.Domain, p.Body)
	if err != nil {
		return nil, err
	}
	return signResult{Signature: sig}, nil
}

func (s *Server) closeHandle(_ context.Context, p handleParams) (any, error) {
	c, ok := s.handles[p.Handle]
	if !ok {
		return struct{}{}, nil
	}
	delete(s.handles, p.Handle)
	return struct{}{}, c.Close()
}

func (s *Server) githubAuth(ctx context.Context, raw json.RawMessage) (any, error) {
	p, err := decode[githubAuthParams](raw)
	if err != nil {
		return nil, errors.New("invalid GitHub credential request")
	}
	if s.GitHubAuth == nil {
		return nil, fmt.Errorf("%s %q", errUnknownMethod, methodGitHubAuth)
	}
	return s.GitHubAuth(ctx, p.Operation, p.Request)
}

func (s *Server) device(d *identity.Device, info identity.PublicInfo) deviceResult {
	return deviceResult{Identity: s.keep(d.Identity), Recipient: d.Identity.Recipient().String(),
		Signer: s.keep(d.Signer), Public: d.Signer.Public(), Info: info, Created: info.Created}
}

func (s *Server) keep(c io.Closer) uint64 {
	s.next++
	s.handles[s.next] = c
	return s.next
}

func (s *Server) closeAll() {
	for h, c := range s.handles {
		_ = c.Close()
		delete(s.handles, h)
	}
}

func handle[T any](s *Server, h uint64) (T, error) {
	v, ok := s.handles[h].(T)
	if !ok {
		var zero T
		return zero, fmt.Errorf("%s %d", errUnknownHandle, h)
	}
	return v, nil
}

func decode[T any](raw json.RawMessage) (T, error) {
	var v T
	if err := json.Unmarshal(raw, &v); err != nil {
		return v, fmt.Errorf("invalid bridge request: %w", err)
	}
	return v, nil
}
