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

load("@bazel_skylib//lib:unittest.bzl", "analysistest", "asserts")
load("//go:def.bzl", "GoArchive", "GoInfo")

_TAGS = "//go/config:tags"
_GC_GOOPTS = "//go/config:gc_goopts"

def _go_settings_transition_impl(settings, attr):
    return {
        _TAGS: attr.gotags,
        _GC_GOOPTS: settings[_GC_GOOPTS] + attr.gc_goopts,
    }

_go_settings_transition = transition(
    implementation = _go_settings_transition_impl,
    inputs = [_GC_GOOPTS],
    outputs = [_TAGS, _GC_GOOPTS],
)

def _with_go_settings_impl(ctx):
    dep = ctx.attr.dep[0]
    return [
        dep[GoInfo],
        dep[GoArchive],
        DefaultInfo(files = dep[DefaultInfo].files),
    ]

with_go_settings = rule(
    implementation = _with_go_settings_impl,
    doc = """Forwards the Go providers of dep after setting its tags to gotags and appending gc_goopts.""",
    attrs = {
        "dep": attr.label(
            cfg = _go_settings_transition,
            mandatory = True,
            providers = [GoInfo, GoArchive],
        ),
        "gc_goopts": attr.string_list(),
        "gotags": attr.string_list(),
        "_allowlist_function_transition": attr.label(
            default = "@bazel_tools//tools/allowlists/function_transition_allowlist",
        ),
    },
)

def _archive_mode_mismatch_test_impl(ctx):
    env = analysistest.begin(ctx)
    asserts.expect_failure(env, ctx.attr.expected_error)
    return analysistest.end(env)

archive_mode_mismatch_test = analysistest.make(
    _archive_mode_mismatch_test_impl,
    attrs = {
        "expected_error": attr.string(mandatory = True),
    },
    config_settings = {
        str(Label(_TAGS)): ["dropped_tag", "kept_tag"],
    },
    expect_failure = True,
)
