package bzltestutil

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"testing/iotest"
)

func TestConvertCoverToLcov(t *testing.T) {
	var tests = []struct {
		name         string
		goCover      string
		expectedLcov string
	}{
		{
			"empty",
			"",
			"",
		},
		{
			"mode only",
			"mode: atomic\n",
			"",
		},
		{
			"single file",
			`mode: count
file.go:0.4,2.10 1 0
`,
			`SF:file.go
DA:0,0
DA:1,0
DA:2,0
LH:0
LF:3
end_of_record
`,
		},
		{
			"blocks without statements",
			`mode: set
file.go:3.24,3.45 1 1
file.go:5.36,5.37 0 0
empty.go:1.30,1.31 0 0
`,
			`SF:file.go
DA:3,1
LH:1
LF:1
end_of_record
SF:empty.go
LH:0
LF:0
end_of_record
`,
		},
		{
			"narrow ranges",
			`mode: atomic
path/to/pkg/file.go:0.1,0.2 5 1
path/to/pkg/file2.go:1.2,1.2 4 2
`,
			`SF:path/to/pkg/file.go
DA:0,1
LH:1
LF:1
end_of_record
SF:path/to/pkg/file2.go
DA:1,2
LH:1
LF:1
end_of_record
`,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := strings.NewReader(tt.goCover)
			var out strings.Builder
			err := convertCoverToLcov(in, &out)
			if err != nil {
				t.Errorf("convertCoverToLcov returned unexpected error: %+v", err)
			}
			actualLcov := out.String()
			if actualLcov != tt.expectedLcov {
				t.Errorf("covertCoverToLcov returned:\n%q\n, expected:\n%q\n", actualLcov, tt.expectedLcov)
			}
		})
	}
}

type errWriter struct{ err error }

func (w errWriter) Write([]byte) (int, error) { return 0, w.err }

func TestConvertCoverToLcovIOError(t *testing.T) {
	const profile = "mode: set\nfile.go:1.1,1.2 1 1\n"
	want := errors.New("input/output error")
	if got := convertCoverToLcov(strings.NewReader(profile), errWriter{want}); got != want {
		t.Errorf("write: got error %v, want %v", got, want)
	}
	if got := convertCoverToLcov(io.MultiReader(strings.NewReader(profile), iotest.ErrReader(want)), io.Discard); got != want {
		t.Errorf("read: got error %v, want %v", got, want)
	}
}

func setCoverageDir(t *testing.T) {
	oldCoverageDir := coverageDir
	coverageDir = t.TempDir()
	t.Cleanup(func() { coverageDir = oldCoverageDir })
}

func checkFiles(t *testing.T, dir string, want ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got files %q in %s, want %q", got, dir, want)
	}
}

func TestConvertCoverToLcovPrivateDir(t *testing.T) {
	setCoverageDir(t)
	covDir := t.TempDir()
	const metaFiles = "metafiles.txt"
	for _, name := range []string{metaFiles, "covcounters.other"} {
		if err := os.WriteFile(filepath.Join(covDir, name), []byte(name), 0o666); err != nil {
			t.Fatal(err)
		}
	}

	if err := ConvertCoverToLcov(covDir, func(dir, profile string) error {
		// The counters of other processes must not be in the report.
		checkFiles(t, dir, metaFiles)
		if got, err := os.ReadFile(filepath.Join(dir, metaFiles)); err != nil || string(got) != metaFiles {
			t.Errorf("got %s with content %q and error %v, want %q", metaFiles, got, err, metaFiles)
		}
		// Raw counters and the profile must not use the space of COVERAGE_DIR.
		checkFiles(t, coverageDir)
		return os.WriteFile(profile, []byte("mode: set\n"), 0o666)
	}); err != nil {
		t.Fatal(err)
	}
	checkFiles(t, covDir, "covcounters.other", metaFiles)
}

func TestConvertCoverToLcovError(t *testing.T) {
	setCoverageDir(t)
	covDir := t.TempDir()

	want := errors.New("no space left on device")
	if got := ConvertCoverToLcov(covDir, func(_, profile string) error {
		// The profile is not complete.
		if err := os.WriteFile(profile, []byte("mode: set\n"), 0o666); err != nil {
			t.Error(err)
		}
		return want
	}); got != want {
		t.Errorf("got error %v, want %v", got, want)
	}
	checkFiles(t, covDir)
	checkFiles(t, coverageDir)
}
