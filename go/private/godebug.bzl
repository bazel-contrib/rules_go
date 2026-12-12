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

GoGodebugInfo = provider(
    doc = "The inputs of the default GODEBUG of Go binaries, see go_sdk.from_file.",
    fields = {
        "go_version": "The language version of the main module, or \"\" if the default GODEBUG isn't set from it.",
        "godebugs": "The godebug directives of the main module, as key=value strings.",
    },
)

def _godebug_defaults_impl(ctx):
    return [GoGodebugInfo(
        go_version = ctx.attr.go_version,
        godebugs = ctx.attr.godebugs,
    )]

godebug_defaults = rule(
    _godebug_defaults_impl,
    attrs = {
        "go_version": attr.string(),
        "godebugs": attr.string_list(),
    },
)

def _go_godebug_defaults_impl(ctx):
    # A target rather than a .bzl file so that a change doesn't invalidate the loading of every
    # package with Go targets, only the link actions.
    ctx.file(
        "BUILD.bazel",
        """\
load("{defs}", "godebug_defaults")

godebug_defaults(
    name = "godebug",
    go_version = {go_version},
    godebugs = {godebugs},
    visibility = ["//visibility:public"],
)
""".format(
            defs = str(Label("//go/private:godebug.bzl")),
            go_version = repr(ctx.attr.go_version),
            godebugs = repr(ctx.attr.godebugs),
        ),
        executable = False,
    )

go_godebug_defaults = repository_rule(
    _go_godebug_defaults_impl,
    attrs = {
        "go_version": attr.string(),
        "godebugs": attr.string_list(),
    },
    doc = "Records the inputs of the default GODEBUG of Go binaries, see go_sdk.from_file.",
)
