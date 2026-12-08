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
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
)

func TestMatchImportPaths(t *testing.T) {
	pr := NewPackageRegistry(
		&FlatPackage{ID: "//lib:go_default_library", Name: "lib", PkgPath: "example.com/lib"},
		&FlatPackage{ID: "//lib/sub:go_default_library", Name: "sub", PkgPath: "example.com/lib/sub"},
		&FlatPackage{ID: "//other:go_default_library", Name: "other", PkgPath: "example.com/other"},
		&FlatPackage{ID: "//stdlib:fmt", Name: "fmt", PkgPath: "fmt", Standard: true},
		&FlatPackage{ID: "//stdlib:io", Name: "io", PkgPath: "io", Standard: true},
		&FlatPackage{ID: "//stdlib:net", Name: "net", PkgPath: "net", Standard: true},
		&FlatPackage{ID: "//stdlib:net/http", Name: "http", PkgPath: "net/http", Standard: true},
	)

	t.Run("exact", func(t *testing.T) {
		ids, err := pr.MatchImportPaths([]string{"example.com/lib"})
		if err != nil {
			t.Fatal(err)
		}
		if len(ids) != 1 || ids[0] != "//lib:go_default_library" {
			t.Fatalf("got %v", ids)
		}
	})

	t.Run("prefix", func(t *testing.T) {
		ids, err := pr.MatchImportPaths([]string{"example.com/lib/..."})
		if err != nil {
			t.Fatal(err)
		}
		want := "//lib/sub:go_default_library //lib:go_default_library"
		if got := strings.Join(ids, " "); got != want {
			t.Fatalf("got %q, want %q", got, want)
		}
	})

	t.Run("unknown", func(t *testing.T) {
		_, err := pr.MatchImportPaths([]string{"example.com/missing"})
		if err == nil || !strings.Contains(err.Error(), "found no packages matching import path") {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("stdlib_exact", func(t *testing.T) {
		ids, err := pr.MatchImportPaths([]string{"io"})
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(ids, []string{"//stdlib:io"}) {
			t.Fatalf("got %v, want [//stdlib:io]", ids)
		}
	})

	t.Run("stdlib_prefix_skipped", func(t *testing.T) {
		_, err := pr.MatchImportPaths([]string{"net/..."})
		if err == nil || !strings.Contains(err.Error(), "found no packages matching import path") {
			t.Fatalf("expected error for stdlib prefix query, got %v", err)
		}
	})

	t.Run("file_query", func(t *testing.T) {
		_, err := pr.MatchImportPaths([]string{"file=lib.go"})
		if err == nil || !strings.Contains(err.Error(), "not supported") {
			t.Fatalf("got %v", err)
		}
	})

	t.Run("local_query", func(t *testing.T) {
		_, err := pr.MatchImportPaths([]string{"./lib"})
		if err == nil || !strings.Contains(err.Error(), "not supported") {
			t.Fatalf("got %v", err)
		}
	})
}

func TestMatchDeterministicOrder(t *testing.T) {
	pr := NewPackageRegistry(
		&FlatPackage{ID: "//z:z", Name: "z", PkgPath: "example.com/z", Imports: map[string]string{"example.com/d2": "//d2:d2", "example.com/d1": "//d1:d1"}},
		&FlatPackage{ID: "//a:a", Name: "a", PkgPath: "example.com/a", Imports: map[string]string{"example.com/d1": "//d1:d1"}},
		&FlatPackage{ID: "//m:m", Name: "m", PkgPath: "example.com/m"},
		&FlatPackage{ID: "//d2:d2", Name: "d2", PkgPath: "example.com/d2"},
		&FlatPackage{ID: "//d1:d1", Name: "d1", PkgPath: "example.com/d1"},
	)

	wantRoots := []string{"//a:a", "//m:m", "//z:z"}
	wantPkgIDs := []string{"//a:a", "//d1:d1", "//d2:d2", "//m:m", "//z:z"}

	for i := 0; i < 20; i++ {
		roots, pkgs := pr.MatchCanonicalIDs([]string{"//z:z", "//a:a", "//m:m"}, false)
		if !reflect.DeepEqual(roots, wantRoots) {
			t.Fatalf("iteration %d: roots = %v, want %v", i, roots, wantRoots)
		}
		gotPkgIDs := make([]string, len(pkgs))
		for j, p := range pkgs {
			gotPkgIDs[j] = p.ID
		}
		if !sort.StringsAreSorted(gotPkgIDs) || !reflect.DeepEqual(gotPkgIDs, wantPkgIDs) {
			t.Fatalf("iteration %d: pkg IDs = %v, want %v", i, gotPkgIDs, wantPkgIDs)
		}
	}
}

func TestMatchCanonicalIDsIncludeTests(t *testing.T) {
	dir := t.TempDir()
	libGo := filepath.Join(dir, "lib.go")
	extTestGo := filepath.Join(dir, "lib_external_test.go")
	if err := os.WriteFile(libGo, []byte("package lib\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(extTestGo, []byte("package lib_test\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	pr := NewPackageRegistry(
		&FlatPackage{
			ID:      "//lib:lib_test",
			Name:    "lib",
			PkgPath: "example.com/lib",
			GoFiles: []string{libGo, extTestGo},
		},
		&FlatPackage{
			ID:      "//lib:lib_xtest",
			Name:    "lib_xtest",
			PkgPath: "example.com/lib_xtest",
		},
	)
	if err := pr.ResolveImports(nil); err != nil {
		t.Fatal(err)
	}

	roots, pkgs := pr.MatchCanonicalIDs([]string{"//lib:lib_test"}, false)
	if !reflect.DeepEqual(roots, []string{"//lib:lib_test"}) {
		t.Fatalf("includeTests=false: roots = %v, want [//lib:lib_test]", roots)
	}
	if len(pkgs) != 1 || pkgs[0].ID != "//lib:lib_test" {
		t.Fatalf("includeTests=false: pkgs = %v", pkgs)
	}

	roots, _ = pr.MatchCanonicalIDs([]string{"//lib:lib_test", "//lib:lib_test_xtest", "//lib:lib_xtest"}, false)
	if !reflect.DeepEqual(roots, []string{"//lib:lib_test", "//lib:lib_xtest"}) {
		t.Fatalf("includeTests=false with synthesized and ordinary _xtest: roots = %v, want [//lib:lib_test //lib:lib_xtest]", roots)
	}

	roots, pkgs = pr.MatchCanonicalIDs([]string{"//lib:lib_test"}, true)
	if !reflect.DeepEqual(roots, []string{"//lib:lib_test", "//lib:lib_test_xtest"}) {
		t.Fatalf("includeTests=true: roots = %v, want [//lib:lib_test //lib:lib_test_xtest]", roots)
	}
	if len(pkgs) != 2 {
		t.Fatalf("includeTests=true: got %d pkgs, want 2", len(pkgs))
	}

	t.Run("colliding_real_xtest_library", func(t *testing.T) {
		pr := NewPackageRegistry(
			&FlatPackage{
				ID:      "//lib:lib_test",
				Name:    "lib",
				PkgPath: "example.com/lib",
				GoFiles: []string{libGo, extTestGo},
			},
			&FlatPackage{
				ID:      "//lib:lib_test_xtest",
				Name:    "lib_test_xtest",
				PkgPath: "example.com/lib_test_xtest",
			},
		)
		if err := pr.ResolveImports(nil); err != nil {
			t.Fatal(err)
		}

		roots, pkgs := pr.MatchCanonicalIDs([]string{"//lib:lib_test", "//lib:lib_test_xtest"}, false)
		if !reflect.DeepEqual(roots, []string{"//lib:lib_test", "//lib:lib_test_xtest"}) {
			t.Fatalf("includeTests=false: roots = %v, want [//lib:lib_test //lib:lib_test_xtest]", roots)
		}
		realLib := findPackageByID(pkgs, "//lib:lib_test_xtest")
		if realLib == nil || realLib.PkgPath != "example.com/lib_test_xtest" {
			t.Fatalf("real //lib:lib_test_xtest was overwritten or missing: %+v", realLib)
		}

		roots, pkgs = pr.MatchCanonicalIDs([]string{"//lib:lib_test"}, true)
		if !reflect.DeepEqual(roots, []string{"//lib:lib_test", "//lib:lib_test_xtest_2"}) {
			t.Fatalf("includeTests=true: roots = %v, want [//lib:lib_test //lib:lib_test_xtest_2]", roots)
		}
		synth := findPackageByID(pkgs, "//lib:lib_test_xtest_2")
		if synth == nil || synth.PkgPath != "example.com/lib_test" {
			t.Fatalf("synthesized xtest missing or wrong PkgPath: %+v", synth)
		}
	})
}
