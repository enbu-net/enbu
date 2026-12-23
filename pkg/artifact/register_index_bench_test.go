package artifact

import (
	"encoding/binary"
	"fmt"
	"slices"
	"testing"
)

func BenchmarkRegisterAcceptedReceiptIndex(b *testing.B) {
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
				if got := r.ReceiptCount(); got != tc.artifacts*tc.revisions {
					b.Fatal(got)
				}
			}
		})
	}
}

func receiptIndexBenchInput(artifacts, revisions int) ([]Digest, []*Changes) {
	commits := make([]Digest, revisions)
	log := make([]*Changes, revisions)
	for revision := range commits {
		binary.BigEndian.PutUint32(commits[revision][:], uint32(revision+1))
		edits := make([]Change, artifacts)
		for a := range edits {
			var id ID
			binary.BigEndian.PutUint32(id[:], uint32(a+1))
			parents := []Version{}
			if revision > 0 {
				parents = append(parents, Version{Commit: commits[revision-1], Artifact: id})
			}
			edits[a] = Change{Artifact: id, Observed: parents}
		}
		log[revision] = changes(edits...)
	}
	return commits, log
}

func BenchmarkRegisterRestoreReceiptIndex(b *testing.B) {
	for _, tc := range []struct{ artifacts, revisions int }{{1, 1000}, {1000, 1}, {100, 100}, {1000, 10}} {
		b.Run(fmt.Sprintf("%dx%d", tc.artifacts, tc.revisions), func(b *testing.B) {
			commits, log := receiptIndexBenchInput(tc.artifacts, tc.revisions)
			var base Register
			for i, c := range log {
				if err := base.ApplyVerified(commits[i], c); err != nil {
					b.Fatal(err)
				}
			}
			receipts, proofs := base.Receipts(), base.Proofs()
			b.ReportAllocs()
			for b.Loop() {
				r, err := ReplayReceipts(receipts)
				if err != nil || r.ReceiptCount() != len(receipts) || !slices.Equal(r.Proofs(), proofs) {
					b.Fatal("restored receipts or proofs differ", err)
				}
			}
		})
	}
}
