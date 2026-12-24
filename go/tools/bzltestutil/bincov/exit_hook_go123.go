//go:build go1.23

package bincov

import "internal/runtime/exithook"

// addExitHook registers f to run when the program exits with any exit code.
func addExitHook(f func()) {
	exithook.Add(exithook.Hook{F: f, RunOnFailure: true})
}
