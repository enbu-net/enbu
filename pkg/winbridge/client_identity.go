package winbridge

import (
	"context"
	"encoding/json"
	"errors"

	"filippo.io/age"
	enbuage "github.com/enbu-net/enbu/pkg/age"
	"github.com/enbu-net/enbu/pkg/identity"
	"github.com/enbu-net/enbu/pkg/signing"
)

func ws(id string) workspaceParams { return workspaceParams{WorkspaceID: id} }

func (c *Client) Create(ctx context.Context, workspaceID string) (*identity.Device, identity.PublicInfo, string, error) {
	var r deviceResult
	gen, err := c.open(ctx, methodCreate, ws(workspaceID), &r)
	if err != nil {
		return nil, identity.PublicInfo{}, "", err
	}
	d, err := c.device(gen, &r)
	if err != nil {
		return nil, identity.PublicInfo{}, "", err
	}
	r.Info.Created = r.Created
	return d, r.Info, r.Warning, nil
}

func (c *Client) Load(ctx context.Context, workspaceID string) (*identity.Device, error) {
	var r deviceResult
	gen, err := c.open(ctx, methodLoad, ws(workspaceID), &r)
	if err != nil {
		return nil, err
	}
	return c.device(gen, &r)
}

func (c *Client) Info(ctx context.Context, workspaceID string) (identity.PublicInfo, error) {
	var r infoResult
	if err := c.call(ctx, methodInfo, ws(workspaceID), &r); err != nil {
		return identity.PublicInfo{}, err
	}
	r.Info.Created = r.Created
	return r.Info, nil
}

// Doctor reports the Windows side's diagnosis, and the bridge itself: a
// missing enbu.exe, disabled interop or another version is the problem to
// fix first.
func (c *Client) Doctor(ctx context.Context) identity.Diagnosis {
	var d identity.Diagnosis
	status := &identity.WSLStatus{}
	ctx, done, err := c.begin(ctx)
	if err == nil {
		defer done()
		err = c.connect(ctx)
		status.Exe, status.Version = c.exe, c.version
		if err == nil {
			err = c.send(ctx, methodDoctor, struct{}{}, &d)
		}
	}
	if err != nil {
		status.Error = err.Error()
		return identity.Diagnosis{Backend: "windows", Reason: status.Error, WSL: status}
	}
	d.WSL = status
	return d
}

func (c *Client) device(gen uint64, r *deviceResult) (*identity.Device, error) {
	signer := &remoteSigner{c: c, gen: gen, handle: r.Signer, public: r.Public}
	parsed, err := enbuage.ParseRecipient(r.Recipient)
	recipient, ok := parsed.(identity.Recipient)
	if err != nil || !ok {
		_ = c.release(gen, r.Identity)
		_ = signer.Close()
		return nil, errors.New("the Windows enbu.exe returned an invalid recipient")
	}
	return &identity.Device{Identity: &remoteIdentity{c: c, gen: gen, handle: r.Identity, recipient: recipient}, Signer: signer}, nil
}

func (c *Client) release(gen, h uint64) error {
	ctx, done, err := c.begin(context.Background())
	if err != nil {
		return err
	}
	defer done()
	if c.conn == nil || c.gen != gen {
		return nil // the process is gone, and its handles with it
	}
	return c.send(ctx, methodClose, handleParams{Handle: h}, nil)
}

type remoteIdentity struct {
	c         *Client
	gen       uint64
	handle    uint64
	recipient identity.Recipient
}

func (r *remoteIdentity) Unwrap(stanzas []*age.Stanza) ([]byte, error) {
	var res unwrapResult
	if err := r.c.callHandle(r.gen, methodUnwrap, unwrapParams{Handle: r.handle, Stanzas: stanzas}, &res); err != nil {
		return nil, err
	}
	return res.FileKey, nil
}

func (r *remoteIdentity) Recipient() identity.Recipient { return r.recipient }

func (r *remoteIdentity) Close() error { return r.c.release(r.gen, r.handle) }

type remoteSigner struct {
	c      *Client
	gen    uint64
	handle uint64
	public signing.PublicKey
}

func (s *remoteSigner) Public() signing.PublicKey { return s.public }

func (s *remoteSigner) Sign(domain string, body []byte) ([]byte, error) {
	var res signResult
	if err := s.c.callHandle(s.gen, methodSign, signParams{Handle: s.handle, Domain: domain, Body: body}, &res); err != nil {
		return nil, err
	}
	return res.Signature, nil
}

func (s *remoteSigner) Close() error { return s.c.release(s.gen, s.handle) }

// GitHubAuth calls the Windows GitHub credential service.
func (c *Client) GitHubAuth(ctx context.Context, operation string, params, result any) error {
	raw, err := json.Marshal(params)
	if err != nil {
		return errors.New("invalid GitHub credential request")
	}
	return c.call(ctx, methodGitHubAuth, githubAuthParams{Operation: operation, Request: raw}, result)
}
