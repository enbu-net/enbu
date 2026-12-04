package app

import (
	"github.com/enbu-net/enbu/pkg/apperr"
	"github.com/enbu-net/enbu/pkg/policy"
	"github.com/enbu-net/enbu/pkg/signing"
	"github.com/enbu-net/enbu/pkg/wsp"
)

// changeTarget is what a member change must be allowed to do. A change about
// a device that is no longer a member returns errAlreadyChanged when it may
// finish a removal that was published but not fully re-encrypted: the policy
// decides only about current devices, so an admin who may approve devices may
// finish it.
func (s *session) changeTarget(finishable, kept bool, r policy.Request) (policy.Request, error) {
	if _, member := s.head.Principal(signing.DeviceID(r.Target.Device)); r.Target.Device == "" || member {
		return r, nil
	}
	if !finishable || !s.wasPrincipal(signing.DeviceID(r.Target.Device)) {
		if kept {
			return r, wsp.ErrNotKept // the join removed the device
		}
		return r, apperr.New(apperr.CodeInvalidArgument, msgNotMember, nil)
	}
	return policy.Request{Action: policy.MemberApprove}, errAlreadyChanged
}
