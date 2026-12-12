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
	"os"
	"path/filepath"
	"reflect"
	"strings"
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
	Old     func(string) bool
}

var Removed = []RemovedInfo{
	{Name: "x509sha1", Removed: 24, Old: one},
	{Name: "tlskyber", Removed: 24, Old: zero},
	{Name: "asynctimerchan", Removed: 27, Old: func(s string) bool { return s == "1" || s == "2" }},
	{Name: "weird", Removed: 27, Old: func(s string) bool { return len(s) > 3 }},
}

func zero(s string) bool { return s == "0" }
func one(s string) bool  { return s == "1" }

func Lookup(name string) *Info { return nil }
`

func writeTestGodebugTable(t *testing.T) *godebugTable {
	t.Helper()
	path := filepath.Join(t.TempDir(), "table.go")
	if err := os.WriteFile(path, []byte(testGodebugTable), 0o666); err != nil {
		t.Fatal(err)
	}
	table, err := readGodebugTable(path)
	if err != nil {
		t.Fatal(err)
	}
	return table
}

func TestReadGodebugTable(t *testing.T) {
	got := writeTestGodebugTable(t)
	want := &godebugTable{
		all: []godebugInfo{
			{Name: "fips140"},
			{Name: "httpmuxgo121", Changed: 22, Old: "1"},
			{Name: "panicnil", Changed: 21, Old: "1"},
			{Name: "x509sha256skid", Changed: 25, Old: "0"},
		},
		removed: []removedGodebugInfo{
			{Name: "x509sha1", Removed: 24, Old: []string{"1"}},
			{Name: "tlskyber", Removed: 24, Old: []string{"0"}},
			{Name: "asynctimerchan", Removed: 27, Old: []string{"1", "2"}},
			{Name: "weird", Removed: 27},
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %+v, want %+v", got, want)
	}
}

func TestReadGodebugTableWithoutRemoved(t *testing.T) {
	path := filepath.Join(t.TempDir(), "table.go")
	src := testGodebugTable[:strings.Index(testGodebugTable, "type RemovedInfo")]
	if err := os.WriteFile(path, []byte(src), 0o666); err != nil {
		t.Fatal(err)
	}
	table, err := readGodebugTable(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(table.all) != 4 || table.removed != nil {
		t.Errorf("got %+v", table)
	}
}

func TestDefaultGODEBUG(t *testing.T) {
	table := writeTestGodebugTable(t)
	d := func(k, v string) godebugDirective {
		return godebugDirective{Pos: "main.go:1:1", Key: k, Value: v}
	}
	for _, tc := range []struct {
		name       string
		goVersion  string
		godebugs   []string
		directives []godebugDirective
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
			name:      "go.mod godebug overrides version",
			goVersion: "1.21",
			godebugs:  []string{"panicnil=1", "httpmuxgo121=0", "panicnil=0"},
			want:      "httpmuxgo121=0,panicnil=0,x509sha256skid=0",
		},
		{
			name:       "directives override go.mod godebug",
			goVersion:  "1.21",
			godebugs:   []string{"httpmuxgo121=0", "panicnil=1"},
			directives: []godebugDirective{d("httpmuxgo121", "2"), d("panicnil", "0")},
			want:       "httpmuxgo121=2,panicnil=0,x509sha256skid=0",
		},
		{
			name:       "later directives win",
			goVersion:  "1.25",
			directives: []godebugDirective{d("panicnil", "1"), d("panicnil", "0")},
			want:       "panicnil=0",
		},
		{
			name:      "default in go.mod",
			goVersion: "1.25.0",
			godebugs:  []string{"default=go1.21", "httpmuxgo121=0"},
			want:      "httpmuxgo121=0,x509sha256skid=0",
		},
		{
			name:       "default directive overrides go.mod default",
			goVersion:  "1.25.0",
			godebugs:   []string{"default=go1.21"},
			directives: []godebugDirective{d("default", "go1.22")},
			want:       "x509sha256skid=0",
		},
		{
			name:       "default directive without main module",
			directives: []godebugDirective{d("default", "go1.20")},
			want:       "httpmuxgo121=1,panicnil=1,x509sha256skid=0",
		},
		{
			name:       "directives without main module",
			directives: []godebugDirective{d("panicnil", "1")},
			want:       "panicnil=1",
		},
		{
			name:      "removed setting with new value",
			goVersion: "1.25",
			godebugs:  []string{"asynctimerchan=0", "weird=whatever"},
			want:      "asynctimerchan=0,weird=whatever",
		},
		{name: "fips", goVersion: "1.22.1", fips: true, want: "fips140=on,x509sha256skid=0"},
		{name: "fips without main module", fips: true, want: "fips140=on"},
		{name: "fips overridden", goVersion: "1.25", godebugs: []string{"fips140=only"}, fips: true, want: "fips140=only"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := defaultGODEBUG(table, "1.25.3", tc.goVersion, tc.godebugs, tc.directives, tc.fips)
			if err != nil {
				t.Fatal(err)
			}
			if got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
			}
		})
	}
}

func TestDefaultGODEBUGErrors(t *testing.T) {
	table := writeTestGodebugTable(t)
	for _, tc := range []struct {
		name       string
		godebugs   []string
		directives []godebugDirective
		want       []string
	}{
		{
			name:     "unknown go.mod godebug",
			godebugs: []string{"nosuchkey=1"},
			want:     []string{`go_sdk.from_file: invalid godebug "nosuchkey=1": unknown godebug "nosuchkey"`},
		},
		{
			name:       "unknown directive",
			directives: []godebugDirective{{Pos: "main.go:2:1", Key: "nosuchkey", Value: "1"}},
			want:       []string{`main.go:2:1: invalid //go:debug: unknown //go:debug setting "nosuchkey"`},
		},
		{
			name:     "removed setting with old value",
			godebugs: []string{"x509sha1=1"},
			want:     []string{`removed GODEBUG "x509sha1" set to old value "1" (https://go.dev/doc/godebug#go-124)`},
		},
		{
			name:       "removed setting with other old value",
			directives: []godebugDirective{{Pos: "main_test.go:1:1", Key: "asynctimerchan", Value: "2"}},
			want:       []string{`main_test.go:1:1: invalid //go:debug: removed GODEBUG "asynctimerchan" set to old value "2"`},
		},
		{
			name:       "default too new",
			directives: []godebugDirective{{Pos: "main.go:1:1", Key: "default", Value: "go1.26"}},
			want:       []string{`main.go:1:1: invalid //go:debug: default=go1.26 too new (toolchain is go1.25.3)`},
		},
		{
			name:     "invalid default",
			godebugs: []string{"default=1.21"},
			want:     []string{"value for default= must be goVERSION"},
		},
		{
			name:       "all errors",
			godebugs:   []string{"a=1"},
			directives: []godebugDirective{{Pos: "main.go:1:1", Key: "b", Value: "1"}},
			want:       []string{`unknown godebug "a"`, `main.go:1:1: invalid //go:debug: unknown //go:debug setting "b"`},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := defaultGODEBUG(table, "1.25.3", "1.25", tc.godebugs, tc.directives, false)
			if err == nil {
				t.Fatal("got no error")
			}
			for _, want := range tc.want {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("got error %q, want it to contain %q", err, want)
				}
			}
		})
	}
	if _, err := defaultGODEBUG(table, "1.26.0", "1.25", nil, []godebugDirective{{Pos: "x", Key: "default", Value: "go1.26"}}, false); err != nil {
		t.Errorf("default equal to the toolchain version: %v", err)
	}
}

func TestParseGoDebug(t *testing.T) {
	for _, tc := range []struct {
		text, key, value, err string
	}{
		{text: "//go:debug panicnil=1", key: "panicnil", value: "1"},
		{text: "//go:debug\tpanicnil=1  ", key: "panicnil", value: "1"},
		{text: "//go:debug default=go1.21", key: "default", value: "go1.21"},
		{text: "//go:debugger", err: errNotGoDebug.Error()},
		{text: "//go:build linux", err: errNotGoDebug.Error()},
		{text: "//go:debug", err: "missing key=value"},
		{text: "//go:debug panicnil", err: "missing key=value"},
		{text: "//go:debug panicnil=1 // comment", err: "value contains space"},
		{text: "//go:debug a b=1", err: "key contains space"},
		{text: "//go:debug a,b=1", err: "key contains comma"},
		{text: "//go:debug a=1,b=2", err: "value contains comma"},
		{text: "//go:debug default=1.21", err: "value for default= must be goVERSION"},
		{text: "//go:debug default=go1.21.x", err: "value for default= must be goVERSION"},
		{text: "//go:debug default=go1.21x", key: "default", value: "go1.21x"},
	} {
		k, v, err := parseGoDebug(tc.text)
		if tc.err != "" {
			if err == nil || err.Error() != tc.err {
				t.Errorf("parseGoDebug(%q): got error %v, want %q", tc.text, err, tc.err)
			}
			continue
		}
		if err != nil || k != tc.key || v != tc.value {
			t.Errorf("parseGoDebug(%q) = %q, %q, %v; want %q, %q", tc.text, k, v, err, tc.key, tc.value)
		}
	}
}

func TestCollectGodebugDirectives(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"a.go": `// Copyright notice.

//go:debug panicnil=1
//go:build !nosuchtag

//go:debug httpmuxgo121=0
package main

//go:debug ignored=1 after the package clause
`,
		"b.go": `/* block comment */
//go:debug x509sha256skid=0
// +build ignore_this_constraint_style

package main
`,
		"excluded.go": `//go:build nosuchtag

//go:debug panicnil=0

package main
`,
	}
	var srcs []fileInfo
	for name, content := range files {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(content), 0o666); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"a.go", "b.go", "excluded.go"} {
		fi, err := readFileInfo(build.Default, filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		if fi.matched {
			srcs = append(srcs, fi)
		}
	}
	got, err := collectGodebugDirectives(srcs)
	if err != nil {
		t.Fatal(err)
	}
	var gotKV []string
	for _, d := range got {
		gotKV = append(gotKV, d.Key+"="+d.Value)
		if !strings.HasSuffix(d.Pos, ".go:3:1") && !strings.HasSuffix(d.Pos, ".go:6:1") && !strings.HasSuffix(d.Pos, ".go:2:1") {
			t.Errorf("unexpected position %q", d.Pos)
		}
	}
	want := []string{"panicnil=1", "httpmuxgo121=0", "x509sha256skid=0"}
	if !reflect.DeepEqual(gotKV, want) {
		t.Errorf("got %v, want %v", gotKV, want)
	}

	path := filepath.Join(dir, "directives.txt")
	if err := writeGodebugDirectives(path, got); err != nil {
		t.Fatal(err)
	}
	read, err := readGodebugDirectives(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(read, got) {
		t.Errorf("round trip: got %v, want %v", read, got)
	}
}

func TestCollectGodebugDirectivesErrors(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"a.go": "//go:debug panicnil=1\n//go:debug panicnil=0\n\npackage main\n",
		"b.go": "//go:debug panicnil=2\n//go:debug\n//go:debug x=1,2\n\npackage main\n",
	}
	var srcs []fileInfo
	for _, name := range []string{"a.go", "b.go"} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(files[name]), 0o666); err != nil {
			t.Fatal(err)
		}
		fi, err := readFileInfo(build.Default, path)
		if err != nil {
			t.Fatal(err)
		}
		srcs = append(srcs, fi)
	}
	_, err := collectGodebugDirectives(srcs)
	if err == nil {
		t.Fatal("got no error")
	}
	for _, want := range []string{
		"a.go:2:1: repeated //go:debug for panicnil\n\t",
		"a.go:1:1: previous //go:debug",
		"b.go:1:1: repeated //go:debug for panicnil",
		"b.go:2:1: invalid //go:debug: missing key=value",
		"b.go:3:1: invalid //go:debug: value contains comma",
	} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("got error %q, want it to contain %q", err, want)
		}
	}
}

func TestGover(t *testing.T) {
	for _, tc := range []struct {
		x, y string
		want int
	}{
		{"1.21", "1.21.0", -1},
		{"1.21rc1", "1.21.0", -1},
		{"1.21", "1.21rc1", -1},
		{"1.20", "1.20.0", 0},
		{"1.26", "1.25.9", 1},
		{"1.10", "1.9", 1},
		{"1.21.10", "1.21.9", 1},
		{"invalid", "1.21", -1},
	} {
		if got := goverCompare(tc.x, tc.y); got != tc.want {
			t.Errorf("goverCompare(%q, %q) = %d, want %d", tc.x, tc.y, got, tc.want)
		}
	}
	for v, want := range map[string]string{
		"go1.25.3":                    "1.25.3",
		"go1.24.1 X:boringcrypto":     "1.24.1",
		"go1.22.0-bigcorp":            "1.22.0",
		"go1.26rc2":                   "1.26rc2",
		"devel go1.27-abcdef Mon Jan": "1.27",
		"weird":                       "",
	} {
		if got := goverLocal(v); got != want {
			t.Errorf("goverLocal(%q) = %q, want %q", v, got, want)
		}
	}
}
