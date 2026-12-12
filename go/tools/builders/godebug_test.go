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
	"testing"
)

const testGodebugTable = `package godebugs

type Info struct {
	Name    string
	Package string
	Changed int
	Old     string
	Opaque  bool
}

var All = []Info{
	{Name: "fips140", Package: "crypto/fips140", Opaque: true},
	{Name: "httpmuxgo121", Package: "net/http", Changed: 22, Old: "1"},
	{Name: "panicnil", Package: "runtime", Changed: 21, Old: "1"},
	{Name: "x509sha256skid", Package: "crypto/x509", Changed: 25, Old: "0"},
}

type RemovedInfo struct {
	Name    string
	Removed int
}

var Removed = []RemovedInfo{
	{Name: "x509sha1", Removed: 24},
}
`

func TestReadGodebugTable(t *testing.T) {
	path := filepath.Join(t.TempDir(), "table.go")
	if err := os.WriteFile(path, []byte(testGodebugTable), 0o666); err != nil {
		t.Fatal(err)
	}
	got, err := readGodebugTable(path)
	if err != nil {
		t.Fatal(err)
	}
	want := []godebugInfo{
		{Name: "fips140"},
		{Name: "httpmuxgo121", Changed: 22, Old: "1"},
		{Name: "panicnil", Changed: 21, Old: "1"},
		{Name: "x509sha256skid", Changed: 25, Old: "0"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func TestDefaultGODEBUG(t *testing.T) {
	table := []godebugInfo{
		{Name: "fips140"},
		{Name: "httpmuxgo121", Changed: 22, Old: "1"},
		{Name: "panicnil", Changed: 21, Old: "1"},
		{Name: "x509sha256skid", Changed: 25, Old: "0"},
	}
	for _, tc := range []struct {
		name       string
		goVersion  string
		directives []string
		fips       bool
		want       string
	}{
		{name: "current", goVersion: "1.25.0", want: ""},
		{name: "newer than table", goVersion: "1.27", want: ""},
		{name: "minor version", goVersion: "1.22", want: "x509sha256skid=0"},
		{name: "patch version", goVersion: "1.21.3", want: "httpmuxgo121=1,x509sha256skid=0"},
		{name: "before godebug", goVersion: "1.16", want: "httpmuxgo121=1,panicnil=1,x509sha256skid=0"},
		{name: "prerelease", goVersion: "1.21rc1", want: ""},
		{name: "no main module", want: ""},
		{
			name:       "directives override",
			goVersion:  "1.21",
			directives: []string{"panicnil=1", "httpmuxgo121=0", "panicnil=0"},
			want:       "httpmuxgo121=0,panicnil=0,x509sha256skid=0",
		},
		{
			name:       "default directive",
			goVersion:  "1.25.0",
			directives: []string{"default=go1.21", "httpmuxgo121=0"},
			want:       "httpmuxgo121=0,x509sha256skid=0",
		},
		{name: "fips", goVersion: "1.22.1", fips: true, want: "fips140=on,x509sha256skid=0"},
		{name: "fips without main module", fips: true, want: "fips140=on"},
		{name: "fips overridden", goVersion: "1.25", directives: []string{"fips140=only"}, fips: true, want: "fips140=only"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := defaultGODEBUG(table, tc.goVersion, tc.directives, tc.fips)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}
