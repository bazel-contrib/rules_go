# Copyright 2014 The Bazel Authors. All rights reserved.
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

load("//go/private:common.bzl", "GO_TOOLCHAIN_LABEL", "SUPPORTS_PATH_MAPPING_REQUIREMENT")
load(
    "//go/private:providers.bzl",
    "GoSDK",
)

def _go_sdk_impl(ctx):
    package_list = ctx.file.package_list
    if package_list == None:
        package_list = ctx.actions.declare_file("packages.txt")
        _build_package_list(ctx, ctx.files.srcs, ctx.file.root_file, package_list)
    return [
        DefaultInfo(
            files = depset(
                [ctx.file.go] +
                ctx.files.libs +
                ctx.files.headers +
                ctx.files.srcs +
                ctx.files.tools,
            ),
        ),
        GoSDK(
            goos = ctx.attr.goos,
            goarch = ctx.attr.goarch,
            experiments = ",".join(ctx.attr.experiments),
            gofips140 = ctx.attr.gofips140,
            root_file = ctx.file.root_file,
            package_list = package_list,
            fips_package_list = ctx.file.fips_package_list,
            libs = depset(ctx.files.libs),
            headers = depset(ctx.files.headers),
            srcs = depset(ctx.files.srcs),
            tools = depset(ctx.files.tools),
            go = ctx.executable.go,
            version = ctx.attr.version,
        ),
    ]

go_sdk = rule(
    _go_sdk_impl,
    attrs = {
        "goos": attr.string(
            mandatory = True,
            doc = "The host OS the SDK was built for",
        ),
        "goarch": attr.string(
            mandatory = True,
            doc = "The host architecture the SDK was built for",
        ),
        "experiments": attr.string_list(
            mandatory = False,
            doc = "Go experiments to enable via GOEXPERIMENT",
        ),
        "gofips140": attr.string(
            default = "off",
            doc = "The GOFIPS140 mode to build with.",
        ),
        "root_file": attr.label(
            mandatory = True,
            allow_single_file = True,
            doc = "A file in the SDK root directory. Used to determine GOROOT.",
            cfg = "exec",
        ),
        "package_list": attr.label(
            allow_single_file = True,
            doc = ("A text file containing a list of packages in the " +
                   "standard library that may be imported."),
        ),
        "fips_package_list": attr.label(
            allow_single_file = True,
            doc = "A text file containing a list of the packages in the GOFIPS140 snapshot.",
        ),
        "libs": attr.label_list(
            # allow_files is not set to [".a"] because that wouldn't allow
            # for zero files to be present, as is the case in Go 1.20+.
            # See also https://github.com/bazelbuild/bazel/issues/7516
            #
            # These pre-compiled .a files are semantically target-configured,
            # so unlike the other SDK layout attrs they are left unpinned. In
            # practice this is moot: since none are present the bootstrap SDK
            # never produces them under a mismatched configuration.
            allow_files = True,
            doc = ("Pre-compiled .a files for the standard library, " +
                   "built for the execution platform"),
        ),
        "headers": attr.label_list(
            cfg = "exec",
            allow_files = [".h"],
            doc = (".h files from pkg/include that may be included in " +
                   "assembly sources"),
        ),
        "srcs": attr.label_list(
            cfg = "exec",
            allow_files = True,
            doc = "Source files for packages in the standard library",
        ),
        "tools": attr.label_list(
            allow_files = True,
            cfg = "exec",
            doc = ("List of executable files in the SDK built for " +
                   "the execution platform, excluding the go binary"),
        ),
        "go": attr.label(
            mandatory = True,
            allow_single_file = True,
            executable = True,
            cfg = "exec",
            doc = "The go binary",
        ),
        "version": attr.string(
            doc = "The version of the Go SDK.",
        ),
    },
    doc = ("Collects information about a Go SDK. The SDK must have a normal " +
           "GOROOT directory structure."),
    provides = [GoSDK],
)

def _dirname(file):
    return file.dirname

def _go_sdk_tool_impl(ctx):
    toolchain = ctx.toolchains[GO_TOOLCHAIN_LABEL]
    sdk = toolchain.sdk
    name = ctx.attr.tool
    if not name or "/" in name or "\\" in name or name in [".", ".."]:
        fail("tool must be a command name in the Go SDK")
    suffix = ".exe" if toolchain.default_goos == "windows" else ""
    out = ctx.actions.declare_file(ctx.label.name + suffix)
    if (toolchain.default_goos, toolchain.default_goarch) == (sdk.goos, sdk.goarch):
        path = "%s/pkg/tool/%s_%s/%s%s" % (sdk.root_file.dirname, sdk.goos, sdk.goarch, name, suffix)
        for tool in sdk.tools.to_list():
            if tool.path == path:
                ctx.actions.symlink(output = out, target_file = tool, is_executable = True)
                return [DefaultInfo(executable = out)]

    args = ctx.actions.args()
    args.add("sdktool")
    args.add_all("-sdk", [sdk.root_file], map_each = _dirname, expand_directories = False)
    args.add("-out", out)
    args.add(name)
    ctx.actions.run(
        executable = toolchain._builder,
        arguments = [args],
        inputs = depset([sdk.go, sdk.root_file], transitive = [sdk.headers, sdk.srcs, sdk.tools, sdk.libs]),
        outputs = [out],
        env = {
            "CGO_ENABLED": "0",
            "GO111MODULE": "off",
            "GOARCH": toolchain.default_goarch,
            "GOENV": "off",
            "GOEXPERIMENT": sdk.experiments,
            "GOOS": toolchain.default_goos,
            "GOTELEMETRY": "off",
            "GOTOOLCHAIN": "local",
        },
        mnemonic = "GoSDKTool",
        toolchain = GO_TOOLCHAIN_LABEL,
        execution_requirements = SUPPORTS_PATH_MAPPING_REQUIREMENT,
    )
    return [DefaultInfo(executable = out)]

go_sdk_tool = rule(
    _go_sdk_tool_impl,
    doc = "Provides a Go SDK command as an executable. Use it in the exec configuration to run it in a build action.",
    attrs = {
        "tool": attr.string(mandatory = True, doc = "Command name under the Go SDK's cmd directory, such as objdump."),
    },
    executable = True,
    toolchains = [GO_TOOLCHAIN_LABEL],
)

def _package_list_impl(ctx):
    _build_package_list(ctx, ctx.files.srcs, ctx.file.root_file, ctx.outputs.out, ctx.attr.fips_packages)
    fips_content = "".join([pkg + "\n" for pkg in sorted(ctx.attr.fips_packages)])
    ctx.actions.write(ctx.outputs.fips_out, fips_content)
    return [DefaultInfo(files = depset([ctx.outputs.out]))]

package_list = rule(
    _package_list_impl,
    attrs = {
        "srcs": attr.label_list(
            allow_files = True,
            doc = "Source files for packages in the standard library",
        ),
        "root_file": attr.label(
            mandatory = True,
            allow_single_file = True,
            doc = "A file in the SDK root directory. Used to determine GOROOT.",
        ),
        "fips_packages": attr.string_list(
            doc = "Import paths of the GOFIPS140 snapshot packages, e.g. " +
                  "crypto/internal/fips140/v1.0.0-c2097c7c/aes. Empty unless " +
                  "the SDK builds against a snapshot.",
        ),
        "out": attr.output(
            mandatory = True,
            doc = "File to write. Must be 'packages.txt'.",
            # Gazelle depends on this file directly. It has to be an output
            # attribute because Bazel has no other way of knowing what rule
            # produces this file.
            # TODO(jayconrod): Update Gazelle and simplify this.
        ),
        "fips_out": attr.output(
            mandatory = True,
            doc = "File to write with one fips_packages entry per line.",
        ),
    },
)

def _build_package_list(ctx, srcs, root_file, out, fips_packages = []):
    packages = {pkg: None for pkg in fips_packages}
    src_dir = root_file.dirname + "/src/"
    for src in srcs:
        pkg_src_dir = src.dirname
        if not pkg_src_dir.startswith(src_dir):
            continue
        pkg_name = pkg_src_dir[len(src_dir):]
        packages[pkg_name] = None
    content = "\n".join(sorted(packages.keys())) + "\n"
    ctx.actions.write(out, content)
