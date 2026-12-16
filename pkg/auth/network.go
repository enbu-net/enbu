package auth

import (
	"context"
	"errors"
	"net"
	"net/url"
)

// IsNetworkFailure reports a request to GitHub or a storage service that got
// no answer: the host could not be resolved or reached, the connection broke,
// or the request timed out. The person can check the connection and retry.
// A malformed request, a refused redirect or a TLS failure is not one, nor is
// a deadline that expires with no request in flight, and a cancelled
// operation never is.
func IsNetworkFailure(err error) bool {
	if errors.Is(err, context.Canceled) {
		return false
	}
	if _, ok := errors.AsType[*net.OpError](err); ok {
		return true
	}
	if _, ok := errors.AsType[*net.DNSError](err); ok {
		return true
	}
	if request, ok := errors.AsType[*url.Error](err); ok {
		return request.Timeout()
	}
	return false
}
