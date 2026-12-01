package rpc

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strconv"
)

func (s *Server) reply(id json.RawMessage, result any, rpcErr *Error) {
	if id == nil && rpcErr == nil {
		return // a notification gets no response
	}
	msg := message{JSONRPC: "2.0", ID: id, Error: rpcErr}
	if id == nil {
		msg.ID = json.RawMessage("null")
	}
	if rpcErr == nil {
		data, err := json.Marshal(result)
		if err != nil {
			slog.Error("rpc result not encodable", "err", err)
			msg.Error = applicationError(err)
		} else {
			msg.Result = data
		}
	}
	s.write(msg)
}

func (s *Server) notify(method string, params any) {
	data, err := json.Marshal(params)
	if err != nil {
		slog.Error("rpc notification not encodable", "method", method, "err", err)
		return
	}
	s.write(message{JSONRPC: "2.0", Method: method, Params: data})
}

func (s *Server) write(msg message) {
	s.writeMu.Lock()
	defer s.writeMu.Unlock()
	if err := s.enc.Encode(msg); err != nil {
		slog.Error("rpc write failed", "err", err)
	}
}

// call sends a request to the client and waits for its response.
func (s *Server) call(ctx context.Context, method string, params any, result any) error {
	data, err := json.Marshal(params)
	if err != nil {
		return err
	}
	s.callMu.Lock()
	s.nextID++
	id := "s" + strconv.Itoa(s.nextID)
	ch := make(chan message, 1)
	s.pending[id] = ch
	s.callMu.Unlock()
	defer func() {
		s.callMu.Lock()
		delete(s.pending, id)
		s.callMu.Unlock()
	}()

	rawID, err := json.Marshal(id)
	if err != nil {
		return err
	}
	s.write(message{JSONRPC: "2.0", ID: rawID, Method: method, Params: data})
	select {
	case <-ctx.Done():
		return ctx.Err()
	case resp, ok := <-ch:
		if !ok {
			return errors.New("rpc client disconnected")
		}
		if resp.Error != nil {
			return resp.Error
		}
		if result != nil && len(resp.Result) > 0 {
			return json.Unmarshal(resp.Result, result)
		}
		return nil
	}
}

// resolve hands a client's response to the call waiting for it.
func (s *Server) resolve(msg message) {
	var id string
	if err := json.Unmarshal(msg.ID, &id); err != nil {
		return
	}
	s.callMu.Lock()
	ch := s.pending[id]
	delete(s.pending, id)
	s.callMu.Unlock()
	if ch != nil {
		ch <- msg
	}
}

func (s *Server) failPending() {
	s.callMu.Lock()
	defer s.callMu.Unlock()
	for id, ch := range s.pending {
		close(ch)
		delete(s.pending, id)
	}
}
