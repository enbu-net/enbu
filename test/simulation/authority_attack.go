package simulation

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

var AuthorityAttacks = []string{"member-promotes-self", "member-removes-admin", "demoted-admin-promotes-self", "removed-admin-rejoins-self", "member-excuses-rollback", "removed-admin-excuses-rollback", "fork-promotes-member", "fork-swaps-recipient"}

// AuthorityAttack publishes canonical objects signed by real retained keys.
// These objects pass structural and cryptographic checks; parent authority or
// compaction authority is what must reject them.
func (w *World) AuthorityAttack(ctx context.Context, mode string) error {
	ctx = w.serialReads(ctx)
	a := w.Devices[0].App
	if err := a.AddVariable(ctx, app.Env("default"), "", "BASE", "accepted"); err != nil {
		return err
	}
	w.Model["default"]["BASE"] = "accepted"
	if err := a.CreateEnvironment(ctx, "sentinel"); err != nil {
		return err
	}
	if err := a.AddVariable(ctx, app.Env("sentinel"), "", "SENTINEL", "kept"); err != nil {
		return err
	}
	w.Model["sentinel"] = map[string]string{"SENTINEL": "kept"}
	if err := w.Share(0); err != nil {
		return err
	}
	if err := w.Check(ctx, "default"); err != nil {
		return err
	}
	if mode == "demoted-admin-promotes-self" || mode == "removed-admin-rejoins-self" || mode == "removed-admin-excuses-rollback" {
		if err := a.SetRole(ctx, w.Devices[1].ID, "admin", "", true); err != nil {
			return err
		}
		if mode == "demoted-admin-promotes-self" {
			if err := a.SetRole(ctx, w.Devices[1].ID, "admin", "", false); err != nil {
				return err
			}
		} else {
			if err := a.RemoveMember(ctx, w.Devices[1].ID); err != nil {
				return err
			}
		}
		if mode == "removed-admin-excuses-rollback" {
			// Everyone left accepts the re-encryption the removal made; it is
			// the revision the removed admin then deletes.
			for i, d := range w.Devices {
				if i == 1 {
					continue
				}
				if _, err := d.App.ListVariables(ctx, "default", ""); err != nil {
					return err
				}
			}
		}
	}
	cfg, err := config.LoadProjectFrom(a.RepositoryDir)
	if err != nil {
		return err
	}
	view, err := wsp.LoadControl(ctx, w.Devices[0].Store, cfg.WorkspaceID, digest.Digest(cfg.ControlGenesis), nil)
	if err != nil {
		return err
	}
	head, err := view.Head()
	if err != nil {
		return err
	}
	expected := map[string]bool{}
	for _, p := range head.Principals {
		expected[string(p.ID)] = head.HasRole(p.ID, "admin")
	}
	signer, err := w.Devices[1].Keys.Signer(cfg.WorkspaceID)
	if err != nil {
		return err
	}
	defer func() { _ = signer.Close() }()
	if mode == "member-excuses-rollback" || mode == "removed-admin-excuses-rollback" {
		states, err := wsp.LoadStates(ctx, w.Devices[0].Store, view, cfg.WorkspaceID, cfg.Resource("default"))
		if err != nil {
			return err
		}
		if len(states.Heads) != 1 {
			return fmt.Errorf("expected single accepted head")
		}
		current := states.Heads[0]
		// Keep a different genuine state visible as the forged compaction floor.
		floor, err := w.publishMergeNode(ctx, 0, map[string]string{"BASE": "rolled-back"})
		if err != nil {
			return err
		}
		// A member can publish a record, but no Control it may sign lists it.
		record := wsp.Compaction{Workspace: cfg.WorkspaceID, Resource: cfg.Resource("default"), Floor: floor.Rev, Removed: []digest.Digest{current.Digest}}
		signed, err := wsp.EncodeCompaction(record)
		if err != nil {
			return err
		}
		if err := w.Devices[1].Store.Publish(ctx, storage.Object{Kind: storage.KindCompaction, Scope: record.Scope(), Rev: digest.SHA384.FromBytes(signed), Head: signed}); err != nil {
			return err
		}
		if mode == "removed-admin-excuses-rollback" {
			// The removed admin lists its record in a Control it signs on
			// the Control where it was still an admin. Device 0 stays an
			// admin there, so it joins the fork; the merge discards the
			// branch, record included.
			old, ok := view.Get(head.Parents[0])
			if !ok {
				return fmt.Errorf("the removal has no parent")
			}
			forged := old.Control
			forged.Parents, forged.Height, forged.Author = []digest.Digest{old.Digest}, old.Height+1, signer.Public().DeviceID()
			forged = forged.WithEnv(record.Resource)
			forged.SetCompactionRecords(record.Resource, []digest.Digest{digest.SHA384.FromBytes(signed)})
			control, err := wsp.SignControl(&old.Control, forged, signer)
			if err != nil {
				return err
			}
			if err := w.Devices[1].Store.Publish(ctx, storage.Object{Kind: storage.KindControl, Rev: digest.SHA384.FromBytes(control), Head: control}); err != nil {
				return err
			}
		}
		blob, err := wsp.ReadCiphertext(ctx, w.Devices[0].Store, current)
		if err != nil {
			return err
		}
		signedState, err := w.Devices[0].Store.FetchHead(ctx, storage.KindState, current.Scope(), current.Digest)
		if err != nil {
			return err
		}
		if err := w.Devices[1].Store.Delete(ctx, storage.KindState, current.Scope(), current.Digest); err != nil {
			return err
		}
		for i := range w.Devices {
			if i == 1 && mode == "removed-admin-excuses-rollback" {
				continue // no longer a member
			}
			w.Restart(i)
			d := w.Devices[i]
			_, err := d.App.ListVariables(ctx, "default", "")
			if apperr.Is(err, apperr.CodeReencryptIncomplete) {
				// Joining the fork re-encrypts, which meets the rollback first.
				_, err = d.App.ListVariables(ctx, "default", "")
			}
			if requireCode(err, apperr.CodeRollback) != nil {
				return fmt.Errorf("unauthorized compaction excused rollback on device %d: %v", i, err)
			}
		}
		if err := w.Devices[0].Store.Publish(ctx, storage.Object{Kind: storage.KindState, Scope: current.Scope(), Rev: current.Digest, Head: signedState, Payload: blob}); err != nil {
			return err
		}
		if err := w.Devices[0].Store.Delete(ctx, floor.Kind, floor.Scope, floor.Rev); err != nil {
			return err
		}
	} else if strings.HasPrefix(mode, "fork-") {
		if err := w.forkResolutionAttack(ctx, mode, cfg, head); err != nil {
			return err
		}
		// The genuine fork promotes device 2 on one branch, which the 3-way
		// merge keeps; the forged resolution's own change must not survive.
		expected[w.Devices[2].ID] = true
	} else {
		next := head.Control
		next.Principals = slices.Clone(head.Principals)
		next.Parents = []digest.Digest{head.Digest}
		next.Height++
		next.Author = signer.Public().DeviceID()
		switch mode {
		case "member-removes-admin":
			next.RemovePrincipal(signing.DeviceID(w.Devices[0].ID))
			// The forged resulting set still has an admin; parser rejection is not enough.
			for i := range next.Principals {
				if next.Principals[i].ID == next.Author {
					next.SetBinding(wsp.Binding{Device: next.Principals[i].ID, Role: "admin"}, true)
				}
			}
		case "member-promotes-self", "demoted-admin-promotes-self":
			for i := range next.Principals {
				if next.Principals[i].ID == next.Author {
					next.SetBinding(wsp.Binding{Device: next.Principals[i].ID, Role: "admin"}, true)
				}
			}
		case "removed-admin-rejoins-self":
			// The attacker's former principal remains available in their signed history.
			var former wsp.Principal
			for _, rev := range view.Digests() {
				v, _ := view.Get(rev)
				if p, ok := v.Principal(signing.DeviceID(w.Devices[1].ID)); ok {
					former = p
					break
				}
			}
			next.Principals = append(next.Principals, former)
			next.SetBinding(wsp.Binding{Device: former.ID, Role: "admin"}, true)
		default:
			return fmt.Errorf("unknown authority attack %q", mode)
		}
		signed, err := wsp.SignControl(&head.Control, next, signer)
		if err != nil {
			return err
		}
		if err := w.Devices[1].Store.Publish(ctx, storage.Object{Kind: storage.KindControl, Rev: digest.SHA384.FromBytes(signed), Head: signed}); err != nil {
			return err
		}
	}
	if err := w.Tape.Observe("authority-attack", mode, expected); err != nil {
		return err
	}
	for i := range w.Devices {
		w.Restart(i)
		members, err := w.Devices[i].App.ListMembers(ctx)
		if err != nil {
			return err
		}
		actual := map[string]bool{}
		for _, m := range members {
			actual[m.DeviceID] = m.ManagesMembers
		}
		if !reflect.DeepEqual(actual, expected) {
			return fmt.Errorf("authority attack %s changed membership: %v", mode, actual)
		}
	}
	if mode == "removed-admin-rejoins-self" || mode == "removed-admin-excuses-rollback" {
		if _, err := w.Devices[1].App.ListVariables(ctx, "default", ""); requireCode(err, apperr.CodeNotMember) != nil {
			return fmt.Errorf("removed attacker regained access: %v", err)
		}
		if _, err := w.Devices[1].App.InitializeRepository(ctx, app.InitOptions{}); err != nil {
			return err
		}
		if err := w.Devices[0].App.ApproveMember(ctx, w.Devices[1].ID, ""); err != nil {
			return err
		}
	}
	for _, env := range []string{"default", "sentinel"} {
		if err := w.Check(ctx, env); err != nil {
			return err
		}
		if err := w.Devices[0].App.AddVariable(ctx, app.Env(env), "", "AFTER_ATTACK", "legitimate"); err != nil {
			return err
		}
		w.Model[env]["AFTER_ATTACK"] = "legitimate"
		if _, err := w.Devices[0].App.CompactHistory(ctx, env, 1); err != nil {
			return err
		}
		if err := w.Check(ctx, env); err != nil {
			return err
		}
	}
	return nil
}

// Even a genuine admin cannot smuggle new authority or a replacement recipient
// through fork resolution; that action must only reconcile existing authority.
func (w *World) forkResolutionAttack(ctx context.Context, mode string, cfg *config.ProjectConfig, head *wsp.Verified) error {
	signer, err := w.Devices[0].Keys.Signer(cfg.WorkspaceID)
	if err != nil {
		return err
	}
	defer func() { _ = signer.Close() }()
	var parents []digest.Digest
	children := map[digest.Digest]wsp.Control{}
	for _, admin := range []bool{false, true} {
		child := head.Control
		child.Parents = []digest.Digest{head.Digest}
		child.Height++
		child.Principals = slices.Clone(head.Principals)
		child.Author = signer.Public().DeviceID()
		for i := range child.Principals {
			if string(child.Principals[i].ID) == w.Devices[2].ID {
				// One branch promotes the device, the other renames it, so
				// each changes something.
				if admin {
					child.SetBinding(wsp.Binding{Device: child.Principals[i].ID, Role: "admin"}, true)
				} else {
					child.Principals[i].Name = "renamed on a branch"
				}
			}
		}
		signed, err := wsp.SignControl(&head.Control, child, signer)
		if err != nil {
			return err
		}
		rev := digest.SHA384.FromBytes(signed)
		if err := w.Devices[0].Store.Publish(ctx, storage.Object{Kind: storage.KindControl, Rev: rev, Head: signed}); err != nil {
			return err
		}
		parents = append(parents, rev)
		children[rev] = child
	}
	slices.Sort(parents)
	malicious := head.Control
	malicious.Parents = parents
	malicious.Height += 2
	malicious.Principals = slices.Clone(head.Principals)
	malicious.Author = signer.Public().DeviceID()
	for i := range malicious.Principals {
		if string(malicious.Principals[i].ID) == w.Devices[1].ID {
			if mode == "fork-promotes-member" {
				malicious.SetBinding(wsp.Binding{Device: malicious.Principals[i].ID, Role: "admin"}, true)
			} else {
				malicious.Principals[i].Recipient = head.Principals[0].Recipient
				if malicious.Principals[i].Recipient == head.Principals[i].Recipient {
					malicious.Principals[i].Recipient = head.Principals[len(head.Principals)-1].Recipient
				}
			}
		}
	}
	base := children[parents[0]]
	signed, err := wsp.SignControl(&base, malicious, signer)
	if err != nil {
		return err
	}
	if err := w.Devices[0].Store.Publish(ctx, storage.Object{Kind: storage.KindControl, Rev: digest.SHA384.FromBytes(signed), Head: signed}); err != nil {
		return err
	}
	// Device 0, the only admin of both heads, joins the fork with its next
	// operation; every other device stays stopped until then.
	for i := range w.Devices {
		w.Restart(i)
		if i == 0 {
			continue
		}
		if _, err := w.Devices[i].App.ListVariables(ctx, "default", ""); requireCode(err, apperr.CodeControlForked) != nil {
			return fmt.Errorf("malicious resolution bypassed fork: %v", err)
		}
	}
	_, err = w.Devices[0].App.ListVariables(ctx, "default", "")
	return err
}
