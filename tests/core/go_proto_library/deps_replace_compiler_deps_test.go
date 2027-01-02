package deps_replace_compiler_deps_test

import (
	"testing"

	"github.com/bazelbuild/rules_go/tests/core/go_proto_library/foo"
	"github.com/bazelbuild/rules_go/tests/core/go_proto_library/runtime"
)

// Without the replacement, both runtime packages reach the linker, which fails
// with a package conflict.
func TestDepsReplaceCompilerDeps(t *testing.T) {
	_ = foo.Foo{}
	if runtime.Owner != "deps" {
		t.Errorf("got the runtime of the %s", runtime.Owner)
	}
}
