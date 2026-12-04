package wsp

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/enbu-net/enbu/pkg/policy"
)

// Running out of time says nothing about a Control, so it must not read as
// invalid: a slow device would drop a Control a fast one accepts.
func TestPolicyErrorKeepsTimeoutsApartFromVerdicts(t *testing.T) {
	t.Parallel()
	for _, cause := range []error{context.DeadlineExceeded, context.Canceled, fmt.Errorf("evaluate policy: %w", context.DeadlineExceeded)} {
		err := policyError("control policy", cause)
		if errors.Is(err, ErrInvalid) || !timedOut(err) || !errors.Is(err, cause) {
			t.Errorf("policyError(%v) = %v, want a timeout that is not invalid", cause, err)
		}
	}
	for _, cause := range []error{policy.ErrInvalidDecision, policy.ErrInvalidPolicy, errors.New("rego: conflicting rules")} {
		err := policyError("control policy", cause)
		if !errors.Is(err, ErrInvalid) || !errors.Is(err, cause) || timedOut(err) {
			t.Errorf("policyError(%v) = %v, want invalid keeping its cause", cause, err)
		}
	}
}
