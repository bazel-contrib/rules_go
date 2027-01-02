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

load("@io_bazel_rules_go_bazel_features//:features.bzl", "bazel_features")

def nogo_flag(**kwargs):
    """The label_flag in @io_bazel_rules_nogo that selects the nogo binary."""

    # Bazel versions without the scope attribute also don't drop Starlark flags
    # from the exec configuration based on it.
    if bazel_features.rules.label_build_setting_has_scope:
        # The noop nogo set by go_tool_transition has to reach the Go libraries
        # nogo is built from across their cfg = "exec" dependency on nogo.
        kwargs["scope"] = "universal"
    native.label_flag(**kwargs)
