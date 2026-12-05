package simulation

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/storage/storagetest"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// RequestFlood makes untrusted request discovery claim more requests than the
// protocol reads, all newer than the genuine one. The refs need not exist:
// even fetching nonexistent garbage is work. Reading stops at the budget, the
// genuine request stays hidden behind the flood, and nothing else stops.
func (w *World) RequestFlood(ctx context.Context) error {
	admin := w.Devices[0].App
	target := len(w.Devices) - 1
	if err := admin.RemoveMember(ctx, w.Devices[target].ID); err != nil {
		return err
	}
	result, err := w.Devices[target].App.InitializeRepository(ctx, app.InitOptions{})
	if err != nil {
		return err
	}
	if !result.Pending {
		return fmt.Errorf("removed device did not require readmission")
	}
	before, err := admin.ListMembers(ctx)
	if err != nil {
		return err
	}
	refs := make([]storage.RequestRef, storage.MaxRequestRefs+1)
	for i := range refs {
		refs[i] = storage.RequestRef{Scope: storage.RequestScope(1 << 40), Rev: digest.SHA384.FromString(fmt.Sprintf("attacker-request-%d", i))}
	}
	requestReads := 0
	base := w.Devices[0].Store.Store
	attacked := storagetest.Wrap(base, storagetest.Hooks{
		Requests: func(context.Context, storage.Store) ([]storage.RequestRef, error) { return refs, nil },
		FetchHead: func(ctx context.Context, next storage.Store, kind storage.Kind, scope string, rev digest.Digest) ([]byte, error) {
			if kind == storage.KindRequest {
				requestReads++
			}
			return next.FetchHead(ctx, kind, scope, rev)
		},
	})
	for _, d := range w.Devices {
		d.Store.Store = attacked
	}
	path := filepath.Join(w.Devices[target].App.RepositoryDir, ".env")
	local := []byte("LOCAL_ONLY=personal\nBASE=before-flood\n")
	if err := os.WriteFile(path, local, 0600); err != nil {
		return err
	}
	requests, err := admin.ListJoinRequests(ctx)
	if err != nil || len(requests) != 0 {
		return fmt.Errorf("request flood listed %d requests: %v", len(requests), err)
	}
	if requestReads != storage.MaxRequestRefs {
		return fmt.Errorf("request flood fetched %d attacker objects, want %d", requestReads, storage.MaxRequestRefs)
	}
	for _, op := range []struct {
		name string
		run  func() error
		code apperr.Code
	}{
		{"approve", func() error { return admin.ApproveMember(ctx, w.Devices[target].ID, "") }, apperr.CodeInvalidArgument},
		{"rejoin", func() error { _, err := w.Devices[target].App.InitializeRepository(ctx, app.InitOptions{}); return err }, ""},
	} {
		err := op.run()
		if op.code == "" && err != nil || op.code != "" && requireCode(err, op.code) != nil {
			return fmt.Errorf("request flood %s: %v", op.name, err)
		}
		if err := w.Tape.Observe("request-flood", op.name, ErrorCode(err)); err != nil {
			return err
		}
	}
	after, err := admin.ListMembers(ctx)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(before, after) {
		return fmt.Errorf("request flood changed membership")
	}
	got, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if string(got) != string(local) {
		return fmt.Errorf("rejected rejoin modified local secrets")
	}
	if _, err := w.Devices[target].App.ListVariables(ctx, "default", ""); requireCode(err, apperr.CodeNotMember) != nil {
		return fmt.Errorf("request flood implicitly readmitted attacker: %v", err)
	}
	// The flood only hides requests: acknowledged team work remains usable.
	if err := admin.EditVariable(ctx, app.Env("default"), "", "BASE", "teammate-during-flood"); err != nil {
		return err
	}
	w.Model["default"]["BASE"] = "teammate-during-flood"
	for i, d := range w.Devices {
		if i == target {
			continue
		}
		secrets, err := d.App.ListVariables(ctx, "default", "")
		if err != nil || !reflect.DeepEqual(secrets, w.Model["default"]) {
			return fmt.Errorf("flood interrupted continuing member %d: %v", i, err)
		}
	}
	// Once the flood is gone, explicit approval must resume with the genuine
	// request and preserve the teammate's newer state.
	for _, d := range w.Devices {
		d.Store.Store = base
	}
	for i := range w.Devices {
		w.Restart(i)
	}
	// A request dated ahead of every clock is what an admin deletes as old.
	junk := []byte("attacker-request-ahead")
	if err := w.Devices[0].Store.Publish(ctx, storage.Object{Kind: storage.KindRequest, Scope: storage.RequestScope(1 << 40), Rev: storage.Sum(junk), Head: junk}); err != nil {
		return err
	}
	// Skewed clocks put the target's own requests a year or more ahead of the
	// admin's: they go too, and the target asks again.
	n, err := w.Devices[0].App.DeleteOldJoinRequests(ctx, 30)
	if err != nil || n != 1 && w.Clock != "skewed" || n < 2 && w.Clock == "skewed" {
		return fmt.Errorf("deleting the request dated ahead removed %d: %v", n, err)
	}
	if _, err := w.Devices[target].App.InitializeRepository(ctx, app.InitOptions{}); err != nil {
		return fmt.Errorf("asking again after deleting old requests: %v", err)
	}
	if err := w.Devices[0].App.ApproveMember(ctx, w.Devices[target].ID, ""); err != nil {
		return err
	}
	if err := w.Check(ctx, "default"); err != nil {
		return err
	}
	// The file here is not one enbu wrote: taking the team's state replaces it.
	if _, err := w.Devices[target].App.PullToFolder(ctx, "default", app.PullOptions{Replace: true, ConfirmAll: true}); err != nil {
		return err
	}
	expected := clone(w.Model["default"])
	return w.checkOutput("request-flood-recovery", path, expected)
}

// HiddenRequestConflict puts the target's second valid request just outside the
// display window. Discovery order is not authority and need not be sorted.
func (w *World) HiddenRequestConflict(ctx context.Context) error {
	target := len(w.Devices) - 1
	admin := w.Devices[0].App
	if err := admin.RemoveMember(ctx, w.Devices[target].ID); err != nil {
		return err
	}
	cfg, err := config.LoadProjectFrom(admin.RepositoryDir)
	if err != nil {
		return err
	}
	signer, err := w.Devices[target].Keys.Signer(cfg.WorkspaceID)
	if err != nil {
		return err
	}
	defer func() { _ = signer.Close() }()
	current, err := w.Devices[target].Keys.Info(ctx, cfg.WorkspaceID)
	if err != nil {
		return err
	}
	firstBlob, err := wsp.NewJoinRequest(cfg.WorkspaceID, "", current.Recipient, "", w.Devices[target].App.Runtime.Clock.Now(), signer)
	if err != nil {
		return err
	}
	first, err := wsp.PublishJoinRequest(ctx, w.Devices[0].Store, firstBlob)
	if err != nil {
		return err
	}
	ordered := []storage.RequestRef{first}
	spammer := &Keys{Tape: w.Tape, Device: len(w.Devices)}
	if _, _, _, err := spammer.Create(ctx, cfg.WorkspaceID); err != nil {
		return err
	}
	spamSigner, err := spammer.Signer(cfg.WorkspaceID)
	if err != nil {
		return err
	}
	defer func() { _ = spamSigner.Close() }()
	// These are genuine, distinct, self-signed requests of another non-member.
	// They fill the display window without adding another request of the target.
	for i := range 255 {
		id, info, _, err := spammer.Create(ctx, fmt.Sprintf("%s/filler-%d", cfg.WorkspaceID, i))
		if err != nil {
			return err
		}
		_ = id.Close()
		blob, err := wsp.NewJoinRequest(cfg.WorkspaceID, "", info.Recipient, "", w.Devices[target].App.Runtime.Clock.Now(), spamSigner)
		if err != nil {
			return err
		}
		rev, err := wsp.PublishJoinRequest(ctx, w.Devices[0].Store, blob)
		if err != nil {
			return err
		}
		ordered = append(ordered, rev)
	}
	alternate, info, _, err := spammer.Create(ctx, cfg.WorkspaceID+"/target-alternate")
	if err != nil {
		return err
	}
	_ = alternate.Close()
	secondBlob, err := wsp.NewJoinRequest(cfg.WorkspaceID, "", info.Recipient, "", w.Devices[target].App.Runtime.Clock.Now(), signer)
	if err != nil {
		return err
	}
	second, err := wsp.PublishJoinRequest(ctx, w.Devices[0].Store, secondBlob)
	if err != nil {
		return err
	}
	ordered = append(ordered, second)
	base := w.Devices[0].Store.Store
	reordered := storagetest.Wrap(base, storagetest.Hooks{Requests: func(context.Context, storage.Store) ([]storage.RequestRef, error) {
		return append([]storage.RequestRef(nil), ordered...), nil
	}})
	for _, d := range w.Devices {
		d.Store.Store = reordered
	}
	before, err := admin.ListMembers(ctx)
	if err != nil {
		return err
	}
	visible, err := admin.ListJoinRequests(ctx)
	if err != nil || len(visible) != 256 {
		return fmt.Errorf("request display window = %d: %v", len(visible), err)
	}
	for _, request := range visible {
		if request.DeviceID == w.Devices[target].ID && request.Recipient == info.Recipient {
			return fmt.Errorf("conflicting request fixture was not hidden")
		}
	}
	if err := requireCode(admin.ApproveMember(ctx, w.Devices[target].ID, ""), apperr.CodeInvalidArgument); err != nil {
		return fmt.Errorf("approval ignored undisplayed conflict: %w", err)
	}
	after, err := admin.ListMembers(ctx)
	if err != nil || !reflect.DeepEqual(before, after) {
		return fmt.Errorf("ambiguous approval changed membership: %v", err)
	}
	if _, err := w.Devices[target].App.ListVariables(ctx, "default", ""); requireCode(err, apperr.CodeNotMember) != nil {
		return fmt.Errorf("hidden conflict implicitly admitted device: %v", err)
	}
	if err := admin.EditVariable(ctx, app.Env("default"), "", "BASE", "teammate-during-conflict"); err != nil {
		return err
	}
	w.Model["default"]["BASE"] = "teammate-during-conflict"
	// Resolve explicitly by removing the conflicting request and the filler
	// objects, not by picking whichever request a registry lists first.
	for _, d := range w.Devices {
		d.Store.Store = base
	}
	spam := spamSigner.Public().DeviceID()
	if n, err := admin.RejectJoinRequest(ctx, string(spam)); err != nil || n != len(ordered)-2 {
		return fmt.Errorf("rejecting the filler removed %d: %v", n, err)
	}
	if err := w.Devices[0].Store.Delete(ctx, storage.KindRequest, second.Scope, second.Rev); err != nil {
		return err
	}
	if err := admin.ApproveMember(ctx, w.Devices[target].ID, ""); err != nil {
		return err
	}
	for i := range w.Devices {
		w.Restart(i)
	}
	return w.Check(ctx, "default")
}
