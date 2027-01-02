package proto_coverage_test

import (
	"strings"
	"testing"

	"github.com/bazelbuild/rules_go/go/tools/bazel_testing"
)

func TestMain(m *testing.M) {
	bazel_testing.TestMain(m, bazel_testing.Args{
		Main: `
-- BUILD.bazel --
load("@com_google_protobuf//bazel:proto_library.bzl", "proto_library")
load("@io_bazel_rules_go//proto:def.bzl", "go_proto_library")

proto_library(
    name = "foo_proto",
    srcs = ["foo.proto"],
)

go_proto_library(
    name = "foo_go_proto",
    importpath = "example.com/foo",
    proto = ":foo_proto",
)
-- foo.proto --
syntax = "proto3";

package foo;

option go_package = "example.com/foo";

message Foo {
  int64 value = 1;
}
`,
		ModuleFileSuffix: `
bazel_dep(name = "protobuf", version = "29.0-rc2", repo_name = "com_google_protobuf")
bazel_dep(name = "toolchains_protoc", version = "0.3.4")
`,
	})
}

func TestInstrumentationFilter(t *testing.T) {
	for _, test := range []struct {
		name, filter string
		want         bool
	}{
		{"included", "^//:foo_go_proto$", true},
		{"excluded", "-^//:foo_go_proto$", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			out, err := bazel_testing.BazelOutput(
				"aquery",
				"--collect_code_coverage",
				"--instrumentation_filter="+test.filter,
				"--output=text",
				"--include_param_files",
				`mnemonic("^GoCompilePkg$", //:foo_go_proto)`,
			)
			if err != nil {
				t.Fatal(err)
			}
			args := strings.NewReplacer("'", "", "\\", " ").Replace(string(out))
			var compiled, covered bool
			fields := strings.Fields(args)
			for i, arg := range fields[:max(len(fields)-1, 0)] {
				if strings.HasSuffix(fields[i+1], "/foo.pb.go") {
					compiled = compiled || arg == "-src"
					covered = covered || arg == "-cover"
				}
			}
			if !compiled {
				t.Fatalf("foo.pb.go is not compiled; actions:\n%s", out)
			}
			if covered != test.want {
				t.Errorf("foo.pb.go covered = %t, want %t; actions:\n%s", covered, test.want, out)
			}
		})
	}
}
