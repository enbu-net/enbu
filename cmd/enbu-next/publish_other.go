//go:build !linux && !darwin && !windows

package main

import "os"

func publishFile(root *os.Root, from, to string) error { return root.Link(from, to) }
