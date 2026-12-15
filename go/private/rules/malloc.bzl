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

load("@rules_cc//cc/common:cc_info.bzl", "CcInfo")
load(
    "//go/private/rules:transition.bzl",
    "non_go_transition",
)

def _custom_malloc_impl(ctx):
    malloc = ctx.attr._custom_malloc
    if malloc == None:
        return [CcInfo()]
    return [
        malloc[CcInfo],
        DefaultInfo(runfiles = malloc[DefaultInfo].default_runfiles),
    ]

# Forwards the target of --custom_malloc. Late-bound attributes can't have a
# transition, so go_binary and go_test depend on this through non_go_transition
# instead, which configures the malloc like cdeps.
custom_malloc = rule(
    implementation = _custom_malloc_impl,
    attrs = {
        "_custom_malloc": attr.label(
            default = configuration_field(fragment = "cpp", name = "custom_malloc"),
            providers = [CcInfo],
        ),
    },
    fragments = ["cpp"],
)

MALLOC_ATTRS = {
    "_custom_malloc": attr.label(
        default = "//go/private/rules:custom_malloc",
        providers = [CcInfo],
        cfg = non_go_transition,
    ),
}

def malloc_for_target(ctx):
    """Returns the malloc Target to link into a go_binary or go_test.

    Like cc_binary, executables built with cgo link the target of --custom_malloc
    after all other C/C++ libraries.
    """

    # Attributes with a Starlark transition are lists, even for 1:1 transitions.
    return ctx.attr._custom_malloc[0]
