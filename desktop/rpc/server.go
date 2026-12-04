// Package rpc serves desktop.Service over JSON-RPC 2.0 on a byte stream, one
// JSON message per line. Editor extensions run `enbu rpc --stdio` as a child
// process and show the same frontend as the desktop app against it.
//
// Requests call the methods in Methods with positional params. The server sends
// backend events as "event" notifications and asks the client for what needs
// the editor: "pickDirectory" (a native folder dialog) and "openExternal" (the
// OS browser).
//
// Requests are handled concurrently, as the desktop app's binding calls are:
// a folder dialog or a GitHub sign-in waits on the client while other calls go
// on. A client that needs one call to finish before the next, such as a write
// before a sync, waits for its response first, as the UI does.
//
// Params and results carry secret values. Nothing here logs them.
package rpc

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"reflect"
	"sync"

	"github.com/enbu-net/enbu/desktop"
	"github.com/enbu-net/enbu/pkg/apperr"
)

// ProtocolVersion changes when a client built for an older server can no
// longer talk to this one.
const ProtocolVersion = 4

// Methods are the methods a client may call: every exported method of
// desktop.Service, by its Go name, as the desktop app binds them.
var Methods = serviceMethods()

func serviceMethods() []string {
	t := reflect.TypeFor[*desktop.Service]()
	names := make([]string, t.NumMethod())
	for i := range names {
		names[i] = t.Method(i).Name
	}
	return names
}

// Methods handled by the server itself rather than desktop.Service.
const (
	methodInitialize = "initialize"
	methodEvent      = "event"
	methodPickDir    = "pickDirectory"
	methodOpenURL    = "openExternal"
)

// JSON-RPC error codes. An application error carries its AppError payload as
// the error's data, so the client shows it the way the desktop app does.
const (
	codeParseError     = -32700
	codeInvalidRequest = -32600
	codeMethodNotFound = -32601
	codeInvalidParams  = -32602
	codeApplication    = -32000
)

// defaultMaxMessageSize bounds one message unless Server.MaxMessageSize says
// otherwise.
const defaultMaxMessageSize = 16 << 20

type message struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method,omitempty"`
	Params  json.RawMessage `json:"params,omitempty"`
	Result  json.RawMessage `json:"result,omitempty"`
	Error   *Error          `json:"error,omitempty"`
}

// Error is a JSON-RPC error object.
type Error struct {
	Code    int             `json:"code"`
	Message string          `json:"message"`
	Data    *apperr.Payload `json:"data,omitempty"`
}

func (e *Error) Error() string { return e.Message }

// UnmarshalJSON accepts any data a client puts in an error, as JSON-RPC allows;
// only an AppError payload is kept. A response that failed to decode would
// leave the call waiting for it.
func (e *Error) UnmarshalJSON(data []byte) error {
	var wire struct {
		Code    int             `json:"code"`
		Message string          `json:"message"`
		Data    json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(data, &wire); err != nil {
		return err
	}
	e.Code, e.Message, e.Data = wire.Code, wire.Message, nil
	var payload apperr.Payload
	if len(wire.Data) > 0 && json.Unmarshal(wire.Data, &payload) == nil && payload.Code != "" {
		e.Data = &payload
	}
	return nil
}

// InitializeResult answers the "initialize" request a client sends first.
type InitializeResult struct {
	ProtocolVersion int      `json:"protocol_version"`
	AppVersion      string   `json:"app_version"`
	Methods         []string `json:"methods"`
	Events          []string `json:"events"`
}

type eventParams struct {
	Name string `json:"name"`
	Data any    `json:"data"`
}

// Server is one connection to one client.
type Server struct {
	// MaxMessageSize bounds one message (16 MiB when zero).
	MaxMessageSize int

	core    *desktop.Service
	methods map[string]reflect.Value

	writeMu sync.Mutex
	enc     *json.Encoder

	callMu  sync.Mutex
	nextID  int
	pending map[string]chan message

	wg sync.WaitGroup
}

// NewServer serves core and routes its dialogs, browser and events to the
// client.
func NewServer(core *desktop.Service) *Server {
	s := &Server{
		core:    core,
		methods: make(map[string]reflect.Value, len(Methods)),
		pending: make(map[string]chan message),
	}
	value := reflect.ValueOf(core)
	for _, name := range Methods {
		s.methods[name] = value.MethodByName(name)
	}
	return s
}

// Serve reads requests from r and writes responses to w until r ends, then
// waits for the calls in flight. Cancelling ctx cancels those calls and closes
// r when it implements io.Closer, interrupting a blocked transport read.
func (s *Server) Serve(ctx context.Context, r io.Reader, w io.Writer) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	if closer, ok := r.(io.Closer); ok {
		stop := context.AfterFunc(ctx, func() { _ = closer.Close() })
		defer stop()
	}

	s.enc = json.NewEncoder(w)
	desktop.Attach(ctx, s.core, desktop.Host{
		PickDirectory: func(ctx context.Context) (string, error) {
			var path string
			err := s.call(ctx, methodPickDir, nil, &path)
			return path, err
		},
		OpenURL: func(url string) error {
			return s.call(ctx, methodOpenURL, []string{url}, nil)
		},
		Emit: func(name string, data any) {
			s.notify(methodEvent, eventParams{Name: name, Data: data})
		},
	})

	reader := bufio.NewReaderSize(r, 64<<10)
	var readErr error
	for {
		line, err := readLine(reader, s.maxMessageSize())
		if errors.Is(err, errTooLong) {
			s.reply(nil, nil, &Error{Code: codeInvalidRequest, Message: "message too large"})
			continue
		}
		if err != nil {
			if ctx.Err() != nil {
				readErr = ctx.Err()
			} else if !errors.Is(err, io.EOF) {
				readErr = err
			}
			break
		}
		if len(line) == 0 {
			continue
		}
		var msg message
		if err := json.Unmarshal(line, &msg); err != nil {
			s.reply(nil, nil, &Error{Code: codeParseError, Message: "invalid JSON"})
			continue
		}
		if msg.Method == "" {
			s.resolve(msg)
			continue
		}
		s.wg.Go(func() {
			s.handle(msg)
		})
	}
	cancel()
	s.failPending()
	s.wg.Wait()
	// Nothing is left to answer; the service must not write to a closed stream.
	desktop.Attach(ctx, s.core, desktop.Host{})
	return readErr
}

var errTooLong = errors.New("rpc message too large")

func (s *Server) maxMessageSize() int {
	if s.MaxMessageSize > 0 {
		return s.MaxMessageSize
	}
	return defaultMaxMessageSize
}

// readLine reads one message. A line over maxMessageSize is skipped to its end
// and reported as errTooLong, so the next message is read as usual.
func readLine(r *bufio.Reader, maxMessageSize int) ([]byte, error) {
	var line []byte
	tooLong := false
	for {
		chunk, err := r.ReadSlice('\n')
		if !tooLong {
			if len(line)+len(chunk) > maxMessageSize {
				tooLong, line = true, nil
			} else {
				line = append(line, chunk...)
			}
		}
		switch {
		case errors.Is(err, bufio.ErrBufferFull):
			continue
		case err != nil && (len(line) == 0 || !errors.Is(err, io.EOF)):
			return nil, err
		case tooLong:
			return nil, errTooLong
		default:
			return bytes.TrimSpace(line), nil
		}
	}
}

func (s *Server) handle(msg message) {
	// A panic in one method must not end the process and every other call with
	// it. Its value and stack can hold arguments, which can be secret values,
	// so only the method's name is logged.
	defer func() {
		if recover() != nil {
			slog.Error("rpc method panicked", "method", msg.Method)
			s.reply(msg.ID, nil, applicationError(errors.New("method panicked")))
		}
	}()
	if msg.JSONRPC != "2.0" {
		s.reply(msg.ID, nil, &Error{Code: codeInvalidRequest, Message: "jsonrpc must be 2.0"})
		return
	}
	if msg.Method == methodInitialize {
		s.reply(msg.ID, InitializeResult{
			ProtocolVersion: ProtocolVersion,
			AppVersion:      s.core.GetAppVersion(),
			Methods:         Methods,
			Events:          []string{desktop.EventProgress},
		}, nil)
		return
	}
	method, ok := s.methods[msg.Method]
	if !ok {
		s.reply(msg.ID, nil, &Error{Code: codeMethodNotFound, Message: "method not found: " + msg.Method})
		return
	}
	args, err := decodeParams(method.Type(), msg.Params)
	if err != nil {
		s.reply(msg.ID, nil, &Error{Code: codeInvalidParams, Message: err.Error()})
		return
	}
	result, err := invoke(method, args)
	if err != nil {
		s.reply(msg.ID, nil, applicationError(err))
		return
	}
	s.reply(msg.ID, result, nil)
}
