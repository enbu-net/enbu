//go:build enbu_next_candidate

package app

import "github.com/enbu-net/enbu/pkg/artifact/nextwire"

// Public candidate application identities; not physical object locators.
// Keep desktop adapter on app boundary, not a new dependency on nextwire.
type NextCandidateMemberArtifactID = nextwire.ArtifactID
type NextCandidateMemberStatementID = nextwire.StatementID
type NextCandidateMemberVersionID = nextwire.VersionID
type NextCandidateMemberMetadata = nextwire.Metadata
type NextCandidateMemberMergeKind = nextwire.MergeKind

const (
	NextCandidateMemberMergeOpaque = nextwire.MergeOpaque
	NextCandidateMemberMergeText   = nextwire.MergeText
	NextCandidateMemberMergeDotenv = nextwire.MergeDotenv
)
