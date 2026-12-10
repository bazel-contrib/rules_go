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

package go_sdk_registration_test

import (
	"os"
	"strings"
	"testing"

	"github.com/bazelbuild/rules_go/go/tools/bazel_testing"
)

func TestMain(m *testing.M) {
	bazel_testing.TestMain(m, bazel_testing.Args{
		Main: `
-- BUILD.bazel --
-- sdk_dep/BUILD.bazel --
alias(
    name = "sdk",
    actual = "@sdk_dep__download_0_linux_amd64//:ROOT",
)
-- sdk_dep/MODULE.bazel --
module(name = "sdk_dep")

bazel_dep(name = "rules_go")

go_sdk = use_extension("@rules_go//go:extensions.bzl", "go_sdk")
go_sdk.download(version = "1.21.1")
use_repo(go_sdk, "sdk_dep__download_0_linux_amd64")
`,
		// The root module wraps the host SDK without goos and goarch, which
		// covers the host exec platform.
		ModuleFileSuffix: `
bazel_dep(name = "sdk_dep")
local_path_override(
    module_name = "sdk_dep",
    path = "sdk_dep",
)

use_repo(_host_go_sdk, "go_toolchains")
`,
	})
}

// Substrings of the names of the toolchains the go_sdk extension declares
// for an SDK repository.
const (
	rootSDK = "_main___wrap_0_"
	depSDK  = "_sdk_dep__download_0_"
	// The SDK that rules_go registers for the host platform.
	defaultHostSDK = "_go_default_sdk_"
	// The SDKs that rules_go registers for the common exec platforms other
	// than the host.
	defaultOtherSDKs = "_rules_go__download_0_"
)

func TestDefault(t *testing.T) {
	toolchains := registeredToolchains(t)
	assertRegistered(t, toolchains, rootSDK, true)
	assertRegistered(t, toolchains, depSDK, false)
	assertRegistered(t, toolchains, defaultHostSDK, false)
	assertRegistered(t, toolchains, defaultOtherSDKs, true)
}

// The SDK repositories of a module whose SDKs are not registered must still be
// created, as the module may reference them with use_repo.
func TestNonRootSDKRepoIsCreated(t *testing.T) {
	if err := bazel_testing.RunBazel("query", "@sdk_dep//:sdk"); err != nil {
		t.Fatal(err)
	}
}

func TestLegacyRegisterNonRootSDKs(t *testing.T) {
	origModuleData, err := os.ReadFile("MODULE.bazel")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.WriteFile("MODULE.bazel", origModuleData, 0666); err != nil {
			t.Errorf("error restoring MODULE.bazel: %v", err)
		}
	})
	moduleData := string(origModuleData) + "\n_host_go_sdk.legacy_register_non_root_sdks()\n"
	if err := os.WriteFile("MODULE.bazel", []byte(moduleData), 0666); err != nil {
		t.Fatal(err)
	}

	toolchains := registeredToolchains(t)
	assertRegistered(t, toolchains, rootSDK, true)
	assertRegistered(t, toolchains, depSDK, true)
	assertRegistered(t, toolchains, defaultHostSDK, true)
	assertRegistered(t, toolchains, defaultOtherSDKs, true)
}

func registeredToolchains(t *testing.T) []string {
	t.Helper()
	out, err := bazel_testing.BazelOutput("query", "kind(toolchain, @go_toolchains//:all)")
	if err != nil {
		t.Fatal(err)
	}
	return strings.Fields(string(out))
}

func assertRegistered(t *testing.T, toolchains []string, sdk string, want bool) {
	t.Helper()
	got := false
	for _, toolchain := range toolchains {
		if strings.Contains(toolchain, sdk) {
			got = true
			break
		}
	}
	if got != want {
		t.Errorf("toolchains for %q registered: got %v, want %v; toolchains:\n%s", sdk, got, want, strings.Join(toolchains, "\n"))
	}
}
