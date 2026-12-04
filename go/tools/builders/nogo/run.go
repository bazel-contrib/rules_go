/* Copyright 2018 The Bazel Authors. All rights reserved.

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

// Package nogo loads Go packages and runs registered analyses.
package nogo

import (
	"bytes"
	"encoding/gob"
	"errors"
	"flag"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"io/ioutil"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"sync"

	"golang.org/x/tools/go/analysis"
	"golang.org/x/tools/go/gcexportdata"
	"golang.org/x/tools/internal/facts"
)

const nogoBaseConfigName = "_base"

// The exit codes and patch basename are part of the protocol with the
// bootstrap builder (../constants.go), which cannot import this package.
const (
	nogoSuccess   = 0
	nogoError     = 1
	nogoViolation = 3 // 2 is the Go runtime's exit status for a panic.

	nogoFixBasename = "nogo.patch"
)

var typesSizes = types.SizesFor("gc", os.Getenv("GOARCH"))

// Run loads a package and runs its configured analyzers. It returns an error
// or diagnostic message and its process exit code. The launcher expands Bazel
// parameter files and validates the analyzer graph before calling Run.
func Run(args []string, analyzers []*analysis.Analyzer, configs map[string]Config, debug bool) (error, int) {
	factMap := factMultiFlag{}
	flags := flag.NewFlagSet("nogo", flag.ExitOnError)
	flags.Var(&factMap, "fact", "Import path and file containing facts for that library, separated by '=' (may be repeated)'")
	factsOnly := flags.Bool("facts_only", false, "If true, only facts are emitted, no analyzers are run")
	importcfg := flags.String("importcfg", "", "The import configuration file")
	goVersion := flags.String("go_version", "", "The SDK Go version from rules_go, without the leading 'go' prefix (for example 1.24.3); nogo normalizes it for go/types")
	packagePath := flags.String("p", "", "The package path (importmap) of the package being compiled")
	xPath := flags.String("x", "", "The archive file where serialized facts should be written")
	nogoFixDir := flags.String("fix_dir", "", "The path of the directory to store the nogo fixes in")
	var ignores []string
	flags.Func("ignore", "Names of files to ignore", func(value string) error {
		ignores = append(ignores, value)
		return nil
	})
	flags.Parse(args)
	srcs := flags.Args()

	packageFile, importMap, err := readImportCfg(*importcfg)
	if err != nil {
		return fmt.Errorf("error parsing importcfg: %v", err), nogoError
	}

	normalizedGoVersion := normalizeGoVersion(*goVersion)

	diagnostics, pkg, err := checkPackage(analyzers, configs, *packagePath, normalizedGoVersion, packageFile, importMap, factMap, *factsOnly, srcs, ignores)
	if err != nil {
		return fmt.Errorf("error running analyzers: %v", err), nogoError
	}

	// Write the facts file for downstream consumers before failing due to diagnostics.
	if *xPath != "" {
		var factsContent []byte
		if pkg != nil {
			factsContent = pkg.facts.Encode()
		}

		if err := os.WriteFile(absoluteOutputPath(*xPath), factsContent, 0o666); err != nil {
			return fmt.Errorf("error writing facts: %v", err), nogoError
		}
	}

	var fset *token.FileSet
	if pkg != nil {
		fset = pkg.fset
	} else if len(diagnostics) > 0 {
		return fmt.Errorf("pkg should not be nil with diagnostics"), nogoError
	}

	exitCode := nogoSuccess
	var errMsg bytes.Buffer
	if len(diagnostics) > 0 {
		exitCode = nogoViolation
		if debug {
			// Force actions running nogo to fail to help debug issues.
			exitCode = nogoError
		}
		errMsg.WriteString("errors found by nogo during build-time code analysis:")
		for _, d := range diagnostics {
			fmt.Fprintf(&errMsg, "\n%s: %s (%s)", fset.Position(d.Pos), d.Message, d.analyzerName)
		}
	}

	if errs := saveSuggestedFixes(*nogoFixDir, diagnostics, fset); len(errs) > 0 {
		errMsg.WriteString("\nsaving suggested fixes:")
		for _, err := range errs {
			fmt.Fprintf(&errMsg, "\n%v", err)
		}
	}

	if errMsg.Len() > 0 {
		return errors.New(errMsg.String()), exitCode
	}
	return nil, exitCode
}

func saveSuggestedFixes(nogoFixDir string, diagnostics []diagnosticEntry, fset *token.FileSet) []error {
	if nogoFixDir == "" {
		return nil
	}
	var errs []error
	fixes, err := getFixes(diagnostics, fset)
	if err != nil {
		errs = append(errs, err)
	}
	if len(fixes) == 0 {
		return errs
	}
	patchFilePath := filepath.Join(nogoFixDir, nogoFixBasename)
	patchFile, err := os.Create(patchFilePath)
	if err != nil {
		errs = append(errs, fmt.Errorf("creating %q: %w", patchFilePath, err))
		return errs
	}
	defer patchFile.Close()
	if err := writePatch(patchFile, fixes); err != nil {
		errs = append(errs, err)
	}
	return errs
}

// Adapted from go/src/cmd/compile/internal/gc/main.go. Keep in sync.
func readImportCfg(file string) (packageFile map[string]string, importMap map[string]string, err error) {
	packageFile, importMap = make(map[string]string), make(map[string]string)
	data, err := ioutil.ReadFile(file)
	if err != nil {
		return nil, nil, fmt.Errorf("-importcfg: %v", err)
	}

	for lineNum, line := range strings.Split(string(data), "\n") {
		lineNum++ // 1-based
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}

		var verb, args string
		if i := strings.Index(line, " "); i < 0 {
			verb = line
		} else {
			verb, args = line[:i], strings.TrimSpace(line[i+1:])
		}
		var before, after string
		if i := strings.Index(args, "="); i >= 0 {
			before, after = args[:i], args[i+1:]
		}
		switch verb {
		default:
			return nil, nil, fmt.Errorf("%s:%d: unknown directive %q", file, lineNum, verb)
		case "importmap":
			if before == "" || after == "" {
				return nil, nil, fmt.Errorf(`%s:%d: invalid importmap: syntax is "importmap old=new"`, file, lineNum)
			}
			importMap[before] = after
		case "packagefile":
			if before == "" || after == "" {
				return nil, nil, fmt.Errorf(`%s:%d: invalid packagefile: syntax is "packagefile path=filename"`, file, lineNum)
			}
			packageFile[before] = after
		}
	}
	return packageFile, importMap, nil
}

func setAnalyzerFlags(a *analysis.Analyzer, flags map[string]string) error {
	for flagKey, flagVal := range flags {
		if strings.HasPrefix(flagKey, "-") {
			return fmt.Errorf("%s: flag should not begin with '-': %s", a.Name, flagKey)
		}
		if flag := a.Flags.Lookup(flagKey); flag == nil {
			return fmt.Errorf("%s: unrecognized flag: %s", a.Name, flagKey)
		}
		if err := a.Flags.Set(flagKey, flagVal); err != nil {
			return fmt.Errorf("%s: invalid value for flag: %s=%s: %w", a.Name, flagKey, flagVal, err)
		}
	}
	return nil
}

// checkPackage runs all the given analyzers on the specified package and
// returns the source code diagnostics that the must be printed in the build log.
// It returns an empty string if no source code diagnostics need to be printed.
//
// This implementation was adapted from that of golang.org/x/tools/go/checker/internal/checker.
func checkPackage(analyzers []*analysis.Analyzer, configs map[string]Config, packagePath, goVersion string, packageFile, importMap, factMap map[string]string, factsOnly bool, filenames, ignoreFiles []string) ([]diagnosticEntry, *goPackage, error) {
	// Register fact types and establish dependencies between analyzers.
	actions := make(map[*analysis.Analyzer]*action)
	var visit func(a *analysis.Analyzer) *action
	visit = func(a *analysis.Analyzer) *action {
		act, ok := actions[a]
		if !ok {
			act = &action{a: a}
			actions[a] = act
			for _, f := range a.FactTypes {
				act.usesFacts = true
				gob.Register(f)
			}
			act.deps = make([]*action, len(a.Requires))
			for i, req := range a.Requires {
				dep := visit(req)
				if dep.usesFacts {
					act.usesFacts = true
				}
				act.deps[i] = dep
			}
		}
		return act
	}

	// We populate flags for analyzers and their subanalyzers to depth of one. Some analyzers require to provide
	// flags to their dependencies e.g. nilaway has specific nilaway_config subanalyzer.
	for _, a := range analyzers {
		if cfg, ok := configs[a.Name]; ok {
			if err := setAnalyzerFlags(a, cfg.AnalyzerFlags); err != nil {
				return nil, nil, err
			}
		}
		for _, ra := range a.Requires {
			if cfg, ok := configs[ra.Name]; ok {
				if err := setAnalyzerFlags(ra, cfg.AnalyzerFlags); err != nil {
					return nil, nil, err
				}
			}
		}
	}

	// In facts-only mode diagnostics are discarded, so we only need to run
	// analyzers that produce facts.
	//
	// Note that this set may be disjoint from the initial set of analyzers: root
	// analyzers may consume results from required analyzers which themselves use
	// facts.
	roots := make([]*action, 0, len(analyzers))
	if factsOnly {
		for _, a := range factProducers(analyzers) {
			roots = append(roots, visit(a))
		}
	} else {
		for _, a := range analyzers {
			roots = append(roots, visit(a))
		}
	}
	if len(roots) == 0 {
		// No analyzers to run, return early.
		return nil, nil, nil
	}

	// Load the package, including AST, types, and facts.
	imp := newImporter(importMap, packageFile, factMap)
	pkg, err := load(packagePath, goVersion, imp, filenames)
	if err != nil {
		return nil, nil, fmt.Errorf("error loading package: %v", err)
	}

	for _, act := range actions {
		act.pkg = pkg
	}

	ignoreFilesSet := map[string]struct{}{}
	for _, ignore := range ignoreFiles {
		ignoreFilesSet[ignore] = struct{}{}
	}
	// Process nolint directives similar to golangci-lint.
	// Also skip over fully ignored files.
	for _, f := range pkg.syntax {
		if _, ok := ignoreFilesSet[pkg.fset.Position(f.Pos()).Filename]; ok {
			for _, act := range actions {
				act.nolint = append(act.nolint, &Range{
					from: pkg.fset.Position(f.Pos()),
					to:   pkg.fset.Position(f.End()).Line,
				})
			}
			continue
		}
		// CommentMap will correctly associate comments to the largest node group
		// applicable. This handles inline comments that might trail a large
		// assignment and will apply the comment to the entire assignment.
		commentMap := ast.NewCommentMap(pkg.fset, f, f.Comments)
		for node, groups := range commentMap {
			rng := &Range{
				from: pkg.fset.Position(node.Pos()),
				to:   pkg.fset.Position(node.End()).Line,
			}
			for _, group := range groups {
				for _, comm := range group.List {
					linters, ok := parseNolint(comm.Text)
					if !ok {
						continue
					}
					for analyzer, act := range actions {
						if linters == nil || linters[analyzer.Name] {
							act.nolint = append(act.nolint, rng)
						}
					}
				}
			}
		}
	}

	// Execute the analyzers.
	execAll(roots)

	diagnostics, err := checkAnalysisResults(roots, pkg, configs)
	return diagnostics, pkg, err
}

type Range struct {
	from token.Position
	to   int
}

// factProducers returns the set of analyzers that declare facts among the
// transitive closure of as.
func factProducers(as []*analysis.Analyzer) []*analysis.Analyzer {
	var producers []*analysis.Analyzer
	seen := make(map[*analysis.Analyzer]bool)
	var visit func(a *analysis.Analyzer)
	visit = func(a *analysis.Analyzer) {
		if seen[a] {
			return
		}
		seen[a] = true
		if len(a.FactTypes) > 0 {
			producers = append(producers, a)
		}
		for _, req := range a.Requires {
			visit(req)
		}
	}
	for _, a := range as {
		visit(a)
	}
	return producers
}

// An action represents one unit of analysis work: the application of
// one analysis to one package. Actions form a DAG within a
// package (as different analyzers are applied, either in sequence or
// parallel).
type action struct {
	once        sync.Once
	a           *analysis.Analyzer
	pass        *analysis.Pass
	pkg         *goPackage
	deps        []*action
	inputs      map[*analysis.Analyzer]interface{}
	result      interface{}
	diagnostics []analysis.Diagnostic
	usesFacts   bool
	err         error
	nolint      []*Range
}

func (act *action) String() string {
	return fmt.Sprintf("%s@%s", act.a, act.pkg)
}

func execAll(actions []*action) {
	var wg sync.WaitGroup
	wg.Add(len(actions))
	for _, act := range actions {
		go func(act *action) {
			defer wg.Done()
			act.exec()
		}(act)
	}
	wg.Wait()
}

func (act *action) exec() { act.once.Do(act.execOnce) }

func (act *action) execOnce() {
	// Analyze dependencies.
	execAll(act.deps)

	// Report an error if any dependency failed.
	var failed []string
	for _, dep := range act.deps {
		if dep.err != nil {
			failed = append(failed, dep.String())
		}
	}
	if failed != nil {
		sort.Strings(failed)
		act.err = fmt.Errorf("failed prerequisites: %s", strings.Join(failed, ", "))
		return
	}

	// Plumb the output values of the dependencies
	// into the inputs of this action.
	inputs := make(map[*analysis.Analyzer]interface{})
	for _, dep := range act.deps {
		// Same package, different analysis (horizontal edge):
		// in-memory outputs of prerequisite analyzers
		// become inputs to this analysis pass.
		inputs[dep.a] = dep.result
	}

	ignoreNolintReporter := func(d analysis.Diagnostic) {
		pos := act.pkg.fset.Position(d.Pos)
		for _, rng := range act.nolint {
			// The list of nolint ranges is built for the entire package. Make sure we
			// only apply ranges to the correct file.
			if pos.Filename != rng.from.Filename {
				continue
			}
			if pos.Line < rng.from.Line || pos.Line > rng.to {
				continue
			}
			// Found a nolint range. Ignore the issue.
			return
		}
		act.diagnostics = append(act.diagnostics, d)
	}

	// Run the analysis.
	factFilter := make(map[reflect.Type]bool)
	for _, f := range act.a.FactTypes {
		factFilter[reflect.TypeOf(f)] = true
	}
	pass := &analysis.Pass{
		Analyzer:          act.a,
		Fset:              act.pkg.fset,
		Files:             act.pkg.syntax,
		Pkg:               act.pkg.types,
		TypesInfo:         act.pkg.typesInfo,
		ResultOf:          inputs,
		Report:            ignoreNolintReporter,
		ImportPackageFact: act.pkg.facts.ImportPackageFact,
		ExportPackageFact: act.pkg.facts.ExportPackageFact,
		ImportObjectFact:  act.pkg.facts.ImportObjectFact,
		ExportObjectFact:  act.pkg.facts.ExportObjectFact,
		AllPackageFacts:   func() []analysis.PackageFact { return act.pkg.facts.AllPackageFacts(factFilter) },
		AllObjectFacts:    func() []analysis.ObjectFact { return act.pkg.facts.AllObjectFacts(factFilter) },
		TypesSizes:        typesSizes,
	}
	act.pass = pass

	var err error
	defer func() {
		if r := recover(); r != nil {
			// If the analyzer panics, we catch it here and return an error.
			act.err = fmt.Errorf("panic: %v", r)
		}
	}()
	if !act.pkg.illTyped || pass.Analyzer.RunDespiteErrors {
		act.result, err = pass.Analyzer.Run(pass)
		if err == nil {
			if got, want := reflect.TypeOf(act.result), pass.Analyzer.ResultType; got != want {
				err = fmt.Errorf(
					"internal error: on package %s, analyzer %s returned a result of type %v, but declared ResultType %v",
					pass.Pkg.Path(), pass.Analyzer, got, want)
			}
		}
	}
	act.err = err
}

// load parses and type checks the source code in each file in filenames.
// load also deserializes facts stored for imported packages.
func load(packagePath, goVersion string, imp *importer, filenames []string) (*goPackage, error) {
	if len(filenames) == 0 {
		return nil, errors.New("no filenames")
	}
	var syntax []*ast.File
	for _, file := range filenames {
		s, err := parser.ParseFile(imp.fset, file, nil, parser.ParseComments)
		if err != nil {
			return nil, err
		}
		syntax = append(syntax, s)
	}
	pkg := &goPackage{fset: imp.fset, syntax: syntax}

	config := types.Config{
		GoVersion: goVersion,
		Importer:  imp,
	}
	info := &types.Info{
		Types:      make(map[ast.Expr]types.TypeAndValue),
		Instances:  make(map[*ast.Ident]types.Instance),
		Uses:       make(map[*ast.Ident]types.Object),
		Defs:       make(map[*ast.Ident]types.Object),
		Implicits:  make(map[ast.Node]types.Object),
		Scopes:     make(map[ast.Node]*types.Scope),
		Selections: make(map[*ast.SelectorExpr]*types.Selection),
	}

	initFileVersions(info)

	types, err := config.Check(packagePath, pkg.fset, syntax, info)
	if err != nil {
		pkg.illTyped, pkg.typeCheckError = true, err
	}
	pkg.types, pkg.typesInfo = types, info

	pkg.facts, err = facts.NewDecoder(pkg.types, imp.cachedPackage).Decode(imp.readFacts)
	if err != nil {
		return nil, fmt.Errorf("internal error decoding facts: %v", err)
	}

	return pkg, nil
}

// A goPackage describes a loaded Go package.
type goPackage struct {
	// fset provides position information for types, typesInfo, and syntax.
	// It is set only when types is set.
	fset *token.FileSet
	// syntax is the package's syntax trees.
	syntax []*ast.File
	// types provides type information for the package.
	types *types.Package
	// facts contains information saved by the analysis framework. Passes may
	// import facts for imported packages and may also export facts for this
	// package to be consumed by analyses in downstream packages.
	facts *facts.Set
	// illTyped indicates whether the package or any dependency contains errors.
	// It is set only when types is set.
	illTyped bool
	// typeCheckError contains any error encountered during type-checking. It is
	// only set when illTyped is true.
	typeCheckError error
	// typesInfo provides type information about the package's syntax trees.
	// It is set only when syntax is set.
	typesInfo *types.Info
}

func (g *goPackage) String() string {
	return g.types.Path()
}

// checkAnalysisResults checks the analysis diagnostics in the given actions
// and returns a string containing all the diagnostics that should be printed
// to the build log.
func checkAnalysisResults(actions []*action, pkg *goPackage, configs map[string]Config) ([]diagnosticEntry, error) {
	var diagnostics []diagnosticEntry
	var errs []error
	cwd, err := os.Getwd()
	if cwd == "" || err != nil {
		errs = append(errs, fmt.Errorf("nogo failed to get CWD: %w", err))
	}
	numSkipped := 0
	for _, act := range actions {
		if act.pkg.illTyped && !act.a.RunDespiteErrors {
			// Don't report type-checking errors once per analyzer.
			numSkipped++
			continue
		}
		if act.err != nil {
			// Analyzer failed.
			errs = append(errs, fmt.Errorf("analyzer %q failed: %v", act.a.Name, act.err))
			continue
		}
		if len(act.diagnostics) == 0 {
			continue
		}
		var currentConfig Config
		// Use the base config if it exists.
		if baseConfig, ok := configs[nogoBaseConfigName]; ok {
			currentConfig = baseConfig
		}
		// Overwrite the config with the desired config. Any unset fields
		// in the config will default to the base config.
		if actionConfig, ok := configs[act.a.Name]; ok {
			if actionConfig.AnalyzerFlags != nil {
				currentConfig.AnalyzerFlags = actionConfig.AnalyzerFlags
			}
			if actionConfig.OnlyFiles != nil {
				currentConfig.OnlyFiles = actionConfig.OnlyFiles
			}
			if actionConfig.ExcludeFiles != nil {
				currentConfig.ExcludeFiles = actionConfig.ExcludeFiles
			}
		}

		if currentConfig.OnlyFiles == nil && currentConfig.ExcludeFiles == nil {
			for _, diag := range act.diagnostics {
				diagnostics = append(diagnostics, diagnosticEntry{Diagnostic: diag, analyzerName: act.a.Name})
			}
			continue
		}
		// Discard diagnostics based on the analyzer configuration.
		for _, d := range act.diagnostics {
			// NOTE(golang.org/issue/31008): nilness does not set positions,
			// so don't assume the position is valid.
			p := pkg.fset.Position(d.Pos)
			filename := "-"
			if p.IsValid() {
				filename = p.Filename
			}
			if cwd != "" {
				if relname, err := filepath.Rel(cwd, filename); err == nil {
					filename = relname
				}
			}
			include := true
			if len(currentConfig.OnlyFiles) > 0 {
				// This analyzer emits diagnostics for only a set of files.
				include = false
				for _, pattern := range currentConfig.OnlyFiles {
					if pattern.MatchString(filename) {
						include = true
						break
					}
				}
			}
			if include {
				for _, pattern := range currentConfig.ExcludeFiles {
					if pattern.MatchString(filename) {
						include = false
						break
					}
				}
			}
			if include {
				diagnostics = append(diagnostics, diagnosticEntry{Diagnostic: d, analyzerName: act.a.Name})
			}
		}
	}
	if numSkipped > 0 {
		errs = append(errs, fmt.Errorf("%d analyzers skipped due to type-checking error: %v", numSkipped, pkg.typeCheckError))
	}
	sort.Slice(diagnostics, func(i, j int) bool {
		return diagnostics[i].Pos < diagnostics[j].Pos
	})

	if len(errs) == 0 {
		return diagnostics, nil
	}

	errMsg := &bytes.Buffer{}
	sep := ""
	for _, err := range errs {
		errMsg.WriteString(sep)
		sep = "\n"
		errMsg.WriteString(err.Error())
	}
	return diagnostics, errors.New(errMsg.String())
}

// Config determines how an analyzer is configured and which files it reports.
// The generated launcher supplies these values.
type Config struct {
	// OnlyFiles is a list of regular expressions that match files an analyzer
	// will emit diagnostics for. When empty, the analyzer will emit diagnostics
	// for all files.
	OnlyFiles []*regexp.Regexp

	// ExcludeFiles is a list of regular expressions that match files that an
	// analyzer will not emit diagnostics for.
	ExcludeFiles []*regexp.Regexp

	// AnalyzerFlags is a map of flag names to flag values which will be passed
	// to Analyzer.Flags. Note that no leading '-' should be present in a flag
	// name
	AnalyzerFlags map[string]string
}

// importer is an implementation of go/types.Importer that imports type
// information from the export data in compiled .a files.
type importer struct {
	fset         *token.FileSet
	importMap    map[string]string         // map import path in source code to package path
	packageCache map[string]*types.Package // cache of previously imported packages
	packageFile  map[string]string         // map package path to .a file with export data
	factMap      map[string]string         // map import path in source code to file containing serialized facts
}

func newImporter(importMap, packageFile map[string]string, factMap map[string]string) *importer {
	return &importer{
		fset:         token.NewFileSet(),
		importMap:    importMap,
		packageCache: make(map[string]*types.Package),
		packageFile:  packageFile,
		factMap:      factMap,
	}
}

func (i *importer) Import(path string) (*types.Package, error) {
	if imp, ok := i.importMap[path]; ok {
		// Translate import path if necessary.
		path = imp
	}
	if path == "unsafe" {
		// Special case: go/types has pre-defined type information for unsafe.
		// See https://github.com/golang/go/issues/13882.
		return types.Unsafe, nil
	}
	if pkg, ok := i.packageCache[path]; ok && pkg.Complete() {
		return pkg, nil // cache hit
	}

	archive, ok := i.packageFile[path]
	if !ok {
		return nil, fmt.Errorf("could not import %q", path)
	}
	// open file
	f, err := os.Open(archive)
	if err != nil {
		return nil, err
	}
	defer func() {
		f.Close()
		if err != nil {
			// add file name to error
			err = fmt.Errorf("reading export data: %s: %v", archive, err)
		}
	}()

	r, err := gcexportdata.NewReader(f)
	if err != nil {
		return nil, err
	}

	return gcexportdata.Read(r, i.fset, i.packageCache, path)
}

// cachedPackage returns the already-imported package with the given path, or
// nil. The package cache holds every package (perhaps indirect) that may own an
// object facts are attached to, which is the lookup facts.NewDecoder needs.
func (i *importer) cachedPackage(path string) *types.Package {
	return i.packageCache[path]
}

func (i *importer) readFacts(pkgPath string) ([]byte, error) {
	facts := i.factMap[pkgPath]
	if facts == "" {
		// Packages that were not built with the nogo toolchain will not be
		// analyzed, so there's no opportunity to store facts. This includes
		// packages in the standard library and packages built with go_tool_library,
		// such as coverdata. Analyzers are expected to hard code information
		// about standard library definitions and must gracefully handle packages
		// that don't have facts. For example, the "printf" analyzer must know
		// fmt.Printf accepts a format string.
		return nil, nil
	}
	return os.ReadFile(facts)
}

type factMultiFlag map[string]string

func (m *factMultiFlag) String() string {
	if m == nil || len(*m) == 0 {
		return ""
	}
	return fmt.Sprintf("%v", *m)
}

func (m *factMultiFlag) Set(v string) error {
	parts := strings.Split(v, "=")
	if len(parts) != 2 {
		return fmt.Errorf("badly formatted -fact flag: %s", v)
	}
	(*m)[parts[0]] = parts[1]
	return nil
}

// absoluteOutputPath keeps handling of paths identical to the bootstrap builder.
// Go on Windows may need the absolute form to address a long path.
func absoluteOutputPath(path string) string {
	if strings.HasPrefix(path, "__BAZEL_") {
		return path
	}
	if abs, err := filepath.Abs(path); err == nil {
		return abs
	}
	return path
}
