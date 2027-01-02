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

package empty_test

import (
	"errors"
	"strings"
	"testing"

	"github.com/bazelbuild/rules_go/go/tools/bazel_testing"
)

func TestMain(m *testing.M) {
	bazel_testing.TestMain(m, bazel_testing.Args{
		Main: `
-- BUILD.bazel --
load("@io_bazel_rules_go//go:def.bzl", "go_library", "go_test")

go_test(
    name = "no_function_test",
    srcs = [
        "example.go",
        "no_function_test.go",
    ],
)

go_test(
    name = "excluded_file_test",
    srcs = ["excluded_file_test.go"],
)

go_test(
    name = "other_platform_test",
    srcs = select({
        "@platforms//:incompatible": ["no_function_test.go"],
        "//conditions:default": [],
    }),
)

go_test(
    name = "benchmark_test",
    srcs = ["benchmark_test.go"],
)

go_test(
    name = "alias_test",
    srcs = ["alias_test.go"],
)

go_test(
    name = "dot_import_benchmark_test",
    srcs = ["dot_import_benchmark_test.go"],
)

go_test(
    name = "dot_import_test",
    srcs = ["dot_import_test.go"],
)

go_library(
    name = "own_types",
    srcs = ["own_types.go"],
    importpath = "example.com/own_types",
)

go_test(
    name = "own_types_test",
    srcs = ["own_types_test.go"],
    embed = [":own_types"],
)

go_test(
    name = "example_test",
    srcs = ["example_test.go"],
)

go_test(
    name = "one_test",
    srcs = ["one_test.go"],
    shard_count = 2,
)

-- no_function_test.go --
package no_function

import "testing"

// Not a test, since the name doesn't start with "Test".
func testSomething(t *testing.T) {}

-- example.go --
package no_function

// Not run and not in a test file.
func Example() {}

-- excluded_file_test.go --
//go:build never

package excluded_file

import "testing"

func Test(t *testing.T) {}

-- benchmark_test.go --
package benchmark

import "testing"

func Benchmark(b *testing.B) {}

-- alias_test.go --
package alias

import "testing"

type T = testing.T

func Test(t *T) {}

-- dot_import_benchmark_test.go --
package dot_import_benchmark

import . "testing"

func BenchmarkDotImport(b *B) {}

-- dot_import_test.go --
package dot_import

import (
	"os"
	. "testing"
)

var inTestMain, testRan, fuzzRan bool

func TestMain(m *M) {
	inTestMain = true
	if m.Run() != 0 || !testRan || !fuzzRan {
		os.Exit(1)
	}
}

func Test(t *T) {
	testRan = true
	if !inTestMain {
		t.Fatal("TestMain was not called")
	}
}

func Fuzz(f *F) {
	fuzzRan = true
	f.Skip()
}

-- own_types.go --
package own_types

type T struct{}

type M struct{}

// Not tests, since this is not a test file.
func TestAll[T any](v *T) {}
func TestNode(t *T)       {}
func TestMain(m *M)       {}

-- own_types_test.go --
package own_types

import "testing"

func Test(t *testing.T) {}

// Not a test, since it has two parameters.
func Testequal(a, b *T) {}

-- example_test.go --
package example

// Without an output comment, it is only compiled.
func Example() {}

-- one_test.go --
package one

import "testing"

func Test(t *testing.T) {}
`,
	})
}

func TestEmptyFails(t *testing.T) {
	out, err := bazel_testing.BazelOutput("test", "--test_output=errors", "//:no_function_test")
	var xerr *bazel_testing.StderrExitError
	if !errors.As(err, &xerr) || xerr.Err.ExitCode() != 3 {
		t.Fatalf("expected bazel test to fail with exit code 3 (TESTS_FAILED), got: %v", err)
	}
	if want := "no tests, benchmarks, fuzz targets or examples"; !strings.Contains(string(out), want) {
		t.Errorf("output does not contain %q:\n%s", want, out)
	}
}

func TestNotEmptyPasses(t *testing.T) {
	// The second shard of one_test has nothing to run.
	if err := bazel_testing.RunBazel("test", "//:alias_test", "//:benchmark_test", "//:dot_import_benchmark_test", "//:dot_import_test", "//:example_test", "//:excluded_file_test", "//:one_test", "//:other_platform_test", "//:own_types_test"); err != nil {
		t.Error(err)
	}
	if err := bazel_testing.RunBazel("test", "--test_filter=NoSuchTest", "//:one_test"); err != nil {
		t.Error(err)
	}
}
