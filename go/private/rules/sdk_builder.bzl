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
load("//go/private:providers.bzl", "GoSDK", "GoSDKCommandsInfo")
load("//go/private:sdk.bzl", "parse_version")
load(":transition.bzl", "non_go_tool_transition")

_SH_TOOLCHAIN = Label("@bazel_tools//tools/sh:toolchain_type")
_BUILD_PROCS = 4

# Compile these with the builder to share its Go cache. Give other commands
# separate actions so only actions using a command pay to compile it.
_BOOTSTRAP_COMMANDS = ["pack", "covdata"]

def _resources(_os, _inputs_size):
    return {"cpu": _BUILD_PROCS}

def _build_commands(ctx, sdk_inputs, commands, builder = None):
    sdk = ctx.attr.sdk[GoSDK]
    windows = sdk.goos == "windows"

    wrapper = ctx.file._bat_wrapper if windows else ctx.file._sh_wrapper
    shell = None
    if not windows and ctx.attr._use_sh_toolchain[BuildSettingInfo].value:
        shell = ctx.toolchains[_SH_TOOLCHAIN]

    outputs = commands.values()
    srcs = []
    ldflags = "-buildid="
    if builder:
        srcs = ctx.files._builder_srcs
        outputs = [builder] + outputs
        ldflags += " -X main.rulesGoStdlibPrefix=" + RULES_GO_STDLIB_PREFIX

    # With GO111MODULE=off the builder's absolute source directory would
    # enter the build ID even with -trimpath. Leave the build ID empty.
    env = {
        "CGO_ENABLED": "0",
        "GO111MODULE": "off",
        "GOARCH": sdk.goarch,
        "GOENV": "off",
        "GOEXPERIMENT": sdk.experiments,
        "GOFLAGS": '-trimpath "-ldflags={}"'.format(ldflags),
        "GOMAXPROCS": str(_BUILD_PROCS),
        "GOOS": sdk.goos,
        "GOPROXY": "off",
        "GOTELEMETRY": "off",
        "GOTOOLCHAIN": "local",
        "GOWORK": "off",
        "SDK_PACKAGES": " ".join(["cmd/" + name for name in commands]),
    }

    out = outputs[0]
    args = ctx.actions.args()
    if shell:
        args.add(wrapper)
    if windows:
        # Keep %* available for the batch file's "go build -o" arguments.
        env["GO_BINARY"] = sdk.go.path.replace("/", "\\")
        outputs.append(ctx.actions.declare_directory(out.basename + ".gotmp", sibling = out))
    else:
        args.add(sdk.go)
    args.add(out)
    args.add_all(srcs)

    ctx.actions.run(
        executable = shell.path if shell else wrapper,
        arguments = [args],
        inputs = depset(srcs, transitive = [sdk_inputs]),
        outputs = outputs,
        env = env,
        tools = [wrapper, sdk.go],
        toolchain = _SH_TOOLCHAIN if shell else None,
        execution_requirements = {} if windows else SUPPORTS_PATH_MAPPING_REQUIREMENT,
        mnemonic = "GoToolchainBinaryBuild",
        progress_message = "Building %{output}",
        resource_set = _resources,
    )

def _sdk_builder_impl(ctx):
    sdk = ctx.attr.sdk[GoSDK]
    windows = sdk.goos == "windows"
    suffix = ".exe" if windows else ""

    # Build commands from their output directories in a private module so Go
    # embeds GODEBUG defaults for this SDK's language version.
    go_mod = ctx.actions.declare_file("go.mod")
    ctx.actions.write(go_mod, "module bootstrap\n\ngo %d.%d\n" % parse_version(sdk.version)[:2])

    sdk_inputs = depset([go_mod] + ctx.files.command_assets, transitive = [ctx.attr.sdk[DefaultInfo].files])

    commands = {
        name: ctx.actions.declare_file(name + suffix)
        for name in _BOOTSTRAP_COMMANDS
    }
    builder = ctx.actions.declare_file("builder" + suffix)
    _build_commands(ctx, sdk_inputs, commands, builder = builder)
    for name in ctx.attr.commands:
        if name not in commands:
            commands[name] = ctx.actions.declare_file("sdk_commands/" + name + suffix)
            _build_commands(ctx, sdk_inputs, {name: commands[name]})

    # Preserve <sdk>/<name>.exe in runfiles for consumers of the legacy labels.
    legacy = {}
    for name in _BOOTSTRAP_COMMANDS:
        exe = commands[name]
        if not windows:
            exe = ctx.actions.declare_file(name + ".exe")
            ctx.actions.symlink(output = exe, target_file = commands[name], is_executable = True)
        legacy[name] = depset([exe])

    return [
        DefaultInfo(executable = builder),
        GoSDKCommandsInfo(commands = commands),
        OutputGroupInfo(**legacy),
    ]

_sdk_builder = rule(
    implementation = _sdk_builder_impl,
    executable = True,
    cfg = non_go_tool_transition,
    attrs = {
        "sdk": attr.label(mandatory = True, providers = [GoSDK]),
        "command_assets": attr.label_list(allow_files = True),
        "commands": attr.string_list(),
        "_builder_srcs": attr.label(default = "//go/tools/builders:builder_srcs"),
        "_bat_wrapper": attr.label(default = ":sdk_builder.bat", allow_single_file = True),
        "_sh_wrapper": attr.label(default = ":sdk_builder.sh", allow_single_file = True),
        "_use_sh_toolchain": attr.label(default = "//go/config:experimental_use_sh_toolchain"),
        "_allowlist_function_transition": attr.label(default = "@bazel_tools//tools/allowlists/function_transition_allowlist"),
    },
    toolchains = [config_common.toolchain_type(_SH_TOOLCHAIN, mandatory = False)],
)

def declare_sdk_builder(exec_compatible_with, command_assets):
    """Declares the builder and commands in an SDK repository."""
    sources = native.glob(
        ["src/cmd/*/*.go"],
        exclude = [
            "src/cmd/*/*_test.go",
            "src/cmd/tools/**",  # The tools package exists only to record test dependencies.
        ],
        allow_empty = True,
    )
    packages = {src.split("/")[2]: None for src in sources}
    _sdk_builder(
        name = "builder",
        sdk = ":go_sdk",
        command_assets = command_assets,
        # SDK_PACKAGES is expanded as command arguments by both wrappers.
        commands = [name for name in packages if name.isalnum()],
        exec_compatible_with = exec_compatible_with,
    )

    # Preserve the labels exposed by earlier SDK repositories.
    native.alias(name = "builder_reset", actual = ":builder")
    for name in _BOOTSTRAP_COMMANDS:
        native.filegroup(name = name + ".exe", srcs = [":builder"], output_group = name)
        native.alias(name = name + "_reset", actual = name + ".exe")
