//go:build !windows

package main

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestCommandGOROOT(t *testing.T) {
	t.Setenv("GOROOT", "inherited")
	e := &env{sdk: "sdk"}
	if err := e.checkFlags(); err != nil {
		t.Fatal(err)
	}
	if e.goroot != "inherited" {
		t.Fatalf("inherited GOROOT = %q, want inherited", e.goroot)
	}

	e = &env{sdk: "sdk", goroot: "target"}
	if err := e.checkFlags(); err != nil {
		t.Fatal(err)
	}
	check := func(overrides []string, want string) {
		t.Helper()
		cmd := e.command([]string{"go"}, overrides)
		if got, _ := lookupEnv(cmd.Environ(), "GOROOT"); got != want {
			t.Errorf("command GOROOT = %q, want %q", got, want)
		}
	}
	check([]string{"GOROOT=linker"}, "linker")
	check(nil, "target")
	if got := os.Getenv("GOROOT"); got != "inherited" {
		t.Errorf("parent GOROOT = %q, want inherited", got)
	}
}

func TestVerbFromName(t *testing.T) {
	testCases := []struct {
		name string
		verb string
	}{
		{"/a/b/c/d/builder", ""},
		{"builder", ""},
		{"/a/b/c/d/builder-cc", "cc"},
		{"builder-ld", "ld"},
		{"c:\\builder\\builder.exe", ""},
		{"c:\\builder with spaces\\builder-cc.exe", "cc"},
	}

	for _, tc := range testCases {
		result := verbFromName(tc.name)
		if result != tc.verb {
			t.Fatalf("retrieved invalid verb %q from name %q", result, tc.name)
		}
	}
}

func TestTransformArgs(t *testing.T) {
	upper := func(s string) string { return strings.ToUpper(s) }

	testCases := []struct {
		name     string
		args     []string
		flags    []string
		expected []string
	}{
		{
			name:     "space-separated",
			args:     []string{"-isystem", "relative/path"},
			flags:    []string{"-isystem"},
			expected: []string{"-isystem", "RELATIVE/PATH"},
		},
		{
			name:     "equals-separated",
			args:     []string{"-isystem=relative/path"},
			flags:    []string{"-isystem"},
			expected: []string{"-isystem=RELATIVE/PATH"},
		},
		{
			name:     "concatenated",
			args:     []string{"-Irelative/path"},
			flags:    []string{"-I"},
			expected: []string{"-IRELATIVE/PATH"},
		},
		{
			name:     "xclang forwarding",
			args:     []string{"-Xclang", "-internal-isystem", "-Xclang", "relative/path"},
			flags:    []string{"-internal-isystem"},
			expected: []string{"-Xclang", "-internal-isystem", "-Xclang", "RELATIVE/PATH"},
		},
		{
			name:     "extern-C forwarding",
			args:     []string{"-Xclang", "-internal-externc-isystem", "-Xclang", "relative/path"},
			flags:    cgoAbsEnvFlags,
			expected: []string{"-Xclang", "-internal-externc-isystem", "-Xclang", "RELATIVE/PATH"},
		},
		{
			name:     "early C forwarding",
			args:     []string{"-Xpreprocessor", "-internal-externc-isystem", "-Xpreprocessor", "relative/path"},
			flags:    cgoAbsEnvFlags,
			expected: []string{"-Xpreprocessor", "-internal-externc-isystem", "-Xpreprocessor", "RELATIVE/PATH"},
		},
		{
			name:     "early C++ forwarding",
			args:     []string{"-Xpreprocessor", "-internal-isystem", "-Xpreprocessor", "relative/path"},
			flags:    cgoAbsEnvFlags,
			expected: []string{"-Xpreprocessor", "-internal-isystem", "-Xpreprocessor", "RELATIVE/PATH"},
		},
		{
			name:     "joined C++ path",
			args:     []string{"-stdlib++-isystemrelative/path"},
			flags:    cgoAbsEnvFlags,
			expected: []string{"-stdlib++-isystemRELATIVE/PATH"},
		},
	}

	for _, tc := range testCases {
		t.Run(tc.name, func(t *testing.T) {
			args := make([]string, len(tc.args))
			copy(args, tc.args)
			transformArgs(args, tc.flags, upper)
			if !reflect.DeepEqual(args, tc.expected) {
				t.Errorf("got %v, want %v", args, tc.expected)
			}
		})
	}
}

func TestEncodeResponseFileArg(t *testing.T) {
	for _, tc := range []struct {
		name string
		arg  string
		want string
	}{
		{
			name: "empty",
			arg:  "",
			want: `""`,
		},
		{
			name: "unchanged without special characters",
			arg:  "-pthread",
			want: "-pthread",
		},
		{
			name: "keeps whitespace in one argument",
			arg:  "-target x86_64-linux-gnu --sysroot=/dev/null",
			want: `"-target x86_64-linux-gnu --sysroot=/dev/null"`,
		},
		{
			name: "escapes special characters",
			arg:  `-Wl,-rpath,$ORIGIN -X "quoted" C:\tmp\lib`,
			want: `"-Wl,-rpath,\$ORIGIN -X \"quoted\" C:\\tmp\\lib"`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := encodeResponseFileArg(tc.arg); got != tc.want {
				t.Fatalf("encodeResponseFileArg(%q) = %q; want %q", tc.arg, got, tc.want)
			}
		})
	}
}
