/* Copyright 2026 The Bazel Authors. All rights reserved.

Licensed under the Apache License, Version 2.0 (the "License");
you may not use this file except in compliance with the License.
You may obtain a copy of the License at

   http://www.apache.org/licenses/LICENSE-2.0

Unless required by applicable law or agreed to in writing, software
distributed under the License is distributed on an "AS IS" BASIS,
WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
See the License for the specific language governing permissions and
limitations under the License.
*/

package main

import (
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"golang.org/x/tools/go/analysis"
)

var (
	analyzers []*analysis.Analyzer
	configs   map[string]config
)

const debugMode = false

func TestGenNogoMainLazyRegexp(t *testing.T) {
	tmpDir := t.TempDir()
	cfgPath := filepath.Join(tmpDir, "config.json")
	outPath := filepath.Join(tmpDir, "nogo_main.go")

	cfgJSON := `{
  "_base": {
    "exclude_files": {
      "third_party/": "skip vendored code",
      "\\.pb\\.go$": "skip generated protos"
    }
  },
  "sample_analyzer": {
    "only_files": {
      "^pkg/": "check only pkg"
    },
    "exclude_files": {
      "pkg/legacy/": "skip legacy directory"
    }
  }
}`
	if err := os.WriteFile(cfgPath, []byte(cfgJSON), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}

	if err := genNogoMain([]string{
		"-output", outPath,
		"-config", cfgPath,
		"-analyzer_importpath", "example.com/analyzers/sample",
	}); err != nil {
		t.Fatalf("genNogoMain failed: %v", err)
	}

	gotBytes, err := os.ReadFile(outPath)
	if err != nil {
		t.Fatalf("read generated output: %v", err)
	}
	got := string(gotBytes)

	if _, err := parser.ParseFile(token.NewFileSet(), outPath, got, parser.ParseComments); err != nil {
		t.Fatalf("generated nogo_main.go is not valid Go: %v\n%s", err, got)
	}
	if strings.Contains(got, "regexp.MustCompile") {
		t.Errorf("generated nogo_main.go should not eagerly call regexp.MustCompile:\n%s", got)
	}
	if strings.Contains(got, `"regexp"`) {
		t.Errorf("generated nogo_main.go should not import regexp:\n%s", got)
	}
	for _, want := range []string{
		"onlyFiles: []*lazyRegexp{",
		"excludeFiles: []*lazyRegexp{",
		`{pattern: "third_party/"},`,
		`{pattern: "\\.pb\\.go$"},`,
		`{pattern: "^pkg/"},`,
		`{pattern: "pkg/legacy/"},`,
		"// skip vendored code",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("generated nogo_main.go missing %q:\n%s", want, got)
		}
	}
}

func TestGenNogoMainInvalidPattern(t *testing.T) {
	tests := []struct {
		name string
		cfg  string
	}{
		{
			name: "invalid only_files regex",
			cfg:  `{"sample": {"only_files": {"[unclosed": "bad"}}}`,
		},
		{
			name: "invalid exclude_files regex",
			cfg:  `{"sample": {"exclude_files": {"(unclosed": "bad"}}}`,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			tmpDir := t.TempDir()
			cfgPath := filepath.Join(tmpDir, "config.json")
			outPath := filepath.Join(tmpDir, "nogo_main.go")
			if err := os.WriteFile(cfgPath, []byte(tc.cfg), 0o600); err != nil {
				t.Fatalf("write config: %v", err)
			}
			err := genNogoMain([]string{"-output", outPath, "-config", cfgPath})
			if err == nil {
				t.Fatalf("expected error for invalid pattern, got nil")
			}
			if !strings.Contains(err.Error(), "invalid pattern") {
				t.Errorf("expected invalid pattern error, got: %v", err)
			}
		})
	}
}

func TestLazyRegexpConcurrent(t *testing.T) {
	re := &lazyRegexp{pattern: `^pkg/foo/.*\.go$`}
	if re.re != nil {
		t.Fatal("expected regexp to start uncompiled")
	}

	var wg sync.WaitGroup
	for i := 0; i < 32; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			if !re.MatchString(fmt.Sprintf("pkg/foo/file%d.go", idx)) {
				t.Errorf("expected match for pkg/foo/file%d.go", idx)
			}
			if re.MatchString(fmt.Sprintf("pkg/bar/file%d.go", idx)) {
				t.Errorf("unexpected match for pkg/bar/file%d.go", idx)
			}
		}(i)
	}
	wg.Wait()

	if re.re == nil {
		t.Fatal("expected regexp to be compiled after MatchString")
	}
}

func newTestPackageAndPositions(filenames ...string) (*goPackage, map[string]token.Pos) {
	fset := token.NewFileSet()
	positions := make(map[string]token.Pos, len(filenames))
	for _, name := range filenames {
		f := fset.AddFile(name, -1, 100)
		positions[name] = f.Pos(1)
	}
	return &goPackage{fset: fset}, positions
}

func TestCheckAnalysisResultsLazyFiltering(t *testing.T) {
	withConfigs := func(t *testing.T, next map[string]config) {
		t.Helper()
		prev := configs
		configs = next
		t.Cleanup(func() {
			configs = prev
		})
	}

	t.Run("zero diagnostics compiles no regexes", func(t *testing.T) {
		basePat := &lazyRegexp{pattern: `third_party/`}
		analyzerPat := &lazyRegexp{pattern: `pkg/legacy/`}
		withConfigs(t, map[string]config{
			nogoBaseConfigName: {excludeFiles: []*lazyRegexp{basePat}},
			"checker":          {excludeFiles: []*lazyRegexp{analyzerPat}},
		})

		pkg, _ := newTestPackageAndPositions("pkg/foo/bar.go")
		act := &action{
			a:   &analysis.Analyzer{Name: "checker"},
			pkg: pkg,
		}
		diags, err := checkAnalysisResults([]*action{act}, pkg)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(diags) != 0 {
			t.Fatalf("expected 0 diagnostics, got %d", len(diags))
		}
		if basePat.re != nil || analyzerPat.re != nil {
			t.Fatalf("expected no regexes compiled when there are no diagnostics")
		}
	})

	t.Run("base exclude_files inherited and unused analyzers stay uncompiled", func(t *testing.T) {
		basePat := &lazyRegexp{pattern: `\.pb\.go$`}
		otherPat := &lazyRegexp{pattern: `pkg/other/`}
		withConfigs(t, map[string]config{
			nogoBaseConfigName: {excludeFiles: []*lazyRegexp{basePat}},
			"unused":           {excludeFiles: []*lazyRegexp{otherPat}},
		})

		pkg, pos := newTestPackageAndPositions("pkg/api/service.pb.go", "pkg/api/handler.go")
		act := &action{
			a:   &analysis.Analyzer{Name: "checker"},
			pkg: pkg,
			diagnostics: []analysis.Diagnostic{
				{Pos: pos["pkg/api/service.pb.go"], Message: "excluded"},
				{Pos: pos["pkg/api/handler.go"], Message: "kept"},
			},
		}
		diags, err := checkAnalysisResults([]*action{act}, pkg)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(diags) != 1 || diags[0].Message != "kept" {
			t.Fatalf("expected only 'kept' diagnostic, got %+v", diags)
		}
		if basePat.re == nil {
			t.Error("expected _base pattern to be compiled")
		}
		if otherPat.re != nil {
			t.Error("expected unrelated analyzer pattern to stay uncompiled")
		}
	})

	t.Run("analyzer exclude_files overrides base exclude_files", func(t *testing.T) {
		basePat := &lazyRegexp{pattern: `pkg/foo/`}
		overridePat := &lazyRegexp{pattern: `pkg/bar/`}
		withConfigs(t, map[string]config{
			nogoBaseConfigName: {excludeFiles: []*lazyRegexp{basePat}},
			"checker":          {excludeFiles: []*lazyRegexp{overridePat}},
		})

		pkg, pos := newTestPackageAndPositions("pkg/foo/a.go", "pkg/bar/b.go")
		act := &action{
			a:   &analysis.Analyzer{Name: "checker"},
			pkg: pkg,
			diagnostics: []analysis.Diagnostic{
				{Pos: pos["pkg/foo/a.go"], Message: "kept"},
				{Pos: pos["pkg/bar/b.go"], Message: "excluded"},
			},
		}
		diags, err := checkAnalysisResults([]*action{act}, pkg)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(diags) != 1 || diags[0].Message != "kept" {
			t.Fatalf("expected only 'kept' diagnostic, got %+v", diags)
		}
		if basePat.re != nil {
			t.Error("expected overridden _base pattern to stay uncompiled")
		}
		if overridePat.re == nil {
			t.Error("expected analyzer override pattern to be compiled")
		}
	})

	t.Run("only_files miss skips exclude_files compilation", func(t *testing.T) {
		onlyPat := &lazyRegexp{pattern: `^pkg/in/`}
		exclPat := &lazyRegexp{pattern: `^pkg/in/skip\.go$`}
		withConfigs(t, map[string]config{
			"checker": {
				onlyFiles:    []*lazyRegexp{onlyPat},
				excludeFiles: []*lazyRegexp{exclPat},
			},
		})

		pkg, pos := newTestPackageAndPositions("pkg/out/file.go")
		act := &action{
			a:   &analysis.Analyzer{Name: "checker"},
			pkg: pkg,
			diagnostics: []analysis.Diagnostic{
				{Pos: pos["pkg/out/file.go"], Message: "outside"},
			},
		}
		diags, err := checkAnalysisResults([]*action{act}, pkg)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(diags) != 0 {
			t.Fatalf("expected 0 diagnostics, got %+v", diags)
		}
		if onlyPat.re == nil {
			t.Error("expected only_files pattern to be compiled")
		}
		if exclPat.re != nil {
			t.Error("expected exclude_files pattern to stay uncompiled when only_files did not match")
		}
	})

	t.Run("only_files match then exclude_files filters", func(t *testing.T) {
		onlyPat := &lazyRegexp{pattern: `^pkg/in/`}
		exclPat := &lazyRegexp{pattern: `^pkg/in/skip\.go$`}
		withConfigs(t, map[string]config{
			"checker": {
				onlyFiles:    []*lazyRegexp{onlyPat},
				excludeFiles: []*lazyRegexp{exclPat},
			},
		})

		pkg, pos := newTestPackageAndPositions("pkg/in/keep.go", "pkg/in/skip.go")
		act := &action{
			a:   &analysis.Analyzer{Name: "checker"},
			pkg: pkg,
			diagnostics: []analysis.Diagnostic{
				{Pos: pos["pkg/in/keep.go"], Message: "kept"},
				{Pos: pos["pkg/in/skip.go"], Message: "excluded"},
			},
		}
		diags, err := checkAnalysisResults([]*action{act}, pkg)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if len(diags) != 1 || diags[0].Message != "kept" {
			t.Fatalf("expected only 'kept' diagnostic, got %+v", diags)
		}
		if onlyPat.re == nil || exclPat.re == nil {
			t.Error("expected both only_files and exclude_files patterns to be compiled")
		}
	})

	t.Run("concurrent checkAnalysisResults calls are race-free", func(t *testing.T) {
		withConfigs(t, map[string]config{
			nogoBaseConfigName: {excludeFiles: []*lazyRegexp{{pattern: `\.pb\.go$`}}},
			"checker": {
				onlyFiles:    []*lazyRegexp{{pattern: `^pkg/`}},
				excludeFiles: []*lazyRegexp{{pattern: `pkg/legacy/`}},
			},
		})

		pkg, pos := newTestPackageAndPositions("pkg/app/main.go", "pkg/legacy/old.go", "other/x.go")
		var wg sync.WaitGroup
		for i := 0; i < 16; i++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				act := &action{
					a:   &analysis.Analyzer{Name: "checker"},
					pkg: pkg,
					diagnostics: []analysis.Diagnostic{
						{Pos: pos["pkg/app/main.go"], Message: "kept"},
						{Pos: pos["pkg/legacy/old.go"], Message: "excluded"},
						{Pos: pos["other/x.go"], Message: "outside"},
					},
				}
				diags, err := checkAnalysisResults([]*action{act}, pkg)
				if err != nil {
					t.Errorf("unexpected error: %v", err)
					return
				}
				if len(diags) != 1 || diags[0].Message != "kept" {
					t.Errorf("expected only 'kept' diagnostic, got %+v", diags)
				}
			}()
		}
		wg.Wait()
	})
}

func syntheticPatterns(n int) []string {
	patterns := make([]string, n)
	for i := 0; i < n; i++ {
		switch i % 3 {
		case 0:
			patterns[i] = fmt.Sprintf(`^pkg/service%03d/legacy/handler_%03d\.go$`, i/10, i)
		case 1:
			patterns[i] = fmt.Sprintf(`generated/proto/v%d/pkg_%03d/.*\.pb\.go$`, (i%4)+1, i)
		default:
			patterns[i] = fmt.Sprintf(`third_party/module_%03d/(internal|vendor)/`, i)
		}
	}
	return patterns
}

func BenchmarkConfigInitZeroDiagnostics(b *testing.B) {
	pkg, _ := newTestPackageAndPositions("pkg/app/main.go")
	analyzer := &analysis.Analyzer{Name: "checker"}

	for _, count := range []int{50, 200, 500} {
		patterns := syntheticPatterns(count)

		b.Run(fmt.Sprintf("eager_%d", count), func(b *testing.B) {
			prev := configs
			b.Cleanup(func() { configs = prev })

			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				compiled := make([]*regexp.Regexp, len(patterns))
				for j, p := range patterns {
					compiled[j] = regexp.MustCompile(p)
				}
				configs = map[string]config{
					"checker": {},
				}
				act := &action{a: analyzer, pkg: pkg}
				diags, err := checkAnalysisResults([]*action{act}, pkg)
				if err != nil || len(diags) != 0 || len(compiled) != count {
					b.Fatalf("unexpected result: diags=%d err=%v", len(diags), err)
				}
			}
		})

		b.Run(fmt.Sprintf("lazy_%d", count), func(b *testing.B) {
			prev := configs
			b.Cleanup(func() { configs = prev })

			b.ReportAllocs()
			for i := 0; i < b.N; i++ {
				entries := make([]*lazyRegexp, len(patterns))
				for j, p := range patterns {
					entries[j] = &lazyRegexp{pattern: p}
				}
				configs = map[string]config{
					"checker": {excludeFiles: entries},
				}
				act := &action{a: analyzer, pkg: pkg}
				diags, err := checkAnalysisResults([]*action{act}, pkg)
				if err != nil || len(diags) != 0 {
					b.Fatalf("unexpected result: diags=%d err=%v", len(diags), err)
				}
			}
		})
	}
}
