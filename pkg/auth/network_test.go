package auth

import (
	"context"
	"crypto/x509"
	"errors"
	"fmt"
	"net"
	"net/url"
	"syscall"
	"testing"
)

func TestIsNetworkFailure(t *testing.T) {
	t.Parallel()
	request := func(err error) error {
		return fmt.Errorf("listing roots: %w", &url.Error{Op: "Get", URL: "https://registry.example/v2/", Err: err})
	}
	for name, tt := range map[string]struct {
		err  error
		want bool
	}{
		"connection refused":    {request(&net.OpError{Op: "dial", Net: "tcp", Err: syscall.ECONNREFUSED}), true},
		"host not found":        {request(&net.DNSError{Err: "no such host", Name: "registry.example", IsNotFound: true}), true},
		"request timed out":     {request(context.DeadlineExceeded), true},
		"cancelled request":     {request(context.Canceled), false},
		"malformed request":     {request(errors.New("unsupported protocol scheme")), false},
		"untrusted TLS":         {request(x509.UnknownAuthorityError{}), false},
		"TLS alert from server": {request(&net.OpError{Op: "remote error", Err: errors.New("tls: handshake failure")}), false},
		"TLS alert sent":        {request(&net.OpError{Op: "local error", Err: errors.New("tls: bad certificate")}), false},
		"connection reset":      {request(&net.OpError{Op: "read", Net: "tcp", Err: syscall.ECONNRESET}), true},
		"deadline, no request":  {fmt.Errorf("waiting for the lock: %w", context.DeadlineExceeded), false},
		"other failure":         {errors.New("disk full"), false},
	} {
		if got := IsNetworkFailure(tt.err); got != tt.want {
			t.Errorf("%s: IsNetworkFailure = %v, want %v", name, got, tt.want)
		}
	}
}
