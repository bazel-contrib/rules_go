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
    doc = "The main module of Go binaries, from which their default GODEBUG is derived, see go_sdk.from_file.",
    fields = {
        "main_module_file": "The go.mod or go.work file of the main module, or None if there is none.",
    },
)

def _godebug_defaults_impl(ctx):
    return [GoGodebugInfo(main_module_file = ctx.file.main_module_file)]

godebug_defaults = rule(
    _godebug_defaults_impl,
    attrs = {
        "main_module_file": attr.label(allow_single_file = True),
    },
)

def _go_godebug_defaults_impl(ctx):
    # A copy of the file rather than a reference to it, so that its package doesn't have to export
    # it. The go command of the SDK that links a binary interprets it, rules_go doesn't.
    main_module_file = None
    if ctx.attr.main_module_file:
        main_module_file = ctx.attr.main_module_file.name
        ctx.file(main_module_file, ctx.read(ctx.attr.main_module_file), executable = False)

    # A target rather than a .bzl file so that a change doesn't invalidate the loading of every
    # package with Go targets, only the link actions.
    ctx.file(
        "BUILD.bazel",
        """\
load("{defs}", "godebug_defaults")

godebug_defaults(
    name = "godebug",
    main_module_file = {main_module_file},
    visibility = ["//visibility:public"],
)
""".format(
            defs = str(Label("//go/private:godebug.bzl")),
            main_module_file = repr(main_module_file),
        ),
        executable = False,
    )

go_godebug_defaults = repository_rule(
    _go_godebug_defaults_impl,
    attrs = {
        "main_module_file": attr.label(
            doc = "The go.mod or go.work file of the main module.",
        ),
    },
    doc = "Records the main module of Go binaries, from which their default GODEBUG is derived, see go_sdk.from_file.",
)
