//go:build production

package main

// productionBuild marks the release build (task gui/build and the release
// assets pass -tags production); `task gui/run` and go run do not, so a
// development run never becomes the setup program.
const productionBuild = true
