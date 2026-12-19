# Copyright 2026 The Bazel Authors. All rights reserved.
#
# Licensed under the Apache License, Version 2.0 (the "License");
# you may not use this file except in compliance with the License.
# You may obtain a copy of the License at
#
#    http://www.apache.org/licenses/LICENSE-2.0
#
# Unless required by applicable law or agreed to in writing, software
# distributed under the License is distributed on an "AS IS" BASIS,
# WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
# See the License for the specific language governing permissions and
# limitations under the License.

"""Builds the rules_go builder and SDK commands without a Go toolchain."""

load("@bazel_skylib//rules:common_settings.bzl", "BuildSettingInfo")
load("//go/private:common.bzl", "RULES_GO_STDLIB_PREFIX", "SUPPORTS_PATH_MAPPING_REQUIREMENT")
load("//go/private:providers.bzl", "GoSDK")
load(":transition.bzl", "non_go_reset_target")

# go build runs up to GOMAXPROCS compiles at once, so the action reserves that many cores.
_GO_TOOL_BINARY_PROCS = 4

def _go_tool_binary_resources(_os, _inputs_size):
    return {"cpu": _GO_TOOL_BINARY_PROCS}

def _go_tool_binary_impl(ctx):
    # Keep in mind that the actions registered by this rule may not be
    # sandboxed, so care must be taken to make them hermetic, for example by
    # preventing `go build` from searching for go.mod or downloading a
    # different toolchain version.
    #
    # A side effect of the usage of GO111MODULE below is that the absolute
    # path to the sources is included in the buildid, which would make the
    # resulting binary non-reproducible. We thus need to blank it out.
    # https://github.com/golang/go/blob/583d750fa119d504686c737be6a898994b674b69/src/cmd/go/internal/load/pkg.go#L1764-L1766
    # https://github.com/golang/go/blob/583d750fa119d504686c737be6a898994b674b69/src/cmd/go/internal/work/exec.go#L284

    sdk = ctx.attr.sdk[GoSDK]
    name = ctx.label.name
    if sdk.goos == "windows":
        name += ".exe"

    out = ctx.actions.declare_file(name)
    if sdk.goos == "windows":
        # Using pre-declared directory for temporary output as there is no safe
        # way under Windows to create unique temporary dir.
        gotmp = ctx.actions.declare_directory("gotmp")
        cmd = """@echo off
set GOMAXPROCS={gomaxprocs}
set GOCACHE=%cd%\\{gotmp}\\gocache
set GOPATH=%cd%"\\{gotmp}\\gopath
set GOTOOLCHAIN=local
set GO111MODULE=off
set GOTELEMETRY=off
set GOENV=off
set GOEXPERIMENT={goexperiment}
{go} build -trimpath -ldflags \"-buildid='' {ldflags}\" -o {out_pack} cmd/pack
if %ERRORLEVEL% EQU 0 (
  {go} build -trimpath -ldflags \"-buildid='' {ldflags}\" -o {out_covdata} cmd/covdata
)
if %ERRORLEVEL% EQU 0 (
  {go} build -trimpath -ldflags \"-buildid='' {ldflags}\" -o {out} {srcs}
)
set GO_EXIT_CODE=%ERRORLEVEL%
RMDIR /S /Q "{gotmp}"
MKDIR "{gotmp}"
exit /b %GO_EXIT_CODE%
""".format(
            gotmp = gotmp.path.replace("/", "\\"),
            go = sdk.go.path.replace("/", "\\"),
            goexperiment = sdk.experiments,
            gomaxprocs = _GO_TOOL_BINARY_PROCS,
            out = out.path,
            out_pack = ctx.outputs.out_pack.path,
            out_covdata = ctx.outputs.out_covdata.path,
            srcs = " ".join([f.path for f in ctx.files.srcs]),
            ldflags = ctx.attr.ldflags,
        )
        bat = ctx.actions.declare_file(name + ".bat")
        ctx.actions.write(
            output = bat,
            content = cmd,
        )
        ctx.actions.run(
            executable = bat,
            tools = depset(
                ctx.files.srcs + [sdk.go],
                transitive = [sdk.headers, sdk.srcs, sdk.tools],
            ),
            toolchain = None,
            outputs = [out, ctx.outputs.out_pack, ctx.outputs.out_covdata, gotmp],
            mnemonic = "GoToolchainBinaryBuild",
            resource_set = _go_tool_binary_resources,
        )
    else:
        # Pass (potentially) generated files in via args to support path mapping.
        args = ctx.actions.args()
        args.add(ctx.outputs.out_pack)
        args.add(ctx.outputs.out_covdata)
        args.add(out)
        args.add_all(ctx.files.srcs)

        setting = ctx.attr._use_sh_toolchain_for_bootstrap_process_wrapper[BuildSettingInfo].value
        sh_toolchain = ctx.toolchains["@bazel_tools//tools/sh:toolchain_type"]
        binary_wrapper = ctx.file._binary_wrapper
        if setting and sh_toolchain:
            binary_wrapper = ctx.actions.declare_file(name + "_binary_wrapper.sh")
            ctx.actions.expand_template(
                template = ctx.file._binary_wrapper,
                output = binary_wrapper,
                is_executable = True,
                substitutions = {
                    "#!/usr/bin/env bash": "#!{}".format(sh_toolchain.path),
                },
            )

        ctx.actions.run(
            executable = binary_wrapper,
            arguments = [args],
            tools = [sdk.go],
            env = {
                "GOMAXPROCS": str(_GO_TOOL_BINARY_PROCS),
                "GOTOOLCHAIN": "local",
                "GO111MODULE": "off",
                "GOTELEMETRY": "off",
                "GOENV": "off",
                "GOEXPERIMENT": sdk.experiments,
                "GO_BINARY": sdk.go.path,
                "LD_FLAGS": ctx.attr.ldflags,
            },
            inputs = depset(
                ctx.files.srcs,
                transitive = [sdk.headers, sdk.srcs, sdk.libs, sdk.tools],
            ),
            toolchain = None,
            outputs = [out, ctx.outputs.out_pack, ctx.outputs.out_covdata],
            execution_requirements = SUPPORTS_PATH_MAPPING_REQUIREMENT,
            mnemonic = "GoToolchainBinaryBuild",
            resource_set = _go_tool_binary_resources,
        )

    return [DefaultInfo(
        files = depset([out]),
        executable = out,
    )]

go_tool_binary = rule(
    implementation = _go_tool_binary_impl,
    attrs = {
        "srcs": attr.label_list(
            allow_files = True,
            doc = "Source files for the binary. Must be in 'package main'.",
        ),
        "sdk": attr.label(
            mandatory = True,
            providers = [GoSDK],
            doc = "The SDK containing tools and libraries to build this binary",
        ),
        "ldflags": attr.string(
            doc = "Raw value to pass to go build via -ldflags without tokenization",
        ),
        "out_pack": attr.output(),
        "out_covdata": attr.output(),
        "_binary_wrapper": attr.label(
            allow_single_file = True,
            default = "//go/private/rules:sdk_builder.sh",
        ),
        "_use_sh_toolchain_for_bootstrap_process_wrapper": attr.label(
            default = Label("//go/config:experimental_use_sh_toolchain"),
        ),
    },
    executable = True,
    doc = """Used instead of go_binary for executables used in the toolchain.

go_tool_binary depends on tools and libraries that are part of the Go SDK.
It does not depend on other toolchains. It can only compile binaries that
just have a main package and only depend on the standard library and don't
require build constraints.

It is currently only used to build the `builder` tool maintained as part of
rules_go as well as the `pack` and `covdata` tools provided by the Go SDK in
source form only as of Go 1.25. Combining these builds into a single action
drastically reduces the overall build time due to Go's own caching mechanism.
""",
    toolchains = [config_common.toolchain_type("@bazel_tools//tools/sh:toolchain_type", mandatory = False)],
)

def declare_sdk_builder(exec_compatible_with):
    """Declares the builder and commands in an SDK repository."""
    go_tool_binary(
        name = "builder",
        srcs = ["@io_bazel_rules_go//go/tools/builders:builder_srcs"],
        exec_compatible_with = exec_compatible_with,
        ldflags = "-X main.rulesGoStdlibPrefix={}".format(RULES_GO_STDLIB_PREFIX),
        # The .exe suffix is required on Windows and harmless on other platforms.
        # Output attributes are not configurable, so we use it everywhere.
        out_pack = "pack.exe",
        out_covdata = "covdata.exe",
        sdk = ":go_sdk",
    )

    non_go_reset_target(
        name = "builder_reset",
        dep = ":builder",
    )

    non_go_reset_target(
        name = "pack_reset",
        dep = ":pack.exe",
    )

    non_go_reset_target(
        name = "covdata_reset",
        dep = ":covdata.exe",
    )
