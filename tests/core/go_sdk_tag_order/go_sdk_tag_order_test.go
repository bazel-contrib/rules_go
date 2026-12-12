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

package go_sdk_tag_order_test

import (
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/bazelbuild/rules_go/go/tools/bazel_testing"
)

func TestMain(m *testing.M) {
	bazel_testing.TestMain(m, bazel_testing.Args{
		Main: `
-- BUILD.bazel --
-- go.mod --
module example.com/tag_order

go 1.22.0
`,
		ModuleFileSuffix: `
go_sdk = use_extension("@io_bazel_rules_go//go:extensions.bzl", "go_sdk")
go_sdk.download(version = "1.21.1")
go_sdk.from_file(go_mod = "//:go.mod")
use_repo(go_sdk, "go_toolchains")
`,
	})
}

// Matches the index and SDK repository at the start of the toolchain names
// that the go_sdk extension declares in @go_toolchains.
var toolchainRe = regexp.MustCompile(`//:_(\d+)_(main___download_\d)_`)

// The from_file tag gets the first index of the download tags.
const fromFileSDK, downloadSDK = "main___download_0", "main___download_1"

func TestTagOrder(t *testing.T) {
	if major, minor := bazel_testing.BazelVersion(); major < 9 || major == 9 && minor < 2 {
		// Without module_ctx.tag_sort_key, from_file tags are registered before
		// download tags.
		assertOrder(t, fromFileSDK, downloadSDK)
	} else {
		assertOrder(t, downloadSDK, fromFileSDK)
	}
}

func TestLegacySDKRegistration(t *testing.T) {
	origModuleData, err := os.ReadFile("MODULE.bazel")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.WriteFile("MODULE.bazel", origModuleData, 0666); err != nil {
			t.Errorf("error restoring MODULE.bazel: %v", err)
		}
	})
	moduleData := string(origModuleData) + "\ngo_sdk.legacy_sdk_registration()\n"
	if err := os.WriteFile("MODULE.bazel", []byte(moduleData), 0666); err != nil {
		t.Fatal(err)
	}

	assertOrder(t, fromFileSDK, downloadSDK)
}

// assertOrder checks that all toolchains of the SDK first are registered before
// those of the SDK second.
func assertOrder(t *testing.T, first, second string) {
	t.Helper()
	out, err := bazel_testing.BazelOutput("query", "kind(toolchain, @go_toolchains//:all)")
	if err != nil {
		t.Fatal(err)
	}
	indices := map[string][]int{}
	for _, toolchain := range strings.Fields(string(out)) {
		m := toolchainRe.FindStringSubmatch(toolchain)
		if m == nil {
			continue
		}
		index, err := strconv.Atoi(m[1])
		if err != nil {
			t.Fatal(err)
		}
		indices[m[2]] = append(indices[m[2]], index)
	}
	if len(indices[first]) == 0 || len(indices[second]) == 0 {
		t.Fatalf("toolchains of %s and %s not found in:\n%s", first, second, out)
	}
	if slices.Max(indices[first]) >= slices.Min(indices[second]) {
		t.Errorf("want all toolchains of %s registered before those of %s, got indices %v and %v", first, second, indices[first], indices[second])
	}
}
