//go:build !windows

package main

import (
	"os"
	"path/filepath"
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

func TestAbsCCLinker(t *testing.T) {
	argFile := filepath.Join(t.TempDir(), "args")
	if err := os.WriteFile(argFile, []byte("-extld=other-cc\n"), 0o666); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		goos, last, compiler, extld string
	}{
		{"linux", "-s", "toolchain-cc", "WRAPPER"},
		{"linux", "-extld=", "gcc", "WRAPPER"},
		{"darwin", "-extld=", "clang", "WRAPPER"},
		{"linux", "@" + argFile, "other-cc", "WRAPPER"},
		{"linux", "-extld=gcc -Wl,-rpath,/home/o'brien/lib", "gcc", "WRAPPER -Wl,-rpath,/home/o'brien/lib"},
		// The Go linker needs no space after a closing quote.
		{"linux", `-extld="a cc"-m64 "-DA=b c"`, "a cc", `WRAPPER -m64 "-DA=b c"`},
	} {
		t.Setenv("GOOS", tc.goos)
		t.Setenv("GO_CC", "")
		t.Setenv("GO_CC_ROOT", "")
		args, cleanup, err := absCCLinker([]string{"-extld", "toolchain-cc", tc.last})
		if err != nil {
			t.Fatal(err)
		}
		cleanup()
		if got := os.Getenv("GO_CC"); got != tc.compiler {
			t.Errorf("%s: GO_CC is %q, want %q", tc.last, got, tc.compiler)
		}
		if len(args) != 5 || args[3] != "-extld" {
			t.Errorf("%s: %q doesn't end with -extld", tc.last, args)
			continue
		}
		before, after, _ := strings.Cut(tc.extld, "WRAPPER")
		wrapper := strings.TrimSuffix(strings.TrimPrefix(args[4], before), after)
		if before+wrapper+after != args[4] || verbFromName(strings.TrimSuffix(wrapper, filepath.Ext(wrapper))) != "cc" {
			t.Errorf("%s: -extld is %q, want %q with the cc wrapper", tc.last, args[4], tc.extld)
		}
	}
}
