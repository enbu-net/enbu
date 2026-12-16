package app

import (
	"context"
	"errors"
	"net"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/storage"
)

// normalizeError maps domain failures once at the application boundary.
// Preserve typed errors and the underlying cause through nested operations.
func normalizeError(err *error) {
	if *err == nil {
		return
	}
	if _, ok := errors.AsType[*apperr.Error](*err); ok {
		apperr.NormalizeInto(err)
		return
	}
	var code apperr.Code
	switch {
	case errors.Is(*err, artifact.ErrControlFork):
		code = apperr.CodeControlForked
	case errors.Is(*err, artifact.ErrConflict):
		code = apperr.CodeConflict
	case errors.Is(*err, artifact.ErrAuthority):
		code = apperr.CodeAccessDenied
	case errors.Is(*err, artifact.ErrIncompleteCut), errors.Is(*err, storage.ErrCorrupt):
		code = apperr.CodeUntrusted
	case errors.Is(*err, artifact.ErrDependency), errors.Is(*err, storage.ErrNotFound):
		code = apperr.CodeUnavailable
	case isNetworkFailure(*err):
		code = apperr.CodeNetworkUnreachable
	default:
		apperr.NormalizeInto(err)
		return
	}
	*err = apperr.Wrap(code, "", *err, nil)
}

// isNetworkFailure reports a storage or GitHub request that never got an
// answer: the host could not be resolved or reached, the connection broke or
// timed out. A cancelled operation is not one.
func isNetworkFailure(err error) bool {
	if errors.Is(err, context.Canceled) {
		return false
	}
	_, ok := errors.AsType[net.Error](err)
	return ok
}
