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
	"path"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// Set via x_defs. The SDK's directory in the runfiles tree is its canonical
// repository name, which isn't known statically.
var goSDKRootFileRlocationPath string

func TestCollectGodebugDirectives(t *testing.T) {
	dir := t.TempDir()
	files := map[string]string{
		"a.go": `// Copyright notice.

//go:debug panicnil=1
//go:build !nosuchtag

//go:debug httpmuxgo121=0 // comment
package main

//go:debug ignored=1 after the package clause
`,
		"b.go": `/* block comment */
//go:debug
// +build ignore_this_constraint_style

package main
`,
		"excluded.go": `//go:build nosuchtag

//go:debug panicnil=0

package main
`,
	}
	var srcs []fileInfo
	for _, name := range []string{"a.go", "b.go", "excluded.go"} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(files[name]), 0o666); err != nil {
			t.Fatal(err)
		}
		fi, err := readFileInfo(build.Default, path)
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
	want := []godebugDirective{
		{Pos: filepath.Join(dir, "a.go") + ":3:1", Text: "//go:debug panicnil=1"},
		{Pos: filepath.Join(dir, "a.go") + ":6:1", Text: "//go:debug httpmuxgo121=0 // comment"},
		{Pos: filepath.Join(dir, "b.go") + ":2:1", Text: "//go:debug"},
	}
	for i := range got {
		// Positions are relative to the working directory where possible.
		if !filepath.IsAbs(got[i].Pos) {
			cwd, _ := os.Getwd()
			got[i].Pos = filepath.Join(cwd, got[i].Pos)
		}
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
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

func TestWithGodebug(t *testing.T) {
	for _, tc := range []struct{ in, want string }{
		{"", "fips140=on"},
		{"panicnil=1", "fips140=on,panicnil=1"},
		{"asynctimerchan=1,x509sha1=1", "asynctimerchan=1,fips140=on,x509sha1=1"},
		{"fips140=off,panicnil=1", "fips140=off,panicnil=1"},
	} {
		if got := withGodebug(tc.in, "fips140", "on"); got != tc.want {
			t.Errorf("withGodebug(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func directives(pos string, texts ...string) []godebugDirective {
	var ds []godebugDirective
	for i, text := range texts {
		ds = append(ds, godebugDirective{Pos: pos + ":" + string(rune('1'+i)) + ":1", Text: text})
	}
	return ds
}

func TestDefaultGODEBUG(t *testing.T) {
	goenv := &env{sdk: filepath.Join("..", path.Dir(goSDKRootFileRlocationPath))}
	for _, tc := range []struct {
		name       string
		file       string
		content    string
		directives [][]godebugDirective
		want       []string
		wantExact  *string
		wantErr    []string
	}{
		{
			name:      "nothing",
			wantExact: new(string),
		},
		{
			name:       "no main module",
			directives: [][]godebugDirective{directives("main.go", "//go:debug panicnil=1")},
			wantExact:  ptr("panicnil=1"),
		},
		{
			name:       "go.mod",
			file:       "go.mod",
			content:    "module example.com/m\n\ngo\t1.21 // comment\n\nrequire example.com/dep v1.0.0\n\ngodebug (\n\thttpmuxgo121=0\n)\n",
			directives: [][]godebugDirective{directives("main.go", "//go:debug panicnil=1")},
			want:       []string{"asynctimerchan=1", "httpmuxgo121=0", "panicnil=1"},
		},
		{
			name:    "go.mod without graph pruning",
			file:    "go.mod",
			content: "module example.com/m\n\ngo 1.16\n\nrequire example.com/dep v1.0.0\n",
			want:    []string{"asynctimerchan=1", "panicnil=1"},
		},
		{
			name:      "go.mod newer than the SDK",
			file:      "go.mod",
			content:   "module example.com/m\n\ngo 1.999\n\ntoolchain go1.999.1\n",
			wantExact: new(string),
		},
		{
			name:    "go.work",
			file:    "go.work",
			content: "go 1.22\n\ngodebug panicnil=1\n\nuse (\n\t.\n\t./sub\n\t../other\n)\n",
			want:    []string{"asynctimerchan=1", "panicnil=1"},
		},
		{
			name: "test",
			directives: [][]godebugDirective{
				directives("lib.go", "//go:debug panicnil=1"),
				directives("x_test.go", "//go:debug panicnil=0"),
			},
			wantExact: ptr("panicnil=0"),
		},
		{
			name:    "unknown godebug in go.mod",
			file:    "go.mod",
			content: "module example.com/m\n\ngo 1.21\n\ngodebug nosuchkey=1\n",
			wantErr: []string{`unknown godebug "nosuchkey"`},
		},
		{
			name: "invalid directives",
			directives: [][]godebugDirective{
				directives("a.go", "//go:debug panicnil=1", "//go:debug panicnil=1", "//go:debug nosuchkey=1"),
				directives("x_test.go", "//go:debug"),
			},
			wantErr: []string{
				"a.go:2:1: repeated //go:debug for panicnil\n\ta.go:1:1: previous //go:debug",
				`a.go:3:1: invalid //go:debug: unknown //go:debug setting "nosuchkey"`,
				"x_test.go:1:1: invalid //go:debug: missing key=value",
			},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var file string
			if tc.file != "" {
				file = filepath.Join(t.TempDir(), tc.file)
				if err := os.WriteFile(file, []byte(tc.content), 0o666); err != nil {
					t.Fatal(err)
				}
			}
			got, err := defaultGODEBUG(goenv, file, tc.directives)
			if tc.wantErr != nil {
				if err == nil {
					t.Fatalf("got %q, want an error", got)
				}
				for _, want := range tc.wantErr {
					if !strings.Contains(err.Error(), want) {
						t.Errorf("got error:\n%v\nwant it to contain %q", err, want)
					}
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if tc.wantExact != nil && got != *tc.wantExact {
				t.Errorf("got %q, want %q", got, *tc.wantExact)
			}
			for _, want := range tc.want {
				if !strings.Contains(","+got+",", ","+want+",") {
					t.Errorf("got %q, want it to contain %q", got, want)
				}
			}
		})
	}
}

func ptr(s string) *string { return &s }
