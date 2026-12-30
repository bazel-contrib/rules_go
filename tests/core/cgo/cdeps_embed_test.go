package cdeps_embed

import "testing"

// TestCdepsEmbedPropagation tests that cdeps are properly propagated
// when a go_library with cdeps embeds another go_library with cgo=True,
// and a go_test embeds the library with cdeps.
//
// This is a regression test for the issue where cdeps were not being
// propagated through embed chains in rules_go v0.51.0+.
func TestCdepsEmbedPropagation(t *testing.T) {
	// The base cgo library links on its own. Only the cdeps on the
	// intermediate Go library supply the constructor that sets this value.
	if !NativeInitialized() {
		t.Fatal("the embedded library's cdeps constructor did not run")
	}
}
