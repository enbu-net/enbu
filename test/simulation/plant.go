package simulation

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"maps"
	"slices"

	"github.com/enbu-net/enbu/pkg/config"
	"github.com/enbu-net/enbu/pkg/dotenv"
	"github.com/enbu-net/enbu/pkg/environment"
	"github.com/enbu-net/enbu/pkg/storage"
	"github.com/enbu-net/enbu/pkg/wsp"
	"github.com/opencontainers/go-digest"
)

// plantRevision signs, as device actor, a revision of resource on its current
// heads that sets K to value, sealed with the newest key, which actor must
// open, and publishes it without the app.
func (w *World) plantRevision(ctx context.Context, actor int, resource, name, value string) error {
	_, err := w.plantAt(ctx, actor, resource, name, value, nil, nil)
	return err
}

// plantAt is plantRevision naming the Control at (nil: the head) and sealed
// with the newest key actor opens: the newest of all for a reader, an older
// one for a device that lost access and kept what it had. The bundles of
// ignore are never used.
func (w *World) plantAt(ctx context.Context, actor int, resource, name, value string, at *digest.Digest, ignore map[digest.Digest]bool) (digest.Digest, error) {
	d := w.Devices[actor]
	cfg, err := config.LoadProjectFrom(w.Devices[0].App.RepositoryDir)
	if err != nil {
		return "", err
	}
	view, err := wsp.LoadControl(ctx, d.Store, cfg.WorkspaceID, digest.Digest(cfg.ControlGenesis), nil)
	if err != nil {
		return "", err
	}
	control, err := view.Head()
	if err != nil {
		return "", err
	}
	if at != nil {
		named, ok := view.Get(*at)
		if !ok {
			return "", fmt.Errorf("planting on unknown control %s", *at)
		}
		control = named
	}
	bundles, err := wsp.LoadKeys(ctx, d.Store, view, cfg.WorkspaceID, resource)
	if err != nil {
		return "", err
	}
	maps.DeleteFunc(bundles, func(rev digest.Digest, _ *wsp.VerifiedKeys) bool { return ignore[rev] })
	id, err := d.Keys.Load(ctx, cfg.WorkspaceID)
	if err != nil {
		return "", err
	}
	keys, err := reachableKeysIn(ctx, d.Store, bundles, id.Identity)
	_ = id.Close()
	if err != nil {
		return "", err
	}
	bundle, err := newestKey(view, bundles, keys, at == nil)
	if err != nil {
		return "", fmt.Errorf("device %d planting into %s: %w", actor, resource, err)
	}
	states, err := wsp.LoadStates(ctx, d.Store, view, cfg.WorkspaceID, resource)
	if err != nil {
		return "", err
	}
	var parents []digest.Digest
	for _, h := range states.Heads {
		parents = append(parents, h.Digest)
	}
	slices.Sort(parents)
	vars := maps.Clone(w.Model[name])
	vars["K"] = value
	data, err := dotenv.Format(vars)
	if err != nil {
		return "", err
	}
	content := map[string]string{"enbu:name": name, environment.FilePrefix + environment.OutputFile(name): base64.StdEncoding.EncodeToString(data)}
	plaintext, err := json.Marshal(content)
	if err != nil {
		return "", err
	}
	nonce, err := d.App.Runtime.Random(wsp.NonceSize)
	if err != nil {
		return "", err
	}
	cipher, err := wsp.Seal(keys[bundle], plaintext, wsp.StateAD(bundle), nonce)
	if err != nil {
		return "", err
	}
	signer, err := d.Keys.Signer(cfg.WorkspaceID)
	if err != nil {
		return "", err
	}
	defer func() { _ = signer.Close() }()
	state := wsp.State{Workspace: cfg.WorkspaceID, Resource: resource, Control: control.Digest, Parents: parents, Author: signer.Public().DeviceID(), Ciphertext: digest.SHA384.FromBytes(cipher), Keys: bundle, CreatedAt: d.App.Runtime.Clock.Now().Unix()}
	signed, err := wsp.SignState(state, signer)
	if err != nil {
		return "", err
	}
	obj := storage.Object{Kind: storage.KindState, Scope: state.Scope(), Rev: digest.SHA384.FromBytes(signed), Head: signed, Payload: cipher}
	if err := d.Store.Publish(ctx, obj); err != nil {
		return "", err
	}
	return obj.Rev, w.Tape.Observe("plant", []any{actor, resource, value}, obj.Rev)
}

// newestKey picks the bundle a planted revision is sealed with: the one key
// head when it must be (a reader's plant), else the opened bundle whose
// Control is the highest, the smallest digest among equals.
func newestKey(view *wsp.ControlView, bundles map[digest.Digest]*wsp.VerifiedKeys, keys map[digest.Digest][]byte, head bool) (digest.Digest, error) {
	heads := wsp.KeyHeads(bundles)
	if len(heads) == 1 {
		if _, ok := keys[heads[0].Digest]; ok {
			return heads[0].Digest, nil
		}
	}
	if head {
		return "", fmt.Errorf("%d key heads, and the newest key does not open", len(heads))
	}
	var best digest.Digest
	height := uint64(0)
	for _, rev := range slices.Sorted(maps.Keys(keys)) {
		c, ok := view.Get(bundles[rev].Control)
		if ok && (best == "" || c.Height > height) {
			best, height = rev, c.Height
		}
	}
	if best == "" {
		return "", fmt.Errorf("no key opens")
	}
	return best, nil
}
