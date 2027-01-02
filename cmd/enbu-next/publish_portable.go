//go:build !windows && !linux

package main

import (
	"io"
	"os"
)

func publishVerified(root *os.Root, to string, write func(io.Writer) error) error {
	return publishNamed(root, to, write)
}
