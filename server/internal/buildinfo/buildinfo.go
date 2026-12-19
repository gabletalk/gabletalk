// Package buildinfo exposes version information injected at build time.
package buildinfo

// Version is set with -ldflags "-X server/internal/buildinfo.Version=...".
var Version = "dev"

// String returns a human-readable version line.
func String() string { return "app " + Version }
