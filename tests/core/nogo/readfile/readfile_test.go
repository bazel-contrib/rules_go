// Copyright 2026 The Bazel Authors. All rights reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//    http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package readfile_test

import (
	"strings"
	"testing"

	"github.com/bazelbuild/rules_go/go/tools/bazel_testing"
)

// Only the root package is in the nogo includes, so nogo runs on //old in
// facts-only mode, as it does on a dependency in another repository.
func TestMain(m *testing.M) {
	bazel_testing.TestMain(m, bazel_testing.Args{
		Nogo:         "@//:nogo",
		NogoIncludes: []string{"@//:__pkg__"},
		Main: `
-- BUILD.bazel --
load("@io_bazel_rules_go//go:def.bzl", "go_library", "nogo")

nogo(
    name = "nogo",
    deps = [
        ":readfile",
        "@org_golang_x_tools//go/analysis/passes/inline",
    ],
    visibility = ["//visibility:public"],
)

go_library(
    name = "readfile",
    srcs = ["readfile.go"],
    importpath = "readfileanalyzer",
    deps = ["@org_golang_x_tools//go/analysis"],
)

go_library(
    name = "marked",
    srcs = ["marked.go"],
    importpath = "example.com/marked",
)

go_library(
    name = "caller",
    srcs = ["caller.go"],
    importpath = "example.com/caller",
    deps = ["//old"],
)

go_library(
    name = "outside",
    srcs = ["outside.go"],
    importpath = "example.com/outside",
)

-- readfile.go --
// Package readfile reads the files of example.com/outside through
// pass.ReadFile, then a file that exists but is not one of them, and reports
// whether that second read was refused.
package readfile

import (
	"os"

	"golang.org/x/tools/go/analysis"
)

var Analyzer = &analysis.Analyzer{
	Name: "readfile",
	Doc:  "reports whether pass.ReadFile refuses a file outside the package",
	Run:  run,
}

func run(pass *analysis.Pass) (interface{}, error) {
	if pass.Pkg.Path() != "example.com/outside" {
		return nil, nil
	}
	for _, f := range pass.Files {
		if _, err := pass.ReadFile(pass.Fset.File(f.Pos()).Name()); err != nil {
			return nil, err
		}
	}
	// The nogo binary exists, so a refusal can only come from the check.
	outside, err := os.Executable()
	if err != nil {
		return nil, err
	}
	pos := pass.Files[0].Pos()
	if _, err := pass.ReadFile(outside); err != nil {
		pass.Reportf(pos, "read outside the package refused: %v", err)
	} else {
		pass.Reportf(pos, "read outside the package allowed: %s", outside)
	}
	return nil, nil
}

-- marked.go --
package marked

//go:fix inline
func Old() int { return New() }

func New() int { return 1 }

-- caller.go --
package caller

import "example.com/old"

func F() int { return old.Old() }

-- outside.go --
package outside

-- old/BUILD.bazel --
load("@io_bazel_rules_go//go:def.bzl", "go_library")

go_library(
    name = "old",
    srcs = ["old.go"],
    importpath = "example.com/old",
    visibility = ["//visibility:public"],
)

-- old/old.go --
package old

//go:fix inline
func Old() int { return New() }

func New() int { return 1 }
`,
	})
}

// TestInlineDirective builds a package with a function marked
// //go:fix inline. The inline analyzer reads that function's file with
// pass.ReadFile, which panicked while nogo left ReadFile nil.
func TestInlineDirective(t *testing.T) {
	if err := bazel_testing.RunBazel("build", "//:marked"); err != nil {
		t.Fatal(err)
	}
}

// TestInlineCall builds a call to a marked function in //old, on which nogo
// runs in facts-only mode. The inline analyzer reports the call from the fact
// it exported for old.Old, which it can export only after it reads old.go
// through pass.ReadFile.
func TestInlineCall(t *testing.T) {
	err := bazel_testing.RunBazel("build", "//:caller")
	if err == nil {
		t.Fatal("expected build of //:caller to fail with an inline diagnostic")
	}
	if want := "Call of old.Old should be inlined (inline)"; !strings.Contains(err.Error(), want) {
		t.Fatalf("expected error to contain %q, got:\n%s", want, err)
	}
}

// TestReadOutsidePackage checks that pass.ReadFile reads the package's own
// files and refuses any other file, as the x/tools drivers do.
func TestReadOutsidePackage(t *testing.T) {
	err := bazel_testing.RunBazel("build", "//:outside")
	if err == nil {
		t.Fatal("expected build of //:outside to fail with a readfile diagnostic")
	}
	if want := "read outside the package refused: Pass.ReadFile: "; !strings.Contains(err.Error(), want) {
		t.Fatalf("expected error to contain %q, got:\n%s", want, err)
	}
}
