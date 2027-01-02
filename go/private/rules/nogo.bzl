# Copyright 2018 The Bazel Authors. All rights reserved.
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

load(
    "//go/private:common.bzl",
    "GO_TOOLCHAIN_LABEL",
)
load(
    "//go/private:context.bzl",
    "go_context",
    "go_rule",
    "maybe_needs_cc_toolchain",
    "new_go_info",
)
load(
    "//go/private:providers.bzl",
    "EXPORT_PATH",
    "GoArchive",
)
load(
    "//go/private/rules:transition.bzl",
    "go_tool_transition",
)

def _nogo_impl(ctx):
    analyzer_deps = ctx.attr.deps + ctx.attr.analyzer_suites.keys()
    if not analyzer_deps:
        # If there aren't any analyzers to run, don't generate a binary.
        # go_context will check for this condition.
        return None

    # Generate the source for the nogo binary.
    analyzer_archives = [dep[GoArchive] for dep in analyzer_deps]
    if ctx.attr.analyzer_suites:
        archives_by_importpath = {}
        for archive in analyzer_archives:
            data = archive.data
            previous = archives_by_importpath.get(data.importpath)
            if previous != None and previous != data.file:
                fail("nogo analyzer import path {} has conflicting archives: {} and {}".format(
                    data.importpath,
                    previous.owner,
                    data.file.owner,
                ))
            archives_by_importpath[data.importpath] = data.file
    go = go_context(
        ctx,
        maybe_needs_cc_toolchain = maybe_needs_cc_toolchain(ctx.attr, go_infos = analyzer_deps),
    )
    nogo_main = go.declare_file(go, path = "nogo_main.go")
    nogo_args = ctx.actions.args()
    nogo_args.add("gennogomain")
    nogo_args.add("-output", nogo_main)
    if ctx.attr.debug:
        nogo_args.add("-debug")
    nogo_inputs = []
    analyzer_importpaths = [dep[GoArchive].data.importpath for dep in ctx.attr.deps]
    nogo_args.add_all(analyzer_importpaths, before_each = "-analyzer_importpath")
    suite_imports = [
        "{}={}".format(dep[GoArchive].data.importpath, symbol)
        for dep, symbol in ctx.attr.analyzer_suites.items()
    ]
    nogo_args.add_all(suite_imports, before_each = "-analyzer_suite")
    if ctx.file.config:
        nogo_args.add("-config", ctx.file.config)
        nogo_inputs.append(ctx.file.config)
    ctx.actions.run(
        inputs = nogo_inputs,
        outputs = [nogo_main],
        mnemonic = "GoGenNogo",
        executable = go.toolchain._builder,
        toolchain = GO_TOOLCHAIN_LABEL,
        arguments = [nogo_args],
    )

    # Compile the nogo binary itself.
    nogo_info = new_go_info(
        go,
        struct(
            embed = [ctx.attr._nogo_srcs],
            deps = analyzer_archives + [dep[GoArchive] for dep in ctx.attr._diff_deps],
        ),
        generated_srcs = [nogo_main],
        name = go.label.name + "~nogo",
        importpath = "nogomain",
        pathtype = EXPORT_PATH,
        is_main = True,
        coverage_instrumented = False,
    )
    _, executable, runfiles = go.binary(
        go,
        name = ctx.label.name,
        source = nogo_info,
    )
    return [DefaultInfo(
        files = depset([executable]),
        runfiles = runfiles,
        executable = executable,
    )]

_nogo = go_rule(
    implementation = _nogo_impl,
    attrs = {
        "deps": attr.label_list(
            providers = [GoArchive],
        ),
        "analyzer_suites": attr.label_keyed_string_dict(providers = [GoArchive]),
        "config": attr.label(
            allow_single_file = True,
        ),
        "debug": attr.bool(
            default = False,
        ),
        "_nogo_srcs": attr.label(
            default = "//go/tools/builders:nogo_srcs",
        ),
        "_go_context_data": attr.label(default = "//:go_context_data"),
        "_go_config": attr.label(default = "//:go_config"),
        "_diff_deps": attr.label_list(default = [
            "@com_github_aymanbagabas_go_udiff//:go_default_library",
        ]),
        "_stdlib": attr.label(default = "//:stdlib"),
        "_allowlist_function_transition": attr.label(
            default = "@bazel_tools//tools/allowlists/function_transition_allowlist",
        ),
    },
    cfg = go_tool_transition,
)

def nogo(name, visibility = None, **kwargs):
    actual_name = "%s_actual" % name

    # With --use_top_level_targets_for_symlinks, which is enabled by default in
    # Bazel 6.0.0, self-transitioning top-level targets prevent the bazel-bin
    # convenience symlink from being created. Since nogo targets are of this
    # type, their presence would trigger this behavior. Work around this by
    # excluding them from wildcards - they are still transitively built as a
    # tool dependency of every Go target.
    #
    # The alias needs the tag too: a wildcard that matches it builds the nogo
    # binary anyway, in a configuration derived from the target configuration
    # rather than the exec configuration Go targets build it in.
    kwargs.setdefault("tags", [])
    if "manual" not in kwargs["tags"]:
        kwargs["tags"].append("manual")

    native.alias(
        name = name,
        actual = select({
            str(Label("//go/private:nogo_active")): actual_name,
            "//conditions:default": Label("//:default_nogo"),
        }),
        tags = kwargs["tags"],
        visibility = visibility,
    )

    _nogo(
        name = actual_name,
        visibility = visibility,
        **kwargs
    )

def nogo_wrapper(**kwargs):
    if kwargs.get("vet"):
        kwargs["deps"] = kwargs.get("deps", []) + [
            Label("@org_golang_x_tools//go/analysis/passes/atomic:go_default_library"),
            Label("@org_golang_x_tools//go/analysis/passes/bools:go_default_library"),
            Label("@org_golang_x_tools//go/analysis/passes/buildtag:go_default_library"),
            Label("@org_golang_x_tools//go/analysis/passes/nilfunc:go_default_library"),
            Label("@org_golang_x_tools//go/analysis/passes/printf:go_default_library"),
        ]
        kwargs = {k: v for k, v in kwargs.items() if k != "vet"}
    nogo(**kwargs)
