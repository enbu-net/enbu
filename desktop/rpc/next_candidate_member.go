//go:build enbu_next_candidate

package rpc

import (
	"context"
	"encoding/json"

	"github.com/enbu-net/enbu/desktop"
)

// Explicit local candidate handler only. It is never in default Server,
// method dispatch or generated desktop bindings. A small JSON transport
// budget is independent of the actual protocol's material/file limits.
const candidateMemberRPCMaxBytes = desktop.NextCandidateMemberJSONMaxBytes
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
		v, err := desktop.DecodeNextCandidateMemberBegin(msg.Params)
		if err != nil {
			reply.Error = &Error{Code: codeInvalidParams, Message: candidateMemberParamsMessage}
			return json.Marshal(reply)
		}
		out, e = w.Begin(ctx, v)
	case "NextCandidateMemberResume":
		pos, err := desktop.DecodeNextCandidateMemberResume(msg.Params)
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
