package repository

import "github.com/enbu-net/enbu/pkg/artifact"

func edit(id byte, value *artifact.Artifact) artifact.Change {
	return artifact.Change{Artifact: artifact.ID{id}, Observed: []artifact.Version{}, Value: value}
}

func inline(b []byte) *artifact.Artifact {
	return &artifact.Artifact{Metadata: artifact.Metadata{Name: "sample", Mode: artifact.Dotenv, Tags: []string{}, Annotations: map[string]string{}}, Material: artifact.Material{Inline: &b}}
}
