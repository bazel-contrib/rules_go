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

package plugin_coverage_test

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
load("@io_bazel_rules_go//go:def.bzl", "go_binary", "go_library", "go_test")

go_library(
    name = "lib",
    srcs = ["lib.go"],
    importpath = "example.com/lib",
)

go_binary(
    name = "my_plugin",
    srcs = ["plugin.go"],
    out = "plugin.so",
    linkmode = "plugin",
    deps = [":lib"],
)

go_binary(
    name = "cli",
    srcs = ["cli.go"],
    out = "cli",
)

go_test(
    name = "plugin_test",
    srcs = ["plugin_test.go"],
    data = [
        ":cli",
        ":my_plugin",
    ],
    deps = [":lib"],
)

go_test(
    name = "shared_dir_test",
    srcs = ["shared_dir_test.go"],
    deps = [":lib"],
)
-- lib.go --
package lib

func CalledByHost() int {
	return 12
}

func CalledByPlugin() int {
	return 34
}
-- plugin.go --
package main

import "example.com/lib"

func Call() int {
	return lib.CalledByPlugin()
}
-- cli.go --
package main

import "fmt"

func main() {
	fmt.Println("ok")
}
-- plugin_test.go --
package plugin_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"plugin"
	"testing"

	"example.com/lib"
)

func Test(t *testing.T) {
	lib.CalledByHost()

	p, err := plugin.Open("plugin.so")
	if err != nil {
		t.Fatal(err)
	}
	call, err := p.Lookup("Call")
	if err != nil {
		t.Fatal(err)
	}
	call.(func() int)()

	// The coverage of the binary must not add a warning to its output.
	out, err := exec.Command("./cli").CombinedOutput()
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(out), "ok\n"; got != want {
		t.Errorf("cli printed %q, want %q", got, want)
	}

	// The converted counters must not stay on disk.
	left, err := filepath.Glob(filepath.Join(os.Getenv("TEST_TMPDIR"), "coverage*"))
	if err != nil {
		t.Fatal(err)
	}
	if len(left) != 0 {
		t.Errorf("cli left %q", left)
	}
}
-- shared_dir_test.go --
package shared_dir_test

import (
	"os"
	"os/exec"
	"testing"

	"example.com/lib"
)

func Test(t *testing.T) {
	lib.CalledByHost()

	if os.Getenv("IS_CHILD") != "" {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for i := 0; i < 2; i++ {
		cmd := exec.Command(exe, "-test.gocoverdir="+dir)
		cmd.Env = append(os.Environ(), "IS_CHILD=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
}
`,
	})
}

func Test(t *testing.T) {
	for _, tt := range []struct {
		name string
		args []string
	}{
		{name: "default"},
		{
			// The report in COVERAGE_DIR does not depend on this variable.
			name: "without COVERAGE_OUTPUT_FILE",
			args: []string{"--run_under=/usr/bin/env -u COVERAGE_OUTPUT_FILE"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			args := append([]string{
				"coverage",
				"--instrumentation_filter=^//:(lib|cli)$",
			}, tt.args...)
			if err := bazel_testing.RunBazel(append(args, "//:plugin_test")...); err != nil {
				t.Fatal(err)
			}

			coveragePath := filepath.FromSlash("bazel-testlogs/plugin_test/coverage.dat")
			coverageData, err := os.ReadFile(coveragePath)
			if err != nil {
				t.Fatal(err)
			}
			// Each function runs once, so a higher count means that the
			// counters were collected more than once.
			const wantCLI = `SF:cli.go
FNF:0
FNH:0
DA:5,1
DA:6,1
DA:7,1
LH:3
LF:3
end_of_record
`
			const wantLib = `SF:lib.go
FNF:0
FNH:0
DA:3,1
DA:4,1
DA:5,1
DA:7,1
DA:8,1
DA:9,1
LH:6
LF:6
end_of_record
`
			got := string(coverageData)
			for _, want := range []string{wantCLI, wantLib} {
				if !strings.Contains(got, want) {
					t.Errorf("%s: does not contain:\n\n%s\nactual content:\n\n%s", coveragePath, want, got)
				}
			}
		})
	}
}

func TestSharedDir(t *testing.T) {
	if err := bazel_testing.RunBazel("coverage", "--instrumentation_filter=^//:lib$", "//:shared_dir_test"); err != nil {
		t.Fatal(err)
	}

	coveragePath := filepath.FromSlash("bazel-testlogs/shared_dir_test/coverage.dat")
	coverageData, err := os.ReadFile(coveragePath)
	if err != nil {
		t.Fatal(err)
	}
	// The test and both of its children call the function once.
	const want = `SF:lib.go
FNF:0
FNH:0
DA:3,3
DA:4,3
DA:5,3
DA:7,0
DA:8,0
DA:9,0
LH:3
LF:6
end_of_record
`
	if got := string(coverageData); !strings.Contains(got, want) {
		t.Errorf("%s: does not contain:\n\n%s\nactual content:\n\n%s", coveragePath, want, got)
	}
}
