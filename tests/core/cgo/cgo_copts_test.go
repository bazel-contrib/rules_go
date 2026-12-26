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
-- plain.c --
#ifdef CGO_COPTS_ON
#error "cgo_copts reached a cc_library"
#endif
int plain(void) { return 0; }
`,
	})
}

const cgoCoptsFlag = "--@io_bazel_rules_go//go/config:cgo_copts=-DCGO_COPTS_ON,-DCGO_COPTS_OVERRIDDEN"

func TestCgoCopts(t *testing.T) {
	for _, tc := range []struct {
		desc, target string
	}{
		{"reaches C", "//:cgo_c"},
		{"reaches C++", "//:cgo_cxx"},
		{"target copts win", "//:cgo_target_copts"},
		{"skips cc_library", "//:plain_cc"},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			if err := bazel_testing.RunBazel("build", cgoCoptsFlag, tc.target); err != nil {
				t.Fatal(err)
			}
		})
	}
}
