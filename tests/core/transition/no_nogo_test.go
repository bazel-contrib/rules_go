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

package no_nogo_test

import (
	"strings"
	"testing"

	"github.com/bazelbuild/rules_go/go/tools/bazel_testing"
)

func TestMain(m *testing.M) {
	bazel_testing.TestMain(m, bazel_testing.Args{
		Main: `
-- BUILD.bazel --
load("@io_bazel_rules_go//go:def.bzl", "go_binary", "go_reset_target")

go_binary(
    name = "tool",
    srcs = ["main.go"],
)

go_reset_target(
    name = "reset_tool",
    dep = ":tool",
)

genrule(
    name = "gen",
    outs = ["gen.txt"],
    cmd = "$(execpath :tool) && $(execpath :reset_tool) && touch $@",
    tools = [
        ":reset_tool",
        ":tool",
    ],
)
-- main.go --
package main

func main() {}
`,
	})
}

// TestGoToolSharesExecConfiguration verifies that, without a registered nogo,
// a Go tool built with go_tool_transition is built in the same configuration
// as a plain exec tool. Any difference forks the configuration of everything
// the tool resolves in it, e.g. the C++ toolchain.
func TestGoToolSharesExecConfiguration(t *testing.T) {
	// Analyze first so that the bazel config call below doesn't fail due to
	// the creation of MODULE.bazel.lock.
	if err := bazel_testing.RunBazel("build", "//:gen", "--nobuild"); err != nil {
		t.Fatalf("bazel build //:gen: %v", err)
	}
	const query = "deps(//:gen) intersect //:tool"
	out, err := bazel_testing.BazelOutput("cquery", query)
	if err != nil {
		t.Fatalf("bazel cquery '%s': %v", query, err)
	}
	var hashes []string
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		_, hash, _ := strings.Cut(line, " (")
		hashes = append(hashes, strings.TrimSuffix(hash, ")"))
	}
	if len(hashes) == 1 {
		return
	}
	diff, err := bazel_testing.BazelOutput(append([]string{"config"}, hashes...)...)
	if err != nil {
		t.Fatalf("bazel config %s: %v", strings.Join(hashes, " "), err)
	}
	t.Errorf("//:tool is built in %d configurations, want 1:\n%s", len(hashes), diff)
}
