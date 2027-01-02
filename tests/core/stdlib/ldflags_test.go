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
	"io/fs"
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
load("@io_bazel_rules_go//go:def.bzl", "go_binary")

go_binary(
    name = "bin",
    srcs = ["main.go"],
    gc_linkopts = ["-linkmode=external"],
    pure = "off",
)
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

func info(t *testing.T, suffix, key string) string {
	out, err := bazel_testing.BazelOutput("info", "--platform_suffix="+suffix, key)
	if err != nil {
		t.Fatal(err)
	}
	return strings.TrimSpace(string(out))
}

// build builds the binary with a linker flag that names its output directory.
// It returns the binary, the path in that flag and the archives of the standard
// library.
func build(t *testing.T, suffix string) ([]byte, string, map[string][]byte) {
	binDir := info(t, suffix, "bazel-bin")
	rel, err := filepath.Rel(info(t, suffix, "execution_root"), binDir)
	if err != nil {
		t.Fatal(err)
	}
	marker := filepath.ToSlash(rel) + "/marker"
	if err := bazel_testing.RunBazel("build", "--platform_suffix="+suffix, "--linkopt=-Wl,-rpath,"+marker, "//:bin"); err != nil {
		t.Fatal(err)
	}

	binary, err := os.ReadFile(filepath.Join(binDir, "bin_", "bin"))
	if err != nil {
		t.Fatal(err)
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
	return binary, marker, archives
}

func TestOutputDirLdflags(t *testing.T) {
	binary, marker, archives := build(t, "a")
	_, _, otherArchives := build(t, "b")

	if len(archives) != len(otherArchives) {
		t.Errorf("got %d and %d archives", len(archives), len(otherArchives))
	}
	recorded := false
	for name, archive := range archives {
		if !bytes.Equal(archive, otherArchives[name]) {
			t.Errorf("%s differs between the configurations", name)
		}
		recorded = recorded || bytes.Contains(archive, []byte("/bin/marker"))
	}
	if !recorded {
		t.Error("no archive records the linker flag")
	}

	if bytes.Contains(binary, []byte("__GO_BAZEL_STDLIB_ROOT__")) {
		t.Error("the binary was linked with a placeholder")
	}
	if !bytes.Contains(binary, []byte(marker)) {
		t.Errorf("the binary lacks the rpath %s", marker)
	}
}
