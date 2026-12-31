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

package ldflags_test

import (
	"bytes"
	"debug/elf"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/bazelbuild/rules_go/go/tools/bazel_testing"
)

func TestMain(m *testing.M) {
	bazel_testing.TestMain(m, bazel_testing.Args{
		Main: `
-- BUILD.bazel --
load("@io_bazel_rules_go//go:def.bzl", "go_binary")
load("@rules_cc//cc:cc_library.bzl", "cc_library")

go_binary(
    name = "bin",
    srcs = ["main.go"],
    gc_linkopts = ["-linkmode=external"],
    pure = "off",
)

go_binary(
    name = "own_extld",
    srcs = ["main.go"],
    # Replaces the linker of the C toolchain.
    gc_linkopts = [
        "-linkmode=external",
        "-extld=cc",
    ],
    pure = "off",
)

# Selects the default linker of the Go linker instead.
go_binary(
    name = "default_extld",
    srcs = ["main.go"],
    gc_linkopts = [
        "-linkmode=external",
        "-extld=",
    ],
    pure = "off",
)

# Makes the file an input of the link action.
cc_library(
    name = "extld_args",
    additional_linker_inputs = ["extld.args"],
)

go_binary(
    name = "extld_in_arg_file",
    srcs = ["main.go"],
    cdeps = [":extld_args"],
    cgo = True,
    gc_linkopts = [
        "-linkmode=external",
        "@extld.args",
    ],
    pure = "off",
)

-- extld.args --
-extld=cc
-- main.go --
package main

import (
	_ "net"
	_ "runtime/cgo"
)

func main() {}
`,
	})
}

const placeholder = "__GO_BAZEL_STDLIB_ROOT__"

func info(t *testing.T, suffix, key string) string {
	out, err := bazel_testing.BazelOutput("info", "--platform_suffix="+suffix, key)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

// build builds the binaries with linker flags that name their output directory
// and returns them, that directory and the archives of the standard library.
func build(t *testing.T, suffix string, flags ...string) (map[string][]byte, string, map[string][]byte) {
	binDir := info(t, suffix, "bazel-bin")
	rel, err := filepath.Rel(info(t, suffix, "execution_root"), binDir)
	if err != nil {
		t.Fatal(err)
	}
	rel = filepath.ToSlash(rel)

	args := append([]string{
		"build",
		"--platform_suffix=" + suffix,
		"--linkopt=-Wl,-rpath," + rel + "/output_marker",
		"--linkopt=-Wl,-rpath,vendor_marker",
	}, flags...)
	if runtime.GOOS == "linux" {
		// The go command doesn't allow the second flag if it checks the two.
		args = append(args, "--linkopt=-Wl,--build-id", "--linkopt=-Wl,--build-id=sha1")
		// Before Go 1.26.11 and 1.27.4 backslashes make the go command check
		// all recorded flags, so it has to allow them as it passes them to cgo.
		args = append(args, `--linkopt=-Lvendor\SDK\lib`, "--linkopt=-Wl,--library-path,"+rel+"/lib")
	}
	names := []string{"bin", "own_extld", "default_extld", "extld_in_arg_file"}
	for _, name := range names {
		args = append(args, "//:"+name)
	}
	if err := bazel_testing.RunBazel(args...); err != nil {
		t.Fatal(err)
	}

	binaries := map[string][]byte{}
	for _, name := range names {
		binaries[name], err = os.ReadFile(filepath.Join(binDir, name+"_", name))
		if err != nil {
			t.Fatal(err)
		}
	}
	pkgDirs, err := filepath.Glob(filepath.Join(binDir, "external", "*", "stdlib_", "pkg"))
	if err != nil || len(pkgDirs) != 1 {
		t.Fatalf("looking for the standard library: %v %q", err, pkgDirs)
	}
	archives := map[string][]byte{}
	if err := fs.WalkDir(os.DirFS(pkgDirs[0]), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".a") {
			return err
		}
		archives[p], err = os.ReadFile(filepath.Join(pkgDirs[0], p))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if len(archives) == 0 {
		t.Fatalf("no archives in %s", pkgDirs[0])
	}
	return binaries, rel, archives
}

func TestOutputDirLdflags(t *testing.T) {
	t.Run("default", func(t *testing.T) {
		testOutputDirLdflags(t)
	})
	t.Run("path_mapping", func(t *testing.T) {
		testOutputDirLdflags(t, "--experimental_output_paths=strip")
	})
}

func testOutputDirLdflags(t *testing.T, flags ...string) {
	binaries, dir, archives := build(t, "a", flags...)
	_, _, otherArchives := build(t, "b", flags...)

	if len(archives) != len(otherArchives) {
		t.Errorf("got %d and %d archives", len(archives), len(otherArchives))
	}
	recorded := false
	for name, archive := range archives {
		if !bytes.Equal(archive, otherArchives[name]) {
			t.Errorf("%s differs between the configurations", name)
		}
		if bytes.Contains(archive, []byte("/bin/output_marker")) {
			recorded = true
		}
	}
	if !recorded {
		t.Error("no archive records the linker flag")
	}

	for name, binary := range binaries {
		if bytes.Contains(binary, []byte(placeholder)) {
			t.Errorf("%s was linked with a placeholder", name)
		}
		if !bytes.Contains(binary, []byte(dir+"/output_marker")) {
			t.Errorf("%s lacks the rpath in %s", name, dir)
		}
	}

	if runtime.GOOS != "linux" {
		return
	}
	file, err := elf.NewFile(bytes.NewReader(binaries["bin"]))
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	var rpaths []string
	for _, tag := range []elf.DynTag{elf.DT_RPATH, elf.DT_RUNPATH} {
		values, err := file.DynString(tag)
		if err != nil {
			t.Fatal(err)
		}
		rpaths = append(rpaths, values...)
	}
	rpath := strings.Join(rpaths, ":")
	first, second := strings.Index(rpath, "output_marker"), strings.Index(rpath, "vendor_marker")
	if first < 0 || second < first {
		t.Errorf("got rpath %q, want the output directory before vendor_marker", rpath)
	}
}
