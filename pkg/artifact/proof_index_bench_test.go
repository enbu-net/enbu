package artifact

import (
	"fmt"
	"testing"
)

func BenchmarkRegisterProofList(b *testing.B) {
	for _, tc := range []struct{ artifacts, revisions int }{{1, 1000}, {1000, 1}, {100, 100}, {1000, 10}} {
		b.Run(fmt.Sprintf("%dx%d", tc.artifacts, tc.revisions), func(b *testing.B) {
			commits, log := receiptIndexBenchInput(tc.artifacts, tc.revisions)
			var r Register
			for i, c := range log {
				if err := r.ApplyVerified(commits[i], c); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportAllocs()
			for b.Loop() {
				if got := r.Proofs(); len(got) != len(commits) {
					b.Fatal(len(got))
				}
			}
		})
	}
}

func BenchmarkRegisterApplyAndProof(b *testing.B) {
	for _, tc := range []struct{ artifacts, revisions int }{{1, 1000}, {1000, 1}, {100, 100}, {1000, 10}} {
		b.Run(fmt.Sprintf("%dx%d", tc.artifacts, tc.revisions), func(b *testing.B) {
			commits, log := receiptIndexBenchInput(tc.artifacts, tc.revisions)
			b.ReportAllocs()
			for b.Loop() {
				var r Register
				for i, c := range log {
					if err := r.ApplyVerified(commits[i], c); err != nil {
						b.Fatal(err)
					}
				}
				if got := r.Proofs(); len(got) != len(commits) {
					b.Fatal(len(got))
				}
			}
		})
	}
}
