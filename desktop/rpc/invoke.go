package rpc

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"

	"github.com/enbu-net/enbu/desktop"
)

// decodeParams turns positional params into the method's arguments. Missing
// trailing params are zero values, as an omitted argument is in the bindings.
func decodeParams(t reflect.Type, raw json.RawMessage) ([]reflect.Value, error) {
	var params []json.RawMessage
	if len(raw) > 0 && string(raw) != jsonNull {
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, errors.New("params must be an array")
		}
	}
	if len(params) > t.NumIn() {
		return nil, fmt.Errorf("expected at most %d params, got %d", t.NumIn(), len(params))
	}
	args := make([]reflect.Value, t.NumIn())
	for i := range args {
		arg := reflect.New(t.In(i))
		if i < len(params) {
			if err := json.Unmarshal(params[i], arg.Interface()); err != nil {
				return nil, fmt.Errorf("param %d: invalid %s", i, t.In(i))
			}
		}
		args[i] = arg.Elem()
	}
	return args, nil
}

var errorType = reflect.TypeFor[error]()

// invoke calls a method returning (T, error), error, or T.
func invoke(method reflect.Value, args []reflect.Value) (any, error) {
	out := method.Call(args)
	var result any
	var err error
	for _, v := range out {
		if v.Type() == errorType {
			if !v.IsNil() {
				err, _ = reflect.TypeAssert[error](v)
			}
			continue
		}
		result = v.Interface()
	}
	return result, err
}

func applicationError(err error) *Error {
	payload := desktop.ErrorPayload(err)
	return &Error{Code: codeApplication, Message: payload.Message, Data: &payload}
}
