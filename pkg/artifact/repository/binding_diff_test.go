package repository

import (
	"cmp"
	"encoding/binary"
	"math/rand/v2"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact"
	"github.com/enbu-net/enbu/pkg/policy"
)

func compareBindingReference(a, b Binding) int {
	if order := artifact.CompareDigest(a.Device, b.Device); order != 0 {
		return order
	}
	if order := strings.Compare(a.Role, b.Role); order != 0 {
		return order
	}
	return strings.Compare(bindingScope(a), bindingScope(b))
}

func appendBindingChangesReference(out []policy.Request, to, from []Binding, action policy.Action) []policy.Request {
	for _, binding := range to {
		if _, ok := slices.BinarySearchFunc(from, binding, compareBindingReference); !ok {
			out = append(out, policy.Request{Action: action, Target: policy.Target{Role: binding.Role, Env: bindingScope(binding)}})
		}
	}
	return out
}

func TestBindingDiffMatchesCanonicalOrder(t *testing.T) {
	t.Parallel()
	random := rand.New(rand.NewPCG(17, 31))
	for range 1000 {
		var to, from []Binding
		for range 128 {
			var device artifact.Digest
			binary.BigEndian.PutUint32(device[:4], random.Uint32N(8))
			var scope *artifact.ID
			if random.Uint32N(4) != 0 {
				scope = new(artifact.ID)
				// Mix shared scopes with arbitrary bytes, including high
				// hex digits and the nil-versus-all-zero boundary.
				if random.Uint32N(4) == 0 {
					binary.BigEndian.PutUint32(scope[:4], random.Uint32())
				} else {
					binary.BigEndian.PutUint32(scope[:4], random.Uint32N(8))
				}
			}
			binding := Binding{Device: device, Scope: scope, Role: []string{"admin", "reader", "writer"}[random.Uint32N(3)]}
			which := random.Uint32N(3)
			if which != 1 {
				to = append(to, binding)
			}
			if which != 0 {
				from = append(from, binding)
			}
		}
		slices.SortFunc(to, compareBindingReference)
		slices.SortFunc(from, compareBindingReference)
		for _, a := range to {
			for _, b := range from {
				if cmp.Compare(compareBinding(a, b), 0) != cmp.Compare(compareBindingReference(a, b), 0) {
					t.Fatalf("comparison mismatch: %v %v", a, b)
				}
			}
		}
		for _, action := range []policy.Action{policy.RoleAssign, policy.RoleUnassign} {
			want := appendBindingChangesReference(nil, to, from, action)
			got := appendBindingChanges(nil, to, from, action)
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("binding diff mismatch: %v != %v", got, want)
			}
		}
	}
}

func BenchmarkBindingDiff(b *testing.B) {
	to := make([]Binding, 4096)
	for i := range to {
		var device artifact.Digest
		binary.BigEndian.PutUint32(device[:4], uint32(i/4))
		scope := new(artifact.ID)
		binary.BigEndian.PutUint32(scope[:4], uint32(i%4))
		to[i] = Binding{Device: device, Role: "reader", Scope: scope}
	}
	from := slices.Clone(to)
	from = append(from[:len(from)/2], from[len(from)/2+1:]...)
	b.ReportAllocs()
	for b.Loop() {
		if got := appendBindingChanges(nil, to, from, policy.RoleAssign); len(got) != 1 {
			b.Fatal(len(got))
		}
	}
}
