package main

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestAbsCCLinker(t *testing.T) {
	// Restore the variables set by absCCLinker after the test.
	for _, name := range []string{"GO_CC", "GO_CC_ROOT", builderVerbEnv} {
		t.Setenv(name, "")
	}

	args := []string{"-extld", "some-cc", "-extldflags", "-static"}
	if err := absCCLinker(args); err != nil {
		t.Fatal(err)
	}

	extld := strings.Trim(args[1], `'"`)
	if !filepath.IsAbs(extld) {
		t.Errorf("-extld %q is not absolute", extld)
	}
	builder, err := os.Stat(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(extld); err != nil || !os.SameFile(info, builder) {
		t.Errorf("-extld %q is not this program: %v", extld, err)
	}
	if got := os.Getenv("GO_CC"); got != "some-cc" {
		t.Errorf("GO_CC is %q; want some-cc", got)
	}
	if verb := takeVerbFromEnv(); verb != "cc" {
		t.Errorf("takeVerbFromEnv() = %q; want cc", verb)
	}
	if verb, ok := os.LookupEnv(builderVerbEnv); ok {
		t.Errorf("%s is still set to %q", builderVerbEnv, verb)
	}
}

func TestAbsCCLinkerWithoutExtld(t *testing.T) {
	t.Setenv(builderVerbEnv, "")
	args := []string{"-extldflags", "-static"}
	if err := absCCLinker(args); err != nil {
		t.Fatal(err)
	}
	if verb := os.Getenv(builderVerbEnv); verb != "" {
		t.Errorf("%s is %q; want it unset", builderVerbEnv, verb)
	}
}

func TestQuoteToolPath(t *testing.T) {
	for _, tc := range []struct {
		path, want string
	}{
		{"/a/b/builder", "/a/b/builder"},
		{`C:\a\builder.exe`, `C:\a\builder.exe`},
		{`C:\a b\builder.exe`, `'C:\a b\builder.exe'`},
		{"/a'b\"c/builder", "/a'b\"c/builder"},
		{"/a'b c/builder", `"/a'b c/builder"`},
	} {
		got, err := quoteToolPath(tc.path)
		if err != nil {
			t.Errorf("%s: %v", tc.path, err)
		} else if got != tc.want {
			t.Errorf("%s: got %s, want %s", tc.path, got, tc.want)
		}
	}
	if got, err := quoteToolPath(`/a'b"c d/builder`); err == nil {
		t.Errorf("got %s for a path with both kinds of quotes, want an error", got)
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
