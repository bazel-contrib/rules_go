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

package cross_sdk_coverage_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bazelbuild/rules_go/go/tools/bazel_testing"
)

func TestMain(m *testing.M) {
	bazel_testing.TestMain(m, bazel_testing.Args{
		Main: `
-- BUILD.bazel --
load("@io_bazel_rules_go//go:def.bzl", "go_binary", "go_cross_binary", "go_library", "go_test")

go_library(
    name = "lib",
    srcs = ["lib.go"],
    importpath = "example.com/lib",
)

go_binary(
    name = "print_version",
    srcs = ["main.go"],
    deps = [":lib"],
)

go_cross_binary(
    name = "print_version_1_22",
    sdk_version = "1.22.12",
    target = ":print_version",
)

go_test(
    name = "cross_test",
    srcs = ["cross_test.go"],
    data = [":print_version_1_22"],
    x_defs = {
        "binaryRlocationPath": "$(rlocationpath :print_version_1_22)",
    },
    deps = ["@io_bazel_rules_go//go/runfiles"],
)
-- lib.go --
package lib

import "runtime"

func Version() string {
	return runtime.Version()
}
-- main.go --
package main

import (
	"fmt"

	"example.com/lib"
)

func main() {
	fmt.Print(lib.Version())
}
-- cross_test.go --
package cross_test

import (
	"os/exec"
	"testing"

	"github.com/bazelbuild/rules_go/go/runfiles"
)

var binaryRlocationPath string

func Test(t *testing.T) {
	p, err := runfiles.Rlocation(binaryRlocationPath)
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(p).Output()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(out), "go1.22.12"; got != want {
		t.Errorf("got version %q; want %q", got, want)
	}
}
`,
		ModuleFileSuffix: `
go_sdk = use_extension("@io_bazel_rules_go//go:extensions.bzl", "go_sdk")
go_sdk.download(version = "1.22.12")
`,
	})
}

func Test(t *testing.T) {
	if err := bazel_testing.RunBazel(
		"coverage",
		"--instrumentation_filter=^//:lib$",
		"//:cross_test",
	); err != nil {
		t.Fatal(err)
	}

	coveragePath := filepath.FromSlash("bazel-testlogs/cross_test/coverage.dat")
	coverageData, err := os.ReadFile(coveragePath)
	if err != nil {
		t.Fatal(err)
	}
	// Only the binary runs lib.go.
	const want = `SF:lib.go
FNF:0
FNH:0
DA:5,1
DA:6,1
DA:7,1
LH:3
LF:3
end_of_record
`
	if got := string(coverageData); !strings.Contains(got, want) {
		t.Errorf("%s: does not contain:\n\n%s\nactual content:\n\n%s", coveragePath, want, got)
	}
}
