package web

import (
	"embed"
	"io/fs"
)

//go:embed dist/*
var frontendFS embed.FS

func FrontendFS() fs.FS {
	sub, err := fs.Sub(frontendFS, "dist")
	if err != nil {
		panic(err) //nolint:forbidigo // "dist" is a fixed, valid pattern of the embedded FS.
	}
	return sub
}
