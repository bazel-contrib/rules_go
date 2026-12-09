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

package tagsnarrowing_test

import (
	"encoding/json"
	"os"
	"path"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/bazelbuild/rules_go/go/tools/bazel_testing"
)

func TestMain(m *testing.M) {
	bazel_testing.TestMain(m, bazel_testing.Args{
		Main: `
-- BUILD.bazel --
load("@io_bazel_rules_go//go:def.bzl", "go_binary", "go_library")

go_library(
    name = "insensitive",
    srcs = ["insensitive.go"],
    importpath = "example.com/insensitive",
)

go_library(
    name = "sensitive",
    srcs = [
        "sensitive_foo.go",
        "sensitive_nofoo.go",
    ],
    importpath = "example.com/sensitive",
)

DEPS = [
    ":insensitive",
    ":sensitive",
]

go_binary(
    name = "bin_foo",
    srcs = ["main.go"],
    gotags = [
        "foo",
        "bar",
    ],
    deps = DEPS,
)

go_binary(
    name = "bin_bar",
    srcs = ["main.go"],
    gotags = ["bar"],
    deps = DEPS,
)

go_binary(
    name = "bin_baz",
    srcs = ["main.go"],
    gotags = ["baz"],
    deps = DEPS,
)

go_binary(
    name = "bin_plain",
    srcs = ["main.go"],
    deps = DEPS,
)

-- insensitive.go --
package insensitive

func Name() string { return "insensitive" }

-- sensitive_foo.go --
//go:build foo

package sensitive

const Foo = true

-- sensitive_nofoo.go --
//go:build !foo

package sensitive

const Foo = false

-- main.go --
package main

import (
	"fmt"

	"example.com/insensitive"
	"example.com/sensitive"
)

func main() {
	fmt.Println(insensitive.Name(), sensitive.Foo)
}
`,
	})
}

// narrow enables the feature under test.
const narrow = "--@io_bazel_rules_go//go/config:narrow_compile_tags"

func TestTagSensitiveFileSelection(t *testing.T) {
	for _, flags := range [][]string{nil, {narrow}} {
		for target, want := range map[string]string{
			"//:bin_foo":   "insensitive true",
			"//:bin_bar":   "insensitive false",
			"//:bin_plain": "insensitive false",
		} {
			args := append([]string{"run"}, flags...)
			out, err := bazel_testing.BazelOutput(append(args, target)...)
			if err != nil {
				t.Fatalf("bazel run %v %s: %v", flags, target, err)
			}
			if got := strings.TrimSpace(string(out)); got != want {
				t.Errorf("%s with flags %v printed %q, want %q", target, flags, got, want)
			}
		}
	}
}

func TestDisabledByDefault(t *testing.T) {
	if actions := aquery(t, `outputs(".*[.]tags", deps(//:bin_foo) + deps(//:bin_plain))`); len(actions) != 0 {
		t.Errorf("got %d actions producing tags files, want none", len(actions))
	}
	actions := aquery(t, `mnemonic("GoCompilePkg", outputs(".*/insensitive[.]a", deps(//:bin_foo)))`)
	if len(actions) != 1 {
		t.Fatalf("got %d GoCompilePkg actions, want 1", len(actions))
	}
	args := actions[0].args
	if slices.Contains(args, "-tagsfile") {
		t.Errorf("compile action has -tagsfile: %v", args)
	}
	if i := slices.Index(args, "-tags"); i < 0 || i+1 >= len(args) || args[i+1] != "bar,foo" {
		t.Errorf("compile action doesn't have -tags bar,foo: %v", args)
	}
}

func TestCompileCommandLineIndependentOfIrrelevantTags(t *testing.T) {
	actions := aquery(t, `mnemonic("GoCompilePkg", outputs(".*/insensitive[.]a", deps(//:bin_foo) + deps(//:bin_bar) + deps(//:bin_baz) + deps(//:bin_plain)))`, narrow, "--experimental_output_paths=strip")
	if len(actions) != 4 {
		t.Fatalf("got %d GoCompilePkg actions, want 4", len(actions))
	}
	for _, action := range actions {
		if slices.Contains(action.args, "-tags") {
			t.Errorf("compile action has -tags: %v", action.args)
		}
		if !slices.Contains(action.args, "-tagsfile") {
			t.Errorf("compile action has no -tagsfile: %v", action.args)
		}
	}
	// The tags only enter the action through the content of the tags file,
	// so the path-mapped command lines are identical.
	for _, action := range actions[1:] {
		if !reflect.DeepEqual(action.args, actions[0].args) {
			t.Errorf("path-mapped compile actions differ:\n%v\n%v", actions[0].args, action.args)
		}
	}
}

func TestNoFilterTagsActionWithoutTags(t *testing.T) {
	if actions := aquery(t, `mnemonic("GoFilterTags", deps(//:bin_plain))`, narrow); len(actions) != 0 {
		t.Errorf("got %d GoFilterTags actions without tags, want none", len(actions))
	}
	if actions := aquery(t, `mnemonic("GoFilterTags", deps(//:bin_bar))`, narrow); len(actions) == 0 {
		t.Errorf("got no GoFilterTags actions with tags")
	}
}

func TestTagsFileContents(t *testing.T) {
	if err := bazel_testing.RunBazel("build", narrow, "//:bin_foo", "//:bin_bar", "//:bin_baz", "//:bin_plain"); err != nil {
		t.Fatal(err)
	}
	out, err := bazel_testing.BazelOutput("info", narrow, "execution_root")
	if err != nil {
		t.Fatal(err)
	}
	execRoot := strings.TrimSpace(string(out))
	for _, tc := range []struct {
		binary, lib, want string
	}{
		{"bin_foo", "sensitive", "foo\n"},
		{"bin_bar", "sensitive", ""},
		{"bin_foo", "insensitive", ""},
		{"bin_baz", "insensitive", ""},
		{"bin_plain", "insensitive", ""},
	} {
		actions := aquery(t, `outputs(".*/`+tc.lib+`[.]tags", deps(//:`+tc.binary+`))`, narrow)
		if len(actions) != 1 || len(actions[0].outputs) != 1 {
			t.Fatalf("got %d actions producing the tags file of %s in %s, want 1 with a single output", len(actions), tc.lib, tc.binary)
		}
		content, err := os.ReadFile(filepath.Join(execRoot, filepath.FromSlash(actions[0].outputs[0])))
		if err != nil {
			t.Fatal(err)
		}
		if got := string(content); got != tc.want {
			t.Errorf("got tags %q for %s in %s, want %q", got, tc.lib, tc.binary, tc.want)
		}
	}
}

type action struct {
	args    []string
	outputs []string
}

// aquery returns the arguments and output paths of all actions matching the
// given aquery expression.
func aquery(t *testing.T, query string, extraFlags ...string) []action {
	t.Helper()
	cmd := []string{
		"aquery",
		"--include_commandline",
		"--include_param_files",
		"--output=jsonproto",
	}
	cmd = append(cmd, extraFlags...)
	cmd = append(cmd, query)
	out, err := bazel_testing.BazelOutput(cmd...)
	if err != nil {
		t.Fatalf("bazel aquery %s: %v", query, err)
	}
	var parsed struct {
		Actions []struct {
			Arguments []string `json:"arguments"`
			OutputIds []int    `json:"outputIds"`
		} `json:"actions"`
		Artifacts []struct {
			ID             int `json:"id"`
			PathFragmentID int `json:"pathFragmentId"`
		} `json:"artifacts"`
		PathFragments []struct {
			ID       int    `json:"id"`
			Label    string `json:"label"`
			ParentID int    `json:"parentId"`
		} `json:"pathFragments"`
	}
	if err := json.Unmarshal(out, &parsed); err != nil {
		t.Fatalf("failed to decode aquery output: %v\n%s", err, out)
	}
	type fragment struct {
		label  string
		parent int
	}
	fragments := make(map[int]fragment)
	for _, f := range parsed.PathFragments {
		fragments[f.ID] = fragment{f.Label, f.ParentID}
	}
	artifactPaths := make(map[int]string)
	for _, a := range parsed.Artifacts {
		var segments []string
		for id := a.PathFragmentID; id != 0; id = fragments[id].parent {
			segments = append([]string{fragments[id].label}, segments...)
		}
		artifactPaths[a.ID] = path.Join(segments...)
	}
	var actions []action
	for _, a := range parsed.Actions {
		var outputs []string
		for _, id := range a.OutputIds {
			outputs = append(outputs, artifactPaths[id])
		}
		actions = append(actions, action{args: a.Arguments, outputs: outputs})
	}
	return actions
}
