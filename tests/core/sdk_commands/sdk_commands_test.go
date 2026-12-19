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

package sdk_commands_test

import (
	_ "embed"
	"os"
	"runtime"
	"testing"

	"github.com/bazelbuild/rules_go/go/tools/bazel_testing"
)

const (
	sdkVersion       = "1.26.7"
	toolchainPackage = "@io_bazel_rules_go//go/toolchain:"
	sdkVersionFlag   = "--" + toolchainPackage + "sdk_version=" + sdkVersion
)

func patternPatch(pattern string) string {
	// The underscore keeps this fixture package out of "go install std".
	return `--- /dev/null
+++ b/src/internal/_route/testdata/pattern.txt
@@ -0,0 +1 @@
+` + pattern + "\n"
}

//go:embed workspace.txtar
var workspace string

func TestMain(m *testing.M) {
	bazel_testing.TestMain(m, bazel_testing.Args{
		SkipHostGoSDK: true,
		ModuleFileSuffix: `
go_sdk = use_extension("@io_bazel_rules_go//go:extensions.bzl", "go_sdk")
# Register an unpatched SDK first so that cmd/unused is available only when
# the disassemble exec group honors sdk_version.
go_sdk.download(version = "1.27.5")
go_sdk.download(
    version = "` + sdkVersion + `",
    patches = ["//:commands.patch", "//:pattern.patch"],
    patch_strip = 1,
)
`,
		Main: workspace + "-- pattern.patch --\n" + patternPatch("/index"),
	})
}

func TestCrossDisassembly(t *testing.T) {
	target := toolchainPackage + "linux_arm64"
	if runtime.GOARCH == "arm64" {
		target = toolchainPackage + "linux_amd64"
	}
	args := []string{
		"build", "//:disassembly",
		"--platforms=" + target,
		sdkVersionFlag,
	}
	if bazel_testing.BazelMajorVersion() >= 9 {
		args = append(args, "--incompatible_exclude_starlark_flags_from_exec_config")
	}
	if err := bazel_testing.RunBazel(args...); err != nil {
		t.Fatal(err)
	}

	// Prefer the foreign platform for execution. The disassemble exec group
	// must still get the host SDK's objdump. Only analyze the foreign actions.
	args = append(args, "--nobuild", "--extra_execution_platforms="+target)
	if err := bazel_testing.RunBazel(args...); err != nil {
		t.Fatal(err)
	}
}

func TestEmbeddedRoutePattern(t *testing.T) {
	// Both patterns match the request. If Bazel reuses the old embedded
	// file, the second match is "/index". With httpmuxgo121=1, the second
	// pattern does not match at all.
	t.Setenv("GODEBUG", "")
	for _, pattern := range []string{"/index", "GET /index"} {
		if err := os.WriteFile("pattern.patch", []byte(patternPatch(pattern)), 0666); err != nil {
			t.Fatal(err)
		}
		got, err := bazel_testing.BazelOutput("run", "//:match", sdkVersionFlag)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != pattern {
			t.Fatalf("GET /index matched %q, want the embedded pattern %q", got, pattern)
		}
	}
}
