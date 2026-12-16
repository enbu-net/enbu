package app

import (
	"context"
	"errors"
	"net"
	"net/url"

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
// the request timed out. Only an error from a request counts, so a deadline
// that expires without one (a lock wait) is not reported as the network, and
// a cancelled operation never is.
func isNetworkFailure(err error) bool {
	if errors.Is(err, context.Canceled) {
		return false
	}
	if _, ok := errors.AsType[*url.Error](err); ok {
		return true
	}
	if _, ok := errors.AsType[*net.OpError](err); ok {
		return true
	}
	_, ok := errors.AsType[*net.DNSError](err)
	return ok
}
