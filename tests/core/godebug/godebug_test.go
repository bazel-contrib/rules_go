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

package godebug_test

import (
	"os"
	"strings"
	"testing"

	"github.com/bazelbuild/rules_go/go/tools/bazel_testing"
)

const goMod = `module example.com/godebug

// Older than every setting whose default changed, so that panicnil=1.
go 1.20

godebug (
	httpmuxgo121=0
)
`

func TestMain(m *testing.M) {
	bazel_testing.TestMain(m, bazel_testing.Args{
		Main: `
-- go.mod --
` + goMod + `
-- BUILD.bazel --
load("@io_bazel_rules_go//go:def.bzl", "go_binary", "go_library", "go_test")

go_library(
    name = "report",
    srcs = ["report.go"],
    importpath = "example.com/godebug/report",
)

go_binary(
    name = "default_bin",
    srcs = ["default_bin.go"],
    deps = [":report"],
)

go_binary(
    name = "directive_bin",
    srcs = ["directive_bin.go"],
    deps = [":report"],
)

go_test(
    name = "default_test",
    srcs = ["default_test.go"],
    deps = [":report"],
)

go_library(
    name = "lib",
    srcs = ["lib.go"],
    importpath = "example.com/godebug/lib",
)

go_test(
    name = "directive_test",
    srcs = [
        "directive_test.go",
        "external_test.go",
    ],
    embed = [":lib"],
    deps = [":report"],
)

-- report.go --
// A library's directives are ignored.
//go:debug panicnil=0

package report

import (
	"fmt"
	"runtime/debug"
)

func panicNil() (r any) {
	defer func() { r = recover() }()
	panic(nil)
}

// Report describes the default GODEBUG of the running binary.
func Report() string {
	setting := "<none>"
	if info, ok := debug.ReadBuildInfo(); ok {
		for _, s := range info.Settings {
			if s.Key == "DefaultGODEBUG" {
				setting = s.Value
			}
		}
	}
	return fmt.Sprintf("recover: %T\nDefaultGODEBUG: %s\n", panicNil(), setting)
}

-- default_bin.go --
package main

import (
	"fmt"

	"example.com/godebug/report"
)

func main() {
	fmt.Print(report.Report())
}

-- directive_bin.go --
// Copyright notice.

//go:debug panicnil=0

package main

import (
	"fmt"

	"example.com/godebug/report"
)

func main() {
	fmt.Print(report.Report())
}

-- default_test.go --
package defaulttest

import (
	"strings"
	"testing"

	"example.com/godebug/report"
)

func TestDefault(t *testing.T) {
	got := report.Report()
	for _, want := range []string{"recover: <nil>", "httpmuxgo121=0", "panicnil=1"} {
		if !strings.Contains(got, want) {
			t.Errorf("got:\n%s\nwant it to contain %q", got, want)
		}
	}
}

-- lib.go --
//go:debug panicnil=0

package lib

-- directive_test.go --
//go:debug httpmuxgo121=1

package lib

import (
	"strings"
	"testing"

	"example.com/godebug/report"
)

func TestDirective(t *testing.T) {
	got := report.Report()
	// panicnil=0 comes from the package under test, httpmuxgo121=1 from this
	// file, and multipathtcp=2 from the external test file.
	for _, want := range []string{"recover: *runtime.PanicNilError", "httpmuxgo121=1", "multipathtcp=2", "panicnil=0"} {
		if !strings.Contains(got, want) {
			t.Errorf("got:\n%s\nwant it to contain %q", got, want)
		}
	}
}

-- external_test.go --
//go:debug multipathtcp=2

package lib_test
`,
		ModuleFileSuffix: `
go_sdk = use_extension("@io_bazel_rules_go//go:extensions.bzl", "go_sdk")
go_sdk.from_file(go_mod = "//:go.mod")
`,
	})
}

func run(t *testing.T, target string) string {
	t.Helper()
	out, err := bazel_testing.BazelOutput("run", target)
	if err != nil {
		t.Fatalf("bazel run %s: %v", target, err)
	}
	return string(out)
}

func assertContains(t *testing.T, got string, wants ...string) {
	t.Helper()
	for _, want := range wants {
		if !strings.Contains(got, want) {
			t.Errorf("got:\n%s\nwant it to contain %q", got, want)
		}
	}
}

func TestBinaryGetsGoModDefaults(t *testing.T) {
	got := run(t, "//:default_bin")
	assertContains(t, got, "recover: <nil>", "httpmuxgo121=0", "panicnil=1")
}

func TestDirectiveInMainFileOverridesGoMod(t *testing.T) {
	got := run(t, "//:directive_bin")
	assertContains(t, got, "recover: *runtime.PanicNilError", "httpmuxgo121=0", "panicnil=0")
}

func TestDirectivesApplyToTests(t *testing.T) {
	if err := bazel_testing.RunBazel("test", "//:default_test", "//:directive_test"); err != nil {
		t.Fatal(err)
	}
}

func TestUnknownGoModSettingFails(t *testing.T) {
	writeGoMod(t, strings.Replace(goMod, "httpmuxgo121=0", "httpmuxgo121=0\n\tnosuchkey=1", 1))
	_, stderr, err := bazel_testing.BazelOutputWithInput(nil, "build", "//:default_bin")
	if err == nil {
		t.Fatal("expected the build to fail")
	}
	assertContains(t, string(stderr), `go_sdk.from_file: invalid godebug "nosuchkey=1": unknown godebug "nosuchkey"`)
}

func TestInvalidDirectiveFails(t *testing.T) {
	data, err := os.ReadFile("directive_bin.go")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.WriteFile("directive_bin.go", data, 0o666); err != nil {
			t.Errorf("restoring directive_bin.go: %v", err)
		}
	})
	src := strings.Replace(string(data), "//go:debug panicnil=0\n", "//go:debug panicnil=0\n//go:debug panicnil=1\n", 1)
	if err := os.WriteFile("directive_bin.go", []byte(src), 0o666); err != nil {
		t.Fatal(err)
	}
	_, stderr, err := bazel_testing.BazelOutputWithInput(nil, "build", "//:directive_bin")
	if err == nil {
		t.Fatal("expected the build to fail")
	}
	assertContains(t, string(stderr), "directive_bin.go:4:1: repeated //go:debug for panicnil", "directive_bin.go:3:1: previous //go:debug")
}

func TestNoDefaultsWithOptOut(t *testing.T) {
	data, err := os.ReadFile("MODULE.bazel")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.WriteFile("MODULE.bazel", data, 0o666); err != nil {
			t.Errorf("restoring MODULE.bazel: %v", err)
		}
	})
	src := strings.Replace(string(data), `go_sdk.from_file(go_mod = "//:go.mod")`, `go_sdk.from_file(go_mod = "//:go.mod", godebug_defaults = False)`, 1)
	if err := os.WriteFile("MODULE.bazel", []byte(src), 0o666); err != nil {
		t.Fatal(err)
	}
	// Without a main module, only the //go:debug directives apply, as with
	// "go run main.go" outside of a module.
	assertContains(t, run(t, "//:default_bin"), "recover: *runtime.PanicNilError", "DefaultGODEBUG: <none>")
	assertContains(t, run(t, "//:directive_bin"), "recover: *runtime.PanicNilError", "DefaultGODEBUG: panicnil=0\n")
}

func writeGoMod(t *testing.T, content string) {
	t.Helper()
	data, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.WriteFile("go.mod", data, 0o666); err != nil {
			t.Errorf("restoring go.mod: %v", err)
		}
	})
	if err := os.WriteFile("go.mod", []byte(content), 0o666); err != nil {
		t.Fatal(err)
	}
}
