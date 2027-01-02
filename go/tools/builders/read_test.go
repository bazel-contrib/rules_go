/* Copyright 2016 The Bazel Authors. All rights reserved.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

   http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package main

import (
	"go/build"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/bazelbuild/rules_go/go/runfiles"
)

func TestReadFileInfoEmbeds(t *testing.T) {
	rf, err := runfiles.New()
	if err != nil {
		t.Fatalf("Error creating runfiles: %v", err)
	}

	f, err := rf.Rlocation("io_bazel_rules_go/go/tools/builders/read_test_fixture.go")
	if err != nil {
		t.Fatalf("Unable to get test file: %v", err)
	}

	fileInfo, err := readFileInfo(build.Default, f)
	if err != nil {
		t.Fatalf("readFileInfo: %v", err)
	}

	numExpectedEmbeds := 2
	if len(fileInfo.embeds) != numExpectedEmbeds {
		t.Fatalf("did not find expected number of file embeds! found %d got %d", len(fileInfo.embeds), numExpectedEmbeds)
	}
}

func TestReadFileInfoBOM(t *testing.T) {
	const content = `//go:build !ignore

package bom

// #include <stdlib.h>
import "C"

import (
	_ "embed"
	"fmt"
)

//go:embed data.txt
var data string

func main() {
	fmt.Println(data)
}
`
	type summary struct {
		Matched bool
		IsCgo   bool
		Pkg     string
		Imports []string
		Embeds  []string
	}
	read := func(name, src string) summary {
		t.Helper()
		path := filepath.Join(t.TempDir(), name)
		if err := os.WriteFile(path, []byte(src), 0o666); err != nil {
			t.Fatal(err)
		}
		fi, err := readFileInfo(build.Default, path)
		if err != nil {
			t.Fatalf("readFileInfo(%s): %v", name, err)
		}
		s := summary{Matched: fi.matched, IsCgo: fi.isCgo, Pkg: fi.pkg}
		for _, imp := range fi.imports {
			s.Imports = append(s.Imports, imp.path)
		}
		for _, emb := range fi.embeds {
			s.Embeds = append(s.Embeds, emb.pattern)
		}
		return s
	}

	want := read("nobom.go", content)
	wantFromSource := summary{
		Matched: build.Default.CgoEnabled,
		IsCgo:   true,
		Pkg:     "bom",
		Imports: []string{"C", "embed", "fmt"},
		Embeds:  []string{"data.txt"},
	}
	if !reflect.DeepEqual(want, wantFromSource) {
		t.Fatalf("file without BOM: got %+v, want %+v", want, wantFromSource)
	}

	if got := read("bom.go", "\xef\xbb\xbf"+content); !reflect.DeepEqual(got, want) {
		t.Errorf("file with BOM: got %+v, want %+v", got, want)
	}
}
