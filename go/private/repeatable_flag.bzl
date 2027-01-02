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

"""A string list flag whose command line values are not split at commas."""

load("@bazel_skylib//rules:common_settings.bzl", "BuildSettingInfo")

# Same as repeatable_string_flag in bazel_skylib 1.9.0 and later. rules_go
# still supports older versions, which only have string_list_flag.
repeatable_string_flag = rule(
    implementation = lambda ctx: BuildSettingInfo(value = ctx.build_setting_value),
    build_setting = config.string_list(flag = True, repeatable = True),
)
