//go:build enbu_next_candidate

package rpc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strconv"

	"github.com/enbu-net/enbu/desktop"
)

// Explicit local candidate handler only. It is never in default Server,
// method dispatch or generated desktop bindings. A small JSON transport
// budget is independent of the actual protocol's material/file limits.
const candidateMemberRPCMaxBytes = 2 << 20
const candidateMemberRPCMaxItems = 4096
const candidateMemberParamsMessage = "invalid member parameters"

func HandleNextCandidateMember(ctx context.Context, w *desktop.NextCandidateMemberWorkspace, raw []byte) ([]byte, error) {
	msg, e := decodeCandidateMessageBounded(raw, candidateMemberRPCMaxBytes)
	if e != nil {
		return json.Marshal(message{JSONRPC: "2.0", ID: json.RawMessage(jsonNull), Error: &Error{Code: codeParseError, Message: "invalid candidate request"}})
	}
	reply := message{JSONRPC: "2.0", ID: msg.ID}
	if msg.JSONRPC != "2.0" || len(msg.ID) > 128 || !candidateApprovalID(msg.ID) {
		reply.ID = json.RawMessage(jsonNull)
		reply.Error = &Error{Code: codeInvalidRequest, Message: "explicit request required"}
		return json.Marshal(reply)
	}
	var out desktop.NextCandidateMemberResult
	switch msg.Method {
	case "NextCandidateMemberBegin":
		v, err := decodeMemberBegin(msg.Params)
		if err != nil {
			reply.Error = &Error{Code: codeInvalidParams, Message: candidateMemberParamsMessage}
			return json.Marshal(reply)
		}
		out, e = w.Begin(ctx, v)
	case "NextCandidateMemberResume":
		params, err := memberArray(msg.Params, 1, 1)
		if err != nil {
			reply.Error = &Error{Code: codeInvalidParams, Message: candidateMemberParamsMessage}
			return json.Marshal(reply)
		}
		pos, err := decodeMemberPosition(params[0])
		if err != nil {
			reply.Error = &Error{Code: codeInvalidParams, Message: candidateMemberParamsMessage}
			return json.Marshal(reply)
		}
		out, e = w.Resume(ctx, pos)
	default:
		reply.Error = &Error{Code: codeMethodNotFound, Message: candidateMethodNotFound}
		return json.Marshal(reply)
	}
	if e != nil {
		reply.Error = applicationError(e)
		return json.Marshal(reply)
	}
	reply.Result, e = json.Marshal(out)
	if e != nil {
		return nil, e
	}
	return json.Marshal(reply)
}

var errMemberParameters = errors.New(candidateMemberParamsMessage)

func memberArray(raw []byte, minimum, maximum int) ([]json.RawMessage, error) {
	var out []json.RawMessage
	if len(raw) == 0 || json.Unmarshal(raw, &out) != nil || out == nil || len(out) < minimum || len(out) > maximum {
		return nil, errMemberParameters
	}
	return out, nil
}
func memberString(raw []byte) (string, error) {
	raw = bytes.TrimSpace(raw)
	var out string
	if len(raw) == 0 || raw[0] != '"' || !memberStringEscapes(raw) || json.Unmarshal(raw, &out) != nil {
		return "", errMemberParameters
	}
	return out, nil
}

// encoding/json v1 silently replaces unpaired escaped UTF-16 surrogates.
// Reject them instead of changing an artifact's metadata; normal pairs
// and literal UTF-8 remain valid. json.Unmarshal checks other syntax.
func memberStringEscapes(raw []byte) bool {
	for i := 1; i < len(raw)-1; i++ {
		if raw[i] != '\\' {
			continue
		}
		i++
		if i >= len(raw)-1 {
			return false
		}
		if raw[i] != 'u' {
			continue
		}
		if i+4 >= len(raw) {
			return false
		}
		v, e := strconv.ParseUint(string(raw[i+1:i+5]), 16, 16)
		if e != nil {
			return false
		}
		i += 4
		if v >= 0xdc00 && v <= 0xdfff {
			return false
		}
		if v >= 0xd800 && v <= 0xdbff {
			if i+6 >= len(raw) || raw[i+1] != '\\' || raw[i+2] != 'u' {
				return false
			}
			lo, e := strconv.ParseUint(string(raw[i+3:i+7]), 16, 16)
			if e != nil || lo < 0xdc00 || lo > 0xdfff {
				return false
			}
			i += 6
		}
	}
	return true
}
func memberUint8(raw []byte) (uint8, error) {
	s := bytes.TrimSpace(raw)
	var v uint8
	if len(s) == 0 || s[0] < '0' || s[0] > '9' || json.Unmarshal(s, &v) != nil {
		return 0, errMemberParameters
	}
	return v, nil
}
func memberBool(raw []byte) (bool, error) {
	switch string(bytes.TrimSpace(raw)) {
	case "true":
		return true, nil
	case "false":
		return false, nil
	default:
		return false, errMemberParameters
	}
}
func memberStrings(raw []byte) ([]string, error) {
	p, e := memberArray(raw, 0, candidateMemberRPCMaxItems)
	if e != nil {
		return nil, e
	}
	out := make([]string, 0, len(p))
	for _, v := range p {
		s, e := memberString(v)
		if e != nil {
			return nil, e
		}
		out = append(out, s)
	}
	return out, nil
}
func decodeMemberPosition(raw []byte) (desktop.NextCandidateMemberPosition, error) {
	var out desktop.NextCandidateMemberPosition
	p, e := memberArray(raw, 3, 3)
	if e != nil {
		return out, e
	}
	fields := []*string{&out.Anchor, &out.Term, &out.Sequence}
	for i, d := range fields {
		*d, e = memberString(p[i])
		if e != nil {
			return out, e
		}
	}
	return out, nil
}
func decodeMemberVersions(raw []byte) ([]desktop.NextCandidateMemberVersion, error) {
	p, e := memberArray(raw, 0, candidateMemberRPCMaxItems)
	if e != nil {
		return nil, e
	}
	out := make([]desktop.NextCandidateMemberVersion, 0, len(p))
	for _, row := range p {
		x, e := memberArray(row, 2, 2)
		if e != nil {
			return nil, e
		}
		commit, e := memberString(x[0])
		if e != nil {
			return nil, e
		}
		artifact, e := memberString(x[1])
		if e != nil {
			return nil, e
		}
		out = append(out, desktop.NextCandidateMemberVersion{Commit: commit, Artifact: artifact})
	}
	return out, nil
}
func decodeMemberAnnotations(raw []byte) ([]desktop.NextCandidateMemberAnnotation, error) {
	p, e := memberArray(raw, 0, candidateMemberRPCMaxItems)
	if e != nil {
		return nil, e
	}
	out := make([]desktop.NextCandidateMemberAnnotation, 0, len(p))
	for _, row := range p {
		x, e := memberArray(row, 2, 2)
		if e != nil {
			return nil, e
		}
		key, e := memberString(x[0])
		if e != nil {
			return nil, e
		}
		value, e := memberString(x[1])
		if e != nil {
			return nil, e
		}
		out = append(out, desktop.NextCandidateMemberAnnotation{Key: key, Value: value})
	}
	return out, nil
}
func decodeMemberValue(raw []byte) (*desktop.NextCandidateMemberValue, error) {
	if bytes.Equal(bytes.TrimSpace(raw), []byte(jsonNull)) {
		return nil, errMemberParameters
	}
	p, e := memberArray(raw, 7, 7)
	if e != nil {
		return nil, e
	}
	out := &desktop.NextCandidateMemberValue{}
	out.Name, e = memberString(p[0])
	if e != nil {
		return nil, e
	}
	out.MediaType, e = memberString(p[1])
	if e != nil {
		return nil, e
	}
	out.Merge, e = memberUint8(p[2])
	if e != nil {
		return nil, e
	}
	out.Tags, e = memberStrings(p[3])
	if e != nil {
		return nil, e
	}
	out.Annotations, e = decodeMemberAnnotations(p[4])
	if e != nil {
		return nil, e
	}
	out.Data, e = memberString(p[5])
	if e != nil {
		return nil, e
	}
	out.Blob, e = memberBool(p[6])
	if e != nil {
		return nil, e
	}
	return out, nil
}
func decodeMemberEdit(raw []byte) (desktop.NextCandidateMemberEdit, error) {
	var out desktop.NextCandidateMemberEdit
	p, e := memberArray(raw, 4, 4)
	if e != nil {
		return out, e
	}
	out.Kind, e = memberUint8(p[0])
	if e != nil {
		return out, e
	}
	out.Artifact, e = memberString(p[1])
	if e != nil {
		return out, e
	}
	out.Observed, e = decodeMemberVersions(p[2])
	if e != nil {
		return out, e
	}
	if bytes.Equal(bytes.TrimSpace(p[3]), []byte(jsonNull)) {
		return out, nil
	}
	out.Value, e = decodeMemberValue(p[3])
	if e != nil {
		return out, e
	}
	return out, nil
}
func decodeMemberBegin(raw []byte) (*desktop.NextCandidateMemberBegin, error) {
	p, e := memberArray(raw, 3, 3)
	if e != nil {
		return nil, e
	}
	out := &desktop.NextCandidateMemberBegin{}
	out.Position, e = decodeMemberPosition(p[0])
	if e != nil {
		return nil, e
	}
	out.Selected, e = memberStrings(p[1])
	if e != nil {
		return nil, e
	}
	rows, e := memberArray(p[2], 1, candidateMemberRPCMaxItems)
	if e != nil {
		return nil, e
	}
	for _, row := range rows {
		edit, e := decodeMemberEdit(row)
		if e != nil {
			return nil, e
		}
		out.Edits = append(out.Edits, edit)
	}
	return out, nil
}
