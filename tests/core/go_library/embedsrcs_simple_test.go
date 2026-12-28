package embedsrcs_simple_test

import (
	_ "embed"
	"testing"
)

//go:embed embedsrcs_static/no
var no []byte

// Test passes if it compiles.
func Test(t *testing.T) {}
