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
	"runtime"
	"testing"

	"github.com/bazelbuild/rules_go/go/tools/bazel_testing"
)

const sdkVersion = "1.25.11"

func TestMain(m *testing.M) {
	bazel_testing.TestMain(m, bazel_testing.Args{
		SkipHostGoSDK: true,
		ModuleFileSuffix: `
go_sdk = use_extension("@io_bazel_rules_go//go:extensions.bzl", "go_sdk")
# Register an unpatched SDK first so that cmd/unused is available only when
# the disassemble exec group honors sdk_version.
go_sdk.download(version = "1.26.7")
go_sdk.download(
    version = "` + sdkVersion + `",
    patches = ["//:unused.patch"],
    patch_strip = 1,
)
`,
		Main: `
-- unused.patch --
--- /dev/null
+++ b/src/cmd/unused/main.go
@@ -0,0 +1,3 @@
+package main
+
+func main() { unusedCommandMustNotBeBuilt() }
-- BUILD.bazel --
load("@io_bazel_rules_go//go:def.bzl", "go_library")
load(":disassemble.bzl", "disassemble")

go_library(
    name = "library",
    srcs = ["library.go"],
    importpath = "example.com/library",
)

disassemble(
    name = "disassembly",
    library = ":library",
)
-- library.go --
package library

func F() {}
-- disassemble.bzl --
load("@platforms//host:constraints.bzl", "HOST_CONSTRAINTS")

_GO = Label("@io_bazel_rules_go//go:toolchain")

def _disassemble_impl(ctx):
    toolchain = ctx.exec_groups["disassemble"].toolchains[_GO]
    if "unused" not in toolchain.sdk_commands:
        fail("expected cmd/unused from the patched SDK")
    objdump = toolchain.sdk_commands["objdump"]
    if objdump.owner.repo_name != toolchain.sdk.go.owner.repo_name:
        fail("{} must come from the same SDK as {}".format(objdump, toolchain.sdk.go))

    [archive] = ctx.attr.library[OutputGroupInfo].compilation_outputs.to_list()
    out = ctx.actions.declare_file(ctx.label.name + ".asm")
    args = ctx.actions.args()
    args.add_all([objdump, archive, out])
    ctx.actions.run_shell(
        command = '"$1" -s "^example[.]com/library[.]F$" "$2" > "$3" && test -s "$3"',
        arguments = [args],
        inputs = [archive],
        tools = [objdump],
        outputs = [out],
        exec_group = "disassemble",
        toolchain = _GO,
    )
    return [DefaultInfo(files = depset([out]))]

disassemble = rule(
    implementation = _disassemble_impl,
    attrs = {"library": attr.label(mandatory = True)},
    exec_groups = {
        "disassemble": exec_group(toolchains = [_GO], exec_compatible_with = HOST_CONSTRAINTS),
    },
)
`,
	})
}

func TestCrossDisassembly(t *testing.T) {
	const toolchainPackage = "@io_bazel_rules_go//go/toolchain:"
	target := toolchainPackage + "linux_arm64"
	if runtime.GOARCH == "arm64" {
		target = toolchainPackage + "linux_amd64"
	}
	args := []string{
		"build", "//:disassembly",
		"--platforms=" + target,
		"--" + toolchainPackage + "sdk_version=" + sdkVersion,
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
