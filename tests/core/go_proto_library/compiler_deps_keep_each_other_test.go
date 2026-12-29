package compiler_deps_keep_each_other_test

import (
	"testing"

	"github.com/bazelbuild/rules_go/tests/core/go_proto_library/foo"
	"google.golang.org/protobuf/reflect/protoreflect"
)

// The first compiler brings a copy of protoreflect with another importmap. The
// generated code needs the one of the second compiler, which protoimpl uses.
func TestCompilerDepsKeepEachOther(t *testing.T) {
	var _ protoreflect.Message = (&foo.Foo{}).ProtoReflect()
}
