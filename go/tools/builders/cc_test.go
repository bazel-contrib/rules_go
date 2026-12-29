package main

import (
	"os"
	"path/filepath"
	"reflect"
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
	response := filepath.Join(t.TempDir(), "response")
	content := `"-L` + stdlibRootPlaceholder + `bin/lib"` + "\n" + `"-pthread"` + "\n"
	if err := os.WriteFile(response, []byte(content), 0o666); err != nil {
		t.Fatal(err)
	}

	args := []string{"-Wl,-rpath," + stdlibRootPlaceholder + "bin/lib", "@" + response, "-rpath", "@loader_path/lib"}
	if err := restoreStdlibRoot(args, "bazel-out/cfg/"); err != nil {
		t.Fatal(err)
	}

	want := []string{"-Wl,-rpath,bazel-out/cfg/bin/lib", "@" + response, "-rpath", "@loader_path/lib"}
	if !reflect.DeepEqual(args, want) {
		t.Errorf("got %q, want %q", args, want)
	}
	got, err := os.ReadFile(response)
	if err != nil {
		t.Fatal(err)
	}
	if want := `"-Lbazel-out/cfg/bin/lib"` + "\n" + `"-pthread"` + "\n"; string(got) != want {
		t.Errorf("got response file %q, want %q", got, want)
	}
}

func TestLastExtld(t *testing.T) {
	for _, tc := range []struct {
		args   []string
		index  int
		prefix string
	}{
		{[]string{"-s"}, -1, ""},
		{[]string{"-extld", "cc"}, 1, ""},
		{[]string{"-extld", "cc", "-extld=gcc", "-s"}, 2, "-extld="},
		{[]string{"-extld=cc", "--extld", "gcc"}, 2, ""},
		{[]string{"--extld=gcc", "-extldflags", "-static", "-extld"}, 0, "--extld="},
	} {
		if index, prefix := lastExtld(tc.args); index != tc.index || prefix != tc.prefix {
			t.Errorf("lastExtld(%q) = %d, %q; want %d, %q", tc.args, index, prefix, tc.index, tc.prefix)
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
