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
	"go/build"
	"math/rand"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"
)

var filterTagsFiles = map[string]string{
	"plain.go": `package p
`,
	"gobuild.go": `// Copyright notice.

//go:build (foo || bar) && !baz

package p
`,
	"plusbuild.go": `// +build qux,!quux corge

package p
`,
	"bom.go": "\xef\xbb\xbf//go:build bom\n\npackage p\n",
	"blockcomment.go": `/*
package not_yet
*/

//go:build block

package p
`,
	"afterpackage.go": `package p

//go:build ignored_after_package
`,
	"afterimports.go": `package p

import "fmt"

// +build ignored_after_imports

var _ = fmt.Sprint
`,
	"boring.go": `//go:build boringcrypto

package p
`,
	"name_linux.go": `package p
`,
	"name_arm64_test.go": `package p
`,
	"name_windows_amd64.go": `//go:build windows_inner

package p
`,
	"name_with_many_parts_js_wasm.go": `package p
`,
	"name_test.go": `package p
`,
	"name_debug.go": `package p
`,
	"asm_amd64.s": `//go:build asm_tag

#include "textflag.h"
`,
	"hdr.h": `// +build hdr_tag

int x;
`,
	"blob_darwin.syso": "\x00//go:build not_read\n",
}

func writeFilterTagsFiles(t *testing.T) []string {
	t.Helper()
	dir := t.TempDir()
	var paths []string
	for name, content := range filterTagsFiles {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o666); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	sort.Strings(paths)
	return paths
}

func TestCollectReferencedTags(t *testing.T) {
	paths := writeFilterTagsFiles(t)
	got := make(map[string]bool)
	for _, path := range paths {
		if err := collectReferencedTags(path, got); err != nil {
			t.Fatal(err)
		}
	}
	want := map[string]bool{
		// gobuild.go
		"foo": true,
		"bar": true,
		"baz": true,
		// plusbuild.go
		"qux":   true,
		"quux":  true,
		"corge": true,
		// bom.go
		"bom": true,
		// blockcomment.go
		"block": true,
		// boring.go
		"boringcrypto":              true,
		"goexperiment.boringcrypto": true,
		// name_linux.go
		"linux": true,
		// name_arm64_test.go
		"arm64": true,
		// name_windows_amd64.go
		"windows":       true,
		"amd64":         true,
		"windows_inner": true,
		// name_with_many_parts_js_wasm.go
		"js":   true,
		"wasm": true,
		// name_debug.go: go/build doesn't consult "debug" since it isn't a
		// known GOOS or GOARCH, but it's included regardless.
		"debug": true,
		// asm_amd64.s
		"asm_tag": true,
		// hdr.h
		"hdr_tag": true,
		// blob_darwin.syso
		"darwin": true,
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got referenced tags %v, want %v", sortedKeys(got), sortedKeys(want))
	}
}

func TestRelevantTags(t *testing.T) {
	paths := writeFilterTagsFiles(t)
	got, err := relevantTags([]string{"unrelated", "qux", "foo", "", "foo", "linux", "goexperiment.boringcrypto", "with", "many", "parts"}, paths)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"foo", "goexperiment.boringcrypto", "linux", "qux"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}

	got, err = relevantTags([]string{"foo", "bar"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("got %v for no files, want no tags", got)
	}
}

// TestRelevantTagsPreserveFileSelection verifies that go/build selects the
// same files with only the relevant tags as with all tags, for random subsets
// of a set of candidate tags and a few target platforms.
func TestRelevantTagsPreserveFileSelection(t *testing.T) {
	paths := writeFilterTagsFiles(t)
	candidates := []string{
		"foo", "bar", "baz", "qux", "quux", "corge", "bom", "block",
		"ignored_after_package", "ignored_after_imports",
		"goexperiment.boringcrypto", "linux", "windows", "amd64", "arm64",
		"windows_inner", "asm_tag", "hdr_tag", "not_read", "unrelated",
	}
	platforms := []struct{ goos, goarch string }{
		{"linux", "amd64"},
		{"darwin", "arm64"},
		{"windows", "amd64"},
	}
	rng := rand.New(rand.NewSource(1))
	for _, platform := range platforms {
		for i := 0; i < 1000; i++ {
			var tags []string
			for _, tag := range candidates {
				if rng.Intn(2) == 0 {
					tags = append(tags, tag)
				}
			}
			relevant, err := relevantTags(tags, paths)
			if err != nil {
				t.Fatal(err)
			}
			full := matchedFiles(t, platform.goos, platform.goarch, tags, paths)
			narrowed := matchedFiles(t, platform.goos, platform.goarch, relevant, paths)
			if !reflect.DeepEqual(full, narrowed) {
				t.Fatalf("%s/%s: tags %v select %v, but relevant tags %v select %v",
					platform.goos, platform.goarch, tags, full, relevant, narrowed)
			}
		}
	}
}

func matchedFiles(t *testing.T, goos, goarch string, tags, paths []string) []string {
	t.Helper()
	bctx := build.Default
	bctx.GOOS = goos
	bctx.GOARCH = goarch
	bctx.CgoEnabled = false
	bctx.BuildTags = tags
	var matched []string
	for _, path := range paths {
		dir, base := filepath.Split(path)
		ok, err := bctx.MatchFile(dir, base)
		if err != nil {
			t.Fatalf("MatchFile(%s): %v", path, err)
		}
		if ok {
			matched = append(matched, base)
		}
	}
	return matched
}

func TestTagsFileFlag(t *testing.T) {
	oldTags := build.Default.BuildTags
	defer func() { build.Default.BuildTags = oldTags }()
	build.Default.BuildTags = nil

	path := filepath.Join(t.TempDir(), "tags")
	if err := os.WriteFile(path, []byte("bar\nfoo\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	f := &tagsFileFlag{}
	if err := f.Set(path); err != nil {
		t.Fatal(err)
	}
	if want := []string{"bar", "foo"}; !reflect.DeepEqual(build.Default.BuildTags, want) {
		t.Errorf("got BuildTags %v, want %v", build.Default.BuildTags, want)
	}

	emptyPath := filepath.Join(t.TempDir(), "empty")
	if err := os.WriteFile(emptyPath, nil, 0o666); err != nil {
		t.Fatal(err)
	}
	if err := f.Set(emptyPath); err != nil {
		t.Fatal(err)
	}
	if want := []string{"bar", "foo"}; !reflect.DeepEqual(build.Default.BuildTags, want) {
		t.Errorf("got BuildTags %v after empty file, want %v", build.Default.BuildTags, want)
	}
}

func sortedKeys(m map[string]bool) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
