package main

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestOutputRoot(t *testing.T) {
	for _, tc := range []struct {
		path, want string
	}{
		{"bazel-out/k8-fastbuild/bin/external/rules_go+/stdlib_", "bazel-out/k8-fastbuild/"},
		{"bazel-out/cfg/bin/stdlib_", "bazel-out/cfg/"},
		{"external/go_sdk", ""},
		{"", ""},
	} {
		if got := outputRoot(tc.path); got != tc.want {
			t.Errorf("outputRoot(%q) = %q, want %q", tc.path, got, tc.want)
		}
	}
}

func TestRestoreStdlibRoot(t *testing.T) {
	// Longer than a file name can be.
	operand := "@plugins:" + strings.Repeat("lib:", 100)
	args := []string{"-Wl,-rpath," + stdlibRootPlaceholder + "bin/lib", "-rpath", "@loader_path/lib", "-Xlinker", operand}
	if err := restoreStdlibRoot(args, "bazel-out/cfg/"); err != nil {
		t.Fatal(err)
	}
	want := []string{"-Wl,-rpath,bazel-out/cfg/bin/lib", "-rpath", "@loader_path/lib", "-Xlinker", operand}
	if !reflect.DeepEqual(args, want) {
		t.Errorf("got %q, want %q", args, want)
	}
}

func TestRestoreStdlibRootInResponseFile(t *testing.T) {
	// The Go linker writes each argument with %q.
	content := func(root string) string {
		return fmt.Sprintf("%q\n%q\n", "-L"+root+"bin/lib", "-pthread")
	}
	for _, root := range []string{"bazel-out/cfg/", `bazel-out/cfg-"q"/`} {
		response := filepath.Join(t.TempDir(), "response")
		if err := os.WriteFile(response, []byte(content(stdlibRootPlaceholder)), 0o666); err != nil {
			t.Fatal(err)
		}
		if err := restoreStdlibRoot([]string{"@" + response}, root); err != nil {
			t.Fatal(err)
		}
		got, err := os.ReadFile(response)
		if err != nil {
			t.Fatal(err)
		}
		if want := content(root); string(got) != want {
			t.Errorf("got response file %q, want %q", got, want)
		}
	}
}

func TestExpandArgFiles(t *testing.T) {
	for _, tc := range []struct {
		name, content string
		// want is for Go 1.27 and later, wantLines for older versions.
		want, wantLines []string
	}{
		{"backslashes", "-s\r\n-extld=C:\\\\cc\r\n", []string{"-s", `-extld=C:\cc`}, []string{"-s", `-extld=C:\cc`}},
		{"several arguments on a line", "-extld=cc -s\n", []string{"-extld=cc", "-s"}, []string{"-extld=cc -s"}},
		{"quotes", `-extld 'a "b" \c' "\"\$\d" ''`, []string{"-extld", `a "b" \c`, `"$\d`, ""}, []string{`-extld 'a "b" \c' "\"\$\d" ''`}},
		{"escapes", `a\ b\'`, []string{"a b'"}, []string{`a\ b\'`}},
		{"line continuation", "a\\\nb \"c\\\r\nd\"", []string{"ab", "cd"}, []string{`a\`, `b "c\`, `d"`}},
	} {
		dir := t.TempDir()
		outer, inner := filepath.Join(dir, "outer"), filepath.Join(dir, "inner")
		if err := os.WriteFile(inner, []byte(tc.content), 0o666); err != nil {
			t.Fatal(err)
		}
		for _, gccFormat := range []bool{true, false} {
			if err := os.WriteFile(outer, []byte("-w\n"+formatArgForResponseFile("@"+inner, gccFormat)), 0o666); err != nil {
				t.Fatal(err)
			}
			want := tc.wantLines
			if gccFormat {
				want = tc.want
			}
			got, err := expandArgFiles([]string{"@" + outer}, gccFormat)
			if err != nil {
				t.Fatal(err)
			}
			if want = append([]string{"-w"}, want...); !reflect.DeepEqual(got, want) {
				t.Errorf("%s, gccFormat %t: got %q, want %q", tc.name, gccFormat, got, want)
			}
		}
	}
}

func TestLastExtld(t *testing.T) {
	for _, tc := range []struct {
		args  []string
		value string
		found bool
	}{
		{[]string{"-s"}, "", false},
		{[]string{"-extld", "cc"}, "cc", true},
		{[]string{"-extld", "cc", "-extld=gcc", "-s"}, "gcc", true},
		{[]string{"-extld=cc", "--extld", "gcc"}, "gcc", true},
		{[]string{"-extld", "cc", "--extld=", "-extldflags", "-static"}, "", true},
	} {
		if value, found := lastExtld(tc.args); value != tc.value || found != tc.found {
			t.Errorf("lastExtld(%q) = %q, %t; want %q, %t", tc.args, value, found, tc.value, tc.found)
		}
	}
}

func TestSplitCompiler(t *testing.T) {
	file := filepath.Join(t.TempDir(), "a compiler")
	if err := os.WriteFile(file, nil, 0o777); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		value, compiler, rest string
	}{
		{"cc", "cc", ""},
		{"zig cc -target x86_64-linux-gnu", "zig", " cc -target x86_64-linux-gnu"},
		{`'/a b/cc' -m64`, "/a b/cc", " -m64"},
		{file, file, ""},
		{"", "", ""},
	} {
		if compiler, rest := splitCompiler(tc.value); compiler != tc.compiler || rest != tc.rest {
			t.Errorf("splitCompiler(%q) = %q, %q; want %q, %q", tc.value, compiler, rest, tc.compiler, tc.rest)
		}
	}
}
