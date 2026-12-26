//go:build enbu_next_candidate

package rpc

import (
	"context"
	"encoding/json"
	"reflect"

	"github.com/enbu-net/enbu/desktop"
)

const candidateMethodNotFound = "method not found"

// HandleNextCandidateStatus is an explicit experimental JSON-RPC
// handler, not registered in Server or the default Methods list.
// Same decoder, application error and reply shape as regular RPC.
func HandleNextCandidateStatus(ctx context.Context, w *desktop.NextCandidateWorkspace, raw []byte) ([]byte, error) {
	var msg message
	if len(raw) > defaultMaxMessageSize || json.Unmarshal(raw, &msg) != nil {
		return json.Marshal(message{JSONRPC: "2.0", ID: json.RawMessage(jsonNull), Error: &Error{Code: codeParseError, Message: "invalid JSON"}})
	}
	reply := message{JSONRPC: "2.0", ID: msg.ID}
	switch {
	case msg.JSONRPC != "2.0":
		reply.Error = &Error{Code: codeInvalidRequest, Message: "jsonrpc must be 2.0"}
	case msg.Method != "NextCandidateStatus":
		reply.Error = &Error{Code: codeMethodNotFound, Message: candidateMethodNotFound}
	default:
		method := reflect.ValueOf(func() (any, error) { return w.Status(ctx) })
		args, err := decodeParams(method.Type(), msg.Params)
		if err != nil {
			reply.Error = &Error{Code: codeInvalidParams, Message: err.Error()}
			break
		}
		value, err := invoke(method, args)
		if err != nil {
			reply.Error = applicationError(err)
			break
		}
		reply.Result, err = json.Marshal(value)
		if err != nil {
			return nil, err
		}
	}
	return json.Marshal(reply)
}
