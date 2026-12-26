package nexttrust_test

import (
	"testing"

	"github.com/enbu-net/enbu/pkg/artifact/nextfixtureoci"
	"github.com/enbu-net/enbu/pkg/artifact/nexttrust"
)

// Reuse only this loopback fixture's HTTP connection pool. Each reader
// and operation retains fresh trust/descriptor/object state.
func newRouteComparisonReadTransport(t *testing.T, host string) nexttrust.CandidateOCITransport {
	t.Helper()
	transport, err := nextfixtureoci.NewLocalReadTransport(host, testControlRepo, testDataRepo)
	if err != nil {
		t.Fatal(err)
	}
	closer, ok := transport.(interface{ CloseIdleConnections() })
	if !ok {
		t.Fatal("local transport cannot release idle fixture connections")
	}
	t.Cleanup(closer.CloseIdleConnections)
	return transport
}
