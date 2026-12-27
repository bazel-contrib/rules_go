package copt_with_spaces_test

import (
	"testing"

	"github.com/bazelbuild/rules_go/go/tools/bazel_testing"
)

func TestMain(m *testing.M) {
	bazel_testing.TestMain(m, bazel_testing.Args{
		Main: `
-- BUILD.bazel --
load("@io_bazel_rules_go//go:def.bzl", "go_library")

go_library(
    name = "lib",
    srcs = ["lib.go"],
    cgo = True,
    importpath = "example.com/lib",
)
-- lib.go --
package lib

/*
#if SUM != 3
#error "SUM should be 3"
#endif
*/
import "C"
`,
	})
}

// The library needs the standard library, and the aspect lists its packages.
func TestCoptWithSpaces(t *testing.T) {
	if err := bazel_testing.RunBazel(
		"build",
		"--keep_going",
		"--copt=-DSUM=1 + 2",
		"--aspects=@io_bazel_rules_go//go/tools/gopackagesdriver:aspect.bzl%go_pkg_info_aspect",
		"--output_groups=+go_pkg_driver_stdlib_json_file",
		"//:lib",
	); err != nil {
		t.Fatal(err)
	}
}
