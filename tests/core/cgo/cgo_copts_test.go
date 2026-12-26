package cgo_copts_test

import (
	"testing"

	"github.com/bazelbuild/rules_go/go/tools/bazel_testing"
)

func TestMain(m *testing.M) {
	bazel_testing.TestMain(m, bazel_testing.Args{
		Main: `
-- BUILD.bazel --
load("@io_bazel_rules_go//go:def.bzl", "go_library")
load("@rules_cc//cc:cc_library.bzl", "cc_library")

go_library(
    name = "cgo_c",
    srcs = ["cgo.go", "c.c"],
    cgo = True,
    importpath = "example.com/cgo_c",
)

go_library(
    name = "cgo_cxx",
    srcs = ["cgo.go", "cxx.cc"],
    cgo = True,
    importpath = "example.com/cgo_cxx",
)

go_library(
    name = "cgo_target_copts",
    srcs = ["cgo.go", "target_copts.c"],
    cgo = True,
    copts = ["-UCGO_COPTS_OVERRIDDEN"],
    importpath = "example.com/cgo_target_copts",
)

go_library(
    name = "cgo_target_cxxopts",
    srcs = ["cgo.go", "target_cxxopts.cc"],
    cgo = True,
    cxxopts = ["-UCGO_COPTS_OVERRIDDEN"],
    importpath = "example.com/cgo_target_cxxopts",
)

cc_library(
    name = "plain_cc",
    srcs = ["plain.c"],
)
-- cgo.go --
package lib

import "C"
-- c.c --
#ifndef CGO_COPTS_ON
#error "cgo_copts did not reach the C compiler"
#endif
#ifdef CGO_COPTS_ORDER
#error "cgo_copts occurrences were not kept in order"
#endif
_Static_assert(sizeof((int[]){CGO_COPTS_LIST}) == 2 * sizeof(int), "comma split");
-- cxx.cc --
#ifndef CGO_COPTS_ON
#error "cgo_copts did not reach the C++ compiler"
#endif
-- target_copts.c --
#ifndef CGO_COPTS_ON
#error "cgo_copts did not reach the C compiler"
#endif
#ifdef CGO_COPTS_OVERRIDDEN
#error "the copts of the target did not override cgo_copts"
#endif
-- target_cxxopts.cc --
#ifndef CGO_COPTS_ON
#error "cgo_copts did not reach the C++ compiler"
#endif
#ifdef CGO_COPTS_OVERRIDDEN
#error "the cxxopts of the target did not override cgo_copts"
#endif
-- plain.c --
#ifdef CGO_COPTS_ON
#error "cgo_copts reached a cc_library"
#endif
int plain(void) { return 0; }
`,
	})
}

// One option per occurrence: the comma stays, the order is kept.
var cgoCoptsFlags = []string{
	"--@io_bazel_rules_go//go/config:cgo_copts=-DCGO_COPTS_ON",
	"--@io_bazel_rules_go//go/config:cgo_copts=-DCGO_COPTS_OVERRIDDEN",
	"--@io_bazel_rules_go//go/config:cgo_copts=-DCGO_COPTS_ORDER",
	"--@io_bazel_rules_go//go/config:cgo_copts=-UCGO_COPTS_ORDER",
	"--@io_bazel_rules_go//go/config:cgo_copts=-DCGO_COPTS_LIST=1,2",
}

func TestCgoCopts(t *testing.T) {
	for _, tc := range []struct {
		desc, target string
	}{
		{"reaches C", "//:cgo_c"},
		{"reaches C++", "//:cgo_cxx"},
		{"target copts win", "//:cgo_target_copts"},
		{"target cxxopts win for C++", "//:cgo_target_cxxopts"},
		{"skips cc_library", "//:plain_cc"},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			if err := bazel_testing.RunBazel(append([]string{"build", tc.target}, cgoCoptsFlags...)...); err != nil {
				t.Fatal(err)
			}
		})
	}
}
