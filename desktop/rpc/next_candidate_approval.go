//go:build enbu_next_candidate

package rpc

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"unicode/utf8"

	"github.com/enbu-net/enbu/desktop"
)

// The approval handler is never registered in Server or Methods. Exact
// positional parameters are required (including explicit pending bool
// and generation), unlike the optional defaults of ordinary bindings.
// Notifications cannot issue approval, as there would be no verified reply.
func HandleNextCandidateApproval(ctx context.Context, w *desktop.NextCandidateApprovalWorkspace, raw []byte) ([]byte, error) {
	msg, decodeErr := decodeCandidateApprovalMessage(raw)
	if decodeErr != nil {
		return json.Marshal(message{JSONRPC: "2.0", ID: json.RawMessage(jsonNull), Error: &Error{Code: codeParseError, Message: "invalid candidate request"}})
	}
	reply := message{JSONRPC: "2.0", ID: msg.ID}
	if msg.JSONRPC != "2.0" || !candidateApprovalID(msg.ID) {
		reply.ID = json.RawMessage(jsonNull)
		reply.Error = &Error{Code: codeInvalidRequest, Message: "explicit request required"}
		return json.Marshal(reply)
	}
	method := candidateApprovalMethod(ctx, w, msg.Method)
	if !method.IsValid() {
		reply.Error = &Error{Code: codeMethodNotFound, Message: candidateMethodNotFound}
		return json.Marshal(reply)
	}
	args, err := decodeCandidateApprovalParams(method.Type(), msg.Params)
	if err != nil {
		reply.Error = &Error{Code: codeInvalidParams, Message: "invalid approval parameters"}
		return json.Marshal(reply)
	}
	value, err := invoke(method, args)
	if err != nil {
		reply.Error = applicationError(err)
		return json.Marshal(reply)
	}
	reply.Result, err = json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return json.Marshal(reply)
}

func candidateApprovalMethod(ctx context.Context, w *desktop.NextCandidateApprovalWorkspace, name string) reflect.Value {
	switch name {
	case "NextCandidateApprovalRecovery":
		return reflect.ValueOf(func() (any, error) { return w.RecoveryStatus(ctx) })
	case "NextCandidateApprovalStatus":
		return reflect.ValueOf(func() (any, error) { return w.Status(ctx) })
	case "NextCandidateRosterPage":
		return reflect.ValueOf(func(page int, pending bool) (any, error) { return w.RosterPage(ctx, page, pending) })
	case "NextCandidateReview":
		return reflect.ValueOf(func(id string, pending bool) (any, error) { return w.Review(ctx, id, pending) })
	case "NextCandidateSelect":
		return reflect.ValueOf(func(id string, pending bool) (any, error) { return w.Select(ctx, id, pending) })
	case "NextCandidateApprove":
		return reflect.ValueOf(func(review, selection, comparison, label string, generation uint64) (any, error) {
			return w.Approve(ctx, review, selection, comparison, label, generation)
		})
	case "NextCandidateRetry":
		return reflect.ValueOf(func(review, selection, comparison, label string, generation uint64) (any, error) {
			return w.Retry(ctx, review, selection, comparison, label, generation)
		})
	default:
		return reflect.Value{}
	}
}
func decodeCandidateApprovalParams(t reflect.Type, raw json.RawMessage) ([]reflect.Value, error) {
	var p []json.RawMessage
	if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte(jsonNull)) || json.Unmarshal(raw, &p) != nil || len(p) != t.NumIn() {
		return nil, errors.New("exact parameter array required")
	}
	for _, v := range p {
		if bytes.Equal(bytes.TrimSpace(v), []byte(jsonNull)) {
			return nil, errors.New("explicit non-null parameter required")
		}
	}
	return decodeParams(t, raw)
}

// Only a bounded request object with unique, exact field names is accepted.
// encoding/json v1 otherwise silently resolves duplicate keys and matches
// field names case-insensitively. Inputs here are primitive positional args.
func decodeCandidateApprovalMessage(raw []byte) (message, error) {
	return decodeCandidateMessageBounded(raw, 16<<10)
}
func decodeCandidateMessageBounded(raw []byte, limit int) (message, error) {
	var out message
	invalid := errors.New("invalid approval request")
	if len(raw) > limit || !utf8.Valid(raw) {
		return out, invalid
	}
	d := json.NewDecoder(bytes.NewReader(raw))
	first, err := d.Token()
	if err != nil || first != json.Delim('{') {
		return out, invalid
	}
	seen := make(map[string]bool, 4)
	for d.More() {
		key, e := d.Token()
		if e != nil {
			return out, invalid
		}
		name, ok := key.(string)
		if !ok || seen[name] {
			return out, invalid
		}
		seen[name] = true
		switch name {
		case "jsonrpc":
			e = d.Decode(&out.JSONRPC)
		case "id":
			e = d.Decode(&out.ID)
		case "method":
			e = d.Decode(&out.Method)
		case "params":
			e = d.Decode(&out.Params)
		default:
			return out, invalid
		}
		if e != nil {
			return out, invalid
		}
	}
	last, err := d.Token()
	if err != nil || last != json.Delim('}') {
		return out, invalid
	}
	if _, err = d.Token(); !errors.Is(err, io.EOF) {
		return out, invalid
	}
	return out, nil
}
func candidateApprovalID(raw []byte) bool {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	var id any
	if d.Decode(&id) != nil {
		return false
	}
	switch id.(type) {
	case string, json.Number:
		return true
	default:
		return false
	}
}
