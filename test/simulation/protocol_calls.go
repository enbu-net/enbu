package simulation

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	agecrypto "filippo.io/age"
	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// protocolCall runs op on device and reduces the result to what the model
// checks.
func (w *World) protocolCall(ctx context.Context, device int, op ProtocolOp) (out linearOutput) {
	d := w.Devices[device]
	var err error
	target := func() string { return w.Devices[op.Target].ID }
	scope := func() string {
		if op.Role == "member" {
			return ""
		}
		return vaultEnv
	}
	faulted := op.Fault != "" && op.Kind != "crash"
	if faulted {
		d.Store.Arm(Fault{Method: op.Method, At: op.At, Mode: op.Fault})
	}
	defer func() {
		if !faulted {
			return
		}
		// A fault that met the call leaves its outcome open, unless the
		// app answered with a decision of its own.
		if d.Store.faultHits > 0 && interrupted(out.Code) {
			out = linearOutput{Code: "crash"}
		}
		d.Store.Arm(Fault{})
	}()
	switch op.Kind {
	case "restart":
		w.Restart(device)
		return out
	case "crash":
		d.Store.Arm(Fault{Method: "publish", At: 1, Mode: op.Fault})
		err = catchCrash(func() error {
			_, err := d.App.ImportVariables(ctx, app.Env(op.Env), map[string]string{op.Key: op.Value}, true)
			return err
		})
		d.Store.Arm(Fault{})
		if errors.Is(err, ErrCrash) {
			w.Restart(device)
		}
	case "set":
		_, err = d.App.ImportVariables(ctx, app.Env(op.Env), map[string]string{op.Key: op.Value}, true)
	case "delete":
		err = d.App.DeleteVariable(ctx, app.Env(op.Env), "", op.Key)
	case "file":
		err = d.App.AddFile(ctx, app.Env(op.Env), op.Key+".txt", []byte("V="+op.Value+"\n"))
	case "unfile":
		err = d.App.RemoveFiles(ctx, app.Env(op.Env), []string{op.Key + ".txt"})
	case "compact":
		_, err = d.App.CompactHistory(ctx, op.Env, 1)
	case "migrate":
		err = d.App.ChangeStorage(ctx, op.Value)
	case "grant", "revoke":
		err = d.App.SetRole(ctx, target(), op.Role, scope(), op.Kind == "grant")
	case "remove":
		err = d.App.RemoveMember(ctx, target())
	case "approve":
		err = d.App.ApproveMember(ctx, target(), "")
	case "request":
		_, err = d.App.InitializeRepository(ctx, app.InitOptions{})
	case "read":
		out.Values, err = w.protocolRead(ctx, device, op.Env)
	case "resolve":
		out = w.linearResolve(ctx, device, op.Env, op.Value)
		return out
	default:
		err = fmt.Errorf("unknown protocol operation %q", op.Kind)
	}
	out.Code = ErrorCode(err)
	return out
}

// protocolRead is every variable of env's .env and every file, as file:NAME
// for the file NAME.txt holding V=value.
func (w *World) protocolRead(ctx context.Context, device int, env string) (map[string]string, error) {
	pulled, err := w.Devices[device].App.PullEnvironment(ctx, env)
	if err != nil {
		return nil, err
	}
	values := maps.Clone(pulled.Variables)
	if values == nil {
		values = map[string]string{}
	}
	for _, f := range pulled.Files {
		name, ok := strings.CutSuffix(f.Path, ".txt")
		if !ok {
			continue
		}
		vars, err := pulled.FileVariables(f.Path)
		if err != nil {
			return nil, err
		}
		values[fileModelPrefix+name] = vars["V"]
	}
	return values, nil
}

// linearResolve is linearCall's resolve for env.
func (w *World) linearResolve(ctx context.Context, device int, env, value string) linearOutput {
	a := w.Devices[device].App
	var out linearOutput
	set, err := a.ListConflicts(ctx, env)
	if err == nil && len(set.Conflicts) > 0 {
		out.Conflicts = map[string][]string{}
		choices := make([]app.ConflictChoice, 0, len(set.Conflicts))
		for _, conflict := range set.Conflicts {
			key, file := conflictKey(conflict)
			var candidates []string
			for _, candidate := range conflict.Candidates {
				switch {
				case candidate.Deleted:
					candidates = append(candidates, deleted)
				case file:
					candidates = append(candidates, fileValue(candidate.Value))
				default:
					candidates = append(candidates, candidate.Value)
				}
			}
			slices.Sort(candidates)
			out.Conflicts[key] = candidates
			choice := app.ConflictChoice{Key: conflict.Key, Value: value}
			if file {
				choice.Value = base64.StdEncoding.EncodeToString([]byte("V=" + value + "\n"))
			}
			choices = append(choices, choice)
		}
		err = a.ResolveConflicts(ctx, env, set.Heads, choices)
	}
	out.Code = ErrorCode(err)
	return out
}

// conflictKey is the model key of a conflict: file:NAME for the file
// NAME.txt, which holds the one variable V, so its conflict is that variable
// (false: a plain value) or, when the file changed beyond it, the file (true:
// a stored file).
func conflictKey(c app.KeyConflict) (string, bool) {
	name, ok := strings.CutSuffix(c.Path, ".txt")
	if !ok || c.Name == c.Key {
		return c.Key, false
	}
	return fileModelPrefix + name, c.Name == ""
}

// fileValue is the value V of a stored file's content, V=value.
func fileValue(stored string) string {
	b, err := base64.StdEncoding.DecodeString(stored)
	if err != nil {
		return "<undecodable>"
	}
	v, ok := strings.CutPrefix(strings.TrimSuffix(string(b), "\n"), "V=")
	if !ok {
		return "<unparsed " + string(b) + ">"
	}
	return v
}

// checkSealed is the confidentiality oracle: no device the final Control
// lets not read an environment may decrypt the head device 0 wrote to it
// last, after every change of access.
func (w *World) checkSealed(ctx context.Context) error {
	founder := w.Devices[0]
	cfg, err := config.LoadProjectFrom(founder.App.RepositoryDir)
	if err != nil {
		return err
	}
	// The founder's last write is where its enbu.toml says the workspace is.
	store := w.storeIn(0, cfg.Storage)
	view, err := wsp.LoadControl(ctx, store, cfg.WorkspaceID, digest.Digest(cfg.ControlGenesis), nil)
	if err != nil {
		return err
	}
	for _, env := range []string{defaultEnv, vaultEnv} {
		resource, err := w.resourceOf(ctx, founder.App, env)
		if err != nil {
			return err
		}
		states, err := wsp.LoadStates(ctx, store, view, cfg.WorkspaceID, resource)
		if err != nil {
			return err
		}
		mayRead, err := w.readers(ctx, env)
		if err != nil {
			return err
		}
		for i, d := range w.Devices {
			if mayRead(i) {
				continue
			}
			id, err := d.Keys.Load(ctx, cfg.WorkspaceID)
			if err != nil {
				return err
			}
			checked := 0
			for _, head := range states.Heads {
				// A head of a device that may no longer write it is set
				// aside by every reader, and was written before its author
				// lost access; only what readers take counts.
				if head.Author != signing.DeviceID(w.Devices[0].ID) {
					continue
				}
				checked++
				_, err := decryptWith(ctx, store, view, head, id.Identity)
				if err == nil {
					_ = id.Close()
					return &Violation{Kind: "confidentiality/" + env, Detail: fmt.Errorf("device %d, which may not read %s, decrypted its head %s", i, env, head.Digest)}
				}
				if _, ok := errors.AsType[*agecrypto.NoIdentityMatchError](err); !ok {
					_ = id.Close()
					return fmt.Errorf("checking whether device %d decrypts %s head %s: %w", i, env, head.Digest, err)
				}
			}
			_ = id.Close()
			if checked == 0 {
				return fmt.Errorf("%s has no head of the founder's seal to check", env)
			}
		}
	}
	return nil
}

// interrupted reports whether code is how an operation fails when storage
// fails under it, rather than a decision the model checks. A Control change,
// or the join of a fork an admin's operation makes first, may publish and
// then fail re-encrypting.
func interrupted(code string) bool {
	switch apperr.Code(code) {
	case apperr.CodeInternal, apperr.CodeArtifactNotFound, apperr.CodeUntrusted, apperr.CodeReencryptIncomplete,
		// Following a move wraps whatever stopped it: the device stays where
		// it was and follows on its next operation.
		apperr.CodeStorageMoved:
		return true
	}
	return code == "canceled"
}
