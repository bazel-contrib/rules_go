// Copyright 2026 The Bazel Authors. All rights reserved.
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//    http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

package repo_mapping_test

import (
	"encoding/json"
	"path"
	"strings"
	"testing"

	"github.com/bazelbuild/rules_go/go/tools/bazel_testing"
)

// The checks module refers to itself by the name that rules_go uses for itself,
// so the label its extension registers means //:default_nogo of checks in checks
// and the no-op nogo in rules_go. A WORKSPACE file can do the same with the
// repo_mapping attribute.
func TestMain(m *testing.M) {
	bazel_testing.TestMain(m, bazel_testing.Args{
		Main: `
-- BUILD.bazel --
load("@io_bazel_rules_go//go:def.bzl", "go_library")

go_library(
    name = "lib",
    srcs = ["lib.go"],
    importpath = "example.com/lib",
)

-- lib.go --
package lib

-- checks/MODULE.bazel --
module(name = "checks", repo_name = "io_bazel_rules_go")

bazel_dep(name = "rules_go", repo_name = "real_rules_go")

-- checks/BUILD.bazel --
load("@real_rules_go//go:def.bzl", "nogo")

nogo(
    name = "default_nogo",
    vet = True,
    visibility = ["//visibility:public"],
)

-- checks/extensions.bzl --
load("@real_rules_go//go/private:nogo.bzl", "go_register_nogo")

def _register_impl(_ctx):
    go_register_nogo(
        name = "registered_nogo",
        nogo = "@io_bazel_rules_go//:default_nogo",
    )

register = module_extension(implementation = _register_impl)
`,
		ModuleFileSuffix: `
bazel_dep(name = "checks")
local_path_override(
    module_name = "checks",
    path = "checks",
)

register = use_extension("@checks//:extensions.bzl", "register")
use_repo(register, "registered_nogo")

go_sdk = use_extension("@io_bazel_rules_go//go:extensions.bzl", "go_sdk")
override_repo(go_sdk, io_bazel_rules_nogo = "registered_nogo")
`,
	})
}

func TestRegisteredNogoRuns(t *testing.T) {
	out, err := bazel_testing.BazelOutput("aquery", "--output=jsonproto", "mnemonic(RunNogo, //:lib)")
	if err != nil {
		t.Fatal(err)
	}
	var parsed struct {
		Actions []struct {
			Arguments []string `json:"arguments"`
		} `json:"actions"`
	}
	if err := json.Unmarshal(out, &parsed); err != nil {
		t.Fatalf("decoding the aquery output: %v\n%s", err, out)
	}
	if len(parsed.Actions) != 1 {
		t.Fatalf("got %d RunNogo actions for //:lib, want 1", len(parsed.Actions))
	}
	for _, arg := range parsed.Actions[0].Arguments {
		if strings.Contains(arg, "/external/checks") && strings.HasPrefix(path.Base(arg), "default_nogo") {
			return
		}
	}
	t.Errorf("RunNogo doesn't run the nogo of the checks module: %q", parsed.Actions[0].Arguments)
}
