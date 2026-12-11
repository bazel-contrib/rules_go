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

package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"go/types"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"golang.org/x/tools/go/packages"
)

func TestRunFromPkgJSON(t *testing.T) {
	dir := t.TempDir()
	writePkgJSON(t, filepath.Join(dir, "dep.pkg.json"), FlatPackage{
		ID:      "//offline/dep:dep",
		Name:    "dep",
		PkgPath: "example.com/offline/dep",
	})
	writePkgJSON(t, filepath.Join(dir, "lib.pkg.json"), FlatPackage{
		ID:      "//offline/lib:lib",
		Name:    "lib",
		PkgPath: "example.com/offline/lib",
		Imports: map[string]string{
			"example.com/offline/dep": "//offline/dep:dep",
		},
	})
	listPath := filepath.Join(dir, "pkg_json_list")
	if err := os.WriteFile(listPath, []byte(
		filepath.Join(dir, "dep.pkg.json")+"\n"+
			filepath.Join(dir, "lib.pkg.json")+"\n",
	), 0o644); err != nil {
		t.Fatal(err)
	}

	oldWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(dir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(oldWD) })

	var out bytes.Buffer
	if err := runFromPkgJSON(listPath, &packages.DriverRequest{}, []string{"example.com/offline/lib"}, &out); err != nil {
		t.Fatal(err)
	}
	var resp packages.DriverResponse
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	if len(resp.Roots) != 1 || resp.Roots[0] != "//offline/lib:lib" {
		t.Fatalf("roots: %v", resp.Roots)
	}
	lib := findPackageByID(resp.Packages, "//offline/lib:lib")
	if lib == nil || lib.ExportFile != "" {
		t.Fatalf("lib = %+v, want empty ExportFile", lib)
	}
	if findPackageByID(resp.Packages, "//offline/dep:dep") == nil {
		t.Fatalf("dep missing from packages: %+v", resp.Packages)
	}
}

func TestRunFromPkgJSONTargetSizes(t *testing.T) {
	dir := t.TempDir()
	pkgPath := filepath.Join(dir, "lib.pkg.json")
	writePkgJSON(t, pkgPath, FlatPackage{
		ID:      "//lib:lib",
		Name:    "lib",
		PkgPath: "example.com/lib",
	})
	listPath := filepath.Join(dir, "list")
	if err := os.WriteFile(listPath, []byte(pkgPath+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	oldBuildContext := buildContext
	t.Cleanup(func() { buildContext = oldBuildContext })

	for _, tc := range []struct {
		arch     string
		wordSize int64
	}{
		{arch: "386", wordSize: 4},
		{arch: "amd64", wordSize: 8},
		{arch: "arm64", wordSize: 8},
	} {
		t.Run(tc.arch, func(t *testing.T) {
			targetContext := *oldBuildContext
			targetContext.Compiler = "gc"
			targetContext.GOARCH = tc.arch
			buildContext = &targetContext

			var out bytes.Buffer
			request := &packages.DriverRequest{Mode: packages.NeedTypesSizes}
			if err := runFromPkgJSON(listPath, request, []string{"example.com/lib"}, &out); err != nil {
				t.Fatal(err)
			}
			var resp packages.DriverResponse
			if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
				t.Fatal(err)
			}

			if resp.Arch != tc.arch {
				t.Errorf("Arch = %q, want %q", resp.Arch, tc.arch)
			}
			// go/packages uses these fields to size types when loading a package.
			// Missing fields cause it to fall back to the client's architecture.
			sizes := types.SizesFor(resp.Compiler, resp.Arch)
			if sizes == nil {
				t.Fatalf("no type sizes for Compiler=%q, Arch=%q", resp.Compiler, resp.Arch)
			}
			if got := sizes.Sizeof(types.Typ[types.Int]); got != tc.wordSize {
				t.Errorf("sizeof(int) = %d, want %d for %s", got, tc.wordSize, tc.arch)
			}
		})
	}
}

func TestRunFromPkgJSONUnsupportedQuery(t *testing.T) {
	dir := t.TempDir()
	writePkgJSON(t, filepath.Join(dir, "lib.pkg.json"), FlatPackage{
		ID:      "//lib:lib",
		Name:    "lib",
		PkgPath: "example.com/lib",
	})
	listPath := filepath.Join(dir, "list")
	if err := os.WriteFile(listPath, []byte(filepath.Join(dir, "lib.pkg.json")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := runFromPkgJSON(listPath, &packages.DriverRequest{}, []string{"file=lib.go"}, &bytes.Buffer{})
	if err == nil {
		t.Fatal("expected error")
	}
}

func TestRunFromPkgJSONMissingInput(t *testing.T) {
	t.Run("missing_go_file", func(t *testing.T) {
		dir := t.TempDir()
		writePkgJSON(t, filepath.Join(dir, "lib.pkg.json"), FlatPackage{
			ID:      "//lib:lib",
			Name:    "lib",
			PkgPath: "example.com/lib",
			GoFiles: []string{"__BAZEL_WORKSPACE__/missing.go"},
		})
		listPath := filepath.Join(dir, "list")
		if err := os.WriteFile(listPath, []byte(filepath.Join(dir, "lib.pkg.json")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("GOPACKAGESDRIVER_PKG_JSON_ROOT", dir)

		err := runFromPkgJSON(listPath, &packages.DriverRequest{}, []string{"example.com/lib"}, &bytes.Buffer{})
		if err == nil {
			t.Fatal("expected error for missing GoFile")
		}
		if !strings.Contains(err.Error(), "missing.go") || !strings.Contains(err.Error(), "//lib:lib") {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("missing_compiled_go_file", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "present.go"), []byte("package lib\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		writePkgJSON(t, filepath.Join(dir, "lib.pkg.json"), FlatPackage{
			ID:              "//lib:lib",
			Name:            "lib",
			PkgPath:         "example.com/lib",
			GoFiles:         []string{"__BAZEL_WORKSPACE__/present.go"},
			CompiledGoFiles: []string{"__BAZEL_WORKSPACE__/present.go", "__BAZEL_EXECROOT__/missing_compiled.go"},
		})
		listPath := filepath.Join(dir, "list")
		if err := os.WriteFile(listPath, []byte(filepath.Join(dir, "lib.pkg.json")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("GOPACKAGESDRIVER_PKG_JSON_ROOT", dir)

		err := runFromPkgJSON(listPath, &packages.DriverRequest{}, []string{"example.com/lib"}, &bytes.Buffer{})
		if err == nil {
			t.Fatal("expected error for missing CompiledGoFile")
		}
		if !strings.Contains(err.Error(), "missing_compiled.go") || !strings.Contains(err.Error(), "//lib:lib") {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("missing_export_file", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "present.go"), []byte("package lib\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		writePkgJSON(t, filepath.Join(dir, "lib.pkg.json"), FlatPackage{
			ID:         "//lib:lib",
			Name:       "lib",
			PkgPath:    "example.com/lib",
			GoFiles:    []string{"__BAZEL_WORKSPACE__/present.go"},
			ExportFile: "__BAZEL_EXECROOT__/missing.x",
		})
		listPath := filepath.Join(dir, "list")
		if err := os.WriteFile(listPath, []byte(filepath.Join(dir, "lib.pkg.json")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("GOPACKAGESDRIVER_PKG_JSON_ROOT", dir)

		err := runFromPkgJSON(listPath, &packages.DriverRequest{}, []string{"example.com/lib"}, &bytes.Buffer{})
		if err == nil {
			t.Fatal("expected error for missing ExportFile")
		}
		if !strings.Contains(err.Error(), "missing.x") || !strings.Contains(err.Error(), "//lib:lib") {
			t.Fatalf("unexpected error: %v", err)
		}
	})

	t.Run("overlay_skips_disk_check", func(t *testing.T) {
		dir := t.TempDir()
		overlayPath := filepath.Join(dir, "virtual.go")
		writePkgJSON(t, filepath.Join(dir, "lib.pkg.json"), FlatPackage{
			ID:      "//lib:lib",
			Name:    "lib",
			PkgPath: "example.com/lib",
			GoFiles: []string{"__BAZEL_WORKSPACE__/virtual.go"},
		})
		listPath := filepath.Join(dir, "list")
		if err := os.WriteFile(listPath, []byte(filepath.Join(dir, "lib.pkg.json")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Setenv("GOPACKAGESDRIVER_PKG_JSON_ROOT", dir)

		req := &packages.DriverRequest{
			Overlay: map[string][]byte{overlayPath: []byte("package lib\n")},
		}
		var out bytes.Buffer
		if err := runFromPkgJSON(listPath, req, []string{"example.com/lib"}, &out); err != nil {
			t.Fatalf("unexpected error with overlay: %v", err)
		}
		var resp packages.DriverResponse
		if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
			t.Fatal(err)
		}
		pkg := findPackageByID(resp.Packages, "//lib:lib")
		if pkg == nil {
			t.Fatalf("lib missing from packages: %+v", resp.Packages)
		}
		if !reflect.DeepEqual(pkg.CompiledGoFiles, []string{overlayPath}) {
			t.Fatalf("CompiledGoFiles = %v, want [%s]", pkg.CompiledGoFiles, overlayPath)
		}
	})
}

func TestRunFromPkgJSONRootEnvVar(t *testing.T) {
	rootDir := t.TempDir()
	otherDir := t.TempDir()

	for _, sub := range []string{"src", "json", "out"} {
		if err := os.MkdirAll(filepath.Join(rootDir, sub), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	srcFile := filepath.Join(rootDir, "src", "lib.go")
	exportFile := filepath.Join(rootDir, "out", "lib.x")
	if err := os.WriteFile(srcFile, []byte("package lib\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(exportFile, []byte("export"), 0o644); err != nil {
		t.Fatal(err)
	}
	writePkgJSON(t, filepath.Join(rootDir, "json", "lib.pkg.json"), FlatPackage{
		ID:         "//lib:lib",
		Name:       "lib",
		PkgPath:    "example.com/lib",
		GoFiles:    []string{"__BAZEL_WORKSPACE__/src/lib.go"},
		ExportFile: "__BAZEL_EXECROOT__/out/lib.x",
	})
	if err := os.WriteFile(filepath.Join(rootDir, "pkg_json_list"), []byte("json/lib.pkg.json\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	oldWD, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chdir(otherDir); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chdir(oldWD) })
	t.Setenv("GOPACKAGESDRIVER_PKG_JSON_ROOT", rootDir)

	var out bytes.Buffer
	if err := runFromPkgJSON("pkg_json_list", &packages.DriverRequest{}, []string{"example.com/lib"}, &out); err != nil {
		t.Fatal(err)
	}
	var resp packages.DriverResponse
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatal(err)
	}
	pkg := findPackageByID(resp.Packages, "//lib:lib")
	if pkg == nil {
		t.Fatalf("lib missing from packages: %+v", resp.Packages)
	}
	if !reflect.DeepEqual(pkg.GoFiles, []string{srcFile}) {
		t.Errorf("GoFiles = %v, want [%s]", pkg.GoFiles, srcFile)
	}
	if !reflect.DeepEqual(pkg.CompiledGoFiles, []string{srcFile}) {
		t.Errorf("CompiledGoFiles = %v, want [%s]", pkg.CompiledGoFiles, srcFile)
	}
	if pkg.ExportFile != exportFile {
		t.Errorf("ExportFile = %q, want %q", pkg.ExportFile, exportFile)
	}
}

func TestRunFromPkgJSONTestsFlag(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "lib.go"), []byte("package lib\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "lib_external_test.go"), []byte("package lib_test\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writePkgJSON(t, filepath.Join(dir, "lib.pkg.json"), FlatPackage{
		ID:      "//lib:lib_test",
		Name:    "lib",
		PkgPath: "example.com/lib",
		GoFiles: []string{
			"__BAZEL_WORKSPACE__/lib.go",
			"__BAZEL_WORKSPACE__/lib_external_test.go",
		},
	})
	listPath := filepath.Join(dir, "list")
	if err := os.WriteFile(listPath, []byte(filepath.Join(dir, "lib.pkg.json")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOPACKAGESDRIVER_PKG_JSON_ROOT", dir)

	var outFalse bytes.Buffer
	if err := runFromPkgJSON(listPath, &packages.DriverRequest{Tests: false}, []string{"example.com/lib"}, &outFalse); err != nil {
		t.Fatal(err)
	}
	var respFalse packages.DriverResponse
	if err := json.Unmarshal(outFalse.Bytes(), &respFalse); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(respFalse.Roots, []string{"//lib:lib_test"}) {
		t.Fatalf("Tests=false: roots = %v, want [//lib:lib_test]", respFalse.Roots)
	}

	var outTrue bytes.Buffer
	if err := runFromPkgJSON(listPath, &packages.DriverRequest{Tests: true}, []string{"example.com/lib"}, &outTrue); err != nil {
		t.Fatal(err)
	}
	var respTrue packages.DriverResponse
	if err := json.Unmarshal(outTrue.Bytes(), &respTrue); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(respTrue.Roots, []string{"//lib:lib_test", "//lib:lib_test_xtest"}) {
		t.Fatalf("Tests=true: roots = %v, want [//lib:lib_test //lib:lib_test_xtest]", respTrue.Roots)
	}
}

func TestRunFromPkgJSONOverlayXTest(t *testing.T) {
	dir := t.TempDir()
	libPath := filepath.Join(dir, "lib.go")
	overlayTestPath := filepath.Join(dir, "lib_external_test.go")
	if err := os.WriteFile(libPath, []byte("package lib\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	writePkgJSON(t, filepath.Join(dir, "lib.pkg.json"), FlatPackage{
		ID:      "//lib:lib_test",
		PkgPath: "example.com/lib",
		GoFiles: []string{
			"__BAZEL_WORKSPACE__/lib_external_test.go",
			"__BAZEL_WORKSPACE__/lib.go",
		},
	})
	listPath := filepath.Join(dir, "list")
	if err := os.WriteFile(listPath, []byte(filepath.Join(dir, "lib.pkg.json")+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOPACKAGESDRIVER_PKG_JSON_ROOT", dir)

	overlay := map[string][]byte{
		overlayTestPath: []byte("package lib_test\n"),
	}

	var outFalse bytes.Buffer
	if err := runFromPkgJSON(listPath, &packages.DriverRequest{Tests: false, Overlay: overlay}, []string{"example.com/lib"}, &outFalse); err != nil {
		t.Fatal(err)
	}
	var respFalse packages.DriverResponse
	if err := json.Unmarshal(outFalse.Bytes(), &respFalse); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(respFalse.Roots, []string{"//lib:lib_test"}) {
		t.Fatalf("Tests=false: roots = %v, want [//lib:lib_test]", respFalse.Roots)
	}
	basePkg := findPackageByID(respFalse.Packages, "//lib:lib_test")
	if basePkg == nil || !reflect.DeepEqual(basePkg.CompiledGoFiles, []string{libPath}) {
		t.Fatalf("Tests=false base CompiledGoFiles = %+v, want [%s]", basePkg, libPath)
	}

	var outTrue bytes.Buffer
	if err := runFromPkgJSON(listPath, &packages.DriverRequest{Tests: true, Overlay: overlay}, []string{"example.com/lib"}, &outTrue); err != nil {
		t.Fatal(err)
	}
	var respTrue packages.DriverResponse
	if err := json.Unmarshal(outTrue.Bytes(), &respTrue); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(respTrue.Roots, []string{"//lib:lib_test", "//lib:lib_test_xtest"}) {
		t.Fatalf("Tests=true: roots = %v, want [//lib:lib_test //lib:lib_test_xtest]", respTrue.Roots)
	}
	basePkg = findPackageByID(respTrue.Packages, "//lib:lib_test")
	if basePkg == nil || basePkg.Name != "lib" || !reflect.DeepEqual(basePkg.CompiledGoFiles, []string{libPath}) {
		t.Fatalf("Tests=true base = %+v, want Name=lib CompiledGoFiles=[%s]", basePkg, libPath)
	}
	xtestPkg := findPackageByID(respTrue.Packages, "//lib:lib_test_xtest")
	if xtestPkg == nil || xtestPkg.Name != "lib_test" || !reflect.DeepEqual(xtestPkg.CompiledGoFiles, []string{overlayTestPath}) {
		t.Fatalf("Tests=true xtest = %+v, want Name=lib_test CompiledGoFiles=[%s]", xtestPkg, overlayTestPath)
	}
}

func TestMainOfflineExitNonZeroOnError(t *testing.T) {
	if os.Getenv("GOPACKAGESDRIVER_TEST_RUN_MAIN") == "1" {
		os.Args = []string{"gopackagesdriver", "example.com/missing"}
		main()
		return
	}

	missingList := filepath.Join(t.TempDir(), "missing.list")
	cmd := exec.Command(os.Args[0], "-test.run=^TestMainOfflineExitNonZeroOnError$")
	cmd.Env = append(os.Environ(),
		"GOPACKAGESDRIVER_TEST_RUN_MAIN=1",
		"GOPACKAGESDRIVER_PKG_JSON_LIST="+missingList,
	)
	cmd.Stdin = strings.NewReader("{}")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr

	err := cmd.Run()
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) || exitErr.ExitCode() == 0 {
		t.Fatalf("expected non-zero exit code, got err=%v", err)
	}
	if !strings.Contains(stderr.String(), "missing.list") {
		t.Errorf("stderr = %q, want mention of missing.list", stderr.String())
	}
}

func writePkgJSON(t *testing.T, path string, pkg FlatPackage) {
	t.Helper()
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := json.NewEncoder(f).Encode(pkg); err != nil {
		t.Fatal(err)
	}
}
