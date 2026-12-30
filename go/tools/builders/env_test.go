//go:build !windows

package main

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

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
		{
			name:     "VFS overlay",
			args:     []string{"-ivfsoverlay", "relative/path"},
			flags:    cgoAbsEnvFlags,
			expected: []string{"-ivfsoverlay", "RELATIVE/PATH"},
		},
		{
			name:     "joined VFS overlay",
			args:     []string{"-ivfsoverlayrelative/path"},
			flags:    cgoAbsEnvFlags,
			expected: []string{"-ivfsoverlayRELATIVE/PATH"},
		},
		{
			name:     "VFS overlay forwarding",
			args:     []string{"-Xclang", "-ivfsoverlay", "-Xclang", "relative/path"},
			flags:    cgoAbsEnvFlags,
			expected: []string{"-Xclang", "-ivfsoverlay", "-Xclang", "RELATIVE/PATH"},
		},
		{
			name:     "driver flags between forwarded operands",
			args:     []string{"-Xclang", "-ivfsoverlay", "-Isdk/include", "-isystem", "sdk/system", "-Xclang", "relative/path", "-include", "required.h"},
			flags:    cgoAbsEnvFlags,
			expected: []string{"-Xclang", "-ivfsoverlay", "-ISDK/INCLUDE", "-isystem", "SDK/SYSTEM", "-Xclang", "RELATIVE/PATH", "-include", "REQUIRED.H"},
		},
		{
			name:     "driver VFS overlay",
			args:     []string{"-vfsoverlay", "relative/path"},
			flags:    cgoAbsEnvFlags,
			expected: []string{"-vfsoverlay", "RELATIVE/PATH"},
		},
		{
			name:     "linker VFS overlay",
			args:     []string{"-Xlinker", "/vfsoverlay:relative/path"},
			flags:    cgoAbsEnvFlags,
			expected: []string{"-Xlinker", "/vfsoverlay:RELATIVE/PATH"},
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

func TestAbsCCCompilerQuotedVFSOverlay(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   string
		want string
	}{
		{
			name: "absolute",
			in:   `-ivfsoverlay "/abs/overlay.yaml"`,
			want: `-ivfsoverlay "/abs/overlay.yaml"`,
		},
		{
			name: "absolute with single quotes and a space",
			in:   `-Xclang -ivfsoverlay -Xclang '/abs/my overlay.yaml'`,
			want: `-Xclang -ivfsoverlay -Xclang '/abs/my overlay.yaml'`,
		},
		{
			name: "driver flag before the forwarded path",
			in:   `-Xclang -ivfsoverlay -Isdk/include -Xclang "/abs/overlay.yaml"`,
			want: `-Xclang -ivfsoverlay -I` + cgoAbsPlaceholder + `sdk/include -Xclang "/abs/overlay.yaml"`,
		},
		{
			name: "relative",
			in:   `-vfsoverlay "relative/overlay.yaml"`,
			want: `-vfsoverlay "` + cgoAbsPlaceholder + `relative/overlay.yaml"`,
		},
		{
			name: "unquoted relative",
			in:   `-ivfsoverlay relative/overlay.yaml`,
			want: `-ivfsoverlay ` + cgoAbsPlaceholder + `relative/overlay.yaml`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CC", "clang")
			t.Setenv("GO_CC", "")
			t.Setenv("GO_CC_ROOT", "")
			t.Setenv("CGO_CPPFLAGS", tc.in)
			if err := absCCCompiler([]string{"CGO_CPPFLAGS"}, cgoAbsEnvFlags); err != nil {
				t.Fatal(err)
			}
			if got := os.Getenv("CGO_CPPFLAGS"); got != tc.want {
				t.Errorf("got %q, want %q", got, tc.want)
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
