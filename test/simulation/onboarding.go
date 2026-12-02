package simulation

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// FirstMember starts before the ordinary all-member bootstrap. A real new
// teammate has never held a key that can decrypt the founder's old ciphertext.
func (w *World) FirstMember(ctx context.Context) error {
	ctx = wsp.WithSerialHeadReads(ctx)
	founder := w.Devices[0]
	result, err := founder.App.InitializeRepository(ctx, app.InitOptions{})
	if err != nil {
		return err
	}
	if !result.Founded || !result.KeyCreated || result.Pending {
		return fmt.Errorf("invalid first-founder result: %+v", result)
	}
	founder.ID = result.DeviceID
	for _, env := range []string{"default", "production", "staging"} {
		if env != "default" {
			if err := founder.App.CreateEnvironment(ctx, env); err != nil {
				return err
			}
		}
		if err := founder.App.AddVariable(ctx, app.Env(env), "", "ENDPOINT", env+"-initial"); err != nil {
			return err
		}
		if err := founder.App.EditVariable(ctx, app.Env(env), "", "ENDPOINT", env+"-current"); err != nil {
			return err
		}
		w.Model[env] = map[string]string{"ENDPOINT": env + "-current"}
	}
	if err := founder.App.SwitchEnvironment(ctx, "default"); err != nil {
		return err
	}
	cfg, err := config.LoadProjectFrom(founder.App.RepositoryDir)
	if err != nil {
		return err
	}
	view, err := wsp.LoadControl(ctx, founder.Store, cfg.WorkspaceID, digest.Digest(cfg.ControlGenesis), nil)
	if err != nil {
		return err
	}
	states, err := wsp.LoadStates(ctx, founder.Store, view, cfg.WorkspaceID, cfg.Resource("default"))
	if err != nil {
		return err
	}
	if len(states.Heads) != 1 {
		return fmt.Errorf("founder history is not linear")
	}
	oldState := states.Heads[0]
	if err := w.ShareByInvite(ctx, 0); err != nil {
		return err
	}
	for i := 1; i < len(w.Devices); i++ {
		d := w.Devices[i]
		result, err := d.App.InitializeRepository(ctx, app.InitOptions{})
		if err != nil {
			return err
		}
		d.ID = result.DeviceID
		if !result.Pending || !result.KeyCreated || !result.HasContent {
			return fmt.Errorf("late joiner result: %+v", result)
		}
		localFile := filepath.Join(d.App.RepositoryDir, ".env")
		if err := os.WriteFile(localFile, []byte("LOCAL_ONLY=personal\n"), 0600); err != nil {
			return err
		}
		for _, env := range []string{"default", "production", "staging"} {
			if _, err := d.App.ListVariables(ctx, env, ""); requireCode(err, apperr.CodeNotMember) != nil {
				return fmt.Errorf("unapproved newcomer read %s: %v", env, err)
			}
		}
		if err := requireCode(pullAll(ctx, d.App, "default"), apperr.CodeNotMember); err != nil {
			return err
		}
		if err := w.checkOutput("pending-onboarding-file", localFile, map[string]string{"LOCAL_ONLY": "personal"}); err != nil {
			return err
		}
		// A wait that ends before approval would let `enbu join` say
		// "approved" for a device the member list does not name.
		waitCtx, cancel := context.WithCancel(ctx)
		cancel()
		if err := d.App.WaitForApproval(waitCtx); !errors.Is(err, context.Canceled) {
			return fmt.Errorf("unapproved newcomer stopped waiting: %v", err)
		}
		if err := founder.App.ApproveMember(ctx, d.ID, ""); err != nil {
			return err
		}
		if err := d.App.WaitForApproval(ctx); err != nil {
			return fmt.Errorf("approved newcomer still waits: %w", err)
		}
		id, err := d.Keys.Load(ctx, cfg.WorkspaceID)
		if err != nil {
			return err
		}
		current, err := wsp.LoadControl(ctx, founder.Store, cfg.WorkspaceID, digest.Digest(cfg.ControlGenesis), nil)
		if err != nil {
			_ = id.Close()
			return err
		}
		// Approval hands over the key chain, so the history is readable.
		_, err = decryptWith(ctx, founder.Store, current, oldState, id.Identity)
		_ = id.Close()
		if err != nil {
			return fmt.Errorf("approved newcomer cannot read the history: %w", err)
		}
		if err := d.App.AddVariable(ctx, app.Env("production"), "", fmt.Sprintf("NEWCOMER_%d", i), "acknowledged"); err != nil {
			return err
		}
		w.Model["production"][fmt.Sprintf("NEWCOMER_%d", i)] = "acknowledged"
	}
	for _, env := range []string{"default", "production", "staging"} {
		if err := w.Check(ctx, env); err != nil {
			return err
		}
	}
	return w.Tape.Observe("first-member-onboarding", len(w.Devices), w.Model)
}
