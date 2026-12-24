//go:build !go1.23

package bincov

import _ "unsafe" // for go:linkname

// addExitHook registers f to run when the program exits with any exit code.
func addExitHook(f func()) {
	runtime_addExitHook(f, true)
}

//go:linkname runtime_addExitHook runtime.addExitHook
func runtime_addExitHook(f func(), runOnNonZeroExit bool)
