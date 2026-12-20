//go:build !production

package main

// productionBuild is false outside the release build; see build_production.go.
const productionBuild = false
