//go:build enbu_next_candidate

package desktop

import (
	"context"
	"encoding/base64"
	"encoding/hex"
	"strconv"

	"github.com/enbu-net/enbu/app"
	"github.com/enbu-net/enbu/pkg/apperr"
)

const candidateMemberMaxItems = 4096
const candidateMemberMaxInputBytes = 2 << 20
const candidateMemberMaxDataBytes = 1 << 20

// Explicit isolated desktop candidate port, never part of Service's
// default method set. Canonical decimal strings retain full uint64
// positions at the JSON/JavaScript transport boundary only.
type NextCandidateMemberWorkspace struct {
	Workspace *app.NextCandidateMember
}
type NextCandidateMemberPosition struct {
	Anchor, Term, Sequence string
}
type NextCandidateMemberVersion struct {
	Commit   string `json:"commit"`
	Artifact string `json:"artifact"`
}
type NextCandidateMemberAnnotation struct {
	Key, Value string
}
type NextCandidateMemberValue struct {
	Name, MediaType string
	Merge           uint8
	Tags            []string
	Annotations     []NextCandidateMemberAnnotation
	// Canonical padded standard base64, bounded local candidate payload.
	Data string
	Blob bool
}
type NextCandidateMemberEdit struct {
	Kind     uint8
	Artifact string
	Observed []NextCandidateMemberVersion
	Value    *NextCandidateMemberValue
}
type NextCandidateMemberBegin struct {
	Position NextCandidateMemberPosition
	Selected []string
	Edits    []NextCandidateMemberEdit
}
type NextCandidateMemberResult struct {
	State    app.NextCandidateMemberState `json:"state"`
	Versions []NextCandidateMemberVersion `json:"versions,omitempty"`
	Failure  apperr.Code                  `json:"failure,omitempty"`
}

func memberInputError() error {
	return apperr.New(apperr.CodeInvalidArgument, "candidate member parameters invalid", nil)
}
func memberDecimal(s string) (uint64, error) {
	if len(s) == 0 || len(s) > 20 {
		return 0, memberInputError()
	}
	v, err := strconv.ParseUint(s, 10, 64)
	if err != nil || v == 0 || strconv.FormatUint(v, 10) != s {
		return 0, memberInputError()
	}
	return v, nil
}
func memberHex(s string, dst []byte) error {
	if len(s) != hex.EncodedLen(len(dst)) {
		return memberInputError()
	}
	if n, e := hex.Decode(dst, []byte(s)); e != nil || n != len(dst) || hex.EncodeToString(dst) != s {
		return memberInputError()
	}
	return nil
}
func memberPosition(p NextCandidateMemberPosition) (app.NextCandidateMemberPosition, error) {
	var out app.NextCandidateMemberPosition
	if err := memberHex(p.Anchor, out.Anchor[:]); err != nil || out.Anchor == (app.NextCandidateMemberStatementID{}) {
		return out, memberInputError()
	}
	var err error
	out.Term, err = memberDecimal(p.Term)
	if err != nil {
		return out, err
	}
	out.Sequence, err = memberDecimal(p.Sequence)
	if err != nil {
		return out, err
	}
	return out, nil
}

type memberInputBudget struct{ text, data int }

func (b *memberInputBudget) use(s string) error {
	if len(s) > b.text {
		return memberInputError()
	}
	b.text -= len(s)
	return nil
}
func (b *memberInputBudget) value(v *NextCandidateMemberValue) (*app.NextCandidateMemberValue, error) {
	if v == nil {
		return nil, memberInputError()
	}
	if len(v.Tags) > candidateMemberMaxItems || len(v.Annotations) > candidateMemberMaxItems {
		return nil, memberInputError()
	}
	for _, s := range []string{v.Name, v.MediaType, v.Data} {
		if err := b.use(s); err != nil {
			return nil, err
		}
	}
	var merge app.NextCandidateMemberMergeKind
	switch v.Merge {
	case 1:
		merge = app.NextCandidateMemberMergeOpaque
	case 2:
		merge = app.NextCandidateMemberMergeText
	case 3:
		merge = app.NextCandidateMemberMergeDotenv
	default:
		return nil, memberInputError()
	}
	for _, s := range v.Tags {
		if err := b.use(s); err != nil {
			return nil, err
		}
	}
	annotations := make(map[string]string, len(v.Annotations))
	for _, a := range v.Annotations {
		if _, ok := annotations[a.Key]; ok {
			return nil, memberInputError()
		}
		if err := b.use(a.Key); err != nil {
			return nil, err
		}
		if err := b.use(a.Value); err != nil {
			return nil, err
		}
		annotations[a.Key] = a.Value
	}
	// Encoded bound allows at most two padding bytes of slack; actual
	// decoded length and canonical padded encoding are checked too.
	if len(v.Data) > base64.StdEncoding.EncodedLen(b.data) {
		return nil, memberInputError()
	}
	raw, e := base64.StdEncoding.Strict().DecodeString(v.Data)
	if e != nil || len(raw) > b.data || base64.StdEncoding.EncodeToString(raw) != v.Data {
		return nil, memberInputError()
	}
	b.data -= len(raw)
	return &app.NextCandidateMemberValue{Metadata: app.NextCandidateMemberMetadata{Name: v.Name, MediaType: v.MediaType, Merge: merge, Tags: v.Tags, Annotations: annotations}, Data: raw, Blob: v.Blob}, nil
}
func (b *memberInputBudget) edit(e *NextCandidateMemberEdit) (app.NextCandidateMemberEdit, error) {
	out := app.NextCandidateMemberEdit{Kind: app.NextCandidateMemberEditKind(e.Kind)}
	if len(e.Observed) > candidateMemberMaxItems {
		return out, memberInputError()
	}
	switch out.Kind {
	case app.NextCandidateMemberCreate:
		if e.Artifact != "" || len(e.Observed) != 0 || e.Value == nil {
			return out, memberInputError()
		}
	case app.NextCandidateMemberReplace, app.NextCandidateMemberDelete:
		if err := memberHex(e.Artifact, out.Artifact[:]); err != nil || out.Artifact == (app.NextCandidateMemberArtifactID{}) {
			return out, memberInputError()
		}
		if len(e.Observed) == 0 || (out.Kind == app.NextCandidateMemberReplace) != (e.Value != nil) {
			return out, memberInputError()
		}
	default:
		return out, memberInputError()
	}
	for _, v := range e.Observed {
		var id app.NextCandidateMemberVersionID
		if err := memberHex(v.Artifact, id.Artifact[:]); err != nil || id.Artifact != (out.Artifact) {
			return out, memberInputError()
		}
		if err := memberHex(v.Commit, id.Commit[:]); err != nil || id.Commit == (app.NextCandidateMemberStatementID{}) {
			return out, memberInputError()
		}
		out.Observed = append(out.Observed, id)
		if err := b.use(v.Artifact); err != nil {
			return out, err
		}
		if err := b.use(v.Commit); err != nil {
			return out, err
		}
	}
	if e.Value == nil {
		return out, nil
	}
	var err error
	out.Value, err = b.value(e.Value)
	return out, err
}
func memberBeginInput(in *NextCandidateMemberBegin) (app.NextCandidateMemberBegin, error) {
	var out app.NextCandidateMemberBegin
	if in == nil || len(in.Selected) > candidateMemberMaxItems || len(in.Edits) == 0 || len(in.Edits) > candidateMemberMaxItems {
		return out, memberInputError()
	}
	var err error
	out.Position, err = memberPosition(in.Position)
	if err != nil {
		return out, err
	}
	b := memberInputBudget{text: candidateMemberMaxInputBytes, data: candidateMemberMaxDataBytes}
	for _, s := range in.Selected {
		var id app.NextCandidateMemberStatementID
		if err := memberHex(s, id[:]); err != nil || id == (app.NextCandidateMemberStatementID{}) {
			return out, memberInputError()
		}
		if err := b.use(s); err != nil {
			return out, err
		}
		out.Selected = append(out.Selected, id)
	}
	for i := range in.Edits {
		v, e := b.edit(&in.Edits[i])
		if e != nil {
			return out, e
		}
		out.Edits = append(out.Edits, v)
	}
	return out, nil
}
func (w *NextCandidateMemberWorkspace) Begin(ctx context.Context, in *NextCandidateMemberBegin) (NextCandidateMemberResult, error) {
	if w == nil || w.Workspace == nil {
		return NextCandidateMemberResult{}, memberInputError()
	}
	typed, err := memberBeginInput(in)
	if err != nil {
		return NextCandidateMemberResult{}, err
	}
	out, err := w.Workspace.Begin(ctx, typed)
	return memberDesktopResult(&out, err)
}
func (w *NextCandidateMemberWorkspace) Resume(ctx context.Context, pos NextCandidateMemberPosition) (NextCandidateMemberResult, error) {
	if w == nil || w.Workspace == nil {
		return NextCandidateMemberResult{}, memberInputError()
	}
	typed, err := memberPosition(pos)
	if err != nil {
		return NextCandidateMemberResult{}, err
	}
	out, err := w.Workspace.Resume(ctx, typed)
	return memberDesktopResult(&out, err)
}
func memberDesktopResult(v *app.NextCandidateMemberResult, err error) (NextCandidateMemberResult, error) {
	if v == nil || v.State == 0 {
		if err != nil {
			return NextCandidateMemberResult{}, err
		}
		return NextCandidateMemberResult{}, memberInputError()
	}
	out := NextCandidateMemberResult{State: v.State}
	switch v.State {
	case app.NextCandidateMemberCompleted:
		if err != nil || len(v.Versions) == 0 {
			return NextCandidateMemberResult{}, memberInputError()
		}
		for _, id := range v.Versions {
			out.Versions = append(out.Versions, NextCandidateMemberVersion{Commit: hex.EncodeToString(id.Commit[:]), Artifact: hex.EncodeToString(id.Artifact[:])})
		}
	case app.NextCandidateMemberNoPending:
		if len(v.Versions) != 0 || err != nil {
			return NextCandidateMemberResult{}, memberInputError()
		}
	case app.NextCandidateMemberPendingUnknown, app.NextCandidateMemberReviewRequired, app.NextCandidateMemberConflict, app.NextCandidateMemberStageUncertain:
		if len(v.Versions) != 0 || err == nil {
			return NextCandidateMemberResult{}, memberInputError()
		}
		// Outcome envelope represents a typed non-success operation state,
		// never an RPC success/accepted Cut claim. No raw error detail.
		out.Failure = apperr.CodeOf(err)
	default:
		return NextCandidateMemberResult{}, memberInputError()
	}
	return out, nil
}
