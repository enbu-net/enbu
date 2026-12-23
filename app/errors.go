package app

import (
	"errors"

	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/artifact/repository"
	"github.com/enbu-net/enbu/pkg/auth"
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
	case errors.Is(*err, repository.ErrEnrollmentExpired):
		code = apperr.CodeEnrollmentExpired
	case errors.Is(*err, repository.ErrEnrollmentNotYetValid):
		code = apperr.CodeEnrollmentNotYetValid
	case errors.Is(*err, repository.ErrHistoryFull):
		code = apperr.CodeHistoryFull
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
	case auth.IsNetworkFailure(*err):
		code = apperr.CodeNetworkUnreachable
	default:
		apperr.NormalizeInto(err)
		return
	}
	*err = apperr.Wrap(code, "", *err, nil)
}
