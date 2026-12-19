package app

import (
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/repository"
)

func TestHistoryUsageWarnsFromThreshold(t *testing.T) {
	t.Parallel()
	threshold := (repository.MaxReceipts*repository.ReceiptWarning + 99) / 100
	for updates, want := range map[int]bool{0: false, threshold - 1: false, threshold: true, repository.MaxReceipts: true} {
		got := historyUsage(updates)
		if got.Warning != want || got.Updates != updates || got.Limit != repository.MaxReceipts {
			t.Fatalf("historyUsage(%d) = %+v, want warning %v", updates, got, want)
		}
	}
}
