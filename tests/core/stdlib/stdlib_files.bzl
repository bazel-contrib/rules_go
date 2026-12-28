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

load("//go/private:providers.bzl", "GoStdLib")

def _force_rebuild_transition_impl(settings, attr):
    return {
        "//go/config:race": True,
        "//command_line_option:linkopt": settings["//command_line_option:linkopt"] + [
            # Checked by ldflags_test.
            "-Lstdlib_test_dir",
            # The go command only allows this one through CGO_LDFLAGS_ALLOW, and
            # the builder puts a placeholder in front of the path.
            "-iquotestdlib_test_quote_dir",
            "-Lbazel-out/stdlib_test_output_dir",
        ],
    }

force_rebuild_transition = transition(
    implementation = _force_rebuild_transition_impl,
    inputs = [
        "//command_line_option:linkopt",
        "//go/config:race",
    ],
    outputs = [
        "//command_line_option:linkopt",
        "//go/config:race",
    ],
)

def _stdlib_files_impl(ctx):
    # When an outgoing transition (aka split transition) is used,
    # ctx.attr._stdlib is a list of Target.
    stdlib = ctx.attr._stdlib[0][GoStdLib]
    libs = stdlib.libs
    runfiles = ctx.runfiles(transitive_files = libs)
    return [DefaultInfo(
        files = depset([stdlib._list_json], transitive = [libs]),
        runfiles = runfiles,
    )]

stdlib_files = rule(
    implementation = _stdlib_files_impl,
    attrs = {
        "_stdlib": attr.label(
            default = "@io_bazel_rules_go//:stdlib",
            providers = [GoStdLib],
            cfg = force_rebuild_transition,
        ),
        "_allowlist_function_transition": attr.label(
            default = "@bazel_tools//tools/allowlists/function_transition_allowlist",
        ),
    },
)
