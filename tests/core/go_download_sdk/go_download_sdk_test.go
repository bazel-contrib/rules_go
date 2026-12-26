// Copyright 2019 The Bazel Authors. All rights reserved.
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

package go_download_sdk_test

import (
	"bytes"
	"debug/buildinfo"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/bazelbuild/rules_go/go/tools/bazel_testing"
)

func TestMain(m *testing.M) {
	bazel_testing.TestMain(m, bazel_testing.Args{
		Main: `
-- BUILD.bazel --
load("@io_bazel_rules_go//go:def.bzl", "go_test")

go_test(
    name = "version_test",
    srcs = ["version_test.go"],
)

go_test(
    name = "patch_test",
    srcs = ["patch_test.go"],
)

go_test(
    name = "fips_test",
    srcs = ["fips_test.go"],
)

go_test(
    name = "fips_godebug_x_def_test",
    srcs = ["fips_godebug_x_def_test.go"],
    x_defs = {"runtime.godebugDefault": "panicnil=1"},
)

go_test(
    name = "fips_godebug_gc_linkopts_test",
    srcs = ["fips_godebug_x_def_test.go"],
    gc_linkopts = ["-X", "runtime.godebugDefault=panicnil=1"],
)

-- version_test.go --
package version_test

import (
	"flag"
	"runtime"
	"testing"
)

var want = flag.String("version", "", "")

func Test(t *testing.T) {
	if v := runtime.Version(); v != *want {
		t.Errorf("got version %q; want %q", v, *want)
	}
}
-- patch_test.go --
package version_test

import (
	"os"
	"testing"
)

func Test(t *testing.T) {
	if v := os.SayHello; v != "Hello"{
		t.Errorf("got version %q; want \"Hello\"", v)
	}
}
-- fips_test.go --
package fips_test

import (
	"crypto/fips140"
	"testing"
)

func Test(t *testing.T) {
	if !fips140.Enabled() {
		t.Error("crypto/fips140.Enabled() is false; want true under a GOFIPS140 build")
	}
}
-- fips_godebug_x_def_test.go --
package fips_test

import (
	"crypto/fips140"
	"testing"
)

// The target sets runtime.godebugDefault to panicnil=1 through x_defs or
// gc_linkopts. That setting and fips140=on must both apply.
func Test(t *testing.T) {
	if !fips140.Enabled() {
		t.Error("crypto/fips140.Enabled() is false; want true under a GOFIPS140 build")
	}
	defer func() {
		if r := recover(); r != nil {
			t.Errorf("recover() = %v; want nil under panicnil=1", r)
		}
	}()
	panic(nil)
}
`,
	})
}

func Test(t *testing.T) {
	for _, test := range []struct {
		desc, rule       string
		optToWantVersion map[string]string
		fetchOnly        string
	}{
		{
			desc: "version",
			rule: `
go_sdk.download(
    name = "go_sdk",
    version = "1.20",
)
`,
			optToWantVersion: map[string]string{"": "go1.20"},
		},
		{
			desc: "custom_archives",
			rule: `
go_sdk.download(
    name = "go_sdk",
    sdks = {
        "darwin_amd64": ["go1.20.darwin-amd64.tar.gz", "777025500f62d14bb5a4923072cd97431887961d24de08433a60c2fe1120531d"],
        "darwin_arm64": ["go1.20.darwin-arm64.tar.gz", "32864d6fe888714ca7b421b5997269c7f6349d7e2675c3a399133e521787608b"],
        "linux_amd64": ["go1.20.linux-amd64.tar.gz", "5a9ebcc65c1cce56e0d2dc616aff4c4cedcfbda8cc6f0288cc08cda3b18dcbf1"],
        "windows_amd64": ["go1.20.windows-amd64.zip", "e8f6d8bbcf3df58d2ba29818e13b04c2e42ba2e4d90d580720b21c34d10bbf68"],
    },
)
`,
			optToWantVersion: map[string]string{"": "go1.20"},
		},
		{
			// Verifies that GOPROXY-style mirrors that serve the Go toolchain via the
			// golang.org/toolchain module layout can be used as the SDK source. Unlike
			// the go.dev/dl layout, each per-platform archive has a distinct top-level
			// directory that includes the version and target triple, so a single
			// strip_prefix string is not expressive enough.
			desc: "strip_prefixes_goproxy_layout",
			rule: `
load("@io_bazel_rules_go//go:deps.bzl", "go_download_sdk")

go_download_sdk(
    name = "go_sdk",
    urls = ["https://proxy.golang.org/golang.org/toolchain/@v/{}"],
    sdks = {
        "darwin_amd64":  ("v0.0.1-go1.22.5.darwin-amd64.zip",  "3c17b1ee6d6840157fb8fb2eb9bc48278b99b3f22c57929700ef5c6c757256ad"),
        "darwin_arm64":  ("v0.0.1-go1.22.5.darwin-arm64.zip",  "ebf537a1e8942b5939864e55e38d8885995682da4f04b392cf1017f649f46557"),
        "linux_amd64":   ("v0.0.1-go1.22.5.linux-amd64.zip",   "0eb73889fac3ef46a759ca3f8079a7ff656158ee6aedfe127221101824001a77"),
        "linux_arm64":   ("v0.0.1-go1.22.5.linux-arm64.zip",   "2c4a947f05fdbdfc38bffe548309ab737bf32b4851aca6986625a5a1840381bb"),
        "windows_amd64": ("v0.0.1-go1.22.5.windows-amd64.zip", "45a9ef35178c02c0f77d0fcb77960f7afde532332f12344f822166f21820d02d"),
    },
    strip_prefixes = {
        "darwin_amd64":  "golang.org/toolchain@v0.0.1-go1.22.5.darwin-amd64",
        "darwin_arm64":  "golang.org/toolchain@v0.0.1-go1.22.5.darwin-arm64",
        "linux_amd64":   "golang.org/toolchain@v0.0.1-go1.22.5.linux-amd64",
        "linux_arm64":   "golang.org/toolchain@v0.0.1-go1.22.5.linux-arm64",
        "windows_amd64": "golang.org/toolchain@v0.0.1-go1.22.5.windows-amd64",
    },
)
`,
			optToWantVersion: map[string]string{"": "go1.22.5"},
		},
		{
			desc: "multiple_sdks",
			rule: `
go_sdk.download(
    name = "go_sdk",
    version = "1.20",
)
go_sdk.download(
    name = "go_sdk_1_21_0",
    version = "1.21.0",
)
go_sdk.download(
    name = "go_sdk_1_21_1",
    version = "1.21.1",
)
`,
			optToWantVersion: map[string]string{
				"": "go1.20",
				"--@io_bazel_rules_go//go/toolchain:sdk_version=remote": "go1.20",
				"--@io_bazel_rules_go//go/toolchain:sdk_version=1":      "go1.20",
				"--@io_bazel_rules_go//go/toolchain:sdk_version=1.21":   "go1.21.0",
				"--@io_bazel_rules_go//go/toolchain:sdk_version=1.21.0": "go1.21.0",
				"--@io_bazel_rules_go//go/toolchain:sdk_version=1.21.1": "go1.21.1",
			},
		},
		{
			// Cover workaround for #2771.
			desc: "windows_zip",
			rule: `
go_sdk.download(
    name = "go_sdk",
    goarch = "amd64",
    goos = "windows",
    version = "1.20.4",
)
use_repo(go_sdk, "go_sdk")
`,
			fetchOnly: "@go_sdk//:BUILD.bazel",
		},
		{
			desc: "multiple_sdks_by_name",
			rule: `
go_sdk.download(
    name = "go_sdk",
    version = "1.23.5",
)
go_sdk.download(
    name = "go_sdk_1_20",
    version = "1.20",
)
go_sdk.download(
    name = "go_sdk_1_20_1",
    version = "1.20.1",
)
go_sdk.download(
    name = "go_sdk_with_experiments",
    version = "1.23.5",
    experiments = ["rangefunc"],
)
`,
			optToWantVersion: map[string]string{
				"": "go1.23.5",
				"--@io_bazel_rules_go//go/toolchain:sdk_name=go_sdk_1_20_1":           "go1.20.1",
				"--@io_bazel_rules_go//go/toolchain:sdk_name=go_sdk_1_20":             "go1.20",
				"--@io_bazel_rules_go//go/toolchain:sdk_name=go_sdk":                  "go1.23.5",
				"--@io_bazel_rules_go//go/toolchain:sdk_name=go_sdk_with_experiments": "go1.23.5 X:rangefunc",
			},
		},
	} {
		t.Run(test.desc, func(t *testing.T) {
			origModuleData, err := os.ReadFile("MODULE.bazel")
			if err != nil {
				t.Fatal(err)
			}

			// Replace the SDK the test framework wraps by default with the
			// ones declared by the test case.
			i := bytes.Index(origModuleData, []byte("_host_go_sdk = use_extension"))
			if i < 0 {
				t.Fatal("could not find the default Go SDK declaration")
			}

			buf := &bytes.Buffer{}
			buf.Write(origModuleData[:i])
			buf.WriteString(`go_sdk = use_extension("@io_bazel_rules_go//go:extensions.bzl", "go_sdk")
`)
			buf.WriteString(test.rule)
			if err := os.WriteFile("MODULE.bazel", buf.Bytes(), 0666); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := os.WriteFile("MODULE.bazel", origModuleData, 0666); err != nil {
					t.Errorf("error restoring MODULE.bazel: %v", err)
				}
			}()

			if test.fetchOnly != "" {
				if err := bazel_testing.RunBazel("fetch", test.fetchOnly); err != nil {
					t.Fatal(err)
				}
				return
			}

			for opt, wantVersion := range test.optToWantVersion {
				t.Run(wantVersion, func(t *testing.T) {
					args := []string{
						"test",
						"//:version_test",
						"--test_arg=-version=" + wantVersion,
					}
					if opt != "" {
						args = append(args, opt)
					}
					if err := bazel_testing.RunBazel(args...); err != nil {
						t.Fatal(err)
					}
				})
			}
		})
	}
}

func TestPatch(t *testing.T) {
	origModuleData, err := os.ReadFile("MODULE.bazel")
	if err != nil {
		t.Fatal(err)
	}

	i := bytes.Index(origModuleData, []byte("_host_go_sdk = use_extension"))
	if i < 0 {
		t.Fatal("could not find the default Go SDK declaration")
	}

	buf := &bytes.Buffer{}
	buf.Write(origModuleData[:i])
	buf.WriteString("go_sdk = use_extension(\"@io_bazel_rules_go//go:extensions.bzl\", \"go_sdk\")\n")
	buf.WriteString(`
go_sdk.download(
    name = "go_sdk_patched",
	version = "1.21.1",
    patch_strip = 1,
    patches = ["//:test.patch"],
)

`)
	if err := os.WriteFile("MODULE.bazel", buf.Bytes(), 0666); err != nil {
		t.Fatal(err)
	}

	patchContent := []byte(`diff --git a/src/os/dir.go b/src/os/dir.go
index 5306bcb..d110a19 100644
--- a/src/os/dir.go
+++ b/src/os/dir.go
@@ -17,6 +17,8 @@ const (
 	readdirFileInfo
 )

+const SayHello = "Hello"
+
 // Readdir reads the contents of the directory associated with file and
 // returns a slice of up to n FileInfo values, as would be returned
 // by Lstat, in directory order. Subsequent calls on the same file will yield
`)

	if err := os.WriteFile("test.patch", patchContent, 0666); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.WriteFile("MODULE.bazel", origModuleData, 0666); err != nil {
			t.Errorf("error restoring MODULE.bazel: %v", err)
		}
	}()

	if err := bazel_testing.RunBazel(
		"test",
		"//:patch_test",
	); err != nil {
		t.Fatal(err)
	}
}

func TestGoToolBinaryExperiments(t *testing.T) {
	origModuleData, err := os.ReadFile("MODULE.bazel")
	if err != nil {
		t.Fatal(err)
	}

	i := bytes.Index(origModuleData, []byte("_host_go_sdk = use_extension"))
	if i < 0 {
		t.Fatal("could not find the default Go SDK declaration")
	}

	buf := &bytes.Buffer{}
	buf.Write(origModuleData[:i])
	buf.WriteString(`
go_sdk = use_extension("@io_bazel_rules_go//go:extensions.bzl", "go_sdk")

go_sdk.download(
    name = "go_sdk_with_experiments",
    version = "1.23.5",
    experiments = ["rangefunc"],
)
use_repo(go_sdk, "go_sdk_with_experiments")
`)
	if err := os.WriteFile("MODULE.bazel", buf.Bytes(), 0666); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.WriteFile("MODULE.bazel", origModuleData, 0666); err != nil {
			t.Errorf("error restoring MODULE.bazel: %v", err)
		}
	}()

	if err := bazel_testing.RunBazel("build", "@go_sdk_with_experiments//:builder"); err != nil {
		t.Fatal(err)
	}

	out, err := bazel_testing.BazelOutput("cquery", "@go_sdk_with_experiments//:builder", "--output=files")
	if err != nil {
		t.Fatal(err)
	}
	builderPath := strings.TrimSpace(string(out))

	info, err := buildinfo.ReadFile(builderPath)
	if err != nil {
		t.Fatalf("reading build info from %s: %v", builderPath, err)
	}
	var gotExperiment string
	for _, s := range info.Settings {
		if s.Key == "GOEXPERIMENT" {
			gotExperiment = s.Value
			break
		}
	}
	if !strings.Contains(gotExperiment, "rangefunc") {
		t.Fatalf("builder built from an SDK with experiments = [\"rangefunc\"] should report GOEXPERIMENT containing \"rangefunc\", got %q (settings: %+v)", gotExperiment, info.Settings)
	}
}

// withModuleSDK replaces the SDK the test framework wraps by default with the
// go_sdk tags in sdkTags, so the first SDK they declare becomes the default
// toolchain, and restores the original MODULE.bazel when the test ends.
func withModuleSDK(t *testing.T, sdkTags string) {
	t.Helper()
	origModuleData, err := os.ReadFile("MODULE.bazel")
	if err != nil {
		t.Fatal(err)
	}
	i := bytes.Index(origModuleData, []byte("_host_go_sdk = use_extension"))
	if i < 0 {
		t.Fatal("could not find the default Go SDK declaration")
	}

	buf := &bytes.Buffer{}
	buf.Write(origModuleData[:i])
	buf.WriteString("go_sdk = use_extension(\"@io_bazel_rules_go//go:extensions.bzl\", \"go_sdk\")\n\n")
	buf.WriteString(sdkTags)
	if err := os.WriteFile("MODULE.bazel", buf.Bytes(), 0666); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.WriteFile("MODULE.bazel", origModuleData, 0666); err != nil {
			t.Errorf("error restoring MODULE.bazel: %v", err)
		}
	})
}

// With gofips140 set, the standard library is built in FIPS mode and binaries
// default to GODEBUG=fips140=on. "latest" uses the SDK's own sources, anything
// else a snapshot in the SDK's lib/fips140.
func TestGoFIPS140(t *testing.T) {
	for _, gofips140 := range []string{"latest", "v1.0.0"} {
		t.Run(gofips140, func(t *testing.T) {
			withModuleSDK(t, `go_sdk.download(
    name = "go_sdk_fips",
    version = "1.24.0",
    gofips140 = "`+gofips140+`",
)
use_repo(go_sdk, "go_sdk_fips")
`)

			if err := bazel_testing.RunBazel("test", "//:fips_test", "//:fips_godebug_x_def_test", "//:fips_godebug_gc_linkopts_test"); err != nil {
				t.Fatal(err)
			}
			if err := bazel_testing.RunBazel("test", "--@io_bazel_rules_go//go/config:race", "//:fips_test"); err != nil {
				t.Fatal(err)
			}
		})
	}
}

// With gofips140 = "auto", the GOFIPS140 that a vendor FIPS SDK sets in its
// go.env is used. Without it, go.env is ignored.
func TestGoFIPS140Auto(t *testing.T) {
	patch := []byte(`--- a/go.env
+++ b/go.env
@@ -10,3 +10,4 @@
 # Automatically download newer toolchains as directed by go.mod files.
 # See https://go.dev/doc/toolchain for details.
 GOTOOLCHAIN=auto
+GOFIPS140=v1.0.0
`)
	if err := os.WriteFile("go_env_fips.patch", patch, 0666); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := os.Remove("go_env_fips.patch"); err != nil {
			t.Errorf("error removing go_env_fips.patch: %v", err)
		}
	})

	for _, test := range []struct {
		desc, attr string
		wantFIPS   bool
	}{
		{desc: "auto", attr: `gofips140 = "auto",`, wantFIPS: true},
		{desc: "default"},
	} {
		t.Run(test.desc, func(t *testing.T) {
			withModuleSDK(t, `go_sdk.download(
    name = "go_sdk_fips",
    version = "1.24.0",
    patch_strip = 1,
    patches = ["//:go_env_fips.patch"],
    `+test.attr+`
)
use_repo(go_sdk, "go_sdk_fips")
`)

			if err := bazel_testing.RunBazel("build", "//:fips_test"); err != nil {
				t.Fatal(err)
			}
			err := bazel_testing.RunBazel("test", "//:fips_test")
			if test.wantFIPS && err != nil {
				t.Fatal(err)
			}
			if !test.wantFIPS && err == nil {
				t.Fatal("expected fips_test to fail without FIPS mode")
			}
		})
	}
}

// The SDK must have the requested snapshot, SDKs before Go 1.24 do not know
// GOFIPS140, and the bootstrap SDK build file does not pass it on. All must be
// rejected rather than silently producing a non-FIPS build.
func TestGoFIPS140Unsupported(t *testing.T) {
	for _, test := range []struct {
		desc, attrs string
	}{
		{
			desc: "unknown_snapshot",
			attrs: `version = "1.24.0",
    gofips140 = "v9.9.9",`,
		},
		{
			desc: "sdk_before_go_1_24",
			attrs: `version = "1.23.5",
    gofips140 = "latest",`,
		},
		{
			desc: "build_compiler_from_source",
			attrs: `version = "1.24.0",
    gofips140 = "latest",
    experimental_build_compiler_from_source = True,`,
		},
	} {
		t.Run(test.desc, func(t *testing.T) {
			withModuleSDK(t, `go_sdk.download(
    name = "go_sdk_fips",
    `+test.attrs+`
)
use_repo(go_sdk, "go_sdk_fips")
`)

			err := bazel_testing.RunBazel("build", "@go_sdk_fips//:go_sdk")
			if err == nil {
				t.Fatal("expected the SDK to be rejected")
			}
			if !strings.Contains(err.Error(), "gofips140") {
				t.Fatalf("expected an error about gofips140, got: %v", err)
			}
		})
	}
}

func TestExperimentalBuildCompilerFromSourceDoesNotRequireToolchainBuildSetting(t *testing.T) {
	for _, test := range []struct {
		name, bootstrapAttr string
	}{
		{
			name:          "experimental_build_compiler_from_source",
			bootstrapAttr: "experimental_build_compiler_from_source = True,",
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			origModuleData, err := os.ReadFile("MODULE.bazel")
			if err != nil {
				t.Fatal(err)
			}

			i := bytes.Index(origModuleData, []byte("_host_go_sdk = use_extension"))
			if i < 0 {
				t.Fatal("could not find the default Go SDK declaration")
			}

			buf := &bytes.Buffer{}
			buf.Write(origModuleData[:i])
			buf.WriteString("go_sdk = use_extension(\"@io_bazel_rules_go//go:extensions.bzl\", \"go_sdk\")\n")
			buf.WriteString(`
go_sdk.download(
    name = "go_sdk",
    version = "1.26.0",
    ` + test.bootstrapAttr + `
)
use_repo(go_sdk, "go_toolchains")
`)
			if err := os.WriteFile("MODULE.bazel", buf.Bytes(), 0666); err != nil {
				t.Fatal(err)
			}
			defer func() {
				if err := os.WriteFile("MODULE.bazel", origModuleData, 0666); err != nil {
					t.Errorf("error restoring MODULE.bazel: %v", err)
				}
			}()

			if err := bazel_testing.RunBazel("query", "@go_toolchains//:all"); err != nil {
				t.Fatal(err)
			}

			toolchainsBuildFile := filepath.Join(repoDir(t, "go_toolchains"), "BUILD.bazel")
			toolchainsBuildData, err := os.ReadFile(toolchainsBuildFile)
			if err != nil {
				t.Fatalf("reading %s: %v", toolchainsBuildFile, err)
			}

			if bytes.Contains(toolchainsBuildData, []byte(`sdk_source = `)) {
				t.Fatalf("go_toolchains should not require an sdk_source build setting when go_sdk.download(%s):\n%s", test.bootstrapAttr, toolchainsBuildData)
			}
		})
	}
}

func TestExperimentalBootstrapWithRulesShellToolchains(t *testing.T) {
	origModuleData, err := os.ReadFile("MODULE.bazel")
	if err != nil {
		t.Fatal(err)
	}

	i := bytes.Index(origModuleData, []byte("_host_go_sdk = use_extension"))
	if i < 0 {
		t.Fatal("could not find the default Go SDK declaration")
	}

	buf := &bytes.Buffer{}
	buf.Write(origModuleData[:i])
	buf.WriteString("go_sdk = use_extension(\"@io_bazel_rules_go//go:extensions.bzl\", \"go_sdk\")\n")
	buf.WriteString(`
go_sdk.download(
    name = "go_sdk",
    version = "1.26.0",
    experimental_build_compiler_from_source = True,
)

bazel_dep(name = "rules_shell", version = "0.3.0")
`)
	if err := os.WriteFile("MODULE.bazel", buf.Bytes(), 0666); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.WriteFile("MODULE.bazel", origModuleData, 0666); err != nil {
			t.Errorf("error restoring MODULE.bazel: %v", err)
		}
	}()

	if err := bazel_testing.RunBazel(
		"cquery",
		"//:version_test",
	); err != nil {
		t.Fatal(err)
	}
}

func TestExperimentalBootstrapHostCompatibleSDKRoot(t *testing.T) {
	origModuleData, err := os.ReadFile("MODULE.bazel")
	if err != nil {
		t.Fatal(err)
	}

	i := bytes.Index(origModuleData, []byte("_host_go_sdk = use_extension"))
	if i < 0 {
		t.Fatal("could not find the default Go SDK declaration")
	}

	buf := &bytes.Buffer{}
	buf.Write(origModuleData[:i])
	buf.WriteString("go_sdk = use_extension(\"@io_bazel_rules_go//go:extensions.bzl\", \"go_sdk\")\n")
	buf.WriteString(`
go_sdk.download(
    name = "go_sdk",
    version = "1.26.0",
    experimental_build_compiler_from_source = True,
)
use_repo(go_sdk, "go_host_compatible_sdk_label", "go_sdk")
`)
	if err := os.WriteFile("MODULE.bazel", buf.Bytes(), 0666); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := os.WriteFile("MODULE.bazel", origModuleData, 0666); err != nil {
			t.Errorf("error restoring MODULE.bazel: %v", err)
		}
	}()

	if err := bazel_testing.RunBazel(
		"query",
		"set(@go_host_compatible_sdk_label//:all @go_sdk//:host_compatible_root_file)",
	); err != nil {
		t.Fatal(err)
	}

	defsPath := filepath.Join(repoDir(t, "go_host_compatible_sdk_label"), "defs.bzl")
	defsData, err := os.ReadFile(defsPath)
	if err != nil {
		t.Fatalf("reading %s: %v", defsPath, err)
	}
	if !bytes.Contains(defsData, []byte(`HOST_COMPATIBLE_SDK = Label("@go_sdk//:host_compatible_root_file")`)) {
		t.Fatalf("go_host_compatible_sdk_label should point to :host_compatible_root_file:\n%s", defsData)
	}

	sdkBuildPath := filepath.Join(repoDir(t, "go_sdk"), "BUILD.bazel")
	sdkBuildData, err := os.ReadFile(sdkBuildPath)
	if err != nil {
		t.Fatalf("reading %s: %v", sdkBuildPath, err)
	}
	if !bytes.Contains(sdkBuildData, []byte(`name = "host_compatible_root_file"`)) {
		t.Fatalf("go_sdk BUILD.bazel should define :host_compatible_root_file:\n%s", sdkBuildData)
	}
	if !bytes.Contains(sdkBuildData, []byte(`srcs = [":bootstrap_root_file"]`)) {
		t.Fatalf("go_sdk :host_compatible_root_file should point to :bootstrap_root_file in bootstrap mode:\n%s", sdkBuildData)
	}
	if !bytes.Contains(sdkBuildData, []byte(`exec_compatible_with = [`)) {
		t.Fatalf("go_sdk bootstrap rule should constrain its execution platform to the SDK platform:\n%s", sdkBuildData)
	}
	if !bytes.Contains(sdkBuildData, []byte(`name = "go_sdk_srcs"`)) {
		t.Fatalf("go_sdk BUILD.bazel should define :go_sdk_srcs in bootstrap mode:\n%s", sdkBuildData)
	}
	if !bytes.Contains(sdkBuildData, []byte(`srcs = [":bootstrap_srcs"]`)) {
		t.Fatalf("go_sdk :go_sdk_srcs should point to :bootstrap_srcs in bootstrap mode:\n%s", sdkBuildData)
	}
	if !bytes.Contains(sdkBuildData, []byte(`go_sdk_srcs = [":go_sdk_srcs"]`)) {
		t.Fatalf("go_sdk should wire go_sdk_srcs to :go_sdk_srcs in bootstrap mode:\n%s", sdkBuildData)
	}
	if !bytes.Contains(sdkBuildData, []byte(`package_list_srcs = [":srcs"]`)) {
		t.Fatalf("go_sdk :package_list should be derived from filtered :srcs in bootstrap mode:\n%s", sdkBuildData)
	}
}

func TestExperimentalBootstrapWithBzlmod(t *testing.T) {
	origModuleData, err := os.ReadFile("MODULE.bazel")
	hadModule := err == nil
	if err != nil && !os.IsNotExist(err) {
		t.Fatal(err)
	}
	defer func() {
		if hadModule {
			if err := os.WriteFile("MODULE.bazel", origModuleData, 0666); err != nil {
				t.Errorf("error restoring MODULE.bazel: %v", err)
			}
			return
		}
		if err := os.Remove("MODULE.bazel"); err != nil && !os.IsNotExist(err) {
			t.Errorf("error removing MODULE.bazel: %v", err)
		}
	}()

	const moduleData = `
module(name = "go_download_sdk_bzlmod_test")

bazel_dep(name = "rules_go", repo_name = "io_bazel_rules_go")
# Keep @local_config_cc visible under bzlmod for Windows CI, where
# GO_BAZEL_TEST_BAZELFLAGS includes --extra_toolchains=@local_config_cc//...
bazel_dep(name = "rules_cc", version = "0.1.5")
local_path_override(
    module_name = "rules_go",
    path = "../tested_repo",
)

cc_configure = use_extension("@rules_cc//cc:extensions.bzl", "cc_configure_extension")
use_repo(cc_configure, "local_config_cc")

go_sdk = use_extension("@io_bazel_rules_go//go:extensions.bzl", "go_sdk")
go_sdk.download(
    name = "go_sdk",
    version = "1.26.0",
    experimental_build_compiler_from_source = True,
)
use_repo(go_sdk, "go_sdk")
`
	if err := os.WriteFile("MODULE.bazel", []byte(moduleData), 0666); err != nil {
		t.Fatal(err)
	}

	if err := bazel_testing.RunBazel(
		"cquery",
		"//:version_test",
		"--enable_bzlmod",
		"--noenable_workspace",
	); err != nil {
		t.Fatal(err)
	}
}

// repoDir returns the directory of an external repository. Its name below the
// output base is the canonical repository name, which isn't known statically.
func repoDir(t *testing.T, repo string) string {
	t.Helper()
	outputBase, err := bazel_testing.BazelOutput("info", "output_base")
	if err != nil {
		t.Fatal(err)
	}
	mapping, err := bazel_testing.BazelOutput("mod", "dump_repo_mapping", "")
	if err != nil {
		t.Fatal(err)
	}
	var apparentToCanonical map[string]string
	if err := json.Unmarshal(mapping, &apparentToCanonical); err != nil {
		t.Fatalf("parsing repo mapping: %v", err)
	}
	canonical, ok := apparentToCanonical[repo]
	if !ok {
		t.Fatalf("no repository visible as %q", repo)
	}
	return filepath.Join(strings.TrimSpace(string(outputBase)), "external", canonical)
}
