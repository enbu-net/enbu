//go:build !windows

package main

import "github.com/enbu-net/enbu/desktop"

// newInstaller: only the Windows app installs itself.
func newInstaller(string, func()) desktop.AppInstaller { return nil }

func runsAsSetup(string) bool { return false }

func refreshInstallation(string) {}

func uninstallRequested([]string) bool { return false }

func uninstall() int { return 0 }

func replaceRequested([]string) bool { return false }

func makeWay(func()) {}
