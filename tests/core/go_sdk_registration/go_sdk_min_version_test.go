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

package go_sdk_min_version_test

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/bazelbuild/rules_go/go/tools/bazel_testing"
)

// The SDK versions requested by the dependencies don't have to exist as the
// test never fetches the SDKs.
const newDepModule = `
bazel_dep(name = "new_dep")
local_path_override(
    module_name = "new_dep",
    path = "new_dep",
)
`

func TestMain(m *testing.M) {
	bazel_testing.TestMain(m, bazel_testing.Args{
		Main: `
-- BUILD.bazel --
-- old_dep/BUILD.bazel --
-- old_dep/MODULE.bazel --
module(name = "old_dep")

bazel_dep(name = "rules_go")

go_sdk = use_extension("@rules_go//go:extensions.bzl", "go_sdk")
go_sdk.download(version = "1.21.1")
-- new_dep/BUILD.bazel --
-- new_dep/go.mod --
module example.com/new_dep

go 1.99

toolchain go1.100.0
-- new_dep/MODULE.bazel --
module(name = "new_dep")

bazel_dep(name = "rules_go")

go_sdk = use_extension("@rules_go//go:extensions.bzl", "go_sdk")
go_sdk.from_file(go_mod = "//:go.mod")
`,
		// The root module doesn't register an SDK.
		SkipHostGoSDK: true,
		ModuleFileSuffix: `
bazel_dep(name = "old_dep")
local_path_override(
    module_name = "old_dep",
    path = "old_dep",
)
` + newDepModule + `
go_sdk = use_extension("@io_bazel_rules_go//go:extensions.bzl", "go_sdk")
use_repo(go_sdk, "go_toolchains")
`,
	})
}

// Substrings of the names of the targets the go_sdk extension declares for an
// SDK repository.
const (
	oldDepSDK = "_old_dep__download_0_"
	newDepSDK = "_new_dep__download_0_"
	// The SDK that rules_go registers for the host platform.
	defaultHostSDK = "_go_default_sdk_"
	// The SDKs that rules_go registers for the common exec platforms other
	// than the host.
	defaultOtherSDKs = "_rules_go__download_0_"
)

func TestDefault(t *testing.T) {
	toolchains := registeredToolchains(t)
	assertRegistered(t, toolchains, defaultHostSDK, true)
	assertRegistered(t, toolchains, defaultOtherSDKs, true)
	assertRegistered(t, toolchains, oldDepSDK, false)
	assertRegistered(t, toolchains, newDepSDK, false)

	// new_dep requests "go 1.99", which is first released as 1.99.0. Its
	// toolchain directive doesn't count.
	versions := sdkVersions(t)
	for _, sdk := range []string{defaultHostSDK, defaultOtherSDKs} {
		if got := versionOf(t, versions, sdk); got != "1.99.0" {
			t.Errorf("version of %s: got %q, want %q", sdk, got, "1.99.0")
		}
	}
}

func TestLowerVersionOnly(t *testing.T) {
	restore := editModuleFile(t, legacyModuleFile)
	legacyVersion := versionOf(t, sdkVersions(t), defaultHostSDK)
	restore()
	if legacyVersion == "1.21.1" || legacyVersion == "1.99.0" {
		t.Fatalf("version of %s with legacy registration: got %q, want rules_go's own version", defaultHostSDK, legacyVersion)
	}

	// Without new_dep, only old_dep requests a version, which is lower than
	// rules_go's own one.
	editModuleFile(t, func(m string) string {
		return strings.Replace(m, newDepModule, "", 1)
	})
	if got := versionOf(t, sdkVersions(t), defaultHostSDK); got != legacyVersion {
		t.Errorf("version of %s: got %q, want rules_go's own version %q", defaultHostSDK, got, legacyVersion)
	}
}

func TestLegacySDKRegistration(t *testing.T) {
	editModuleFile(t, legacyModuleFile)
	toolchains := registeredToolchains(t)
	assertRegistered(t, toolchains, defaultHostSDK, true)
	assertRegistered(t, toolchains, defaultOtherSDKs, true)
	assertRegistered(t, toolchains, oldDepSDK, true)
	// The legacy registration uses the toolchain directive.
	if got := versionOf(t, sdkVersions(t), newDepSDK); got != "1.100.0" {
		t.Errorf("version of %s: got %q, want %q", newDepSDK, got, "1.100.0")
	}
}

func legacyModuleFile(m string) string {
	return m + "\ngo_sdk.legacy_sdk_registration()\n"
}

// editModuleFile changes the MODULE.bazel file with edit until the returned
// function is called or the test ends.
func editModuleFile(t *testing.T, edit func(string) string) (restore func()) {
	t.Helper()
	orig, err := os.ReadFile("MODULE.bazel")
	if err != nil {
		t.Fatal(err)
	}
	restored := false
	restore = func() {
		if restored {
			return
		}
		restored = true
		if err := os.WriteFile("MODULE.bazel", orig, 0666); err != nil {
			t.Errorf("error restoring MODULE.bazel: %v", err)
		}
	}
	t.Cleanup(restore)
	if err := os.WriteFile("MODULE.bazel", []byte(edit(string(orig))), 0666); err != nil {
		t.Fatal(err)
	}
	return restore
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

var patchVersionSettingRe = regexp.MustCompile(`(?s)name = "([^"]+)_match_patch_version".*?sdk_version": "([^"]*)"`)

// sdkVersions returns the SDK versions of the toolchains in @go_toolchains by
// the names of their config_setting targets.
func sdkVersions(t *testing.T) map[string]string {
	t.Helper()
	out, err := bazel_testing.BazelOutput("query", "--output=build", `attr(name, "_match_patch_version$", kind(config_setting, @go_toolchains//:all))`)
	if err != nil {
		t.Fatal(err)
	}
	versions := map[string]string{}
	for _, m := range patchVersionSettingRe.FindAllStringSubmatch(string(out), -1) {
		versions[m[1]] = m[2]
	}
	if len(versions) == 0 {
		t.Fatalf("no SDK versions found in:\n%s", out)
	}
	return versions
}

// versionOf returns the version of the toolchains of the given SDK, which must
// all have the same version.
func versionOf(t *testing.T, versions map[string]string, sdk string) string {
	t.Helper()
	version := ""
	for name, v := range versions {
		if !strings.Contains(name+"_", sdk) {
			continue
		}
		if version != "" && version != v {
			t.Fatalf("toolchains of %s have different versions: %v", sdk, versions)
		}
		version = v
	}
	if version == "" {
		t.Fatalf("no toolchains of %s found: %v", sdk, versions)
	}
	return version
}
