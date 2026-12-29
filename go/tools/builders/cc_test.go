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
